# Kiểm chứng M1

Ngày đo: **2026-12-31** (Asia/Saigon). Máy: Linux x86_64, Go `go1.27.5`, Docker. Workspace đã có `.git` nhánh `main` nhưng chưa có commit/push (không có commit nào được tạo trong lượt này). Sau khi đo E2E ban đầu, Go SSR fallback đã được bỏ (ADR 0011): gateway chỉ còn REST API + `GET /` redirect sang FE; test gateway được cập nhật và chạy lại.

## 1. Tóm tắt

| Hạng mục | Kết quả |
| --- | --- |
| `go build ./...`, `go vet ./...`, `gofmt -l cmd internal` | Pass, không diff |
| `go test ./...` (unit + integration với Postgres local) | Pass tất cả package có test |
| `go test -race -count=1 ./...` với `KYUC_TEST_DATABASE_URL` | Pass (exit 0; gồm test CORS/SameSite, `KYUC_FRONTEND_URL` và redirect `/` của `internal/gateway`) |
| Bỏ Go SSR fallback (ADR 0011) | Đã xoá `web/` + `handlers_pages.go`; gateway chỉ còn API JSON; runtime binary mới trên `:8088` với `KYUC_FRONTEND_URL=https://memory-saving-test1-fe...`: `GET /` → **302** đúng `Location`, `/login`, `/day/2026-12-30`, `/static/app.js` → **404**, `/api/v1/auth/me` → **401**; `TestParseFrontendURL`, `TestRootRedirectsToFrontend` pass |
| Frontend React build | `pnpm install --frozen-lockfile && pnpm build` pass; JS **1,028.22 kB** (gzip **332.36 kB**), CSS **7.32 kB** (gzip 2.31 kB); Vite cảnh báo chunk > 500 kB |
| Vite dev proxy | `pnpm dev` `127.0.0.1:5173`: `/` 200, `/api/v1/auth/me` 401 JSON, login qua proxy + `/api/v1/memories?date=2026-12-30` trả memory + presigned URL |
| CORS + SameSite gateway | Unit test pass; runtime binary `:8088` với `KYUC_FRONTEND_ORIGINS=http://localhost:5173`: preflight hợp lệ **204**, origin lạ **403**, GET kèm Origin **401** + ACAO/credentials đúng |
| `setup.sh` + `.env` | `bash -n`, `--help`, thiếu `.env`/`.env.secrets` exit 1; `.env` còn placeholder `REPLACE_ME` bị `create-secrets.sh` từ chối (exit 1); `.env` đã điền + fake `kubectl` (default + `--without-observability`) exit 0 |
| `sqlc generate` | Không tạo diff ở `gateway/db`, `catalog/db`, `media/db` |
| `docker build -t kyuc:local .` | Thành công; image sau khi bỏ SSR **26,194,356 bytes (~25.0 MiB)**; `docker run --rm kyuc:local version` → `kyuc dev (unknown)` (không truyền build-arg) |
| E2E local (Postgres 17 + RustFS 1.0.5) | Pass luồng chính + các nhánh lỗi (mục 3) |
| Idle | App DB connections = **0**; RSS 4 service **84.7–92.6 MiB** tổng (mục 4) |
| Kustomize + kubeconform | App **14/14** valid, observability **28/28** valid (`-strict`, thêm Grafana Ingress); `deploy/argocd/ingress.yaml` + API ingress **2/2** valid |
| YAML/JSON | **53** file YAML parse OK (52 manifest/workflow/sqlc + `frontend/pnpm-lock.yaml`); alerting **5** rules; dashboard **12** panels |
| Scripts | `check-migrations.sh` pass baseline + fail đúng các ca sửa/trùng/thiếu marker; `set-repo-url.sh` đổi đúng repoURL + image với URL bất kỳ tên repo (test `example-org/memory-saving`), nhận SSH, từ chối URL sai (exit 2); `bash -n` pass cho `setup.sh` + 4 script + `deploy/argocd/install.sh`; `create-secrets.sh` từ chối placeholder `REPLACE_ME` (exit 1) và tự chọn `.env.secrets`/`.env` |
| Storage B2-only | `.env`/ConfigMap `KYUC_STORAGE_PROVIDERS=b2`, không còn `KYUC_R2_*`; render kustomize không còn R2; `create-secrets.sh` fake tạo `kyuc-storage` chỉ 2 khóa B2; `setup.sh` fake exit 0 với `.env` B2-only; `go test ./...` pass |
| Git ignore dry-run | Bản copy + `git add -A`: **187** file tracked (sau khi xoá `web/` + `handlers_pages.go`, thêm ADR 0011); `.env` (file thật), `.env.local`, `.env.secrets`, `frontend/.env.local`, `node_modules/`, `dist/`, `bin/`, `.vercel/`, `*.tsbuildinfo` đều ignored; chỉ `.env.example` + `frontend/.env.example` được track |
| Secret scan | Không có pattern secret thật (`ghp_`, `github_pat_`, `AKIA...`, private key); chỉ placeholder/local dev; không hardcode username GitHub cá nhân (chỉ placeholder `OWNER`/`<owner>`) |
| Markdown links | **133** link tương đối trong `README.md` + 22 file `docs/` (23 file) tồn tại, 0 thiếu, anchor khớp; tổng 24 file markdown (gồm `deploy/argocd/README.md`) |

