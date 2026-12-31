# Frontend — React + TypeScript + Ant Design trên Vercel

Giao diện chính của Ký Ức là SPA **React 19 + TypeScript + Vite + Ant Design 6**, đặt trong [`frontend/`](../frontend/), build tĩnh và deploy lên **Vercel** với custom domain `https://memory-saving-test1-fe.vucongtuanduong.dpdns.org`. Backend (Go + Neon + k3s + ArgoCD) giữ nguyên; trình duyệt gọi API qua đường dẫn same-origin `/api/*` và Vercel rewrite đường dẫn này về gateway `https://memory-saving-test1-api.vucongtuanduong.dpdns.org/api/*`.

Quyết định và đánh đổi: [ADR 0010](adr/0010-react-antd-vercel.md). Go SSR cũ (`web/`) đã được **bỏ hẳn** khỏi code — xem [ADR 0011](adr/0011-remove-go-ssr.md); API gateway chỉ còn REST API + auth + presign, `GET /` redirect sang FE.

## 1. Vì sao React + Ant Design + Vercel

| Tiêu chí | Go SSR + vanilla JS (M1 gốc, đã bỏ) | **React TS + AntD trên Vercel (chọn)** | Next.js SSR trên Vercel |
| --- | --- | --- | --- |
| Công sức UI phức tạp (modal, upload nhiều file, DatePicker, preview ảnh) | Tự viết nhiều JS/CSS | Component dựng sẵn, type-safe, HMR | Tốt, nhưng thêm server runtime |
| RAM trong cluster k3s 7.6 GB | 0 MiB thêm | **0 MiB** — chỉ file tĩnh trên CDN Vercel | 0 MiB trong cluster nhưng phụ thuộc serverless/SSR |
| Deploy | Chung image Go + ArgoCD | 2 nơi: Vercel (FE) + k3s/ArgoCD (API) | 2 nơi + cấu hình serverless phức tạp |
| SEO / SSR | Có (không cần cho app riêng tư) | Không cần; SPA sau đăng nhập | Có nhưng không cần |
| Cookie & CORS | Same-origin | Same-origin nhờ Vercel rewrite `/api`; CORS chỉ là tuỳ chọn | Same-origin |
| Bundle / dependency | Rất nhỏ, không toolchain Node | ~1.03 MB JS (~332 KB gzip) + AntD; cần Node/pnpm lúc build | Nặng hơn |

Kết luận: với yêu cầu dùng React TypeScript + Ant Design giống mô hình `web-grading-system-fe`, Vercel là chỗ đặt hợp lý vì **không tốn RAM cluster**, CDN sẵn, build tách khỏi pipeline image Go; đổi lại có thêm một bề mặt deploy và phụ thuộc Vercel. Go SSR đã được bỏ để tránh trùng lặp UI và giảm bề mặt bảo trì ([ADR 0011](adr/0011-remove-go-ssr.md)).

## 2. Kiến trúc request

```mermaid
flowchart LR
  B["Trình duyệt<br/>https://memory-saving-test1-fe.vucongtuanduong.dpdns.org"] -->|"GET tĩnh (HTML/JS/CSS)"| V["Vercel CDN<br/>custom domain -fe"]
  B -->|"GET/POST /api/* (same-origin)"| V
  V -->|"rewrite /api/:path*"| CF["Cloudflare edge<br/>TLS · DNS · WAF · Access"]
  CF -->|"Cloudflare Tunnel (cloudflared trên host)"| TR["Traefik k3s"]
  TR -->|"host: memory-saving-test1-api..."| API["kyuc-api:8080"]
  API --> CAT["kyuc-catalog"]
  API --> DB[("Neon gateway")]
  CAT --> DB2[("Neon catalog")]
  B -->|"PUT/GET presigned URL — trực tiếp, không qua Vercel/tunnel"| S3[("Backblaze B2")]
```

- **API same-origin qua Vercel rewrite**: `frontend/vercel.json` khai báo
  `rewrites: [{ "source": "/api/:path*", "destination": "https://memory-saving-test1-api.vucongtuanduong.dpdns.org/api/:path*" }]`.
  Trình duyệt thấy mọi request API cùng origin `https://memory-saving-test1-fe.vucongtuanduong.dpdns.org`, nên cookie session `HttpOnly` (host-only, `SameSite=Lax`) hoạt động bình thường và **không cần CORS ở gateway** (`KYUC_FRONTEND_ORIGINS` để trống). Nếu truy cập bằng domain `.vercel.app` (preview/prod mặc định), cookie vẫn first-party trên domain đó và rewrite vẫn hoạt động; domain chuẩn là `-fe`.
