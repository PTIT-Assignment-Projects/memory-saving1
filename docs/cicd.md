# CI/CD và GitOps

Mô hình: **monorepo → 1 image → GitHub Actions build/push GHCR → CI commit bump image tag → ArgoCD sync Kustomize overlay → PreSync migration Job → rollout 4 Deployment**.

Tham khảo luồng của org `PTIT-DTL-Project` (repo source + repo config Helm, GitHub Actions build/push DockerHub rồi bump `values-stg.yaml`, ArgoCD auto-sync prune+selfHeal, cài ArgoCD bằng `install.yaml` + `kubectl set resources`, scale notifications/applicationset = 0). Khác biệt có chủ đích:

| Điểm | PTIT tham khảo | Ký Ức | Lý do |
| --- | --- | --- | --- |
| Số repo | 2 (source + config Helm) | 1 monorepo | 1 người/1 repo, tránh đồng bộ 2 repo; ArgoCD chỉ cần quyền đọc 1 repo |
| Đóng gói deploy | Helm chart trong repo config | Kustomize base + overlay | Không cần Helm runtime; manifest đọc trực tiếp, `kubectl kustomize` kiểm tra trong CI; xem [ADR 0005](adr/0005-kustomize-vs-helm.md) |
| Registry | DockerHub | GHCR (`ghcr.io/<owner>/kyuc`) | Dùng `GITHUB_TOKEN` sẵn có, không cần thêm secret registry; package private cần pull secret `kyuc-ghcr` |
| Cập nhật tag | Workflow bump `values-stg.yaml` ở repo config | CI commit bump `newTag` trong overlay local | Cùng nguyên lý GitOps; không cần ArgoCD Image Updater (tiết kiệm pod + quyền ghi registry) |
| Migrations | Chạy tay/entrypoint | ArgoCD PreSync hook Job cho từng service | Migration xong trước rollout, có checksum guard, chạy lại được khi sync |
| Kiến trúc | Nhiều service/Helm | 4 service, 1 binary | Ngân sách RAM 7.6 GB, xem [architecture](architecture.md) |
| ArgoCD install | `install.yaml` + set resources + scale 0 | Pin `v3.6.7` bằng `install.sh` (manifest + set resources + scale 0 + `ARGOCD_SERVER_INSECURE=true` + apply ingress + root) | Tái lập được, có kiểm tra rollout; ArgoCD public hostname bảo vệ bằng Cloudflare Access |
| Frontend deploy | Repo FE riêng + Vercel | `frontend/` trong monorepo, Vercel import repo (Root Directory `frontend`), CI chỉ kiểm tra build | Một repo, FE và API deploy độc lập; Vercel CDN, 0 MiB RAM cluster ([ADR 0010](adr/0010-react-antd-vercel.md)) |

## 1. Pipeline

```mermaid
flowchart LR
  PR["Pull Request → main"] --> T["test<br/>gofmt · vet · go test -race<br/>(Postgres service)"]
  PR --> M["migrations<br/>up → down 0 → up<br/>+ checksum guard"]
  PR --> MG["migration-guard<br/>không sửa migration đã merge"]
  PR --> SQ["sqlc<br/>generate + git diff --exit-code"]
  PR --> FE["frontend<br/>pnpm install --frozen-lockfile<br/>pnpm build"]
  PR --> MF["manifests<br/>kubectl kustomize × 2"]
  PR --> IMG["image (build, không push)<br/>docker build linux/amd64"]

  PUSH["Push main"] --> T2["test + migrations + sqlc + frontend + manifests"]
  T2 --> B["image<br/>build/push ghcr.io/&lt;owner&gt;/kyuc:sha-&lt;7&gt;<br/>linux/amd64"]
  B --> C["commit bump newTag<br/>chore(deploy): pin kyuc image to sha-xxxxxxx [skip ci]"]
  C --> G["GitHub main mới"]
  G --> A["ArgoCD phát hiện OutOfSync"]
  A --> S["Sync: PreSync migration Jobs<br/>(gateway, catalog, media, search-backup)"]
  S --> R["Rollout 4 Deployment"]
```

### Job `test`

- `gofmt -l cmd internal` phải rỗng, `go vet ./...`, `go test -race ./...` với `KYUC_TEST_DATABASE_URL` trỏ Postgres 17 service container (chạy cả unit + integration: gateway, catalog, media, migrate, storage router, exif, httpx, contracts).
- Build `CGO_ENABLED=0` để chắc binary tĩnh (giống image distroless).