## 2. Lệnh và kết quả build/test

```bash
$ go build ./... && go vet ./... && go test ./...
?   	kyuc/cmd/kyuc	[no test files]
ok  	kyuc/internal/catalog	...
ok  	kyuc/internal/contracts	...
ok  	kyuc/internal/gateway	...
ok  	kyuc/internal/media	...
ok  	kyuc/internal/platform/auth	...
ok  	kyuc/internal/platform/exif	...
ok  	kyuc/internal/platform/httpx	...
ok  	kyuc/internal/platform/migrate	...
ok  	kyuc/internal/platform/storage	...
# các package không có test hoặc integration tự skip khi thiếu KYUC_TEST_DATABASE_URL

$ KYUC_TEST_DATABASE_URL='postgres://kyuc:kyuc@127.0.0.1:55432/kyuc?sslmode=disable' go test -race ./...
ok  	kyuc/internal/catalog	3.063s
ok  	kyuc/internal/contracts	1.042s
ok  	kyuc/internal/gateway	1.131s
ok  	kyuc/internal/media	1.887s
ok  	kyuc/internal/platform/auth	1.634s
ok  	kyuc/internal/platform/exif	1.031s
ok  	kyuc/internal/platform/httpx	1.078s
ok  	kyuc/internal/platform/migrate	1.077s
ok  	kyuc/internal/platform/storage	1.078s
# exit 0
```

Ghi chú: integration test (`internal/catalog`, `internal/media`) tự tạo schema tạm `test_catalog_*` / `test_media_*` rồi drop; bỏ qua nếu không đặt `KYUC_TEST_DATABASE_URL`.

## 3. E2E local

Hạ tầng: container `kyuc-pg` (`postgres:17-alpine`, cổng 55432) + `kyuc-rustfs` (`rustfs/rustfs:1.0.5`, cổng 59000/59001, bucket `kyuc-originals`), 4 service chạy từ binary `bin/kyuc` (api :8080, catalog :8081, worker :8082, search-backup :8083).

Luồng đã chạy thật:

