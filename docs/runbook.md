# Runbook vận hành

Mọi lệnh chạy từ thư mục gốc repo. Không commit `.env`, `.env.local`, `.env.secrets` hay bất kỳ secret thật nào (đều đã gitignore).

## 0. Công cụ cần có

| Công cụ | Dùng cho | Ghi chú |
| --- | --- | --- |
| Go 1.27+ | build, test, migrate local | `go version` |
| Node.js 24 LTS+ + pnpm 12.29.0 | frontend React dev/build | CI/Vercel pin Node 24; local đã test Node 26.15.1; không cần cho cluster |
| Vercel (tài khoản) | deploy frontend static | import repo GitHub, Root Directory `frontend`; xem [frontend.md](frontend.md) |
| Docker | Postgres + RustFS local | chỉ dev |
| `kubectl` | kustomize render, thao tác cluster | `kubectl version --client` |
| k3s | cluster single node | cài ở bước 5 |
| `sqlc` v1.32.0 | chỉ khi sửa query/schema | khớp version CI |
| `cloudflared` | Cloudflare Tunnel trên host (đường ra Internet chính) | **bạn tự chạy** `cloudflared tunnel run` với token của bạn; repo chỉ có Ingress Traefik HTTP — xem [cloudflare-tunnel.md](cloudflare-tunnel.md) |
| `mkcert` (tuỳ chọn) | HTTPS nội bộ khi không dùng Cloudflare | không bắt buộc; xem cuối runbook |
| `b2` CLI (tuỳ chọn) | đặt CORS cho B2 | hoặc dùng dashboard B2 |
| `bun`/`jq` | không bắt buộc | test API bằng `curl` + `jq` |

## 1. Chạy local (không cần k3s)

### 1.1 Postgres + RustFS (S3 local)

```bash
docker run -d --name kyuc-pg -p 55432:5432 \
  -e POSTGRES_USER=kyuc -e POSTGRES_PASSWORD=kyuc -e POSTGRES_DB=kyuc \
  -v kyuc-pg-data:/var/lib/postgresql/data postgres:17-alpine

docker run -d --name kyuc-rustfs -p 59000:9000 -p 59001:9001 \
  -e RUSTFS_ROOT_USER=kyucadmin -e RUSTFS_ROOT_PASSWORD=kyucsecret123 \
  -e RUSTFS_CORS_ALLOWED_ORIGINS=http://localhost:5173 \
  -e RUSTFS_CONSOLE_CORS_ALLOWED_ORIGINS='*' \
  -v kyuc-rustfs-data:/data rustfs/rustfs:1.0.5

# chờ sẵn sàng
docker exec kyuc-pg pg_isready -U kyuc -d kyuc
curl -fsS http://127.0.0.1:59000/health/live && echo " rustfs ok"
```

- Postgres: `127.0.0.1:55432`, db/user/pass `kyuc`/`kyuc`/`kyuc`.
- RustFS: S3 API `http://127.0.0.1:59000`, console `http://127.0.0.1:59001` (user/pass `kyucadmin`/`kyucsecret123`).
- Bucket `kyuc-originals` được tạo tự động ở lần presign đầu nếu `KYUC_B2_AUTO_CREATE_BUCKET=true` (hoặc tạo tay trong console).
- `RUSTFS_CORS_ALLOWED_ORIGINS` cần đúng origin của FE dev: `http://localhost:5173` để browser PUT được; curl không cần CORS. Nếu container RustFS đang chạy từ lệnh cũ thiếu `:5173`, tạo lại container với cùng volume: `docker rm -f kyuc-rustfs` rồi chạy lại lệnh trên (dữ liệu trong `kyuc-rustfs-data` còn nguyên).

### 1.2 Env local

`.env` ở thư mục gốc là file cấu hình deploy (đã tạo sẵn, gitignored, điền Neon/B2/secret); local dev dùng `.env.local` từ `.env.example` để không lẫn giá trị production:

```bash
cp .env.example .env.local
sed -i 's#127.0.0.1:5432#127.0.0.1:55432#g; s#127.0.0.1:9000#127.0.0.1:59000#' .env.local
# sửa KYUC_INTERNAL_TOKEN thành chuỗi ngẫu nhiên bất kỳ cho local
set -a; . ./.env.local; set +a
```

Local dùng `KYUC_STORAGE_PROVIDERS=b2` và trỏ `KYUC_B2_*` vào RustFS (`KYUC_B2_PATH_STYLE=true`). (Có thể dùng `.env` với giá trị local nếu muốn, nhưng `.env.example` đã đặt sẵn local defaults.)

### 1.3 Build, migrate, tạo user

```bash
make build                       # → bin/kyuc
./bin/kyuc version
./bin/kyuc migrate --service all # tạo schema gateway, catalog, media, search_backup + bảng

KYUC_ADMIN_PASSWORD='mat-khau-it-nhat-8-ky-tu' \
  ./bin/kyuc createuser --email ban@example.com --name "Bạn"
# hoặc không đặt KYUC_ADMIN_PASSWORD → chương trình hỏi mật khẩu từ stdin (không echo)
```

`createuser` idempotent theo email: chạy lại cùng email sẽ cập nhật mật khẩu (dùng để reset mật khẩu).

### 1.4 Chạy 4 service

Mỗi service cần `KYUC_HTTP_ADDR` riêng và URL nội bộ trỏ đúng cổng:

```bash
# terminal 1 — api (REST API + auth + presign)
KYUC_HTTP_ADDR=:8080 ./bin/kyuc api

# terminal 2 — catalog
KYUC_HTTP_ADDR=:8081 ./bin/kyuc catalog

# terminal 3 — worker (KYUC_CATALOG_URL phải trỏ :8081)
KYUC_HTTP_ADDR=:8082 KYUC_CATALOG_URL=http://127.0.0.1:8081 ./bin/kyuc worker

# terminal 4 — search-backup
KYUC_HTTP_ADDR=:8083 ./bin/kyuc search-backup
```

Env cần cho `api`: `KYUC_CATALOG_URL=http://127.0.0.1:8081`; cho `catalog`: `KYUC_WORKER_URL=http://127.0.0.1:8082`. (Trong K8s, 4 service cùng cổng 8080 và DNS `kyuc-catalog:8080`, `kyuc-worker:8080`.)

Kiểm tra:

```bash
curl -s http://127.0.0.1:8080/healthz   # {"status":"ok"}
curl -s http://127.0.0.1:8080/readyz    # {"status":"ready"}
curl -s http://127.0.0.1:8081/readyz
curl -s http://127.0.0.1:8082/readyz
curl -s http://127.0.0.1:8083/readyz
```

API không phục vụ HTML/SSR: `GET http://localhost:8080/` redirect 302 sang `KYUC_FRONTEND_URL` (mặc định `http://localhost:5173`); `/login`, `/day/*`, `/static/*` trả 404.