### Job `migrations`

- Postgres 17 service sạch; chạy `migrate --service <svc>` → `--down-to 0` → `migrate` lại cho cả 4 service (`gateway`, `catalog`, `media`, `search-backup`).
- **Checksum guard**: sửa `internal/gateway/migrations/00001_init.sql` sau khi đã áp → chạy migrate phải fail; nếu không fail, CI fail. Sau đó `git checkout` khôi phục file.

### Job `migration-guard` (chỉ PR)

`BASE_REF=origin/<base>` gọi `scripts/check-migrations.sh`:
- Kiểm tra tên file `NNNNN_name.sql`, đánh số liên tục từ 1, có `-- +goose Up` trước `-- +goose Down` cho mọi service.
- `git diff BASE...HEAD`: file migration đã tồn tại ở base mà bị `M`/`D`/`R`/`C` → fail; file `A` mới phải có version lớn hơn version lớn nhất của service đó ở base.

### Job `sqlc`

Cài sqlc `v1.32.0` prebuilt, `sqlc generate`, `git diff --exit-code -- internal/gateway/db internal/catalog/db internal/media/db`. Đảm bảo code sinh khớp query/schema đã commit.

### Job `frontend`

- `pnpm/action-setup@v4` (12.29.0) + `actions/setup-node@v4` (Node 24, cache `frontend/pnpm-lock.yaml`), chạy trong `frontend/`: `pnpm install --frozen-lockfile && pnpm build` (`tsc -b && vite build`).
- Chặn lỗi type/lockfile/bundle trước khi merge; **không deploy** lên Vercel từ GitHub Actions — Vercel tự build/deploy khi push nhánh production (Root Directory `frontend`, đọc `frontend/vercel.json`). Deploy FE độc lập với image GHCR/ArgoCD; đổi UI không cần bump tag backend.

### Job `manifests`

`kubectl kustomize deploy/k8s/overlays/local` và `kubectl kustomize deploy/k8s/observability` phải render thành công (bắt lỗi cú pháp, thiếu file, patch sai).

### Job `image`

- Chỉ chạy khi `test`, `migrations`, `sqlc`, `manifests`, `frontend` xanh. Trên PR vẫn build image (không push) để kiểm Dockerfile; trên push main thì push. Dockerfile chỉ chứa binary Go (`.dockerignore` loại `frontend`), nên image/cluster RAM không tăng khi thêm FE React.
- Tag bất biến `sha-<7 ký tự đầu GITHUB_SHA>`; không dùng `:latest`. `platforms: linux/amd64` (node là x86_64; không build multi-arch để tiết kiệm thời gian CI).
- `build-args`: `VERSION=sha-xxxxxxx`, `COMMIT=<sha>` → `kyuc version` in ra được.
- Cache GHA (`type=gha,mode=max`).
- **Bump tag**: `sed` đổi `newName: ghcr.io/<owner_lc>/kyuc` và `newTag: sha-xxxxxxx` trong `deploy/k8s/overlays/local/kustomization.yaml`; nếu thay đổi thì commit `chore(deploy): pin kyuc image to sha-xxxxxxx [skip ci]` và push `HEAD:main` (retry `git pull --rebase origin main` tối đa 3 lần nếu bị push chen ngang).
- Commit do `GITHUB_TOKEN` push **không kích hoạt lại workflow** (GitHub chặn vòng lặp) — `[skip ci]` là lớp bảo hiểm thứ hai; workflow cũng `paths-ignore` chính file overlay để tránh chạy lại khi bump.
- Quyền: workflow mặc định `contents: read`; riêng job `image` có `contents: write` + `packages: write`.

### Giới hạn đã biết

- Nếu bật branch protection bắt buộc PR + review cho `main`, commit bump của bot sẽ bị từ chối → cần cho phép GitHub Actions bypass (hoặc dùng GitHub App token / PAT của bot, hoặc bỏ required PR với `main`). Repo cá nhân 1 người thường để `main` cho phép push; nếu bật bảo vệ, cấu hình "Allow specified actors to bypass required pull requests" cho `github-actions[bot]`.
- Build chỉ amd64; nếu sau này chạy node ARM (Raspberry Pi), thêm `linux/arm64` vào `platforms` (QEMU chậm hơn) hoặc dùng runner ARM.
- Chưa ký image (cosign/SLSA) và chưa quét CVE; M2+ có thể thêm `trivy`/`govulncheck` (không ảnh hưởng RAM cluster).