1. `migrate --service all` → 4 schema + bảng + `schema_migrations`/goose.
2. `createuser` (Argon2id) → login `POST /api/v1/auth/login` → cookie session.
3. `POST /api/v1/assets/presign` với ảnh JPEG mẫu (EXIF: camera, `taken_at`, GPS lat/lon, width/height; sha256 `3a71fc9a5f203d29bce4b9135c8dc9fa5a21225c0c963a435eeebc7efae386d1`) → presigned PUT.
4. `curl -X PUT` trực tiếp lên RustFS → `POST /api/v1/assets/{id}/complete` → asset `ready`, outbox `asset.uploaded`.
5. Outbox dispatcher → `POST /internal/events` → worker tạo job `verify_asset` → tải object, xác minh SHA-256, đọc EXIF/GPS/kích thước → `PATCH /internal/assets/{id}/verification` → asset `verified`, job `done`.
6. `POST /api/v1/memories` → `GET /api/v1/memories?date=YYYY-MM-DD` trả memory + asset kèm presigned GET URL; trang ngày SSR lúc đó hiển thị ảnh + camera, thời gian, GPS, kích thước (SSR đã bỏ sau đó — React FE đọc chính API này).
7. Dedupe: presign lại cùng ảnh → `upload_required=false`, trả asset id hiện có.
8. Nhánh lỗi đã kiểm:
   - Sai mật khẩu → **401**.
   - `complete` trước khi PUT → **409 `upload_not_found`**.
   - SHA-256 sai (hash không khớp object) → worker đánh asset `failed`, job `dead`, `verification_error` ghi rõ.
   - Presign lại asset `failed` → reset `pending`, upload lại thành công.
   - Gắn asset `pending` vào memory → **409 `asset_not_ready`**.
   - Sửa `internal/gateway/migrations/00001_init.sql` sau khi đã áp → migrate từ chối: `migration 00001_init.sql was modified after being applied (checksum mismatch ...)`.
9. Trạng thái DB cuối: `catalog.assets` 2 bản ghi (1 verified + 1 từ ca test), `catalog.memories` 1, `media.jobs` `done:1, dead:1` (job dead là ca cố ý checksum sai), `outbox_events` pending = 0.

### 3.1 Frontend React + Vite dev proxy

- `cd frontend && pnpm install --frozen-lockfile && pnpm build` pass (TypeScript 6 + Vite 8): `dist/index.html` 0.66 kB, CSS 7.32 kB (gzip 2.31 kB), JS 1,028.22 kB (gzip 332.36 kB). Vite chỉ cảnh báo chunk > 500 kB (AntD), không lỗi.
- Chạy `pnpm dev --host 127.0.0.1 --port 5173` (sau đó đã dừng): `curl http://127.0.0.1:5173/` → 200 HTML; `GET /api/v1/auth/me` qua proxy → 401 JSON; đăng nhập qua proxy bằng user local `ban@example.com` → `GET /api/v1/auth/me` trả đúng user `usr_f530547f9c4c8e164f35d89c5446cab0`; `GET /api/v1/memories?date=2026-12-30` trả 1 memory + 1 asset kèm presigned GET URL.
- Sau kiểm chứng, 4 service local đã được khởi động lại bằng binary mới (có CORS/SameSite) và container `kyuc-rustfs` tạo lại với `RUSTFS_CORS_ALLOWED_ORIGINS` gồm `http://localhost:5173`; preflight `OPTIONS` tới RustFS với `Origin: http://localhost:5173` → **200** + `access-control-allow-origin: http://localhost:5173`, methods có PUT, headers `*`, expose `etag`.
- **Chưa mở trình duyệt thật**: chưa kiểm tra upload ảnh qua UI React, preview ảnh, progress/retry, cookie qua Vercel rewrite.

### 3.2 `setup.sh` (test với fake `kubectl`)

- `bash -n setup.sh` OK; `./setup.sh --help` in đúng mô tả; chạy trong thư mục thiếu `.env`/`.env.secrets` → exit **1** kèm hướng dẫn điền `.env`/`cp .env.example .env.secrets`.
- Test end-to-end trong `/tmp/kyuc-setup-test3` với fake `kubectl` ghi log lời gọi (không có k3s thật):
  - `.env` copy từ workspace còn placeholder `REPLACE_ME` → exit **1** tại `create-secrets.sh` với thông báo `env KYUC_GATEWAY_DATABASE_URL còn giá trị placeholder` (không in giá trị).
  - `.env` đã điền (không có `.env.secrets`): setup tự chọn `.env`, exit **0**; `create-secrets.sh` → `install.sh` → `kubectl apply root.yaml` → chờ `kyuc` + `kyuc-observability` Synced/Healthy; in hướng dẫn Cloudflare/ArgoCD/Grafana/Vercel với 4 hostname; cảnh báo overlay còn `newTag: sha-0000000` nhưng không fail.
  - `--without-observability` với `.env`: exit **0**, gọi đúng `kubectl -n argocd patch application kyuc-root --type merge -p {"spec":{"source":{"directory":{"exclude":"observability.yaml"}}}}` và `kubectl -n argocd delete application kyuc-observability --ignore-not-found --wait=false`, bỏ qua bước chờ `kyuc-observability`.
  - `./setup.sh --help` in mô tả hostname API/FE/Grafana/ArgoCD và yêu cầu `.env`.