**Giao diện — React + Ant Design (dev):**

```bash
cd frontend
pnpm install
pnpm dev        # http://localhost:5173, proxy /api → http://localhost:8080
```

- Đăng nhập/xem ngày qua Vite proxy same-origin, không cần CORS gateway.
- Upload ảnh đi thẳng browser (`http://localhost:5173`) → RustFS/B2 nên bucket phải có origin `http://localhost:5173` (RustFS ở lệnh trên đã có; B2 thêm vào CORS bucket mục 3).
- Nếu API local không ở `:8080`, đặt `VITE_API_PROXY_TARGET=http://127.0.0.1:<port>` trong `frontend/.env.local`.
- Chi tiết FE, deploy Vercel, direct API + CORS: [frontend.md](frontend.md).

### 1.5 Chạy test

```bash
go build ./... && go vet ./... && go test ./...

# Integration test cần Postgres (dùng container kyuc-pg ở trên):
KYUC_TEST_DATABASE_URL='postgres://kyuc:kyuc@127.0.0.1:55432/kyuc?sslmode=disable' \
  go test -race ./...
```

Integration test tự tạo schema tạm (`test_catalog_<id>`, `test_media_<id>`) rồi `DROP SCHEMA ... CASCADE` khi xong; nếu `KYUC_TEST_DATABASE_URL` rỗng thì tự skip (unit test vẫn chạy). Vì vậy user test cần quyền `CREATE` trên database test (container `kyuc-pg` là superuser nên đủ). Xem [m1-verification.md](m1-verification.md) cho kết quả đo.

### 1.6 Dừng / dọn local

```bash
# dừng 4 service: Ctrl-C từng terminal hoặc
pkill -x kyuc
docker stop kyuc-pg kyuc-rustfs
# xoá sạch dữ liệu local (không thể khôi phục):
docker rm -f kyuc-pg kyuc-rustfs && docker volume rm kyuc-pg-data kyuc-rustfs-data
```

## 2. Neon: tạo schema và role

Neon Free 2026: 1 project = 1 GB storage, 100 CU-hours/tháng, 5 GB egress/tháng, scale-to-zero sau 5 phút (bắt buộc). Xem [ADR 0001](adr/0001-neon-postgres-free.md).

1. Tạo project trên Neon (region gần nhất, ví dụ `us-east-2` hoặc `ap-southeast-1` nếu có), lấy **connection string trực tiếp** (không có `-pooler`): `postgresql://neondb_owner:<pw>@ep-xxxx.<region>.aws.neon.tech/neondb?sslmode=require`.
2. Mở **SQL Editor** (chạy với role owner `neondb_owner`) và tạo 4 role + 4 schema:

```sql
-- Thay <pw-...> bằng mật khẩu mạnh, khác nhau cho từng service.
CREATE ROLE kyuc_gateway         LOGIN PASSWORD '<pw-gateway>';
CREATE ROLE kyuc_catalog         LOGIN PASSWORD '<pw-catalog>';
CREATE ROLE kyuc_media           LOGIN PASSWORD '<pw-media>';
CREATE ROLE kyuc_search_backup   LOGIN PASSWORD '<pw-search-backup>';

CREATE SCHEMA gateway       AUTHORIZATION kyuc_gateway;
CREATE SCHEMA catalog       AUTHORIZATION kyuc_catalog;
CREATE SCHEMA media         AUTHORIZATION kyuc_media;
CREATE SCHEMA search_backup AUTHORIZATION kyuc_search_backup;

GRANT CONNECT ON DATABASE neondb TO kyuc_gateway, kyuc_catalog, kyuc_media, kyuc_search_backup;
```

Ghi chú:

- Nếu database của bạn không tên `neondb`, đổi `GRANT CONNECT ON DATABASE ...` cho đúng tên.
- Role sở hữu schema nên có toàn quyền tạo bảng/index trong schema đó; `migrate` kiểm tra schema tồn tại và **không** cần quyền `CREATE` trên database khi schema đã có sẵn. Nếu bạn không tạo schema trước, `migrate` sẽ thử `CREATE SCHEMA` và cần quyền `CREATE` trên database (role thường không có) → hãy tạo schema trước bằng SQL trên.
- Mỗi service dùng DSN riêng (role riêng):
  - `KYUC_GATEWAY_DATABASE_URL=postgresql://kyuc_gateway:<pw-gateway>@ep-xxxx.<region>.aws.neon.tech/neondb?sslmode=require`
  - `KYUC_CATALOG_DATABASE_URL=postgresql://kyuc_catalog:<pw-catalog>@...`
  - `KYUC_MEDIA_DATABASE_URL=postgresql://kyuc_media:<pw-media>@...`
  - `KYUC_SEARCH_BACKUP_DATABASE_URL=postgresql://kyuc_search_backup:<pw-search-backup>@...`
- Dùng endpoint **trực tiếp** (không `-pooler`) cho cả app và migrate: tránh vấn đề prepared statement với PgBouncer transaction mode; tổng kết nối tối đa 11 (4+4+2+1) nên không cần pooler.
- Mật khẩu có ký tự đặc biệt phải URL-encode (`@` → `%40`, `#` → `%23`, ...).
- Kiểm tra quyền: `psql "$KYUC_GATEWAY_DATABASE_URL" -c "select current_user, current_schema"` (sau khi app/migrate đặt search_path; với psql thường current_schema = public). Có thể chạy thử migration từ máy local trỏ vào Neon trước khi deploy: `KYUC_GATEWAY_DATABASE_URL=... ./bin/kyuc migrate --service gateway`.
- Cảnh báo: chạy migration từ máy local rồi deploy sẽ ổn vì checksum khớp (cùng binary/commit); nếu khác version binary, migrate sẽ báo lỗi checksum/version.

## 3. Bucket Backblaze B2 + CORS

### 3.1 Backblaze B2 (provider duy nhất)