## 2. ArgoCD (app-of-apps)

```text
deploy/argocd/
├── root.yaml              # Application kyuc-root → path deploy/argocd/apps
├── apps/kyuc.yaml         # Application kyuc → path deploy/k8s/overlays/local, namespace kyuc
├── apps/observability.yaml# Application kyuc-observability → path deploy/k8s/observability, namespace observability
├── ingress.yaml           # Ingress Traefik HTTP: memory-saving-test1-argocd... → argocd-server:80
└── install.sh             # cài ArgoCD v3.6.7 + set resources + scale 0 + insecure + ingress + apply root.yaml
```

- `kyuc-root` (app-of-apps) quản lý 2 Application con; `prune: true`, `selfHeal: true`, `ApplyOutOfSyncOnly=true`.
- `kyuc` và `kyuc-observability` có `CreateNamespace=true`, `retry limit 5` (backoff 10s × 2, max 3m) để chịu Neon cold start / image pull chậm.
- `finalizers: resources-finalizer.argocd.argoproj.io`: xoá Application sẽ xoá tài nguyên con (cẩn thận khi xoá `kyuc` — PVC observability bị xoá theo).
- ArgoCD UI/API: public hostname `https://memory-saving-test1-argocd.vucongtuanduong.dpdns.org` (Cloudflare Tunnel → Traefik → `argocd-server:80`; `install.sh` đặt `ARGOCD_SERVER_INSECURE=true` nên phải bật Cloudflare Access). Port-forward dự phòng HTTP: `kubectl -n argocd port-forward svc/argocd-server 8080:80` → `http://localhost:8080`, user `admin`, mật khẩu lấy từ secret `argocd-initial-admin-secret`; đổi mật khẩu ngay sau khi cài.
- Repo private: cần thêm repo credentials cho ArgoCD (`Settings → Repositories` hoặc secret `argocd-repo-creds`); repo public không cần. Script `install.sh` không tự tạo credentials.
- ArgoCD không tự cài observability plugin/alert contact point; xem [observability.md](observability.md) để thêm contact point sau khi Grafana lên.

### PreSync migration hook

Mỗi service có `migration-job.yaml`:

```yaml
metadata:
  name: kyuc-migrate-<svc>
  annotations:
    argocd.argoproj.io/hook: PreSync
    argocd.argoproj.io/hook-delete-policy: BeforeHookCreation
```

- Job dùng đúng image `kyuc` của release, command `["/kyuc", "migrate", "--service", "<svc>"]`, env DSN từ Secret `<svc>-db`, `backoffLimit`, `ttlSecondsAfterFinished`, `resources 20m/32Mi → 200m/128Mi`, cùng securityContext nonroot/readOnlyRootFilesystem.
- **Thứ tự**: ArgoCD chạy 4 PreSync Job → tất cả thành công → mới apply Deployment/Service/Ingress. Nếu migration fail, ArgoCD dừng sync, Deployment cũ vẫn chạy (an toàn).
- **Cảnh báo runtime chưa kiểm chứng trên cluster**: `CreateNamespace=true` tạo namespace trong bước sync, còn PreSync hook chạy trước bước đó. Nếu namespace `kyuc` chưa tồn tại, hook Job có thể fail vì thiếu namespace. Vì vậy `scripts/create-secrets.sh` đã tạo sẵn namespace `kyuc` và `observability` trước khi bootstrap ArgoCD; nếu bạn bỏ qua bước secrets, hãy `kubectl create namespace kyuc observability` trước. (Có thể thêm `namespace.yaml` với `argocd.argoproj.io/sync-wave: "-1"` nếu muốn tự động hoàn toàn — chưa thêm để tránh trùng với `CreateNamespace=true`.)

### Rollback

**Rollback code (phổ biến nhất):**

```bash
git revert <sha-bump-hỏng>        # hoặc revert commit feature
git push origin main
# CI chạy lại, build image cho commit revert (tag sha mới), bump overlay, ArgoCD sync về image cũ
```

Vì image tag là bất biến và overlay pin theo commit, revert commit bump (hoặc revert feature) đưa cluster về đúng image trước đó mà không cần build lại. Có thể rollback tức thời trong ArgoCD UI (`History → Rollback`) hoặc `argocd app rollback kyuc <id>` — nhưng lần sync sau sẽ đưa về trạng thái Git, nên cách bền vững vẫn là `git revert`.