- **Chưa chạy trên k3s thật**: phần cài/khởi động k3s, `sudo`, ArgoCD install (`ARGOCD_SERVER_INSECURE=true` + Ingress), Grafana Ingress và chờ Synced/Healthy chỉ mới test bằng fake `kubectl`; xem bảng "Chưa kiểm chứng".

### 3.3 CORS + SameSite (gateway)

- Unit test trong `internal/gateway/gateway_test.go`: `TestParseFrontendURL`, `TestRootRedirectsToFrontend`, `TestParseFrontendOrigins`, `TestCookieSameSiteSetting`, `TestCORSHandler`, `TestSessionCookieSameSite` — pass trong `go test ./...` và `go test -race -count=1 ./...`.
- Runtime binary mới (`./bin/kyuc api`) trên cổng `8088` với `KYUC_FRONTEND_ORIGINS=http://localhost:5173`, `KYUC_COOKIE_SAMESITE=lax`:
  - `OPTIONS /api/v1/auth/login` + `Origin: http://localhost:5173` → **204**, `Access-Control-Allow-Origin: http://localhost:5173`, `Access-Control-Allow-Credentials: true`, `Access-Control-Allow-Methods: GET, POST, PUT, PATCH, DELETE, OPTIONS`, `Access-Control-Allow-Headers: Content-Type, Authorization`, `Access-Control-Max-Age: 600`, `Vary: Origin`.
  - `OPTIONS` với `Origin: https://evil.example.com` → **403** (`origin not allowed`).
  - `GET /api/v1/auth/me` + `Origin: http://localhost:5173` → **401** + `Access-Control-Allow-Origin` + `Access-Control-Allow-Credentials: true` + `Vary: Origin`.
- Cấu hình `SameSite=None` bắt buộc `KYUC_COOKIE_SECURE=true` được kiểm bằng unit test (`TestCookieSameSiteSetting`); chưa test cookie cross-site trên trình duyệt thật.

## 4. Idle: kết nối DB và RSS

Đo sau khi không có request nào > 60 giây (vượt `MaxConnIdleTime` 60s):

- `pg_stat_activity` (user `kyuc`, `backend_type='client backend'`, trừ `psql`): **0** kết nối. (Bản ghi duy nhất còn lại là `logical replication launcher` nội bộ của Postgres, không phải app.)
- Không có query nền: outbox/worker ngủ chờ `Notify` hoặc fallback 10 phút; `/readyz` đọc cache atomic; `/metrics` không chạm DB.
- RSS (đo lần 1 lúc idle ngay sau E2E): api **23.4 MiB**, catalog **21.0 MiB**, worker **23.5 MiB**, search-backup **16.7 MiB** — tổng **84.7 MiB**.
- RSS (đo lại sau khi viết docs, cùng tiến trình): api 25.0 MiB, catalog 23.6 MiB, worker 26.0 MiB, search-backup 20.2 MiB — tổng **92.6 MiB** (Go runtime giữ heap/GC dao động; không có leak theo thời gian quan sát).
- Health: `:8080–8083 /healthz` và `/readyz` đều **200**. Trước khi bỏ SSR, `GET /` chưa đăng nhập → **303** về `/login`, `GET /login` → **200**; sau khi bỏ SSR, binary mới chạy thử trên `:8088`: `GET /` → **302** `Location: https://memory-saving-test1-fe.vucongtuanduong.dpdns.org`, `/login` → **404**, `/day/2026-12-30` → **404**, `/static/app.js` → **404**, `/api/v1/auth/me` → **401**.