1. Tạo bucket **private** tên `kyuc-originals` (hoặc tên riêng), region ví dụ `us-west-004`.
2. Tạo **Application Key**: Read and Write, chỉ scope bucket `kyuc-originals`. Lưu `keyID` (`KYUC_B2_ACCESS_KEY_ID`) và `applicationKey` (`KYUC_B2_SECRET_ACCESS_KEY`).
3. Endpoint S3: `https://s3.<region>.backblazeb2.com` (ví dụ `https://s3.us-west-004.backblazeb2.com`), region `<region>` (`us-west-004`), `KYUC_B2_PATH_STYLE=true`.
4. **CORS** (bắt buộc cho browser upload/download):
   - Tạo `cors.json` (không commit):
     ```json
     [
       {
         "corsRuleName": "kyuc-web",
         "allowedOrigins": ["https://memory-saving-test1-fe.vucongtuanduong.dpdns.org", "http://localhost:5173"],
         "allowedHeaders": ["content-type"],
         "allowedOperations": [
           "s3_put", "s3_get", "s3_head",
           "b2_upload_file", "b2_download_file_by_name", "b2_download_file_by_id"
         ],
         "exposeHeaders": ["ETag"],
         "maxAgeSeconds": 3600
       }
     ]
     ```
   - Áp dụng bằng B2 CLI:
     ```bash
     b2 account authorize <keyID> <applicationKey>
     b2 bucket update --cors-rules "$(cat cors.json)" kyuc-originals allPrivate
     ```
     Hoặc dùng S3 API `PutBucketCors` (AWS CLI: `aws s3api put-bucket-cors --bucket kyuc-originals --cors-configuration file://cors-s3.xml --endpoint-url https://s3.us-west-004.backblazeb2.com`), hoặc mục Bucket Settings → CORS Rules trên web console.
   - `allowedOrigins` phải chứa đúng origin trên thanh địa chỉ (có scheme + host + port, không có dấu `/` cuối). Production cần origin FE `https://memory-saving-test1-fe.vucongtuanduong.dpdns.org` (browser upload trực tiếp), `http://localhost:5173` (FE dev); thêm từng preview domain `https://<project>-<hash>.vercel.app` nếu upload trên preview. Không dùng `*` cho bucket ảnh riêng tư.
   - `allowedHeaders` cần `content-type` vì presigned PUT ký Content-Type; `exposeHeaders` ETag để JS đọc được nếu cần.

### 3.2 Cloudflare R2 (không dùng)

Cấu hình này **chỉ dùng Backblaze B2**, không khai báo R2: `KYUC_STORAGE_PROVIDERS=b2`, ConfigMap không có `KYUC_R2_*`, `create-secrets.sh` chỉ tạo secret `kyuc-storage` với 2 khóa B2. Code storage router vẫn hỗ trợ nhiều provider nếu sau này bạn muốn thêm R2, nhưng không cần cấu hình gì thêm cho B2-only.

Kiểm tra CORS nhanh (sau khi app chạy):

```bash
curl -i -X OPTIONS 'https://s3.us-west-004.backblazeb2.com/kyuc-originals/x' \
  -H 'Origin: https://memory-saving-test1-fe.vucongtuanduong.dpdns.org' \
  -H 'Access-Control-Request-Method: PUT' \
  -H 'Access-Control-Request-Headers: content-type'
# mong đợi 200/204 kèm Access-Control-Allow-Origin và Access-Control-Allow-Headers: content-type
```

Lưu ý: curl PUT không gửi preflight nên **không** kiểm tra được CORS; chỉ browser mới bắt lỗi CORS. Luôn thử upload thật trên browser sau khi cấu hình bucket.

## 4. Cài k3s (single node)

```bash
# Kiểm tra cổng 80/443 trống
ss -tlnp | grep -E ':80 |:443 ' || echo "ports free"

curl -sfL https://get.k3s.io | INSTALL_K3S_EXEC="server \
  --disable-cloud-controller \
  --disable-helm-controller \
  --disable-network-policy \
  --write-kubeconfig-mode 644" sh -

# Chờ node Ready
sudo k3s kubectl get nodes -o wide
mkdir -p ~/.kube
sudo cp /etc/rancher/k3s/k3s.yaml ~/.kube/config
sudo chown "$USER:$USER" ~/.kube/config
kubectl get pods -A
```

Giải thích từng thành phần:

| Thành phần | Hành động | Lý do |
| --- | --- | --- |
| `cloud-controller` | **Tắt** (`--disable-cloud-controller`) | Máy bare metal/VM không có cloud API; bỏ cloud-node-controller |
| `helm-controller` | **Tắt** (`--disable-helm-controller`) | Không dùng HelmChart CRD: ArgoCD cài bằng manifest, app dùng Kustomize thuần; tiết kiệm ~30–40 MiB |
| `network-policy` | **Tắt** (`--disable-network-policy`) | M1 chưa dùng NetworkPolicy; tiết kiệm ~20–30 MiB. Bật lại khi thêm policy chặn traffic (M2+) |
| `traefik` | **Giữ** | Ingress controller cho 3 hostname: `memory-saving-test1-api...` → `kyuc-api:8080`, `memory-saving-test1-grafana...` → `grafana:3000`, `memory-saving-test1-argocd...` → `argocd-server:80` (nhận HTTP từ cloudflared trên host, entrypoint `web`). FE trên Vercel không qua Traefik. Không nên tắt nếu expose Grafana/ArgoCD |
| `servicelb` (klipper-lb) | **Giữ** | Traefik Service type LoadBalancer cần nó để bind cổng 80/443 trên node; tắt sẽ phải tự patch Traefik sang NodePort/hostPort (thêm phức tạp, tiết kiệm ~15 MiB không đáng) |
| `coredns` | **Giữ** | DNS nội bộ (`kyuc-catalog.kyuc.svc.cluster.local`) |
| `local-path-provisioner` | **Giữ** | PVC 5 GiB cho VictoriaMetrics và VictoriaLogs |
| `metrics-server` | **Giữ** | `kubectl top nodes/pods` cần nó để kiểm chứng ngân sách RAM |
| `--write-kubeconfig-mode 644` | **Bật** | Cho phép user thường đọc `/etc/rancher/k3s/k3s.yaml` để chạy `kubectl` không cần sudo. Máy 1 người dùng; nếu nhiều user, để 600 và copy kubeconfig |
| kube-proxy, flannel, containerd | Giữ mặc định | Cần cho Service/CNI/runtime |

Lưu ý: k3s mặc định có thể dùng `--disable-kube-proxy` ở một số bản, nhưng M1 giữ nguyên để tránh rủi ro mạng. Nếu cài lại: `/usr/local/bin/k3s-uninstall.sh` (xoá cả cluster + PVC local-path).

`cloudflared` **không phải pod** — bạn tự chạy trên host với token của bạn, trỏ public hostname về Traefik `http://127.0.0.1:80` (ServiceLB bind cổng 80) hoặc NodePort/port-forward 30566. Repo chỉ cung cấp Ingress Traefik HTTP + cấu hình domain cho app. Chi tiết: [cloudflare-tunnel.md](cloudflare-tunnel.md).

## 5. Secrets, Cloudflare Tunnel, ArgoCD và deploy

### 5.0 Dựng nhanh bằng `setup.sh` (khuyến nghị)

Sau khi đã push repo + sửa ConfigMap (mục 5.2) + điền `.env` (mục 5.1), chạy một lệnh từ thư mục gốc repo (checklist push repo + các chỗ sửa tay: [git-setup.md](git-setup.md)):

```bash
./setup.sh                          # k3s → secrets → ArgoCD v3.6.7 + Ingress → kyuc + kyuc-observability
./setup.sh --without-observability  # bỏ kyuc-observability (máy yếu; không có Grafana)
./setup.sh --help                   # xem mô tả
```

Script thực hiện tuần tự:

