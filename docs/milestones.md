# Milestones

Mỗi milestone có phạm vi rõ ràng, tiêu chí hoàn thành kiểm chứng được và ảnh hưởng RAM. Trạng thái tính đến 2026-12-31.

## Tổng quan

| Milestone | Nội dung chính | Trạng thái | RAM ảnh hưởng |
| --- | --- | --- | --- |
| **M1** | Scaffold chạy được: auth, upload presigned, worker verify SHA-256 + EXIF, trang ngày (React SPA trên Vercel), `setup.sh` một lệnh, outbox/job queue, deploy k3s + ArgoCD + observability, CI/CD, docs | **Xong code + kiểm chứng local**; runtime cluster/Vercel/browser chưa đo | 4 service ~85–150 MiB idle; observability ~450–600 MiB; FE React trên Vercel **0 MiB cluster** |
| **M2** | Media pipeline: thumbnail, HEIC/HEIF, xoay EXIF, nhiều ảnh/kỷ niệm, sửa/xoá kỷ niệm, session cleanup, retention, Playwright smoke | Chưa | +0 pod; worker có thể cần thêm RAM khi decode ảnh lớn (limit 256→384 MiB nếu cần) |
| **M3** | Metadata & tìm kiếm: UI người/địa điểm/thẻ, gắn thẻ, trang năm/tháng, tìm kiếm Postgres (tsvector/pg_trgm) | Chưa | +0 pod; index thêm vài MB trên Neon |
| **M4** | Chia sẻ/riêng tư & hardening: link chia sẻ read-only, 2FA, NetworkPolicy, SOPS/Sealed Secrets, audit log, rate limit nâng cao | Chưa | +0–50 MiB (nếu thêm controller secret) |
| **M5** | `search-backup` thật: backup catalog hằng ngày + kiểm tra restore, quota snapshots, cảnh báo hạn mức, prune dữ liệu cũ, search service (read model) | Chưa (schema + service placeholder đã có) | search-backup 32→64–96 MiB; PVC backup tạm hoặc ghi thẳng bucket |

## M1 — Scaffold chạy được (đã bàn giao)

### Phạm vi đã làm