## 5. Manifests, CI, scripts

- `kubectl kustomize deploy/k8s/overlays/local` → **14** resource; `kubeconform -strict` → Valid 14, Invalid 0.
- `kubectl kustomize deploy/k8s/observability` → **28** resource (thêm PVC `grafana-data` + Ingress Grafana); `kubeconform -strict` → Valid 28, Invalid 0.
- 53 file YAML (52 file deploy/.github/workflows/ci.yml/sqlc.yaml + `frontend/pnpm-lock.yaml`; đã loại `frontend/node_modules` và `frontend/dist`) parse thành công bằng `go.yaml.in/yaml/v3`; workflow CI có job `frontend` (`pnpm install --frozen-lockfile && pnpm build`) và `image.needs` gồm `frontend`.
- Frontend build pass (mục 3.1); `frontend/vercel.json` là JSON hợp lệ, rewrite `/api/:path*` → `https://memory-saving-test1-api.vucongtuanduong.dpdns.org/api/:path*`, SPA fallback, headers.
- Alerting provisioned: 5 rule; dashboard: 12 panel; datasource UID `victoriametrics` khớp dashboard.
- Ingress (3 hostname service, đều `ingressClassName: traefik`, annotation `traefik.ingress.kubernetes.io/router.entrypoints: web`, không có `tls:`, `kubeconform -strict` 2/2 valid cho 2 file ngoài kustomize):
  - API: `deploy/k8s/overlays/local/ingress.yaml` host `memory-saving-test1-api.vucongtuanduong.dpdns.org` → `kyuc-api:8080`.
  - Grafana: `deploy/k8s/observability/grafana/ingress.yaml` host `memory-saving-test1-grafana.vucongtuanduong.dpdns.org` → `grafana:3000`; deployment có `GF_SERVER_ROOT_URL`/`GF_SERVER_DOMAIN` khớp host.
  - ArgoCD: `deploy/argocd/ingress.yaml` host `memory-saving-test1-argocd.vucongtuanduong.dpdns.org` → `argocd-server:80`; `install.sh` đặt `ARGOCD_SERVER_INSECURE=true` + apply ingress.
  - ConfigMap `KYUC_PUBLIC_BASE_URL=https://memory-saving-test1-api.vucongtuanduong.dpdns.org`, `KYUC_FRONTEND_URL=https://memory-saving-test1-fe.vucongtuanduong.dpdns.org`; `.env`/`.env.example` chứa `KYUC_HOST_*` tương ứng; Cloudflared/token không nằm trong repo (người vận hành tự chạy).
- `sqlc generate`: diff rỗng cho cả 3 bộ code sinh.
- `scripts/check-migrations.sh` (test trên bản copy có git):
  - baseline → `Migration check OK`.
  - Sửa migration đã có (chưa commit) → fail `Migration đã có trong Git không được sửa/xoá ... (status M)`.
  - Sửa migration đã commit trên branch (BASE_REF=base) → fail `Migration đã merge không được sửa/xoá`.
  - Thêm migration 00002 hợp lệ (chưa commit hoặc đã commit) → pass.
  - Thêm 00002 trùng → fail (contiguity + version không lớn hơn base).
  - Thiếu `-- +goose Up` → fail.
