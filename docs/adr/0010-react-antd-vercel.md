# ADR 0010 — Frontend React + TypeScript + Ant Design deploy trên Vercel

- **Trạng thái**: Chấp nhận (M1 bổ sung) — thay thế một phần [ADR 0008](0008-frontend-ssr-embedded.md); phần giữ Go SSR fallback được thay thế bởi [ADR 0011](0011-remove-go-ssr.md)
- **Ngày**: 2026-12-31

## Bối cảnh

M1 ban đầu chọn SSR Go + vanilla JS nhúng trong binary để tiết kiệm RAM và giữ 1 chỗ deploy ([ADR 0008](0008-frontend-ssr-embedded.md)). Sau khi scaffold hoàn tất, chủ dự án yêu cầu đánh giá và dựng frontend **React TypeScript + Ant Design** deploy trên **Vercel** (tương tự mô hình `web-grading-system-fe` của org PTIT), vẫn giữ backend Go + Neon + k3s + ArgoCD + Cloudflare Tunnel.

Ràng buộc cần cân nhắc:

- Cluster k3s chỉ 7.6 GB RAM — không muốn thêm pod Node/SSR.
- Upload ảnh đi trực tiếp browser → Backblaze B2 bằng presigned URL ([ADR 0002](0002-presigned-direct-upload.md)); session là cookie `HttpOnly`.
- Một người duy trì, cần UI hiện đại hơn cho các tương tác M2–M4 (nhiều ảnh, kéo thả, lọc, chỉnh sửa).
- Gateway đã có CORS? Chưa — ban đầu chỉ phục vụ same-origin SSR.

## Quyết định

1. **Tạo SPA riêng trong `frontend/`**: React 19 + TypeScript 6 + Vite 8 + Ant Design 6 (`antd`, `@ant-design/icons`, `dayjs`), quản lý bằng pnpm 12.29.0; build tĩnh ra `dist/`. UI tiếng Việt (AntD `viVN`), gồm đăng nhập, trang ngày (DatePicker, thống kê, thẻ kỷ niệm, preview ảnh, EXIF, badge verified), modal thêm kỷ niệm với upload nhiều ảnh có progress/retry (Web Crypto SHA-256 → presign → XHR PUT → complete → tạo memory).
2. **Deploy trên Vercel**, không chạy Node runtime trong cluster:
   - Root Directory `frontend`, framework Vite, build `pnpm build`, output `dist`.
   - `frontend/vercel.json` rewrite `/api/:path*` → `https://memory-saving-test1-api.vucongtuanduong.dpdns.org/api/:path*` và SPA fallback `/(.*)` → `/index.html`.
   - Custom domain FE: `memory-saving-test1-fe.vucongtuanduong.dpdns.org` (Vercel Domains + Cloudflare DNS CNAME → `cname.vercel-dns.com`).
   - Trình duyệt gọi `/api/*` **same-origin** trên domain Vercel; cookie session `HttpOnly` + `SameSite=Lax` hoạt động không cần CORS gateway. Gateway chỉ là nguồn API.
   - Upload ảnh vẫn đi trực tiếp browser → Backblaze B2; bucket CORS phải thêm origin FE (`https://memory-saving-test1-fe...`), `http://localhost:5173` (và preview domain nếu cần).
3. **Go SSR fallback (đã bỏ)**: ban đầu giữ `web/` làm fallback tại API gateway; sau khi FE hoàn tất đã bỏ hẳn theo [ADR 0011](0011-remove-go-ssr.md). `GET /` trên API host redirect 302 sang FE.
4. **CORS + SameSite tuỳ chọn cho direct API**: thêm `corsHandler` ở gateway và cấu hình:
   - `KYUC_FRONTEND_ORIGINS` (mặc định rỗng = tắt CORS): danh sách origin cách nhau dấu phẩy, chuẩn hoá lowercase `scheme://host[:port]`; trả `Access-Control-Allow-Origin: <origin>`, `Access-Control-Allow-Credentials: true`, `Vary: Origin`; preflight hợp lệ → 204 kèm methods/headers, origin lạ → 403.
   - `KYUC_COOKIE_SAMESITE` (mặc định `none` nếu có `KYUC_FRONTEND_ORIGINS`, còn lại `lax`; `none` bắt buộc `KYUC_COOKIE_SECURE=true`).
   - Khi chọn direct API: đặt `VITE_API_BASE_URL=https://memory-saving-test1-api.vucongtuanduong.dpdns.org` trên Vercel + `KYUC_FRONTEND_ORIGINS=https://memory-saving-test1-fe.vucongtuanduong.dpdns.org` trên gateway. Đây là phương án dự phòng, không phải mặc định.
5. **CI**: thêm job `frontend` (pnpm 12.29.0 + Node 24 + `pnpm install --frozen-lockfile && pnpm build`) và cho job `image` phụ thuộc job này. Dockerfile chỉ chứa binary Go (`.dockerignore` loại `frontend`), nên image/cluster RAM không đổi.
6. **Cấu hình hạ tầng một lệnh**: thêm `setup.sh` dựng k3s (nếu chưa có) → secrets → ArgoCD → app-of-apps → chờ Synced/Healthy, có `--without-observability`; không quản lý cloudflared (người vận hành tự chạy).

