# Ký Ức

Ứng dụng lưu giữ kỷ niệm cá nhân: ảnh gốc lưu trên **Backblaze B2** (không dùng Cloudflare R2), siêu dữ liệu lưu trên Neon Postgres, chạy trên k3s single node (7.6 GB RAM), triển khai bằng ArgoCD (GitOps) và có observability nhẹ (VictoriaMetrics + VictoriaLogs + Grafana). Giao diện là **React 19 + TypeScript + Ant Design 6** deploy trên **Vercel** tại `memory-saving-test1-fe.vucongtuanduong.dpdns.org`; backend Go tại `memory-saving-test1-api.vucongtuanduong.dpdns.org` chỉ phục vụ API + auth + presigned URL (`GET /` redirect sang FE).

Hostname theo service: API `memory-saving-test1-api...`, FE `memory-saving-test1-fe...`, Grafana `memory-saving-test1-grafana...`, ArgoCD `memory-saving-test1-argocd...` (cùng domain `vucongtuanduong.dpdns.org`). File `.env` đã được tạo sẵn trong workspace (gitignored) để bạn điền giá trị thật; xem [docs/git-setup.md](docs/git-setup.md).

Repo này là **scaffold M1 chạy được**: đăng nhập, upload ảnh trực tiếp bằng presigned URL, worker xác minh SHA-256 + EXIF/GPS, trang ngày (React SPA trên Vercel), outbox + job queue chống mất sự kiện, deploy k3s + ArgoCD + observability bằng một lệnh (`./setup.sh`), CI/CD GitHub Actions.

## Kiến trúc

```mermaid
flowchart LR
  subgraph Client["Trình duyệt — React SPA (Vercel)"]
    UI["React 19 + TS + Ant Design 6<br/>SHA-256 bằng Web Crypto"]
  end

  VC["Vercel CDN<br/>memory-saving-test1-fe...<br/>rewrite /api/:path*"]
  CF["Cloudflare edge<br/>TLS · DNS · WAF · Access"]
  CFD["cloudflared trên host<br/>tunnel outbound"]

  subgraph K3s["k3s single node 7.6 GB"]
    TR["Traefik Ingress<br/>api · grafana · argocd<br/>memory-saving-test1-*.vucongtuanduong.dpdns.org"]
    API["kyuc-api<br/>auth · API · presign"]
    CAT["kyuc-catalog<br/>memories · assets · outbox"]
    WRK["kyuc-worker<br/>verify SHA-256 + EXIF"]
    SB["kyuc-search-backup<br/>M5: backup · search"]
    ARGO["ArgoCD<br/>argocd-server:80"]
    subgraph OBS["namespace observability"]
      VM["VictoriaMetrics"]
      VL["VictoriaLogs"]
      AL["Grafana Alloy"]
      GF["Grafana + KSM"]
    end
  end

  subgraph Neon["Neon Postgres Free"]
    SG[("schema gateway")]
    SC[("schema catalog")]
    SM[("schema media")]
    SS[("schema search_backup")]
  end

  B2[("Backblaze B2<br/>originals")]

  UI -->|"GET tĩnh"| VC
  UI -->|"HTTPS /api/* same-origin"| VC -->|"rewrite /api"| CF -->|tunnel| CFD -->|"HTTP :80"| TR --> API
  TR -.->|"host ...-grafana (Access)"| GF
  TR -.->|"host ...-argocd (Access)"| ARGO
  UI -->|"PUT presigned URL"| B2
  UI -->|"GET presigned URL"| B2
  API -->|"HTTP nội bộ + token"| CAT
  API --> SG
  CAT --> SC
  CAT -->|"outbox: POST /internal/events"| WRK
  WRK --> SM
  WRK -->|"GET object, verify"| B2
  WRK -->|"PATCH verification"| CAT
  SB --> SS
  CAT -->|"SQL + presign GET"| B2
  AL -->|"pod logs"| VL
  VM -->|"scrape /metrics"| API
  GF --> VM
  GF --> VL
```

Chi tiết luồng upload, data ownership, giao tiếp đồng bộ/bất đồng bộ, frontend/CORS và đánh đổi: [docs/architecture.md](docs/architecture.md), [docs/frontend.md](docs/frontend.md).

## Ngân sách RAM (k3s 7.6 GB)