- **Upload ảnh không đi qua Vercel hay Cloudflare Tunnel**: FE tính SHA-256 bằng Web Crypto, xin presigned URL từ API, rồi `PUT` trực tiếp lên Backblaze B2 bằng XHR (có progress). Vì vậy bucket B2 **phải thêm origin FE `https://memory-saving-test1-fe...`**, preview domain nếu cần, và `http://localhost:5173` vào CORS (mục 6).
- **API gateway không còn phục vụ HTML**: `GET https://memory-saving-test1-api.vucongtuanduong.dpdns.org/` redirect 302 sang `KYUC_FRONTEND_URL` (`https://memory-saving-test1-fe...`); các đường dẫn SSR cũ `/login`, `/day/*`, `/static/*`, `/sw.js`, `/manifest.webmanifest` trả 404. API chỉ còn `/healthz`, `/readyz`, `/metrics`, `/api/v1/*`.

## 3. Tính năng M1

- **Đăng nhập / đăng xuất**: form AntD, hiển thị lỗi tiếng Việt thân thiện (sai mật khẩu, 429 quá nhiều lần thử, Neon cold start 503), tự gọi `/api/v1/auth/me` khi mở trang để khôi phục session.
- **Trang ngày**: chọn ngày bằng DatePicker, nút Trước/Sau/Hôm nay, thống kê số kỷ niệm / số ảnh / tổng dung lượng, skeleton khi tải, empty state, nút tải lại.
- **Thẻ kỷ niệm**: ghi chú, địa điểm, người, thẻ; ảnh hiển thị qua presigned GET trong `Image.PreviewGroup` (phóng to/chuyển ảnh); chip EXIF (camera, thời gian chụp, GPS, kích thước) và badge đã xác minh SHA-256.
- **Thêm kỷ niệm**: modal form (ngày, ghi chú, địa điểm, người, thẻ) + `Upload.Dragger` chọn nhiều ảnh JPEG/PNG/WebP tối đa 25 MB/ảnh; mỗi file được tính SHA-256, presign, PUT có thanh tiến độ, complete, rồi tạo memory; upload tuần tự, file lỗi có thể thử lại.
- **Ngôn ngữ & giao diện**: AntD locale `viVN`, theme tuỳ chỉnh trong `src/theme.ts`, responsive cho điện thoại và desktop.

Cấu trúc:

```text
frontend/
├── index.html
├── package.json / pnpm-lock.yaml     # pin React 19.2.8, AntD ^6.6.5, Vite 8.2.1, TS 6.0.3, pnpm 12.29.0
├── vite.config.ts                    # dev proxy /api → VITE_API_PROXY_TARGET (mặc định http://localhost:8080)
├── vercel.json                       # framework vite, build pnpm build, output dist, rewrite /api, SPA fallback, headers
├── .env.example
├── public/favicon.svg
└── src/
    ├── main.tsx                      # ConfigProvider viVN + AntdApp + theme
    ├── App.tsx                       # boot getMe → LoginScreen / AppHeader + DayWorkspace
    ├── api.ts                        # fetch credentials include, ApiError, các endpoint /api/v1/*
    ├── upload.ts                     # validate file, Web Crypto SHA-256, presign, XHR PUT progress, complete
    ├── errors.ts                     # map lỗi API/mạng sang thông báo tiếng Việt
    ├── theme.ts / index.css / types.ts
    └── components/
        ├── LoginScreen.tsx
        ├── AppHeader.tsx
        ├── DayWorkspace.tsx
        ├── MemoryCard.tsx
        └── AddMemoryModal.tsx
```

## 4. Chạy local