- `scripts/set-repo-url.sh https://github.com/example-org/memory-saving.git` (bản copy) → repoURL đổi ở 3 file ArgoCD, image đổi `ghcr.io/example-org/kyuc`; chạy lại với `git@github.com:Example-Org/Kyuc.git` cũng đúng; URL sai định dạng (`https://gitlab.com/...`) bị từ chối (exit 2).
- `bash -n` pass cho `setup.sh`, 4 script trong `scripts/` và `deploy/argocd/install.sh`.
- `setup.sh`: xem chi tiết test fake kubectl ở mục 3.2; test thiếu `.env`/`.env.secrets` exit 1; placeholder bị từ chối; `.env` fallback pass; test lại `/tmp/kyuc-setup-test4` với `.env` B2-only (không có R2) exit 0, cảnh báo duy nhất là overlay còn `newTag: sha-0000000`.
- `scripts/create-secrets.sh`: tự chọn `.env.secrets` nếu có, không thì `.env`; `require`/`require_no_placeholder_if_set` chặn `REPLACE_ME`/`CHANGE_ME`/`change-me` (không in giá trị), `bash -n` OK; test fake kubectl với env B2-only tạo `kyuc-storage` chỉ gồm `b2-access-key-id` + `b2-secret-access-key` (0 khóa R2).
- `.env` / `.env.example`: cả 2 parse được bằng `bash -c 'set -a; . file; set +a'`; `.env` chứa hostname service + placeholder `REPLACE_ME`, `KYUC_STORAGE_PROVIDERS=b2` (không có `KYUC_R2_*`), đã gitignore; `.env.example` giữ local defaults (Postgres/RustFS/5173, B2-only).
- ConfigMap + deployment: `KYUC_STORAGE_PROVIDERS=b2`, bỏ block `KYUC_R2_*` khỏi `deploy/k8s/base/configmap.yaml` và bỏ secret ref R2 khỏi gateway/worker deployment; `kubectl kustomize` + `kubeconform -strict` 42/42 valid, rendered manifest không còn `R2`/`r2`.
- Dry-run `.gitignore` trong bản copy `/tmp/kyuc-git-dryrun2` (`git init -b main` + `git add -A`): **187 file tracked**; `git check-ignore` xác nhận ignore `.env`, `.env.local`, `.env.secrets`, `frontend/.env.local`, `frontend/node_modules/`, `frontend/dist/`, `bin/kyuc`, `.vercel/`, `*.tsbuildinfo`; danh sách tracked chỉ có `.env.example` + `frontend/.env.example` (không có secret/build output).

## 6. Chưa kiểm chứng (trung thực)