1. Kiểm tra `kubectl`, `curl`, file env (ưu tiên `.env.secrets` nếu có, không thì `.env`); cảnh báo (không fail) nếu overlay còn `newTag: sha-0000000`.
2. k3s: dùng cluster đang chạy nếu có; nếu đã cài nhưng service dừng thì `systemctl start k3s`; nếu chưa có thì cài bằng `get.k3s.io` với flags `--disable-cloud-controller --disable-helm-controller --disable-network-policy --write-kubeconfig-mode 644`, rồi chép kubeconfig về `~/.kube/config`.
3. `./scripts/create-secrets.sh <file-env>` → namespaces `kyuc`, `observability` + K8s Secrets (script từ chối nếu DSN/token/khóa còn placeholder `REPLACE_ME`/`change-me`).
4. `./deploy/argocd/install.sh` → cài ArgoCD pin v3.6.7, set resources, scale notifications/applicationset = 0, đặt `ARGOCD_SERVER_INSECURE=true`, tạo Ingress `memory-saving-test1-argocd...`, apply `kyuc-root`.
5. Chờ `kyuc` (và `kyuc-observability` nếu không bật `--without-observability`) Synced + Healthy (timeout ~8 phút).
6. In hướng dẫn Cloudflare Tunnel (cloudflared do bạn tự chạy), hostname API/FE/Grafana/ArgoCD, Vercel frontend và kiểm tra nhanh.

Lưu ý: `setup.sh` dùng `sudo` khi cài/khởi động k3s và chép kubeconfig — cần user có sudo (có thể nhập mật khẩu khi được hỏi). Script **không** quản lý `cloudflared`/token. Nếu không muốn dùng script, làm thủ công các mục 5.1–5.4 tương đương.

### 5.1 Chuẩn bị `.env` (file thật đã có sẵn, gitignored)

Workspace đã có `.env` với placeholder `REPLACE_ME_...` và sẵn hostname theo service; mở lên điền giá trị thật:

```bash
chmod 600 .env
$EDITOR .env
```

Cần điền tối thiểu:

```bash
KYUC_GATEWAY_DATABASE_URL=postgresql://kyuc_gateway:...@ep-xxx.region.aws.neon.tech/neondb?sslmode=require
KYUC_CATALOG_DATABASE_URL=postgresql://kyuc_catalog:...@.../neondb?sslmode=require
KYUC_MEDIA_DATABASE_URL=postgresql://kyuc_media:...@.../neondb?sslmode=require
KYUC_SEARCH_BACKUP_DATABASE_URL=postgresql://kyuc_search_backup:...@.../neondb?sslmode=require
KYUC_INTERNAL_TOKEN=$(openssl rand -hex 32)
KYUC_B2_ACCESS_KEY_ID=...
KYUC_B2_SECRET_ACCESS_KEY=...
# tuỳ chọn:
GRAFANA_ADMIN_PASSWORD=...
# nếu GHCR package private:
GHCR_USERNAME=<github-user>
GHCR_PULL_TOKEN=<PAT read:packages>
```

- `.env` chứa thêm hostname/URL chuẩn (`KYUC_HOST_API`, `KYUC_HOST_FE`, `KYUC_HOST_GRAFANA`, `KYUC_HOST_ARGOCD`, `KYUC_PUBLIC_BASE_URL`, `KYUC_FRONTEND_URL`), storage endpoint/bucket, `KYUC_STORAGE_PROVIDERS`, `KYUC_FRONTEND_ORIGINS` (mặc định rỗng) để bạn đối chiếu khi khai Cloudflare/Vercel/CORS.
- Vẫn hỗ trợ tên cũ `.env.secrets` (`cp .env.example .env.secrets`): `setup.sh` ưu tiên `.env.secrets` nếu có, không thì dùng `.env`; `./scripts/create-secrets.sh` gọi không tham số cũng chọn như vậy.
- `create-secrets.sh` từ chối giá trị còn `REPLACE_ME`/`CHANGE_ME`/`change-me` ở DSN, token, khóa storage (nếu khóa được set) để tránh deploy nhầm placeholder.
- Local dev vẫn dùng `.env.local` từ `.env.example` (giá trị local Postgres/RustFS); xem mục 1.2.

### 5.2 Sửa cấu hình không bí mật

- `deploy/k8s/base/configmap.yaml`: `KYUC_B2_ENDPOINT`, `KYUC_B2_REGION`, `KYUC_B2_BUCKET`, `KYUC_B2_QUOTA_BYTES`; `KYUC_STORAGE_PROVIDERS: b2` (chỉ Backblaze B2).
- Ingress API `deploy/k8s/overlays/local/ingress.yaml`: host `memory-saving-test1-api.vucongtuanduong.dpdns.org`, **không có `tls:`**; khớp public hostname Cloudflare.
- Ingress Grafana `deploy/k8s/observability/grafana/ingress.yaml`: host `memory-saving-test1-grafana.vucongtuanduong.dpdns.org`; `deployment.yaml` đặt `GF_SERVER_ROOT_URL`/`GF_SERVER_DOMAIN` theo hostname này.
- Ingress ArgoCD `deploy/argocd/ingress.yaml`: host `memory-saving-test1-argocd.vucongtuanduong.dpdns.org`; `install.sh` đặt `ARGOCD_SERVER_INSECURE=true` và apply Ingress.
- `deploy/argocd/*.yaml` + `deploy/k8s/overlays/local/kustomization.yaml`: chạy `./scripts/set-repo-url.sh https://github.com/<owner>/<repo>.git` (đổi `repoURL` và `newName` GHCR; script nhận HTTPS có/không `.git` hoặc SSH `git@github.com:...`, từ chối URL sai). Repo chỉ chứa placeholder GitHub, không hardcode username; checklist đầy đủ: [git-setup.md](git-setup.md).
- `deploy/k8s/base/configmap.yaml`: `KYUC_PUBLIC_BASE_URL=https://memory-saving-test1-api.vucongtuanduong.dpdns.org`, `KYUC_FRONTEND_URL=https://memory-saving-test1-fe.vucongtuanduong.dpdns.org` (redirect `GET /` → FE), `KYUC_COOKIE_SECURE="true"`.
- CORS bucket Backblaze B2 (mục 3) phải chứa đủ origin: `https://memory-saving-test1-fe.vucongtuanduong.dpdns.org` (FE), `http://localhost:5173` (FE dev); thêm preview domain nếu upload trên preview.
- `KYUC_FRONTEND_ORIGINS`: để rỗng khi FE gọi same-origin `/api` qua Vercel rewrite (mặc định); chỉ điền khi dùng direct API mode (mục 5.6), ví dụ `https://memory-saving-test1-fe.vucongtuanduong.dpdns.org,http://localhost:5173`.

### 5.3 Tạo secret + Ingress cho Cloudflare Tunnel