- **Một binary `kyuc`** với subcommand `api`, `catalog`, `worker`, `search-backup`, `migrate`, `createuser`, `version`; 4 schema Postgres riêng (`gateway`, `catalog`, `media`, `search_backup`), migration nhúng goose + checksum guard.
- **Auth**: 1 user, Argon2id 19 MiB t=2 p=1, session token 256-bit (DB lưu SHA-256), cookie HttpOnly/Secure/SameSite=Lax, Bearer token, rate limit login 10/5m.
- **Upload trực tiếp**: Web Crypto SHA-256 → presign PUT (ký Content-Type) → XHR PUT lên Backblaze B2 → complete (StatObject) → outbox `asset.uploaded` → worker verify SHA-256 + EXIF/GPS/kích thước → catalog `verified`.
- **Storage Router**: cấu hình chỉ dùng Backblaze B2 (`b2`), soft cap 90%, quota 10 GiB; dedupe sha256; key bất biến (code vẫn hỗ trợ nhiều provider nếu thêm sau này).
- **Frontend chính — React 19 + TypeScript 6 + Vite 8 + Ant Design 6** trong `frontend/`, deploy Vercel: đăng nhập/đăng xuất, trang ngày (DatePicker, thống kê, thẻ kỷ niệm, preview ảnh, EXIF, badge verified), modal thêm kỷ niệm với upload nhiều ảnh có progress/retry (Web Crypto SHA-256 → presign → XHR PUT → complete → tạo memory); `vercel.json` rewrite `/api/:path*` → gateway (cookie same-origin, không cần CORS), SPA fallback, security headers; CI job `frontend` (`pnpm install --frozen-lockfile && pnpm build`).
- **Bỏ Go SSR fallback** ([ADR 0011](adr/0011-remove-go-ssr.md)): xoá `web/` (template/static/PWA/embed) + `handlers_pages.go`; API gateway chỉ còn REST API + auth + presign, `GET /` redirect 302 sang FE; không còn HTML/static trong binary Go.
- **CORS + SameSite tuỳ chọn**: `KYUC_FRONTEND_ORIGINS` (mặc định rỗng = tắt CORS), `corsHandler` preflight 204/403, `KYUC_COOKIE_SAMESITE` tự `none` khi có origins (bắt buộc `KYUC_COOKIE_SECURE=true`), còn lại `lax` — dùng cho direct API mode nếu không qua Vercel rewrite.
- **`setup.sh` một lệnh**: k3s (nếu chưa có) → `create-secrets.sh` → ArgoCD v3.6.7 → app-of-apps → chờ `kyuc`/`kyuc-observability` Synced + Healthy; `--without-observability` bỏ observability; không quản lý cloudflared (người vận hành tự chạy).
- **Outbox + job queue**: `FOR UPDATE SKIP LOCKED`, idempotent theo event_id, retry backoff, dead-letter sau 5 lần, stale requeue, Notify + idle fallback 10 phút (Neon scale-to-zero).
- **K8s**: Kustomize base + overlay local + observability; mọi pod có probes/securityContext/requests/limits; Secret ngoài Git; migration Job là PreSync hook.
- **Hostname theo service + Cloudflare Tunnel**: quy ước `memory-saving-test1-<service>.vucongtuanduong.dpdns.org` — API gateway (`memory-saving-test1-api...`, `GET /` redirect sang FE), FE Vercel custom domain (`memory-saving-test1-fe...`), Grafana (`memory-saving-test1-grafana...`), ArgoCD (`memory-saving-test1-argocd...`). Ingress Traefik chỉ HTTP (`entrypoint web`, không `tls:`) cho API/Grafana/ArgoCD; `install.sh` đặt `ARGOCD_SERVER_INSECURE=true` + apply Ingress ArgoCD; Grafana có Ingress + `GF_SERVER_ROOT_URL`/`GF_SERVER_DOMAIN`; Cloudflare Access bắt buộc cho Grafana/ArgoCD; TLS/DNS ở Cloudflare edge.
- **File `.env` điền tay**: tạo sẵn `.env` (gitignored) với placeholder + hostname chuẩn + URL gọi nội bộ (DB, catalog/worker, storage, CORS); `setup.sh`/`create-secrets.sh` tự đọc `.env` (ưu tiên `.env.secrets` nếu có) và từ chối placeholder `REPLACE_ME`/`change-me`.
- **ArgoCD**: app-of-apps `kyuc-root` → `kyuc`, `kyuc-observability`; `install.sh` pin v3.6.7 + giới hạn RAM + scale notifications/applicationset = 0.
- **Observability**: VictoriaMetrics + VictoriaLogs + Alloy + Grafana + KSM; 12 panel dashboard, 5 alert rules; log JSON có trace_id.
- **CI/CD**: GitHub Actions (gofmt/vet/test race, migrations up/down/up + checksum guard, migration immutability, sqlc diff, kustomize render, build/push GHCR, bump tag bằng commit).
- **Docs**: README, architecture, schema, frontend, git-setup, cicd, observability, runbook, cloudflare-tunnel, dependencies, 11 ADR, verification này.

### Tiêu chí hoàn thành & bằng chứng