| Hạng mục | Trạng thái | Cách kiểm chứng khi triển khai |
| --- | --- | --- |
| k3s + ArgoCD + observability chạy thật trên máy 7.6 GB | **Chưa chạy** — mới validate manifest tĩnh; máy hiện tại không dựng cluster trong phiên này | `docs/runbook.md` mục 4–6; `kubectl top` so với ngân sách; checklist `docs/observability.md` mục 8 |
| ArgoCD PreSync hook + `CreateNamespace=true` | Chưa test runtime; `create-secrets.sh` tạo trước namespace `kyuc`, `observability` để tránh lỗi thiếu namespace | `kubectl -n argocd get app kyuc`, xem 4 Job `kyuc-migrate-*` |
| Alloy → VictoriaLogs, Grafana plugin `victoriametrics-logs-datasource`, alert rules evaluate | Chưa chạy runtime | Checklist observability mục 8 |
| Neon thật | Chỉ test Postgres 17 local; chưa tạo project Neon thật (cần tài khoản) | Chạy SQL mục 2 runbook; migrate từ máy local trước khi deploy |
| Backblaze B2 thật + CORS trên browser | Chưa có credentials; chỉ test RustFS bằng curl (không kiểm CORS preflight) | Cấu hình bucket + CORS mục 3 runbook; upload thử trên browser |
| Browser thật — React FE trên Vercel | **Chưa deploy Vercel, chưa mở trình duyệt thật**; mới build FE, curl Vite proxy và test CORS runtime | Deploy Vercel (Root Directory `frontend`), thêm custom domain `memory-saving-test1-fe.vucongtuanduong.dpdns.org`, mở trên browser, DevTools kiểm tra Network/Cookie/CORS; thử upload ảnh thật |
| Vercel rewrite `/api` + cookie forwarding | Chưa test thật; `vercel.json` rewrite `/api/:path*` → `https://memory-saving-test1-api.vucongtuanduong.dpdns.org/api/:path*` nhưng chưa xác nhận `Set-Cookie`/`Cookie` qua rewrite và Cloudflare Access | `curl -i https://memory-saving-test1-fe.vucongtuanduong.dpdns.org/api/v1/auth/me`; đăng nhập trên browser xem `Set-Cookie`; nếu lỗi chuyển direct API mode (`VITE_API_BASE_URL` + `KYUC_FRONTEND_ORIGINS`) |
| Direct API mode (CORS + SameSite=None) trên browser | Unit + curl gateway pass; chưa test cross-site cookie thật (Safari ITP/chặn cookie bên thứ ba) | Đặt `VITE_API_BASE_URL=https://memory-saving-test1-api...` + `KYUC_FRONTEND_ORIGINS=https://memory-saving-test1-fe...`, redeploy FE, kiểm tra login/upload trên Chrome + Safari |
| CORS bucket Backblaze B2 với origin FE + `localhost:5173` | Chưa có credentials B2; RustFS local đã test preflight 200 cho `http://localhost:5173`; chưa test bucket thật | Thêm origin `https://memory-saving-test1-fe...`, `http://localhost:5173` (và preview domain nếu cần) vào CORS bucket B2; kiểm tra preflight bằng curl + upload thật trên browser |
| `setup.sh` trên k3s thật | Mới test `bash -n`, `--help`, thiếu env, placeholder rejection, fake `kubectl` với `.env`; chưa chạy cài k3s/sudo/ArgoCD thật | Chạy `./setup.sh` trên máy 7.6 GB, kiểm tra log và `kubectl -n argocd get applications`; thử cả `--without-observability` |
| Grafana/ArgoCD Ingress + Cloudflare Access + ArgoCD insecure | Chưa chạy runtime: Ingress + env đã render/kubeconform; chưa tạo Cloudflare public hostname/Access policy, chưa kiểm `ARGOCD_SERVER_INSECURE=true` + port-forward HTTP `8080:80` trên cluster thật | Tạo public hostname API/Grafana/ArgoCD trên Cloudflare; bật Access cho Grafana/ArgoCD; mở từng hostname kiểm tra; xem [cloudflare-tunnel.md](cloudflare-tunnel.md) |
| Cloudflare Access + Vercel rewrite | Chưa test; nếu bật Access cho API host mà chưa bypass `/api/*`, rewrite từ Vercel có thể bị 302 | Tạo Access bypass `/api/*` hoặc dùng direct API mode; kiểm tra `curl https://memory-saving-test1-fe.../api/v1/auth/me` |
| PWA + Playwright cho React FE | Chưa có (PWA cũ đã bỏ cùng Go SSR) | Bổ sung M2 |
| Redirect `GET /` + 404 SSR routes trên cluster thật | Unit test gateway pass (`TestRootRedirectsToFrontend`); chưa test qua Cloudflare Tunnel/Ingress thật | `curl -sSI https://memory-saving-test1-api.vucongtuanduong.dpdns.org/` → 302 sang `https://memory-saving-test1-fe...`; `/login`, `/day/2026-12-30` → 404 |
| GitHub Actions chạy thật + GHCR push + commit bump | Workflow YAML hợp lệ, logic đã review; chưa có repo GitHub để chạy | Push lên GitHub, `gh run watch`; kiểm tra commit `chore(deploy): pin kyuc image...` |
| Image GHCR pull từ cluster + `imagePullSecrets` | Chưa test; secret `kyuc-ghcr` tuỳ chọn (public package không cần) | Mục 3 `docs/cicd.md` |
| Migration Job chạy với Neon role (quyền schema sẵn có) | Chưa test trên Neon; logic `migrate` kiểm schema tồn tại trước khi `CREATE SCHEMA` | Chạy `./bin/kyuc migrate --service all` với DSN Neon từ máy local |
| Kubernetes probes/limits thực tế, `kubectl top` | Chưa có số đo cluster | Ghi lại `kubectl top nodes/pods` sau khi cài |
| `scripts/create-secrets.sh`, `scripts/mkcert-local.sh`, `deploy/argocd/install.sh` | Mới kiểm `bash -n`; chưa chạy với cluster thật | Chạy theo runbook mục 5; kiểm tra `kubectl get secret -n kyuc`, `kubectl -n argocd get applications` |
| Cloudflare Tunnel + 3 Ingress HTTP | 3 Ingress đã render/kubeconform: API (`memory-saving-test1-api...` → kyuc-api:8080), Grafana (`...-grafana...` → grafana:3000), ArgoCD (`...-argocd...` → argocd-server:80); annotation `router.entrypoints: web`, không `tls:`; cloudflared do bạn tự chạy nên chưa test tunnel thật | Trỏ public hostname API/Grafana/ArgoCD trên Cloudflare → `http://127.0.0.1:80` (hoặc NodePort/port-forward 30566), kiểm tra `curl -H 'Host: memory-saving-test1-api.vucongtuanduong.dpdns.org' http://127.0.0.1:80/healthz` rồi `curl https://memory-saving-test1-api.vucongtuanduong.dpdns.org/healthz`; xem [cloudflare-tunnel.md](cloudflare-tunnel.md) |
| Rollback GitOps end-to-end | Chưa có remote/cluster | Thử revert commit bump trên repo thật |
| Retention VM/VL, đầy PVC 5Gi | Chưa cấu hình/đo | Thêm cờ retention ở M2 |