## Phương án thay thế

| Phương án | Ưu | Nhược | Kết luận |
| --- | --- | --- | --- |
| Giữ SSR Go + vanilla JS (ADR 0008) | 0 pod, 1 deploy, CSP chặt, không Node toolchain | UI thủ công, không đáp ứng yêu cầu React/AntD; chậm cho màn hình phức tạp M2–M4 | Không chọn làm chính; đã bỏ hẳn (ADR 0011) |
| **React TS + AntD trên Vercel + rewrite `/api` same-origin (chọn)** | UI hiện đại, HMR, CDN Vercel, 0 MiB RAM cluster, cookie same-origin không cần CORS, deploy FE độc lập | 2 nơi deploy (Vercel + k3s), phụ thuộc Vercel, bundle ~1 MB JS, rewrite chưa kiểm chứng runtime, bucket CORS phải thêm origin Vercel | **Chọn** |
| React SPA nhúng vào image Go (phục vụ static từ `kyuc-api`) | 1 chỗ deploy, cùng ArgoCD/GitOps, không phụ thuộc Vercel, same-origin | Vẫn cần Node build trong CI; image Go tăng; mỗi lần đổi FE phải build/push image + sync ArgoCD; không có CDN | Không chọn ở M1; có thể chuyển nếu muốn giảm số bề mặt deploy |
| React TS + AntD trên Vercel gọi **direct API** (không rewrite) | Không phụ thuộc rewrite Vercel; FE có thể trỏ bất kỳ gateway | Cross-site cookie cần `SameSite=None` — bị Safari ITP/chặn cookie bên thứ ba ảnh hưởng; phải quản lý CORS + origin chính xác; nhiều cấu hình hơn | Không chọn làm mặc định; hỗ trợ như phương án dự phòng |
| Next.js SSR trên Vercel | SEO/SSR, serverless | App riêng tư sau đăng nhập không cần SEO; thêm server runtime/chi phí và độ phức tạp; cookie/rewrite phức tạp hơn | Loại |

## Hệ quả

- **Tích cực**:
  - UI M1 đầy đủ hơn: AntD components, DatePicker, Upload.Dragger, preview ảnh, thông báo lỗi tiếng Việt; nền tảng tốt cho M2–M4.
  - Cluster không tốn thêm RAM/pod; image Go và ngân sách 7.6 GB giữ nguyên; Vercel CDN phục vụ file tĩnh.
  - Cookie vẫn first-party nhờ rewrite same-origin; CORS gateway mặc định tắt (bề mặt tấn công nhỏ).
  - Backend và frontend deploy độc lập: đổi UI không cần build/push image GHCR hay chờ ArgoCD; CI vẫn kiểm tra build FE.
  - Có direct API mode dự phòng nếu rewrite Vercel gặp sự cố; Go SSR đã bỏ (ADR 0011).
- **Tiêu cực / đánh đổi**:
  - **Hai bề mặt deploy**: Vercel (không nằm trong GitOps/ArgoCD, cấu hình project trên dashboard Vercel) + k3s/ArgoCD cho API. Đổi domain gateway phải sửa thêm `frontend/vercel.json`; cần nhớ deploy FE khi đổi API contract.
  - **Phụ thuộc Vercel** (free tier, downtime, thay đổi chính sách, preview domain khác origin); không còn fallback UI SSR trong cluster (ADR 0011).
  - **Bundle lớn**: ~1.03 MB JS (~332 KB gzip) + CSS ~7.3 KB do AntD; có thể code-split/import theo component ở M2. Vite cảnh báo chunk > 500 KB.
  - **Rewrite `/api` của Vercel chưa được kiểm chứng runtime** (forward `Set-Cookie`/`Cookie`, streaming/headers); nếu lỗi, chuyển sang direct API mode (đã có code + test CORS) hoặc nhúng static vào Go.
  - **CORS bucket Backblaze B2** phải thêm origin Vercel (và preview domain nếu upload trên preview); quên sẽ lỗi upload chỉ trên browser.
  - **Cloudflare Access**: nếu bật Access cho domain gateway, phải bypass `/api/*` cho Vercel rewrite hoặc dùng direct API; nếu không, rewrite bị 302 về trang Access.
  - **Trùng lặp UI**: đã giải quyết bằng cách bỏ Go SSR ([ADR 0011](0011-remove-go-ssr.md)).
  - **Chưa có PWA/manifest cho bản React** (PWA cũ đã bỏ cùng Go SSR) và chưa có Playwright test; bổ sung M2.
  - **Dependency npm**: thêm chuỗi cung ứng React/AntD/Vite; giảm rủi ro bằng `pnpm-lock.yaml` + `--frozen-lockfile` trong CI, không dùng script lạ.
- **Khi nào xem lại**:
  - Nếu muốn giảm số nơi deploy hoặc Vercel gây sự cố thường xuyên → chuyển sang build static nhúng vào image Go (giữ nguyên code React, chỉ đổi nơi phục vụ).
  - Nếu cần PWA/offline hoặc SEO → cân nhắc thêm manifest/service worker cho SPA hoặc Next.js.
  - Nếu bật Cloudflare Access chặt cho toàn domain → chuyển FE sang direct API + Access service token hoặc bypass `/api/*` có kiểm soát.