| Tiêu chí | Bằng chứng |
| --- | --- |
| Build/vet/test/race pass | `go build ./...`, `go vet ./...`, `go test ./...`, `go test -race ./...` với Postgres — xem [m1-verification](m1-verification.md) |
| Image chạy được, non-root, nhỏ | `docker build -t kyuc:local .` thành công; image 26.3 MB; `docker run --rm kyuc:local version` chạy với user 65532 |
| E2E upload → verify → day page | Chạy thật với Postgres 17 + RustFS 1.0.5: presign → PUT → complete → outbox → worker verify EXIF/GPS → day page (SSR lúc kiểm chứng; SSR đã bỏ sau đó, React FE đọc `/api/v1/memories`); các nhánh lỗi 401/400/409/checksum mismatch/dead-letter đều đúng |
| Frontend React build | `pnpm install --frozen-lockfile && pnpm build` pass (tsc -b + vite build; JS ~1.03 MB / ~332 KB gzip, CSS 7.3 KB); Vite dev proxy login + list day + presigned URL pass với API local |
| CORS/SameSite gateway | Unit test `internal/gateway` pass; runtime binary với `KYUC_FRONTEND_ORIGINS=http://localhost:5173`: preflight hợp lệ 204, origin lạ 403, GET kèm Origin có ACAO/credentials đúng |
| `setup.sh` một lệnh | `bash -n`, `--help`, thiếu `.env`/`.env.secrets` exit 1 đúng thông báo; chạy end-to-end với fake `kubectl` (default + `--without-observability`) exit 0, gọi đúng patch exclude/delete app; **chưa chạy k3s thật** |
| `.env` + hostname service | `.env` đã tạo sẵn (gitignored) với placeholder; `.env.example` local defaults; 4 hostname service đã áp vào 3 Ingress + ConfigMap + `vercel.json` + `.env.example`; `create-secrets.sh` từ chối placeholder |
| Idle không giữ DB | `pg_stat_activity` app connection = 0 sau idle; RSS 4 service 84.7–92.6 MiB |
| Manifests hợp lệ | `kubectl kustomize` 2 overlay OK; `kubeconform -strict` app **14/14** + observability **28/28** valid (thêm Grafana Ingress); YAML parse OK (số file cập nhật ở [m1-verification](m1-verification.md)) |
| Migration an toàn | `scripts/check-migrations.sh` pass baseline; fail khi sửa migration đã có, trùng version, thiếu marker; checksum guard chặn sửa sau khi áp |
| sqlc đồng bộ | `sqlc generate` không tạo diff ở 3 service |
| CI/CD sẵn sàng | Workflow YAML hợp lệ, đã review logic; **chưa chạy trên GitHub** (chưa có repo/remote) |
| Cluster runtime | **Chưa chạy k3s/ArgoCD/observability/Cloudflare Tunnel trên máy 7.6 GB** — xem phần "Chưa kiểm chứng" trong [m1-verification](m1-verification.md); chưa kiểm chứng Ingress Grafana/ArgoCD + Access + ArgoCD insecure thật |
| Vercel + browser thật | **Chưa deploy Vercel, chưa mở trình duyệt thật**; mới build FE, test Vite proxy bằng curl và CORS runtime bằng curl; rewrite cookie forwarding + CORS bucket với origin Vercel chưa kiểm chứng |

### Không nằm trong M1 (có chủ đích)

Thumbnail/HEIC/xoay ảnh, nhiều ảnh mỗi kỷ niệm, sửa/xoá kỷ niệm, gắn người/địa điểm/thẻ, tìm kiếm, trang năm/tháng, chia sẻ, 2FA, backup tự động, trace backend, NetworkPolicy, Sealed Secrets/SOPS, test browser tự động; PWA/manifest cho React FE và deploy Vercel/browser E2E thật.

## M2 — Media pipeline

**Mục tiêu**: ảnh đẹp và nhẹ trên mọi thiết bị; quản lý kỷ niệm đầy đủ hơn.

- Worker sinh thumbnail WebP (cạnh dài ~480 px) + preview (~1600 px) lưu cùng bucket với `variant='thumb'/'preview'`; cập nhật `asset_locations`; trang ngày dùng `ThumbURL`/preview, chỉ mở ảnh gốc khi bấm.
- Xoay theo EXIF Orientation (khi decode/re-encode thumbnail); giữ nguyên file gốc bất biến.
- HEIC/HEIF: cần decoder (CGO libheif hoặc thư viện thuần Go/CLI trong worker image). Đánh đổi: thêm kích thước image hoặc chuyển ảnh trước khi upload ở client (Safari tự chuyển JPEG; Chrome/Firefox cần lib). Quyết định ở đầu M2 dựa trên nhu cầu thực tế.
- Nhiều ảnh/kỷ niệm (kéo thả sắp xếp `position`), sửa note/ngày, xoá kỷ niệm (asset chỉ xoá khi không còn memory nào tham chiếu — FK RESTRICT đã chặn).
- Dọn `sessions` hết hạn, `outbox_events` đã publish > 30 ngày, `job_attempts` cũ; đặt retention VM/VL + alert dung lượng PVC.
- Playwright smoke test (đăng nhập → upload ảnh nhỏ → thấy ảnh trên trang ngày) chạy local/CI tuỳ chọn, ưu tiên React FE trên Vercel/local.
- PWA/manifest cho React FE (Go SSR fallback đã bỏ ở M1), code-split bundle AntD nếu cần.
- **Tiêu chí**: ảnh 12 MP upload xong có thumbnail < 150 KB; trang ngày không tải ảnh gốc; test E2E browser pass; RAM worker idle không tăng, peak verify < 256 MiB (đo `kubectl top`).

