# ADR 0008 — Frontend SSR bằng Go html/template + static nhúng + PWA

- **Trạng thái**: Bị thay thế hoàn toàn (M1) — [ADR 0010](0010-react-antd-vercel.md) chọn React + TypeScript + Ant Design trên Vercel làm giao diện chính; [ADR 0011](0011-remove-go-ssr.md) bỏ hẳn Go SSR fallback (`web/`, template/static/PWA) khỏi code
- **Ngày**: 2026-12-31
- **Ghi chú (2026-12-31)**: sau khi chủ dự án yêu cầu React TypeScript + Ant Design deploy Vercel và FE hoàn tất, Go SSR (`web/`) đã được xoá; API gateway chỉ còn REST API + auth + presign, `GET /` redirect sang FE. Xem [docs/frontend.md](../frontend.md), [ADR 0010](0010-react-antd-vercel.md) và [ADR 0011](0011-remove-go-ssr.md).

## Bối cảnh

Cần giao diện: đăng nhập, xem kỷ niệm theo ngày, thêm ảnh nhanh (tính SHA-256 → presign → PUT có tiến độ → complete → tạo memory), cài như app (PWA). Ràng buộc: máy 7.6 GB RAM (không muốn thêm pod Node), không muốn CDN ngoài (riêng tư, CSP chặt), 1 người duy trì, thời gian M1 ngắn. Lưu lượng cá nhân, không cần SPA routing phức tạp.

## Quyết định

- **SSR** bằng `html/template` trong `web/templates/` (`layout.html`, `login.html`, `day.html`, `error.html`), render trong `kyuc-api`. Trang ngày là `GET /` và `GET /day/{date}`; chưa đăng nhập redirect `/login`.
- **Static nhúng** bằng `//go:embed templates/*.html static/*` (`web/embed.go`): `app.css`, `app.js`, `sw.js`, `manifest.webmanifest`, `icon.svg`, `icon-192.png`, `icon-512.png`. Không Node build, không bundler, không CDN, không thêm container.
- **Vanilla JS** (`web/static/app.js`): fetch API, Web Crypto SHA-256, XHR PUT để có `upload.onprogress`, hiển thị trạng thái/lỗi tiếng Việt; không framework.
- **PWA**: `manifest.webmanifest` + `sw.js` chỉ cache `/static/` (cache-first, version theo tên cache); **không cache HTML/API/ảnh** để tránh dữ liệu riêng tư trong Cache Storage và tránh nội dung cũ sau deploy. `/sw.js` trả `Cache-Control: no-cache` để cập nhật ngay.
- **Bảo mật**: CSP dựng động theo origin provider storage (`connect-src 'self' <b2>`, `img-src 'self' data: blob: <b2>`), cộng `default-src 'self'`, `frame-ancestors 'none'`, `base-uri 'none'`, `form-action 'self'`; security headers chung (`X-Content-Type-Options`, `Referrer-Policy`, `Permissions-Policy`). HTML escape tự động của `html/template`.
- **Không có build frontend** trong CI; `go test` kiểm tra render template/route; `gofmt` áp cho `web/embed.go`.

## Phương án thay thế

| Phương án | Ưu | Nhược | Kết luận |
| --- | --- | --- | --- |
| SSR Go + vanilla JS + embed (chọn) | 0 pod thêm, 1 binary, deploy đơn giản, CSP chặt, không toolchain Node, nhanh | Tương tác phức tạp khó viết; không có HMR; UI component thủ công | **Chọn** |
| Next.js/React SSR (pod Node) | Ecosystem, DX tốt cho SPA lớn | +1 pod 150–300 MiB RAM + image lớn; build Node trong CI; thêm nhiều dependency/security surface | Loại vì RAM |
| SPA React/Vite build tĩnh, phục vụ bởi Go | UI hiện đại, build ra static | Vẫn cần Node toolchain trong CI/dev; thêm dependency; SSR/SEO không cần cho app riêng tư | Có thể xem xét M3 nếu UI phức tạp |
| SvelteKit/Astro static | Bundle nhỏ | Vẫn thêm toolchain Node; lợi ích không rõ cho 2 màn hình | Loại |
| Server-side thuần không JS (form POST) | Đơn giản tuyệt đối | Không có tiến độ upload, không tính SHA-256 ở browser, upload qua pod → trái ADR 0002 | Loại |

## Hệ quả

- **Tích cực**: 1 binary duy nhất cho API + web; không CDN, không Node runtime, không thêm pod; CSP chặt; trang ngày render nhanh, hoạt động khi JS lỗi (vẫn thấy ảnh/ghi chú); PWA cài được, static cache offline nhẹ; CI không cần bước build frontend.
- **Tiêu cực / đánh đổi**:
  - **UI tương tác hạn chế**: không có state management, component reuse; thêm màn hình phức tạp (chọn nhiều ảnh, kéo thả sắp xếp, chỉnh sửa inline) sẽ phải viết JS thủ công hoặc chuyển sang SPA ở M3. Có thể giữ API Go và thay lớp web sau.
  - **Không có HMR**: dev phải rebuild/reload; chấp nhận được vì static nhỏ, `go run` nhanh.
  - **Web Crypto chỉ có trong secure context**: `http://localhost` được coi là secure; nếu truy cập qua IP LAN HTTP, trình duyệt không có `crypto.subtle` → không tính được SHA-256. Vì vậy production dùng HTTPS qua Vercel custom domain (`https://memory-saving-test1-fe.vucongtuanduong.dpdns.org`) hoặc Cloudflare Tunnel (`https://memory-saving-test1-api.vucongtuanduong.dpdns.org`, [ADR 0009](0009-cloudflare-tunnel.md)); local dùng `kubectl port-forward` về localhost hoặc mkcert fallback.
  - **PWA không offline đầy đủ**: chỉ static được cache; không xem ảnh offline (đúng chủ đích bảo mật, ảnh presigned hết hạn 15 phút). Nếu muốn offline thật cần cache ảnh có kiểm soát + mã hoá, phức tạp hơn.
  - **Test UI**: chưa có test browser tự động (Playwright) ở M1; chỉ test Go handler + kiểm tra thủ công bằng curl/trình duyệt. M2 nên thêm smoke test headless.
- **Khi nào xem lại**: UI cần nhiều màn hình/tương tác phức tạp → thêm SPA build (Vite/Svelte) phục vụ static từ Go, vẫn không cần pod Node runtime; hoặc Next.js nếu cần SSR phức tạp và chấp nhận thêm pod.