Yêu cầu: **Node 24 LTS trở lên** (CI/Vercel pin Node 24; local đã test với Node 26.15.1) + **pnpm 12.29.0** (hoặc `corepack enable`). Backend local chạy theo [runbook mục 1](runbook.md#1-chạy-local-không-cần-k3s) (Postgres + RustFS + 4 service, API ở `:8080`).

```bash
cd frontend
cp .env.example .env.local   # tuỳ chọn: VITE_API_PROXY_TARGET nếu API không ở http://localhost:8080
pnpm install
pnpm dev                     # http://localhost:5173
```

- Vite proxy `/api` → `http://localhost:8080`, nên login/list memory hoạt động same-origin trên `http://localhost:5173` **không cần CORS gateway**.
- **Upload ảnh trong browser local vẫn cần CORS bucket**: presigned PUT đi thẳng từ `http://localhost:5173` tới RustFS/B2. Với RustFS local, khởi động lại container với origin `http://localhost:5173` (xem [runbook mục 1.1](runbook.md#11-postgres--rustfs-s3-local)); với B2 thật, thêm `http://localhost:5173` vào CORS bucket (mục 6).
- Local API hiện đã hỗ trợ CORS nếu bạn muốn FE gọi trực tiếp không qua Vite proxy (đặt `VITE_API_BASE_URL=http://localhost:8080` + `KYUC_FRONTEND_ORIGINS=http://localhost:5173` + `KYUC_COOKIE_SAMESITE=lax`); mặc định Vite proxy same-origin không cần CORS.
- Web Crypto chỉ có trong secure context: `http://localhost` được coi là secure context; truy cập qua IP LAN HTTP sẽ không tính được SHA-256.

Kiểm tra build:

```bash
cd frontend
pnpm build       # tsc -b && vite build → dist/
pnpm typecheck   # chỉ typecheck
pnpm preview     # xem thử dist/ (không có proxy /api, cần VITE_API_BASE_URL nếu muốn gọi API)
```

## 5. Deploy lên Vercel

1. Push repo lên GitHub (cùng repo với backend).
2. Vercel → **Add New → Project** → Import repo.
3. Cấu hình project:
   - **Root Directory**: `frontend`
   - **Framework Preset**: Vite (Vercel đọc `frontend/vercel.json`: `buildCommand: pnpm build`, `outputDirectory: dist`)
   - **Node.js Version**: 24.x (khớp CI); pnpm được kích hoạt theo `packageManager` trong `package.json`.
   - **Environment Variables**: không bắt buộc. Chỉ đặt `VITE_API_BASE_URL` nếu chọn chế độ direct API (mục 7).
4. **Custom domain FE**: Vercel → Project → Settings → Domains → thêm `memory-saving-test1-fe.vucongtuanduong.dpdns.org`. Trong Cloudflare DNS của `vucongtuanduong.dpdns.org`, tạo bản ghi **CNAME** `memory-saving-test1-fe` → `cname.vercel-dns.com` (DNS-only / theo hướng dẫn Vercel; không trỏ vào Traefik/cloudflared vì FE phục vụ từ Vercel). Chờ Vercel xác nhận domain.
5. Deploy. `frontend/vercel.json` đã cấu hình:
   - rewrite `/api/:path*` → `https://memory-saving-test1-api.vucongtuanduong.dpdns.org/api/:path*` (đổi domain API thì sửa đúng một dòng này);
   - rewrite `/(.*)` → `/index.html` để refresh route SPA không 404;
   - header `Cache-Control: no-store` cho `/api/*` và các header an toàn cơ bản (`X-Content-Type-Options`, `Referrer-Policy`, `X-Frame-Options`).
6. Thêm origin vào CORS bucket Backblaze B2 (mục 6): `https://memory-saving-test1-fe.vucongtuanduong.dpdns.org` và `http://localhost:5173` (và preview domain nếu cần) — nếu thiếu, trang vẫn đăng nhập/xem được nhưng upload ảnh sẽ báo lỗi CORS.
7. Mở `https://memory-saving-test1-fe.vucongtuanduong.dpdns.org` (hoặc domain `.vercel.app`), đăng nhập bằng user đã tạo bằng `kyuc createuser`, thử thêm kỷ niệm + upload ảnh.

Lưu ý:

- Mỗi lần push lên nhánh production, Vercel tự build/deploy FE; không đi qua GitHub Actions image/ArgoCD. CI trong repo vẫn chạy job `frontend` (`pnpm install --frozen-lockfile && pnpm build`) để chặn lỗi type/build trước khi merge.
- Preview deployment (`https://<project>-<hash>.vercel.app`) có origin khác production: nếu muốn upload ảnh trên preview, thêm từng origin preview vào CORS bucket hoặc dùng preview domain cố định. Custom domain `-fe` chỉ dành cho production.
- Nếu bật **Cloudflare Access** cho host API (`memory-saving-test1-api...`), request rewrite từ Vercel (server-side) sẽ bị Access chặn (302 về trang login Access) → cần tạo Access policy **bypass** cho đường dẫn `/api/*` (hoặc dùng direct API mode + CORS).
- Vercel không tự deploy backend; backend vẫn deploy bằng `./setup.sh` / ArgoCD theo [runbook](runbook.md#5-secrets-cloudflare-tunnel-argocd-và-deploy).
- `.env` (đã tạo sẵn, gitignored) có sẵn các hostname `KYUC_HOST_FE`, `KYUC_HOST_API`, `KYUC_FRONTEND_URL`, `KYUC_PUBLIC_BASE_URL` để bạn đối chiếu khi khai Vercel/Cloudflare/CORS.

## 6. CORS bucket Backblaze B2 cho origin Vercel

FE upload ảnh trực tiếp lên bucket B2 bằng presigned PUT, nên bucket phải cho phép origin của FE. Thêm vào `allowedOrigins`:

- `https://memory-saving-test1-fe.vucongtuanduong.dpdns.org` (domain FE production — bắt buộc)
- `https://<project>-<preview>.vercel.app` (từng preview domain nếu cần upload trên preview)
- `http://localhost:5173` (FE dev)

Giữ nguyên `allowedHeaders: content-type` (presigned PUT ký `Content-Type`), methods `PUT, GET, HEAD`, `exposeHeaders: ETag`. Không nên dùng `*` cho `allowedOrigins` vì đây là bucket chứa ảnh gốc riêng tư. Chi tiết JSON mẫu và lệnh kiểm tra: [runbook mục 3](runbook.md#3-bucket-backblaze-b2--cors).

## 7. Chế độ direct API (không qua Vercel rewrite)

Mặc định FE gọi same-origin `/api/*` để Vercel rewrite sang gateway. Nếu không muốn phụ thuộc rewrite của Vercel (hoặc rewrite gặp lỗi cookie/header), có thể cho FE gọi thẳng gateway:

1. Trên Vercel (hoặc `frontend/.env.local` khi dev), đặt:
   ```bash
   VITE_API_BASE_URL=https://memory-saving-test1-api.vucongtuanduong.dpdns.org
   ```
   rồi redeploy FE (Vite nhúng biến lúc build).
2. Trên gateway, đặt `KYUC_FRONTEND_ORIGINS` (ConfigMap `deploy/k8s/base/configmap.yaml`) thành danh sách origin FE, cách nhau dấu phẩy, ví dụ:
   ```yaml
   KYUC_FRONTEND_ORIGINS: "https://memory-saving-test1-fe.vucongtuanduong.dpdns.org,http://localhost:5173"
   ```
   - Origin được chuẩn hoá lowercase, dạng `scheme://host[:port]`, không có path/`/` cuối.
   - Gateway trả `Access-Control-Allow-Origin: <origin>`, `Access-Control-Allow-Credentials: true`, `Vary: Origin`; preflight `OPTIONS` trả 204 kèm methods/headers cho origin hợp lệ, **403** cho origin lạ.
   - Khi `KYUC_FRONTEND_ORIGINS` rỗng (mặc định), gateway không gắn header CORS.
3. Cookie session: khi có `KYUC_FRONTEND_ORIGINS`, `KYUC_COOKIE_SAMESITE` mặc định chuyển thành **`none`** (bắt buộc `KYUC_COOKIE_SECURE=true` — ConfigMap production đã đặt `true`). Có thể đặt tay `KYUC_COOKIE_SAMESITE=none` hoặc `lax`.
4. Restart pod `kyuc-api` sau khi đổi ConfigMap.

Đánh đổi của direct API: cookie là **cross-site** (`SameSite=None`) nên trình duyệt chặn cookie bên thứ ba (Safari ITP, chế độ chặn cookie của Chrome/Firefox) có thể không giữ session; ngoài ra CORS mở thêm bề mặt và phải khai báo origin chính xác. Vì vậy rewrite same-origin là mặc định khuyến nghị.

## 8. Bảo mật & giới hạn

- FE chỉ chứa mã tĩnh, **không có secret**; session nằm trong cookie `HttpOnly` do gateway set, JS không đọc được token. Không lưu token trong `localStorage`.
- `frontend/vercel.json` đặt `X-Content-Type-Options: nosniff`, `Referrer-Policy: strict-origin-when-cross-origin`, `X-Frame-Options: DENY`; CSP chưa cấu hình trên Vercel — có thể thêm header CSP qua `vercel.json` ở M2 nếu cần.
- Upload kiểm tra phía client (MIME, kích thước 25 MB) chỉ để phản hồi nhanh; server vẫn kiểm tra lại kích thước/MIME và worker xác minh SHA-256 + EXIF.
- Giới hạn M1: chưa có PWA/manifest cho React (PWA cũ đã bỏ cùng Go SSR), chưa có test browser tự động (Playwright) — xem [milestones](milestones.md).
- Rủi ro phụ thuộc: Vercel là dịch vụ ngoài (hạn mức free tier, thay đổi chính sách); không còn fallback UI SSR trong cluster, nếu Vercel gặp sự cố chỉ API còn hoạt động (có thể thêm lại fallback hoặc nhúng static vào image Go nếu cần).

## 9. Troubleshooting

| Triệu chứng | Nguyên nhân | Cách xử lý |
| --- | --- | --- |
| Refresh ở đường dẫn con bị 404 trên Vercel | Thiếu SPA fallback | Kiểm tra `rewrites` `/(.*)` → `/index.html` trong `frontend/vercel.json` |
| Gọi API trả 404/502 trên Vercel | Rewrite sai domain API, gateway/tunnel chưa chạy | `curl https://memory-saving-test1-api.vucongtuanduong.dpdns.org/healthz`; đối chiếu `destination` trong `vercel.json`; xem Deployment logs trên Vercel |
| Custom domain `-fe` chưa hoạt động | Chưa thêm domain trong Vercel hoặc DNS CNAME chưa đúng | Vercel → Settings → Domains thêm `memory-saving-test1-fe...`; Cloudflare DNS CNAME `memory-saving-test1-fe` → `cname.vercel-dns.com`; chờ verify |
| Đăng nhập xong vẫn quay lại form login | Cookie không được giữ: rewrite không forward `Set-Cookie`, hoặc đang ở direct API với cookie bị chặn | Mở DevTools → Network xem `Set-Cookie` ở `/api/v1/auth/login`; kiểm tra HTTPS; thử direct API + `KYUC_FRONTEND_ORIGINS` + `SameSite=None`; kiểm tra Cloudflare Access có chặn `/api/*` không |
| Upload ảnh lỗi CORS/network, login/xem ảnh bình thường | Bucket B2/RustFS thiếu origin Vercel hoặc `localhost:5173` | Thêm origin vào CORS bucket (mục 6); nhớ `allowedHeaders` có `content-type`, methods có `PUT` |
| Lỗi `crypto.subtle is undefined` | Trang chạy HTTP không phải localhost | Dùng HTTPS (Vercel/Cloudflare) hoặc `http://localhost:5173` |
| `pnpm install` báo lockfile lệch | Sửa `package.json` mà chưa cập nhật lock | Chạy `pnpm install` ở local, commit cả `pnpm-lock.yaml` |
| Preflight tới gateway trả 403 | Origin không có trong `KYUC_FRONTEND_ORIGINS` | Thêm đúng `scheme://host[:port]` (không có `/` cuối), restart `kyuc-api` |

## 10. Kiểm chứng đã chạy

- `pnpm install --frozen-lockfile` + `pnpm build` pass (TypeScript 6 + Vite 8; bundle ~1.03 MB JS / ~332 KB gzip, CSS ~7.3 KB; Vite cảnh báo chunk > 500 KB — chấp nhận ở M1).
- `frontend/vercel.json` rewrite `/api/:path*` → `https://memory-saving-test1-api.vucongtuanduong.dpdns.org/api/:path*`; FE canonical host `https://memory-saving-test1-fe.vucongtuanduong.dpdns.org` (chưa deploy/verify thật).
- Vite dev proxy: chạy `pnpm dev` trên `127.0.0.1:5173`, `GET /` → 200; `GET /api/v1/auth/me` → 401 JSON; đăng nhập qua proxy bằng user local → `GET /api/v1/auth/me` trả đúng user, `GET /api/v1/memories?date=2026-12-30` trả memory + asset kèm presigned URL.
- CORS gateway (binary mới, `KYUC_FRONTEND_ORIGINS=http://localhost:5173`, `KYUC_COOKIE_SAMESITE=lax`, cổng 8088): preflight origin hợp lệ → **204** kèm `Access-Control-Allow-Origin/Credentials/Methods/Headers`, origin lạ → **403**, `GET /api/v1/auth/me` kèm `Origin` → 401 + header CORS đúng; `Vary: Origin` có mặt.
- **Chưa kiểm chứng**: deploy thật trên Vercel, trình duyệt thật (upload ảnh, preview, cookie qua rewrite), CORS bucket thật với origin Vercel, Cloudflare Access + Vercel rewrite. Xem bảng "Chưa kiểm chứng" trong [m1-verification](m1-verification.md).