| Thành phần | Request | Limit | Dự kiến idle | Ghi chú |
| --- | ---: | ---: | ---: | --- |
| k3s server + agent + system pods | — | — | ~650 MiB | Traefik, CoreDNS, local-path, metrics-server, ServiceLB |
| cloudflared (trên host, ngoài cluster) | — | — | ~20–40 MiB | Tunnel ra Internet; không tính vào ngân sách cluster |
| Frontend React (Vercel CDN) | — | — | **0 MiB cluster** | Static trên Vercel; build bằng Node 24/pnpm, không có Node runtime trong cluster |
| ArgoCD (5 pod, non-HA) | 448 MiB | 800 MiB | ~450–550 MiB | notifications/applicationset scale 0 |
| Ứng dụng (4 service) | 208 MiB | 832 MiB | ~120–200 MiB | đo local idle: **84.7 MiB** tổng 4 binary |
| Observability (5 pod) | 352 MiB | 960 MiB | ~450–600 MiB | VM 96, VL 64, Alloy 64, Grafana 96, KSM 32 |
| **Tổng (ArgoCD + app + obs)** | **1008 MiB** | **2592 MiB** | **~1.7–2.0 GiB** | còn dư >2 GiB cho OS/page cache; cộng ~30 MiB cloudflared trên host |