## M3 — Metadata, lịch và tìm kiếm

- UI gắn người/địa điểm/thẻ cho kỷ niệm (dùng bảng đã có + upsert theo tên), gợi ý từ EXIF GPS (reverse geocode tuỳ chọn — cần dịch vụ ngoài hoặc bảng địa điểm tự nhập).
- Trang năm/tháng dùng `memories_year_month_idx`; điều hướng lịch; lọc theo người/địa điểm/thẻ.
- Tìm kiếm: Postgres full-text (tsvector) hoặc `pg_trgm` cho note/tên; index thêm trên Neon (vài MB). Nếu dữ liệu lớn, chuyển sang `search-backup` (M5).
- **Tiêu chí**: tìm "đà lạt" ra kỷ niệm có note/địa điểm phù hợp < 200 ms với 10k bản ghi; trang tháng render từ 1 query dùng index.

## M4 — Chia sẻ, riêng tư và hardening

- Link chia sẻ read-only có thời hạn/ thu hồi (token riêng, chỉ xem ảnh/ghi chú được chọn; presigned GET TTL ngắn).
- 2FA TOTP (tuỳ chọn), đổi mật khẩu qua UI, quản lý session/thiết bị.
- NetworkPolicy: bật lại network-policy controller của k3s; policy ingress chỉ Traefik → api, api → catalog, catalog/worker → egress Neon/B2 (egress ra ngoài cluster), chặn còn lại.
- Secrets: SOPS+age (ưu tiên, 0 pod) hoặc Sealed Secrets (~30–50 MiB) để GitOps hoá Secret; xoay vòng tự động.
- Audit log hành động nhạy cảm (đăng nhập, xoá, chia sẻ); alert bất thường đăng nhập.
- **Tiêu chí**: test NetworkPolicy chứng minh pod không gọi chéo trái phép; không còn secret tạo tay ngoài Git; 2FA hoạt động; link chia sẻ hết hạn bị từ chối.

## M5 — `search-backup` thật

- Backup hằng ngày: `pg_dump` schema `gateway` + `catalog` (chỉ metadata, ảnh đã ở Backblaze B2) nén, mã hoá (age), ghi vào bucket backup (prefix riêng trên B2 hoặc bucket riêng), ghi `backup_runs`; kiểm tra restore định kỳ vào schema tạm + so sánh checksum/số bảng rồi drop.
- Ghi `quota_snapshots` theo provider mỗi lần chạy; expose `kyuc_backup_runs_total`, `kyuc_backup_last_success_timestamp_seconds`, `kyuc_backup_restore_verified`; alert `backup-failed` có dữ liệu thật.
- Prune: outbox đã publish, job done/attempts cũ, session hết hạn, snapshot quota cũ.
- Search service (nếu M3 chưa đủ): read model từ catalog (đồng bộ qua event hoặc rebuild), tìm kiếm nâng cao; expose health/metrics; giữ schema `search_backup`.
- **Tiêu chí**: backup tự chạy theo lịch (không giữ kết nối thường trực ngoài lúc chạy), restore verify thành công từ bản dump mới nhất, alert backup-failed bắn khi giả lập lỗi ghi bucket, RAM search-backup < 96 MiB idle.