## 7. Cách tái lập nhanh

```bash
# 1. Postgres + RustFS (xem docs/runbook.md mục 1)
docker run -d --name kyuc-pg -p 55432:5432 -e POSTGRES_USER=kyuc -e POSTGRES_PASSWORD=kyuc -e POSTGRES_DB=kyuc postgres:17-alpine
docker run -d --name kyuc-rustfs -p 59000:9000 -p 59001:9001 \
  -e RUSTFS_ROOT_USER=kyucadmin -e RUSTFS_ROOT_PASSWORD=kyucsecret123 \
  -e RUSTFS_CORS_ALLOWED_ORIGINS=http://localhost:5173 rustfs/rustfs:1.0.5

# 2. Test + build
go build ./... && go vet ./... && go test ./...
KYUC_TEST_DATABASE_URL='postgres://kyuc:kyuc@127.0.0.1:55432/kyuc?sslmode=disable' go test -race -count=1 ./...
docker build -t kyuc:local . && docker run --rm kyuc:local version
(cd frontend && pnpm install --frozen-lockfile && pnpm build)

# 3. Manifests + scripts
kubectl kustomize deploy/k8s/overlays/local >/dev/null
kubectl kustomize deploy/k8s/observability >/dev/null
kubeconform -strict -summary deploy/argocd/ingress.yaml deploy/k8s/observability/grafana/ingress.yaml
sqlc generate && git diff --exit-code -- internal/gateway/db internal/catalog/db internal/media/db  # khi đã git init
./scripts/check-migrations.sh
bash -n setup.sh scripts/*.sh deploy/argocd/install.sh
./setup.sh --help

# 4. CORS gateway (test nhanh, cần binary mới + env local)
KYUC_FRONTEND_ORIGINS=http://localhost:5173 KYUC_COOKIE_SAMESITE=lax KYUC_HTTP_ADDR=:8088 ./bin/kyuc api &
curl -i -X OPTIONS http://127.0.0.1:8088/api/v1/auth/login \
  -H 'Origin: http://localhost:5173' -H 'Access-Control-Request-Method: POST' \
  -H 'Access-Control-Request-Headers: content-type'   # mong đợi 204 + ACAO
```

Ghi chú trạng thái máy local lúc bàn giao: container `kyuc-pg` (`:55432`), `kyuc-rustfs` (`:59000/59001`, CORS đã gồm `http://localhost:5173`) và 4 service local (cổng 8080–8083) **vẫn đang chạy** để có thể mở ngay `http://localhost:5173` (React FE dev); `http://localhost:8080` chỉ còn API JSON và redirect `GET /` sang FE (không còn Go SSR). User local `ban@example.com` (có thể đặt lại mật khẩu bằng `./bin/kyuc createuser --email ban@example.com`). Dừng bằng `pkill -x kyuc && docker stop kyuc-pg kyuc-rustfs` (xem runbook mục 1.6).