Số liệu chi tiết, cách đo bằng `kubectl top`: [docs/architecture.md](docs/architecture.md#9-ngân-sách-ram) và [docs/runbook.md](docs/runbook.md).

## Cấu trúc repo

```text
.
├── cmd/kyuc/                 # 1 binary: api | catalog | worker | search-backup | migrate | createuser | version
├── internal/
│   ├── gateway/              # api: auth (Argon2id + session), API BFF, presign, CORS tuỳ chọn
│   ├── catalog/              # memories/assets/places/people/tags/outbox + dispatcher
│   ├── media/                # worker: job queue (SKIP LOCKED), verify SHA-256 + EXIF
│   ├── searchbackup/         # service 4 (placeholder M5): health/metrics + schema riêng
│   ├── contracts/            # DTO JSON nội bộ + topic hằng số
│   └── platform/             # config, logging, auth, httpx, telemetry, db, migrate, storage, exif, ids
├── frontend/                 # React 19 + TypeScript + Vite 8 + Ant Design 6 → Vercel (rewrite /api → gateway)
├── deploy/
│   ├── k8s/base/             # 4 service + 4 migration Job (PreSync hook) + ConfigMap
│   ├── k8s/overlays/local/   # namespace kyuc, image tag CI bump, Ingress Traefik (HTTP, cho Cloudflare Tunnel)
│   ├── k8s/observability/    # VM, VictoriaLogs, Alloy, Grafana, KSM (namespace observability)
│   └── argocd/               # app-of-apps (root + 2 Application), install.sh
├── .github/workflows/ci.yml  # test, migrations, sqlc, frontend build, kustomize, build/push GHCR + bump tag
├── scripts/                  # check-migrations, create-secrets, mkcert-local (tuỳ chọn), set-repo-url
├── docs/                     # kiến trúc, schema, frontend, CI/CD, runbook, ADRs, milestones, observability
├── setup.sh                  # one-shot: k3s → secrets → ArgoCD → app-of-apps (--without-observability)
├── Dockerfile                # golang:1.27-alpine → distroless static nonroot (65532)
├── sqlc.yaml                 # 3 bộ query: gateway, catalog, media
└── Makefile
```

## Chạy nhanh ở local

Yêu cầu: Go 1.27+, Docker, Node 24 LTS trở lên (CI/Vercel pin Node 24; local đã test Node 26.15.1) + pnpm 12.29 (cho frontend), `sqlc` (chỉ khi sửa query). Không cần k3s để thử M1.

```bash
# 1. Postgres + RustFS (S3 local) — chi tiết & CORS: docs/runbook.md
docker run -d --name kyuc-pg -p 55432:5432 \
  -e POSTGRES_USER=kyuc -e POSTGRES_PASSWORD=kyuc -e POSTGRES_DB=kyuc postgres:17-alpine
docker run -d --name kyuc-rustfs -p 59000:9000 -p 59001:9001 \
  -e RUSTFS_ROOT_USER=kyucadmin -e RUSTFS_ROOT_PASSWORD=kyucsecret123 \
  -e RUSTFS_CORS_ALLOWED_ORIGINS=http://localhost:5173 \
  -v kyuc-rustfs-data:/data rustfs/rustfs:1.0.5

# 2. Cấu hình local
cp .env.example .env.local
sed -i 's#127.0.0.1:5432#127.0.0.1:55432#g; s#127.0.0.1:9000#127.0.0.1:59000#' .env.local
set -a; . ./.env.local; set +a

# 3. Build + migrate 4 schema + tạo user đầu tiên
make build
./bin/kyuc migrate --service all
KYUC_ADMIN_PASSWORD='mat-khau-it-nhat-8-ky-tu' ./bin/kyuc createuser --email ban@example.com --name "Bạn"

# 4. Chạy 4 service (mỗi service một cổng local; chi tiết: docs/runbook.md)
KYUC_HTTP_ADDR=:8080 ./bin/kyuc api &
KYUC_HTTP_ADDR=:8081 ./bin/kyuc catalog &
KYUC_HTTP_ADDR=:8082 KYUC_CATALOG_URL=http://127.0.0.1:8081 ./bin/kyuc worker &
KYUC_HTTP_ADDR=:8083 ./bin/kyuc search-backup &

# 5. Giao diện — React SPA (http://localhost:5173, proxy /api → :8080)
cd frontend && pnpm install && pnpm dev
```

Lưu ý: upload ảnh từ `http://localhost:5173` đi thẳng tới RustFS/B2 nên bucket cần origin `http://localhost:5173` (RustFS đã đặt trong lệnh trên; B2 thêm vào CORS bucket). Chi tiết: [docs/frontend.md](docs/frontend.md#4-chạy-local).

Build/test:

```bash
go build ./... && go vet ./... && go test ./...
KYUC_TEST_DATABASE_URL='postgres://kyuc:kyuc@127.0.0.1:55432/kyuc?sslmode=disable' go test -race ./...
make render   # kubectl kustomize 2 overlay
(cd frontend && pnpm install --frozen-lockfile && pnpm build)
```

## Deploy lên k3s + ArgoCD

Chuẩn bị một lần (checklist push repo + các chỗ sửa tay: [docs/git-setup.md](docs/git-setup.md); chi tiết vận hành: [docs/runbook.md](docs/runbook.md) mục 5):

```bash
# 1. Tạo 1 repo GitHub duy nhất (nhánh main), push code, rồi trỏ ArgoCD + image về repo đó
#    (script chỉ sửa 3 file deploy/argocd/*.yaml + overlay newName; không sửa tay OWNER)
git init -b main && git add . && git commit -m "chore: scaffold M1"
git remote add origin https://github.com/<owner>/<repo>.git
./scripts/set-repo-url.sh https://github.com/<owner>/<repo>.git
git add deploy/argocd deploy/k8s/overlays/local/kustomization.yaml && git commit -m "chore(deploy): set repo URL"
git push -u origin main     # CI build image GHCR + bump newTag

# 2. Tạo Neon schemas/roles + bucket Backblaze B2 + CORS, điền .env đã có sẵn (gitignored)
$EDITOR .env
# (hoặc dùng .env.secrets: cp .env.example .env.secrets && chmod 600 .env.secrets && $EDITOR .env.secrets)
# sửa deploy/k8s/base/configmap.yaml (endpoint/bucket/quota; giữ KYUC_FRONTEND_ORIGINS rỗng nếu dùng Vercel rewrite)
```

Sau đó dựng tất cả bằng một lệnh:

```bash
./setup.sh                       # k3s (nếu chưa có) → secrets → ArgoCD v3.6.7 → kyuc + kyuc-observability
./setup.sh --without-observability   # bỏ kyuc-observability trên máy yếu
```

`setup.sh` tự cài k3s (hoặc dùng cluster đang chạy), tạo namespaces + K8s Secrets từ `.env` (hoặc `.env.secrets` nếu có), cài ArgoCD pin v3.6.7 giới hạn RAM + Ingress + `ARGOCD_SERVER_INSECURE=true`, bootstrap app-of-apps, chờ `kyuc`/`kyuc-observability` Synced + Healthy rồi in hướng dẫn Cloudflare/ArgoCD/Grafana/Vercel. Script chỉ cảnh báo (không fail) nếu overlay còn `newTag: sha-0000000` — hãy sửa trước khi dùng thật.

Các bước thủ công tương đương (nếu không dùng `setup.sh`): cài k3s → `./scripts/create-secrets.sh .env` → `./deploy/argocd/install.sh` → `kubectl -n argocd get applications -w`. Xem [docs/runbook.md](docs/runbook.md#5-secrets-cloudflare-tunnel-argocd-và-deploy).

**Cloudflare Tunnel (bạn tự chạy `cloudflared` trên host với token của bạn):** thêm các public hostname theo service, tất cả trỏ HTTP → `http://127.0.0.1:80` (Traefik qua ServiceLB) hoặc NodePort/port-forward `30566` nếu VM chặn cổng 80:

- `memory-saving-test1-api.vucongtuanduong.dpdns.org` → API gateway (REST API + auth + presign; `GET /` redirect sang FE)
- `memory-saving-test1-grafana.vucongtuanduong.dpdns.org` → Grafana (**bắt buộc Cloudflare Access**)
- `memory-saving-test1-argocd.vucongtuanduong.dpdns.org` → ArgoCD (**bắt buộc Cloudflare Access**)
- `memory-saving-test1-fe.vucongtuanduong.dpdns.org` → Vercel custom domain (Cloudflare DNS CNAME → `cname.vercel-dns.com`, không qua Traefik)

Repo giữ Ingress Traefik HTTP cho API/Grafana/ArgoCD (entrypoint `web`, không `tls:`, không cert trong cluster, không quản lý token/tunnel). TLS/DNS nằm ở Cloudflare edge; upload ảnh đi trực tiếp browser → Backblaze B2, không qua tunnel. Chi tiết + troubleshooting (1033/502/503/404/CORS/Access): [docs/cloudflare-tunnel.md](docs/cloudflare-tunnel.md).

Giả định mặc định: repo GitHub placeholder `https://github.com/OWNER/kyuc.git` (đổi bằng `scripts/set-repo-url.sh`, tên repo có thể khác `kyuc` — image GHCR vẫn là `ghcr.io/<owner>/kyuc`), bucket `kyuc-originals`, hostname theo service như trên (đã đặt sẵn trong ingress API/Grafana/ArgoCD, configmap, `frontend/vercel.json`, `.env.example`). Nếu đổi domain, sửa đồng bộ theo checklist trong [docs/cloudflare-tunnel.md](docs/cloudflare-tunnel.md) mục 2 (3 ingress, configmap, `frontend/vercel.json`, Vercel custom domain, CORS bucket, Cloudflare public hostnames, Grafana root URL, `.env`). Repo chỉ chứa placeholder GitHub (`OWNER`/`<owner>`), không hardcode username; xem [docs/git-setup.md](docs/git-setup.md) để biết chỗ nào điền tay.

### Frontend trên Vercel

1. Vercel → Import repo GitHub → **Root Directory**: `frontend`, Framework Vite (build `pnpm build`, output `dist` theo `frontend/vercel.json`), Node 24.
2. **Custom domain**: Vercel → Settings → Domains → thêm `memory-saving-test1-fe.vucongtuanduong.dpdns.org`; Cloudflare DNS tạo CNAME `memory-saving-test1-fe` → `cname.vercel-dns.com` (DNS-only/theo Vercel).
3. Không cần env mặc định: FE gọi same-origin `/api/*`, Vercel rewrite sang `https://memory-saving-test1-api.vucongtuanduong.dpdns.org/api/*` nên cookie `HttpOnly` + `SameSite=Lax` hoạt động không cần CORS gateway.
4. Thêm origin vào CORS bucket Backblaze B2: `https://memory-saving-test1-fe.vucongtuanduong.dpdns.org`, `http://localhost:5173` (và preview domain nếu upload trên preview) để upload ảnh trực tiếp.
5. (Tuỳ chọn) Direct API mode: đặt `VITE_API_BASE_URL=https://memory-saving-test1-api.vucongtuanduong.dpdns.org` trên Vercel + `KYUC_FRONTEND_ORIGINS` trên gateway (ví dụ `https://memory-saving-test1-fe.vucongtuanduong.dpdns.org`); cookie tự chuyển `SameSite=None` (cần HTTPS). Chi tiết + đánh đổi: [docs/frontend.md](docs/frontend.md).

## CI/CD

GitHub Actions ([.github/workflows/ci.yml](.github/workflows/ci.yml)): gofmt/vet/test race với Postgres service → migrations up/down/up + checksum guard → migration immutability vs base → sqlc diff → frontend (`pnpm install --frozen-lockfile && pnpm build`) → kustomize render → build/push `ghcr.io/<owner>/kyuc:sha-<7>` (chỉ main) → commit bump `newTag` trong overlay. ArgoCD tự sync khi thấy commit bump (app-of-apps, prune + selfHeal, migration Job là PreSync hook). Frontend được Vercel tự build/deploy từ Git, độc lập với pipeline image Go.

Chi tiết + rollback: [docs/cicd.md](docs/cicd.md).

## Tài liệu

| Tài liệu | Nội dung |
| --- | --- |
| [docs/architecture.md](docs/architecture.md) | Kiến trúc, luồng dữ liệu, data ownership, Neon scale-to-zero, storage router, ngân sách RAM |
| [docs/schema.md](docs/schema.md) | ERD, bảng/cột/index từng schema, quy tắc migration, expand-contract |
| [docs/frontend.md](docs/frontend.md) | React + TypeScript + Ant Design trên Vercel, rewrite `/api`, CORS bucket, direct API + CORS/SameSite, troubleshooting |
| [docs/cicd.md](docs/cicd.md) | Pipeline, job frontend, GitOps bump tag, ArgoCD app-of-apps, rollback |
| [docs/observability.md](docs/observability.md) | Metrics, log, dashboard, alert rules, LogsQL, chi phí RAM |
| [docs/cloudflare-tunnel.md](docs/cloudflare-tunnel.md) | Cloudflare Tunnel trên host, hostname theo service (api/fe/grafana/argocd), Ingress HTTP, Cloudflare Access, troubleshooting 1033/502/404 |
| [docs/git-setup.md](docs/git-setup.md) | Nên dùng bao nhiêu repo, push repo nào, `.gitignore`, file `.env` cần điền, các chỗ sửa tay (GitHub URL, Vercel custom domain, CORS, secrets) và checklist kiểm tra |
| [docs/runbook.md](docs/runbook.md) | Local dev, Neon SQL, Backblaze B2 + CORS, k3s, `setup.sh`, ArgoCD, Cloudflare Tunnel, Vercel, vận hành, troubleshooting |
| [docs/milestones.md](docs/milestones.md) | M1–M5: phạm vi, tiêu chí hoàn thành, trạng thái |
| [docs/dependencies.md](docs/dependencies.md) | Từng dependency (Go + frontend): vì sao cần, phiên bản pin, đánh đổi |
| [docs/adr/](docs/adr/) | 11 ADR: Neon, presigned upload, queue/outbox, observability, Kustomize vs Helm, GitOps tag bump, secrets, SSR nhúng, Cloudflare Tunnel, React/AntD trên Vercel, bỏ Go SSR |
| [docs/m1-verification.md](docs/m1-verification.md) | Bằng chứng kiểm chứng M1 (lệnh, số đo RSS, E2E, frontend build, setup.sh, CORS, những gì chưa chạy trên cluster/Vercel) |

## Trạng thái

- **M1**: code + manifests + CI/CD + docs đã xong và kiểm chứng local (build, test race, E2E upload → verify → day page API, React FE build + Vite proxy, CORS runtime, `setup.sh` chạy với fake kubectl, kustomize/kubeconform). Go SSR fallback đã được bỏ; React SPA là giao diện duy nhất.
- **Chưa kiểm chứng runtime**: k3s/ArgoCD/observability/Cloudflare Tunnel chưa chạy trên máy 7.6 GB tại thời điểm bàn giao; Vercel chưa deploy thật, chưa test trình duyệt thật (upload/CORS/cookie qua rewrite); xem [docs/m1-verification.md](docs/m1-verification.md) để biết đúng những gì đã/chưa đo.
- **M2–M5**: thumbnail/HEIC, nhiều ảnh/kỷ niệm, PWA cho React FE + Playwright, tìm kiếm/lọc theo người–địa điểm–thẻ, backup + kiểm tra khôi phục + search service; xem [docs/milestones.md](docs/milestones.md).