**Rollback schema:** migration đã áp không được sửa. Với thay đổi phá vỡ tương thích, dùng expand-contract (3 bước, xem [schema.md](schema.md#quy-tắc-tiến-hoá-schema-expand-contract)): code cũ vẫn chạy được trên schema mới trong lúc revert code. `migrate --down-to N` chỉ dùng cho môi trường dev hoặc sự cố khẩn cấp đã cân nhắc mất dữ liệu — production nên viết migration mới để sửa (forward-only), tránh down làm mất dữ liệu người dùng.

**Rollback cấu hình:** revert commit trong `deploy/k8s/` hoặc `deploy/argocd/`; ArgoCD selfHeal sẽ áp lại.

## 3. Thiết lập lần đầu

```bash
# 1. Tạo repo GitHub (public hoặc private), push main
git init -b main && git add . && git commit -m "chore: scaffold M1"
git remote add origin https://github.com/<owner>/<repo>.git && git push -u origin main

# 2. Đổi placeholder OWNER trong ArgoCD + overlay
./scripts/set-repo-url.sh https://github.com/<owner>/<repo>.git
git commit -am "chore(deploy): set repo URL" && git push

# 3. Chờ workflow CI xanh; lần đầu image job sẽ bump newTag và push commit [skip ci]
gh run watch

# 4. Nếu GHCR package private: tạo pull secret trên cluster
./scripts/create-secrets.sh .env   # hoặc .env.secrets; cần GHCR_USERNAME + GHCR_PULL_TOKEN (PAT read:packages)
#    hoặc đổi package sang public trong GitHub → Packages → kyuc → Package settings

# 5. Cài ArgoCD + bootstrap (cách nhanh: ./setup.sh làm gộp bước 4 + 5 + chờ Synced/Healthy)
./deploy/argocd/install.sh
kubectl -n argocd get applications -w
```

- **Một lệnh**: sau khi đã điền `.env` (hoặc `.env.secrets`) và sửa ConfigMap, `./setup.sh` tự cài k3s (nếu chưa có), tạo secrets, cài ArgoCD + Ingress + insecure HTTP và chờ app Synced/Healthy; `./setup.sh --without-observability` bỏ `kyuc-observability`. Xem [runbook](runbook.md#50-dựng-nhanh-bằng-setupsh-khuyến-nghị).
- **Frontend Vercel**: tạo project Vercel trỏ repo, Root Directory `frontend`; thêm origin Vercel vào CORS bucket Backblaze B2. Không cần thêm bước nào trong GitHub Actions; xem [frontend.md](frontend.md#5-deploy-lên-vercel).
- **1 repo duy nhất + các chỗ sửa tay**: xem [git-setup.md](git-setup.md) (push repo, `.gitignore`, GitHub Actions permissions, GHCR, Vercel, CORS, checklist kiểm tra).

Lưu ý:

- Mọi Deployment và migration Job đã khai báo `imagePullSecrets: [{name: kyuc-ghcr}]`. Secret này là **tuỳ chọn**: nếu GHCR package public, không cần tạo (kubelet chỉ cảnh báo `FailedToRetrieveImagePullSecret` rồi pull ẩn danh); nếu package private, `scripts/create-secrets.sh` với `GHCR_USERNAME` + `GHCR_PULL_TOKEN` (PAT `read:packages`) sẽ tạo secret trong namespace `kyuc`. Nếu quên và pod `ImagePullBackOff`, chạy lại script rồi `kubectl -n kyuc delete pod -l app.kubernetes.io/part-of=kyuc`.
- Đổi domain thật: sửa hostname trong 3 Ingress (`deploy/k8s/overlays/local/ingress.yaml`, `deploy/k8s/observability/grafana/ingress.yaml`, `deploy/argocd/ingress.yaml`), `KYUC_PUBLIC_BASE_URL` trong `configmap.yaml`, `GF_SERVER_ROOT_URL`/`GF_SERVER_DOMAIN` trong `grafana/deployment.yaml`, `destination` trong `frontend/vercel.json`, Vercel custom domain FE, CORS bucket, public hostname Cloudflare Zero Trust (trỏ Traefik `http://127.0.0.1:80` hoặc NodePort/port-forward 30566) và `.env`. TLS/DNS ở Cloudflare edge; `cloudflared` do bạn tự chạy — xem [cloudflare-tunnel.md](cloudflare-tunnel.md).
- `gh` CLI không cần cho luồng này; mọi thay đổi đi qua Git.