```bash
./scripts/create-secrets.sh .env
# (hoặc không tham số nếu muốn script tự chọn .env.secrets/.env)
# → namespace kyuc, observability; secret DB, internal, storage, grafana-admin, kyuc-ghcr nếu có GHCR_*
```

Repo **không** quản lý cloudflared/token: bạn tự chạy `cloudflared tunnel run --token <TOKEN>` trên host với token của bạn. Các public hostname cần khai trên Cloudflare Zero Trust (Service **HTTP** → `http://127.0.0.1:80` — Traefik qua ServiceLB — hoặc `127.0.0.1:<NodePort>`/`30566` nếu VM chặn cổng 80):

| Hostname | Đích | Ghi chú |
| --- | --- | --- |
| `memory-saving-test1-api.vucongtuanduong.dpdns.org` | Traefik → `kyuc-api:8080` | API gateway (REST API + auth + presign; `GET /` redirect sang FE); giữ Origin Host Header mặc định |
| `memory-saving-test1-grafana.vucongtuanduong.dpdns.org` | Traefik → `grafana:3000` | **Bắt buộc bật Cloudflare Access** |
| `memory-saving-test1-argocd.vucongtuanduong.dpdns.org` | Traefik → `argocd-server:80` | **Bắt buộc bật Cloudflare Access**; argocd-server chạy insecure HTTP |
| `memory-saving-test1-fe.vucongtuanduong.dpdns.org` | Vercel custom domain | **Không** trỏ vào Traefik; Cloudflare DNS CNAME `memory-saving-test1-fe` → `cname.vercel-dns.com` |

Kiểm tra nhanh:

```bash
kubectl -n kube-system get svc traefik \
  -o jsonpath='{range .spec.ports[*]}{.name}: port={.port} nodePort={.nodePort}{"\n"}{end}'
curl -sS -H 'Host: memory-saving-test1-api.vucongtuanduong.dpdns.org' http://127.0.0.1:80/healthz
```

`configmap.yaml`: `KYUC_PUBLIC_BASE_URL=https://memory-saving-test1-api.vucongtuanduong.dpdns.org`, `KYUC_FRONTEND_URL=https://memory-saving-test1-fe.vucongtuanduong.dpdns.org`, `KYUC_COOKIE_SECURE="true"`; CORS bucket Backblaze B2 chứa origin FE + localhost như mục 5.2. Chi tiết Cloudflare Tunnel, Access, Grafana/ArgoCD Ingress và troubleshooting (1033/502/503/404/CORS): [cloudflare-tunnel.md](cloudflare-tunnel.md).

**Không dùng Cloudflare Tunnel (chỉ test nội bộ)?** Dùng `kubectl -n kyuc port-forward svc/kyuc-api 8080:8080` rồi `curl http://localhost:8080/healthz` (FE local chạy `pnpm dev` trên `http://localhost:5173` và proxy `/api` sang `http://localhost:8080`); khi đó đặt `KYUC_PUBLIC_BASE_URL=http://localhost:8080`, `KYUC_FRONTEND_URL=http://localhost:5173` và `KYUC_COOKIE_SECURE=false` (patch overlay). Muốn HTTPS với hostname riêng mà không có tunnel: thêm lại khối `tls:` vào ingress và dùng `scripts/mkcert-local.sh` (mặc định host API; tuỳ chọn, không phải đường chính).

### 5.4 Cài ArgoCD + bootstrap

```bash
./deploy/argocd/install.sh
# → cài ArgoCD v3.6.7, set resources, scale notifications/applicationset=0,
#   ARGOCD_SERVER_INSECURE=true, apply Ingress argocd, apply kyuc-root

kubectl -n argocd get applications -w
# Chờ kyuc và kyuc-observability Synced + Healthy

# Lấy mật khẩu admin ArgoCD (đổi ngay sau khi đăng nhập):
kubectl -n argocd get secret argocd-initial-admin-secret -o jsonpath='{.data.password}' | base64 -d; echo
```

Mở ArgoCD: `https://memory-saving-test1-argocd.vucongtuanduong.dpdns.org` (bật Cloudflare Access trước). Port-forward dự phòng (argocd-server chạy insecure HTTP): `kubectl -n argocd port-forward svc/argocd-server 8080:80` → `http://localhost:8080`, user `admin`.

Lần sync đầu: ArgoCD chạy 4 PreSync migration Job → tạo Deployment/Service/Ingress (API + Grafana) → pull image GHCR. Nếu repo private, cần cấu hình repo credentials cho ArgoCD (UI Settings → Repositories hoặc secret `argocd-repo-creds`).

### 5.5 Frontend React + Ant Design trên Vercel

1. Vercel → **Add New → Project** → import repo GitHub → **Root Directory**: `frontend`; Framework Vite; Node 24; build `pnpm build`, output `dist` (đọc từ `frontend/vercel.json`).
2. Vercel → Settings → Domains → thêm `memory-saving-test1-fe.vucongtuanduong.dpdns.org`; Cloudflare DNS tạo CNAME `memory-saving-test1-fe` → `cname.vercel-dns.com` (DNS-only/theo Vercel).
3. Không cần env mặc định: FE gọi `/api/*` same-origin, `frontend/vercel.json` rewrite `/api/:path*` → `https://memory-saving-test1-api.vucongtuanduong.dpdns.org/api/:path*` (đổi domain API thì sửa `destination` này).
4. Thêm origin vào CORS bucket Backblaze B2 (mục 3): `https://memory-saving-test1-fe...`, `http://localhost:5173` (và preview domain nếu cần) để upload ảnh trực tiếp.
5. Deploy → mở `https://memory-saving-test1-fe.vucongtuanduong.dpdns.org` → đăng nhập bằng user đã tạo → thêm kỷ niệm + upload ảnh thử.
6. Lưu ý Cloudflare Access: nếu bật Access cho host API, tạo policy **bypass** cho `/api/*` để Vercel rewrite đi qua; nếu không request API sẽ bị 302 về trang login Access. Chi tiết: [frontend.md](frontend.md).

### 5.6 Direct API mode + CORS gateway (tuỳ chọn)

Chỉ dùng khi không muốn/không thể qua Vercel rewrite `/api` (hoặc rewrite lỗi cookie):

1. Vercel → Environment Variables: `VITE_API_BASE_URL=https://memory-saving-test1-api.vucongtuanduong.dpdns.org`, rồi redeploy FE.
2. Sửa `deploy/k8s/base/configmap.yaml`:
   ```yaml
   KYUC_FRONTEND_ORIGINS: "https://memory-saving-test1-fe.vucongtuanduong.dpdns.org,http://localhost:5173"
   # tuỳ chọn: KYUC_COOKIE_SAMESITE: none (mặc định tự none khi có origins; cần KYUC_COOKIE_SECURE=true)
   ```
   Origin dạng `scheme://host[:port]`, không có path/`/` cuối; nhiều origin cách nhau dấu phẩy.
