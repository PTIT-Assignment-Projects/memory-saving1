# ADR 0011 — Bỏ Go SSR fallback, React SPA là giao diện duy nhất

- **Trạng thái**: Chấp nhận (M1) — thay thế phần fallback của [ADR 0008](0008-frontend-ssr-embedded.md) và [ADR 0010](0010-react-antd-vercel.md)
- **Ngày**: 2026-12-31

## Bối cảnh

M1 ban đầu dựng Go SSR + vanilla JS nhúng trong `kyuc-api` ([ADR 0008](0008-frontend-ssr-embedded.md)). Sau đó React 19 + TypeScript + Ant Design 6 trên Vercel trở thành giao diện chính ([ADR 0010](0010-react-antd-vercel.md)); Go SSR được giữ tạm làm fallback tại domain API.

Khi FE đã có đủ đăng nhập, trang ngày, upload nhiều ảnh, preview và xử lý lỗi, lớp Go SSR (`web/templates`, `web/static`, PWA, `handlers_pages.go`) trở thành UI thứ hai trùng lặp:

- Phải bảo trì hai bộ giao diện cho cùng nghiệp vụ, dễ lệch tính năng và lệch bug fix.
- Giữ thêm route HTML/PWA/static trong binary API làm tăng bề mặt tấn công và kích thước image không cần thiết.
- Yêu cầu chốt: khi đã có FE thì bỏ các file SSR (bắt đầu từ `web/templates/day.html`).

## Quyết định

1. **Xoá toàn bộ Go SSR**: `web/` (templates, static, PWA, `embed.go`) và `internal/gateway/handlers_pages.go`; bỏ các route `/login`, `/day/{date}`, `/static/*`, `/sw.js`, `/manifest.webmanifest`, `/favicon.ico`.
2. **API gateway chỉ phục vụ API JSON**: giữ `/healthz`, `/readyz`, `/metrics`, `/api/v1/*` và `/internal/*` của các service khác. `GET /` trên API host redirect **302** sang `KYUC_FRONTEND_URL`.
3. **Thêm cấu hình `KYUC_FRONTEND_URL`** (mặc định local `http://localhost:5173`; production `https://memory-saving-test1-fe.vucongtuanduong.dpdns.org` trong ConfigMap + `.env`/`.env.example`). Gateway bỏ `Timezone`/`Location` không còn dùng; catalog/worker vẫn dùng `KYUC_TIMEZONE`.
4. **Bỏ CSP động và static handler** của SSR; gateway dùng security headers chung (`httpx.SecurityHeaders` với CSP rỗng). Không còn HTML/static/PWA trong binary Go.
5. **CORS bucket Backblaze B2** chỉ cần origin FE (`https://memory-saving-test1-fe...`), `http://localhost:5173` khi dev và preview domain nếu upload trên preview; không cần origin API hay `http://localhost:8080`.
6. **Cập nhật tài liệu/ADR**: ADR 0008 và 0010 đánh dấu phần fallback đã bị thay thế; PWA/manifest cho React FE chuyển sang M2; test gateway bỏ test template/format ngày/CSP, thêm test `KYUC_FRONTEND_URL` và redirect `GET /`.

## Phương án thay thế

| Phương án | Ưu | Nhược | Kết luận |
| --- | --- | --- | --- |
| Bỏ hẳn Go SSR, React SPA là UI duy nhất (chọn) | Một bộ UI, repo/binary gọn, ít route và bề mặt bảo mật; hết đồng bộ hai giao diện | Không còn UI fallback khi Vercel gặp sự cố; mất PWA tạm thời (chuyển M2) | **Chọn** |
| Giữ Go SSR làm fallback (ADR 0010 ban đầu) | Có đường lui khi Vercel lỗi; kiểm tra tunnel/Ingress không phụ thuộc Vercel | Trùng lặp UI, bảo trì gấp đôi, thêm template/static/PWA trong binary API | Loại |
| Nhúng React build vào image Go để fallback | Cùng GitOps/ArgoCD, không phụ thuộc Vercel | Vẫn cần Node build trong CI, image Go to hơn, đổi FE phải build/push image | Để ngỏ nếu cần fallback ở M2+ |
| Giữ `/` trả 404 thay vì redirect | API thuần túy | Người dùng truy cập API host dễ nhầm là lỗi | Loại; redirect 302 sang FE thân thiện hơn |

## Hệ quả

- **Tích cực**: một nguồn UI duy nhất; bỏ ~4 template + static/PWA + handler SSR; gateway đơn giản, chỉ còn JSON API; test/CI không còn phụ thuộc template; tài liệu và env phản ánh đúng một frontend.
- **Tiêu cực / đánh đổi**:
  - Nếu Vercel down hoặc rewrite `/api` lỗi, không còn trang HTML fallback tại domain API; chỉ còn API và direct API mode.
  - Bookmark cũ `/login`, `/day/YYYY-MM-DD` trên API host trả 404; `GET /` redirect sang FE (chưa deep-link theo ngày).
  - PWA/manifest cũ mất; cần bổ sung PWA cho React FE ở M2 nếu muốn cài như app.
  - Xoá code trong repo chưa có commit là thao tác không thể khôi phục bằng Git; bản sao tạm `web/` + `handlers_pages.go` được lưu ngoài repo khi thực hiện.
- **Khi nào xem lại**: nếu cần fallback UI khi Vercel sự cố → nhúng `frontend/dist` vào image Go (giữ nguyên code React) hoặc thêm lại trang fallback tối thiểu; nếu cần PWA/offline → thêm manifest/service worker cho React FE.