3. Commit + push để ArgoCD sync (hoặc `kubectl -n kyuc rollout restart deploy/kyuc-api` nếu sửa trực tiếp ConfigMap — không khuyến nghị vì selfHeal sẽ ghi đè).
4. Kiểm tra preflight (mong đợi 204 + `Access-Control-Allow-Origin` đúng origin; origin lạ → 403):
   ```bash
   curl -i -X OPTIONS https://memory-saving-test1-api.vucongtuanduong.dpdns.org/api/v1/auth/login \
     -H 'Origin: https://memory-saving-test1-fe.vucongtuanduong.dpdns.org' \
     -H 'Access-Control-Request-Method: POST' \
     -H 'Access-Control-Request-Headers: content-type'
   ```
5. Đánh đổi: cookie `SameSite=None` là cross-site, có thể bị Safari ITP/chặn cookie bên thứ ba; ưu tiên rewrite same-origin. Chi tiết: [frontend.md](frontend.md#7-chế-độ-direct-api-không-qua-vercel-rewrite).

## 6. Kiểm tra sau khi cài

```bash
kubectl get pods -A -o wide
kubectl -n kyuc get pods,jobs,ingress,svc
kubectl -n observability get pods,pvc,ingress
kubectl -n argocd get pods,ingress,applications

# RAM thực tế (metrics-server)
kubectl top nodes
kubectl top pods -A --sort-by=memory | head -25

# Log + sự kiện khi có lỗi
kubectl -n kyuc logs deploy/kyuc-api --tail=100
kubectl -n kyuc describe pod -l app.kubernetes.io/component=api
kubectl -n argocd logs deploy/argocd-application-controller --tail=100
```

Smoke test qua Cloudflare Tunnel (sau khi cloudflared chạy và các public hostname đã trỏ về Traefik):

```bash
curl -sS https://memory-saving-test1-api.vucongtuanduong.dpdns.org/healthz      # {"status":"ok"}
curl -sS https://memory-saving-test1-api.vucongtuanduong.dpdns.org/readyz       # {"status":"ready"}
curl -sSI https://memory-saving-test1-api.vucongtuanduong.dpdns.org/ | head -5        # 302 Location: https://memory-saving-test1-fe...

# Grafana/ArgoCD: nếu đã bật Cloudflare Access, curl sẽ 302 về trang Access (bình thường)
curl -sSI https://memory-saving-test1-grafana.vucongtuanduong.dpdns.org/ | head -5
curl -sSI https://memory-saving-test1-argocd.vucongtuanduong.dpdns.org/ | head -5

# Soát riêng Traefik/Ingress (không qua Cloudflare):
curl -sS -H 'Host: memory-saving-test1-api.vucongtuanduong.dpdns.org' http://127.0.0.1:80/healthz
```

Nếu chưa dựng tunnel, dùng `kubectl -n kyuc port-forward svc/kyuc-api 8080:8080` rồi `curl http://localhost:8080/healthz`; ArgoCD dùng `kubectl -n argocd port-forward svc/argocd-server 8080:80` (HTTP) → `http://localhost:8080`; Grafana dùng `kubectl -n observability port-forward svc/grafana 3000:3000` → `http://localhost:3000`.

Kiểm tra frontend Vercel (sau khi deploy + custom domain `-fe` đã verify):

```bash
curl -sSI https://memory-saving-test1-fe.vucongtuanduong.dpdns.org/ | head -5      # 200 text/html từ Vercel
curl -sS https://memory-saving-test1-fe.vucongtuanduong.dpdns.org/api/v1/auth/me   # 401 JSON từ gateway (qua rewrite)
curl -sS https://memory-saving-test1-fe.vucongtuanduong.dpdns.org/khong-ton-tai   # 200 HTML (SPA fallback), không 404
```

Kiểm tra chi tiết observability (Grafana, alert, log): [observability.md](observability.md#8-kiểm-tra-sau-khi-cài).

## 7. Vận hành thường ngày

### Deploy thay đổi code

```bash
git add . && git commit -m "feat: ..." && git push origin main
# CI: test → migrations → sqlc → manifests → build/push image → commit bump newTag
# ArgoCD: OutOfSync → Sync → PreSync migrate → rollout
kubectl -n argocd get app kyuc -w
kubectl -n kyuc rollout status deploy/kyuc-api
```

### Deploy frontend

```bash
# Vercel tự build/deploy khi push nhánh production (Root Directory: frontend)
# Kiểm tra local trước khi push:
cd frontend && pnpm install --frozen-lockfile && pnpm build
```

- Không cần build lại image Go/ArgoCD khi chỉ đổi UI; ngược lại đổi API contract phải deploy backend trước hoặc tương thích ngược.
- Rollback FE: Vercel → Deployments → chọn bản cũ → **Promote to Production** (hoặc revert commit trên Git).
- Đổi domain API: sửa `destination` trong `frontend/vercel.json` + commit; Vercel tự deploy lại. Đổi domain FE: cập nhật Vercel Domains + Cloudflare DNS CNAME + CORS bucket + `KYUC_FRONTEND_ORIGINS` (nếu direct API).

### Rollback

```bash
git revert <sha>          # sha của commit bump hoặc feature
git push origin main
# CI build image cho commit revert, bump tag, ArgoCD sync về bản cũ
```

Chi tiết + rollback schema: [cicd.md](cicd.md#rollback).

### Rotate secret

```bash
# 1. Đổi password/key ở Neon/B2/Grafana, cập nhật .env (hoặc .env.secrets)
# 2. Chạy lại script (idempotent; tự chọn .env.secrets nếu có, không thì .env)
./scripts/create-secrets.sh .env
# 3. Restart pod để đọc secret mới
kubectl -n kyuc rollout restart deployment/kyuc-api deployment/kyuc-catalog deployment/kyuc-worker deployment/kyuc-search-backup
kubectl -n observability rollout restart deployment/grafana   # nếu đổi Grafana password
```

Lưu ý: rotate Neon password cho role thì phải sửa DSN trong `.env` (hoặc `.env.secrets`) trước khi chạy script; pod cũ vẫn giữ kết nối cũ tới khi restart.

### Xem log / trạng thái

```bash
kubectl -n kyuc logs deploy/kyuc-worker --tail=200 -f
kubectl -n kyuc get jobs
kubectl -n kyuc get pods -w
kubectl -n argocd get applications
```

Query SQL chẩn đoán (chạy bằng role tương ứng hoặc `psql "$DSN"`):

```sql
-- catalog: asset pending/failed lâu, outbox chưa gửi
SELECT status, count(*) FROM catalog.assets GROUP BY status;
SELECT id, topic, attempts, next_attempt_at, last_error
FROM catalog.outbox_events WHERE published_at IS NULL ORDER BY created_at LIMIT 20;

-- media: job dead / đang chạy
SELECT id, kind, status, attempts, last_error, updated_at
FROM media.jobs WHERE status IN ('dead','running','queued') ORDER BY updated_at DESC LIMIT 20;

-- dung lượng theo provider (catalog)
SELECT provider, sum(size_bytes) FROM catalog.asset_locations GROUP BY provider;
```

### Dọn dead-letter job (khi đã sửa nguyên nhân)

Job `dead` không tự chạy lại. Cách xử lý: sửa lỗi (ví dụ credentials storage/CORS/quyền), rồi **upload lại ảnh** để tạo presign/complete/event mới (asset `failed` được reset `pending`). Hoặc requeue thủ công nếu muốn giữ job id:

```sql
UPDATE media.jobs SET status='queued', attempts=0, run_at=now(), locked_at=NULL, locked_by=NULL, last_error=NULL WHERE id='job_...';
```

Sau đó đánh thức worker bằng cách upload ảnh mới (Notify) hoặc restart pod worker (chạy `RequeueStaleJobs` + loop khởi động). Worker không có API admin requeue ở M1 (tránh mở bề mặt tấn công).

## 8. Troubleshooting

| Triệu chứng | Nguyên nhân thường gặp | Cách xử lý |
| --- | --- | --- |
| Browser upload báo lỗi mạng/CORS, curl PUT chạy được | Bucket thiếu CORS hoặc sai origin/header | Kiểm tra `cors.json`; origin phải khớp chính xác `https://memory-saving-test1-fe.vucongtuanduong.dpdns.org` / `http://localhost:5173`; `allowedHeaders` có `content-type`; `allowedMethods` có PUT/GET/HEAD |
| Presign trả 500/503 | Gateway thiếu credential B2 hoặc catalog lỗi | Kiểm tra secret `kyuc-storage`, env pod, log api/catalog; xác nhận `KYUC_STORAGE_PROVIDERS=b2` và đủ `KYUC_B2_*` |
| Upload xong nhưng ảnh kẹt `pending` | Outbox chưa gửi/worker lỗi/Neon cold | Xem `catalog.outbox_events`, `media.jobs`; log worker; đợi vài giây hoặc restart worker |
| `complete` trả 409 `upload_not_found` | PUT chưa xong/đã fail, hoặc endpoint/bucket khác | Kiểm tra object trên bucket; upload lại; xem log RustFS/B2 |
| Ảnh `failed` + job `dead` | Checksum lệch (client gửi sha sai hoặc object bị đổi), EXIF/format lỗi | Xem `verification_error`; upload lại ảnh đúng; nếu file hợp lệ mà lỗi EXIF, kiểm tra log processor |
| `/readyz` 503 `not_ready` | DB chưa kết nối được (Neon cold, sai DSN, secret thiếu) | Xem log pod; kiểm tra DSN `sslmode=require`, role/schema; thử `psql` từ máy local; chờ Neon wake |
| 503 `database is warming up; retry shortly` | Neon cold start | Bình thường sau idle; thử lại sau 1–3s; nếu kéo dài kiểm tra Neon console (project bị suspend do hết CU-hours/egress?) |
| ArgoCD `ImagePullBackOff` | Package GHCR private, thiếu secret `kyuc-ghcr`, hoặc tag chưa được CI bump | Tạo secret bằng script; kiểm tra `kubectl -n kyuc get secret kyuc-ghcr`; kiểm tra overlay `newTag` đã là commit mới |
| PreSync migration Job fail vì namespace | Namespace `kyuc` chưa tồn tại (hiếm vì script đã tạo) | `kubectl create namespace kyuc observability` rồi sync lại |
| Migration fail `modified after being applied` | Sửa file migration đã áp | Không sửa file cũ; tạo migration mới (hoặc revert nếu môi trường dev) |
| Migration fail checksum nhưng chưa từng sửa | Chạy migration từ binary khác version | Dùng đúng image/commit; `kubectl -n argocd get app kyuc` xem revision |
| `kubectl top` báo không có metrics | metrics-server chưa sẵn sàng | `kubectl -n kube-system get pods -l k8s-app=metrics-server`; chờ 30s |
| Grafana không có dữ liệu metrics | VM chưa scrape được target | Port-forward `svc/victoriametrics 8428:8428`, mở `/targets`; kiểm tra DNS `kyuc-api.kyuc.svc.cluster.local:8080` |
| Grafana Logs rỗng | Alloy chưa đọc được log hoặc VictoriaLogs URL sai | Xem log pod `alloy`; kiểm tra query param `_stream_fields`; xem [observability.md](observability.md) |
| Grafana pod không lên / plugin lỗi | Không tải được plugin do mạng, RAM thấp | `kubectl -n observability describe pod -l app.kubernetes.io/name=grafana`; plugin preinstall cần internet; tăng limit nếu OOM |
| `kyuc-api` OOMKilled khi login | Argon2id 19 MiB × request đồng thời + limit 256 MiB | Giới hạn login đồng thời (rate limit đã có), tăng limit lên 384Mi nếu cần; xem dashboard Pod RAM |
| PVC Pending | local-path provisioner chưa chạy | `kubectl -n kube-system get pods -l app=local-path-provisioner`; kiểm tra dung lượng đĩa |
| Đổi tag nhưng ArgoCD không sync | Commit bump chưa push / CI fail / app OutOfSync bị pause | `kubectl -n argocd get app kyuc -o yaml` xem `status.conditions`; `argocd app get kyuc`; kiểm tra Actions log |
| Cloudflare **1033** | cloudflared chưa chạy / chết / token sai | Kiểm tra tiến trình/log `cloudflared tunnel run` của bạn; chạy foreground để xem lỗi token/tunnel |
| Cloudflare **502** | cloudflared không tới được Traefik/cổng đích | `curl -H 'Host: memory-saving-test1-api.vucongtuanduong.dpdns.org' http://127.0.0.1:80/healthz`; kiểm tra `ss -tlnp \| grep ':80 '`; nếu VM chặn cổng 80 → NodePort/port-forward 30566 trong [cloudflare-tunnel.md](cloudflare-tunnel.md) |
| Cloudflare **404** | Host mismatch: public hostname ≠ `host:` trong Ingress, hoặc đổi Origin Host Header | Sửa `host` trong ingress tương ứng (API/Grafana/ArgoCD) cho khớp public hostname; giữ Origin Host Header mặc định trong Cloudflare |
| Truy cập API host `/` không redirect sang FE | Thiếu/sai `KYUC_FRONTEND_URL` hoặc pod api chưa restart | Đặt `KYUC_FRONTEND_URL=https://memory-saving-test1-fe.vucongtuanduong.dpdns.org`; restart pod api; `curl -sSI https://memory-saving-test1-api.../` phải trả 302 |
| Login trên FE xong vẫn ở form login | Cookie `Secure` khi test HTTP, hoặc Access chặn `/api/*` | Dùng HTTPS; kiểm tra `KYUC_COOKIE_SECURE=true` + Access bypass `/api/*`; restart pod api sau khi đổi ConfigMap |
| Vercel refresh route con bị 404 | Thiếu SPA fallback | Kiểm tra rewrite `/(.*)` → `/index.html` trong `frontend/vercel.json` |
| Vercel gọi API 404/502 | `destination` rewrite sai domain, gateway/tunnel chưa chạy | `curl https://memory-saving-test1-api.vucongtuanduong.dpdns.org/healthz`; đối chiếu `frontend/vercel.json`; xem Deployment logs trên Vercel |
| Vercel gọi API bị 302 về trang Cloudflare Access | Đang bật Access cho API host nhưng chưa bypass `/api/*` | Tạo Access bypass `/api/*` hoặc dùng direct API mode (`VITE_API_BASE_URL` + `KYUC_FRONTEND_ORIGINS` + `SameSite=None`) |
| Vercel đăng nhập xong vẫn ở form login | Rewrite không giữ `Set-Cookie`, cookie bị chặn, hoặc Cloudflare Access chặn `/api/*` | DevTools → Network xem `Set-Cookie`; kiểm tra Access bypass `/api/*`; thử direct API mode |
| Custom domain `-fe` chưa hoạt động | Chưa thêm domain trong Vercel hoặc DNS CNAME chưa đúng | Vercel → Settings → Domains thêm `memory-saving-test1-fe.vucongtuanduong.dpdns.org`; Cloudflare CNAME `memory-saving-test1-fe` → `cname.vercel-dns.com` |
| Upload ảnh trên FE lỗi CORS | Bucket thiếu origin FE | Thêm `https://memory-saving-test1-fe...` (và preview domain nếu cần) vào CORS B2; `allowedHeaders` có `content-type`, methods có `PUT` |
| Grafana trả 404/redirect sai host | Thiếu Ingress hoặc `GF_SERVER_ROOT_URL`/`GF_SERVER_DOMAIN` chưa khớp | Kiểm tra `deploy/k8s/observability/grafana/ingress.yaml` + env trong deployment; `kubectl -n observability get ingress` |
| ArgoCD trả 502/308 về HTTPS | Chưa đặt `ARGOCD_SERVER_INSECURE=true` hoặc Ingress trỏ port 443 | Chạy lại `./deploy/argocd/install.sh` (tự set env + apply ingress); Ingress phải trỏ `argocd-server` port 80; port-forward HTTP `8080:80` |
| Upload ảnh local tại `localhost:5173` lỗi CORS | RustFS/B2 thiếu origin `http://localhost:5173` | Tạo lại container RustFS với env mới (mục 1.1) hoặc thêm origin vào CORS bucket |
| Preflight gateway trả 403 | Origin không nằm trong `KYUC_FRONTEND_ORIGINS` | Thêm đúng `scheme://host[:port]` (không `/` cuối), restart `kyuc-api` |
| `crypto.subtle is undefined` trên FE | Trang chạy HTTP không phải localhost | Dùng HTTPS (Vercel/Cloudflare) hoặc `http://localhost:5173` |

## 9. Đổi domain thật / Cloudflare Tunnel

Đường ra Internet chính của M1 là **Cloudflare Tunnel** (cloudflared trên host + Ingress Traefik HTTP, TLS ở Cloudflare edge) cho API/Grafana/ArgoCD; FE là Vercel custom domain — xem đầy đủ [cloudflare-tunnel.md](cloudflare-tunnel.md) và [ADR 0009](adr/0009-cloudflare-tunnel.md). Hostname theo service đã đặt trong repo (domain gốc `vucongtuanduong.dpdns.org`):

- API gateway: `memory-saving-test1-api.vucongtuanduong.dpdns.org`
- Frontend: `memory-saving-test1-fe.vucongtuanduong.dpdns.org`
- Grafana: `memory-saving-test1-grafana.vucongtuanduong.dpdns.org`
- ArgoCD: `memory-saving-test1-argocd.vucongtuanduong.dpdns.org`

Checklist:

1. Domain `vucongtuanduong.dpdns.org` đã trỏ nameserver về Cloudflare; tạo tunnel + các public hostname API/Grafana/ArgoCD → **HTTP** → `http://127.0.0.1:80` (hoặc `127.0.0.1:30566` nếu dùng port-forward/NodePort). FE dùng Vercel custom domain + Cloudflare DNS CNAME `memory-saving-test1-fe` → `cname.vercel-dns.com` (không trỏ vào Traefik).
2. Đối chiếu hostname trong:
   - `deploy/k8s/overlays/local/ingress.yaml` (API), `deploy/k8s/observability/grafana/ingress.yaml` + `grafana/deployment.yaml` (`GF_SERVER_ROOT_URL`/`GF_SERVER_DOMAIN`), `deploy/argocd/ingress.yaml`;
   - `KYUC_PUBLIC_BASE_URL` + `KYUC_FRONTEND_URL` trong `deploy/k8s/base/configmap.yaml` (giữ `https://` + `KYUC_COOKIE_SECURE=true`);
   - CORS bucket Backblaze B2: origin FE `https://memory-saving-test1-fe...`, `http://localhost:5173` (và preview domain nếu cần);
   - `destination` trong `frontend/vercel.json` (`https://<api-host>/api/:path*`) + Vercel custom domain FE;
   - `.env` / `.env.example` (`KYUC_HOST_*`, `KYUC_PUBLIC_BASE_URL`, `KYUC_FRONTEND_URL`).
3. Bạn tự chạy `cloudflared tunnel run` trên host với token của bạn, trỏ các public hostname về Traefik (`http://127.0.0.1:80` hoặc NodePort/port-forward `30566`); token không nằm trong repo/cluster.
4. **Bắt buộc bật Cloudflare Access** (email OTP/policy) cho `memory-saving-test1-grafana...` và `memory-saving-test1-argocd...`. Với `memory-saving-test1-api...`: có thể bật Access + bypass `/api/*` cho Vercel rewrite (hoặc dùng direct API mode), và bật WAF/rate limiting cho API host; app chỉ có 1 user + mật khẩu, chưa 2FA.
5. ArgoCD đã chạy `ARGOCD_SERVER_INSECURE=true` + Ingress do `install.sh` tạo; port-forward dự phòng dùng HTTP `kubectl -n argocd port-forward svc/argocd-server 8080:80` → `http://localhost:8080`. Grafana có `GF_SERVER_ROOT_URL` HTTPS + Ingress trong app `kyuc-observability`; nếu chạy `setup.sh --without-observability` thì không có Grafana/Ingress này.
6. Không muốn Cloudflare? Có thể quay lại mô hình tự quản TLS: mở inbound 80/443 + trỏ DNS về IP node + thêm `tls:` vào Ingress (cert-manager/Let's Encrypt hoặc mkcert cho nội bộ) — không phải đường mặc định của scaffold này; khi đó bỏ Cloudflare Access và tự bảo vệ ArgoCD/Grafana.
