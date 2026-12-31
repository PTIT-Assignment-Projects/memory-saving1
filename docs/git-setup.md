# Push repo lên GitHub & các chỗ cần điền tay

Tài liệu này chốt: **dùng bao nhiêu repo, repo nào, đã ignore gì, và những gì bạn phải tự điền/sửa tay**. Các URL/username GitHub trong repo chỉ là placeholder (`OWNER`, `<owner>`, `<repo>`); không có username thật nào được hardcode.

## 1. Kết luận: dùng **1 repo duy nhất**

- **1 repo GitHub** (monorepo), khuyến nghị tên `kyuc` (hoặc tên bất kỳ, ví dụ `memory-saving`), nhánh `main`, public hoặc private đều được.
- Repo chứa **tất cả**: backend Go, frontend React (`frontend/`), K8s manifests (`deploy/k8s/`), ArgoCD app-of-apps (`deploy/argocd/`), CI (`.github/workflows/ci.yml`), scripts (`setup.sh`, `scripts/`), docs.
- **Không cần repo riêng cho frontend**: Vercel import cùng repo và dùng **Root Directory = `frontend`**; `frontend/vercel.json` chỉ rewrite `/api` sang API gateway (`memory-saving-test1-api...`), không phụ thuộc tên repo GitHub.
- **Không cần repo config riêng cho ArgoCD**: app-of-apps trỏ vào `deploy/argocd/apps` và `deploy/k8s/overlays/local` **trong cùng repo**; CI bump `newTag` trong cùng repo nên không cần token ghi chéo repo.
- Image GHCR vẫn tên **`ghcr.io/<owner>/kyuc`** kể cả khi repo GitHub tên khác `kyuc` (workflow dùng `github.repository_owner`, package name `kyuc` cố định; `set-repo-url.sh` và CI thống nhất tên này).

### Nếu sau này muốn tách repo?

Chỉ có một cách tách hợp lý: **repo app** (code Go + frontend) và **repo config** (deploy/ArgoCD). Nhưng khi đó:
- CI repo app phải có token/PAT ghi vào repo config để bump tag;
- ArgoCD phải có credentials đọc repo config (nếu private);
- `scripts/check-migrations.sh` / migration-guard vẫn ở repo app nhưng ArgoCD sync từ repo config → dễ lệch commit giữa code và manifest;
- Vercel vẫn cần thêm project trỏ repo app.

Với 1 người duy trì, **1 repo là đơn giản và an toàn nhất**; chưa cần tách. Frontend không bao giờ cần tách repo chỉ vì deploy Vercel.

## 2. Những gì được push và những gì đã gitignore

### Đã ignore (không lên Git)

| Đường dẫn / pattern | Nơi khai báo | Lý do |
| --- | --- | --- |
| `.env`, `.env.local`, `.env.secrets`, `.env.*.local` | `.gitignore` gốc | `.env` là file cấu hình thật đã tạo sẵn (placeholder `REPLACE_ME_...`) để bạn điền; `.env.local`/`.env.secrets` là biến thể local/legacy; tất cả đều không commit |
| `*.pem`, `*.key`, `*.crt` (trừ `.github/**/*.pem`) | `.gitignore` gốc | Không commit khóa/chứng chỉ |
| `/bin/`, `/dist/`, `/kyuc`, `*.test`, `*.out`, `coverage.html` | `.gitignore` gốc | Binary/build/test output |
| `node_modules/`, `.vercel/`, `*.tsbuildinfo` | `.gitignore` gốc + `frontend/.gitignore` | Dependency/build frontend, cache Vercel/TS |
| `frontend/dist` | `frontend/.gitignore` | Bundle build ra (Vercel tự build) |
| `frontend/.env`, `frontend/.env.local`, `frontend/.env.*.local` | `frontend/.gitignore` | Env local FE (nếu có) |
| `.sqlc/`, `.cache/` | `.gitignore` gốc | Cache tool local |
| `.DS_Store`, `.idea/`, `.vscode/` | `.gitignore` gốc | Editor/OS |

### Được push (cố ý)

- Toàn bộ source Go (`cmd/`, `internal/`), `go.mod`, `go.sum`, `sqlc.yaml`, `Dockerfile`, `Makefile`.
- Toàn bộ `frontend/` **trừ** `node_modules/`, `dist/`, env local: gồm `package.json`, `pnpm-lock.yaml`, `src/`, `public/`, `index.html`, `vite.config.ts`, `vercel.json`, `tsconfig*.json`, `frontend/.env.example`.
- `deploy/k8s/` (base, overlay, observability), `deploy/argocd/`, `.github/workflows/ci.yml`, `scripts/`, `setup.sh`, `docs/`, `README.md`.
- `.env.example` và `frontend/.env.example` (chỉ placeholder, không có secret thật). **Không** push `.env` (file thật đã có trong workspace, đã bị ignore).

### Kiểm tra trước khi commit đầu tiên

```bash
cd /home/duongvct/Documents/workspace/memory-saving
git init -b main

# Xem danh sách file sẽ được thêm — không được thấy .env/.env.secrets/.env.local/node_modules/dist/bin
git status --short

# Kiểm tra các file nhạy cảm phải bị ignore (in ra quy tắc khớp)
git check-ignore -v .env .env.local .env.secrets frontend/node_modules frontend/dist bin/kyuc 2>/dev/null || true

# Nếu đã lỡ tạo file local, xác nhận chúng không nằm trong danh sách tracked
git ls-files | grep -E '(^|/)(\\.env(\\.|$)|node_modules/|dist/|bin/)' | grep -vE '(^|/)\\.env\\.example$' \
  || echo "OK: không có file nhạy cảm/build nào được track (chỉ có .env.example)"
```

Lưu ý: hiện tại trong workspace có `.env` (file thật để bạn điền, **đã bị ignore**) cùng `.env.example` và `frontend/.env.example` (được track); chưa có `.env.local`, `.env.secrets`, `.vercel` hay khóa nào. `bin/`, `frontend/node_modules/`, `frontend/dist/` đang tồn tại trên máy nhưng đã bị ignore.

Đã kiểm chứng bằng dry-run trên bản copy (`git init -b main` + `git add -A`): `.env` và các file nhạy cảm/build đều bị ignore; danh sách tracked chỉ có `.env.example` và `frontend/.env.example` (không có secret/binary/build output). Số file tracked cập nhật sau khi thêm `.env`/ingress mới được ghi trong [m1-verification.md](m1-verification.md).

## 3. Commit & push lần đầu (mẫu)

```bash
git init -b main
git add .
git commit -m "chore: scaffold M1 (Go + React/AntD + k3s/ArgoCD + observability)"

# Tạo repo trên GitHub trước, rồi thay <owner>/<repo> bằng giá trị của bạn:
git remote add origin https://github.com/<owner>/<repo>.git

# Chỉ sửa 4 file deploy (3 ArgoCD + overlay image name), không sửa tay từng file:
./scripts/set-repo-url.sh https://github.com/<owner>/<repo>.git
git add deploy/argocd deploy/k8s/overlays/local/kustomization.yaml
git commit -m "chore(deploy): set GitHub repo URL"

git push -u origin main
```

Sau khi push, GitHub Actions chạy `test → migrations → migration-guard (PR) → sqlc → frontend → manifests → image`; job `image` push `ghcr.io/<owner>/kyuc:sha-<7>` và commit bump `newTag` vào `deploy/k8s/overlays/local/kustomization.yaml` (commit này do bot đẩy, `[skip ci]`). Chờ CI xanh trước khi chạy `./setup.sh`.

## 4. Những chỗ phải điền/sửa tay

Chỉ những chỗ dưới đây; mọi chỗ khác đã tự động hoặc là placeholder an toàn.

### 4.1 GitHub repo URL / owner (bắt buộc, 1 lệnh)

```bash
./scripts/set-repo-url.sh https://github.com/<owner>/<repo>.git
# hoặc: ./scripts/set-repo-url.sh git@github.com:<owner>/<repo>.git
```

Script tự sửa:
- `deploy/argocd/root.yaml`
- `deploy/argocd/apps/kyuc.yaml`
- `deploy/argocd/apps/observability.yaml` (`repoURL`)
- `deploy/k8s/overlays/local/kustomization.yaml` (`newName: ghcr.io/<owner>/kyuc`)

Sau đó commit + push (như mục 3). Không cần sửa tay `OWNER` ở đâu khác; CI dùng `github.repository_owner` động.

### 4.2 GitHub repo settings (bắt buộc)

- **Settings → Actions → General → Workflow permissions**: chọn **Read and write permissions** (workflow cần `contents: write` để commit bump `newTag` và `packages: write` để push GHCR). Nếu để read-only, job `image` sẽ fail ở bước push commit.
- **Branch protection** (nếu bật): cho phép `github-actions[bot]` bypass required pull requests, hoặc để `main` cho phép push trực tiếp — nếu không, commit bump của CI bị từ chối. Chi tiết: [cicd.md](cicd.md#giới-hạn-đã-biết).
- **GHCR package** (`ghcr.io/<owner>/kyuc`): nếu để **public**, cluster pull không cần secret. Nếu **private**, tạo PAT `read:packages`, điền `GHCR_USERNAME` + `GHCR_PULL_TOKEN` vào `.env` (hoặc `.env.secrets`) để `scripts/create-secrets.sh` tạo secret `kyuc-ghcr` trong namespace `kyuc`.

### 4.3 `.env` (bắt buộc, local — không commit)

Workspace đã có sẵn `.env` (đã gitignore) với placeholder `REPLACE_ME_...` và hostname chuẩn; chỉ cần mở và điền:

```bash
chmod 600 .env
$EDITOR .env
```

Điền:
- 4 DSN Neon (role `gateway`, `catalog`, `media`, `search_backup`; có `sslmode=require`).
- `KYUC_INTERNAL_TOKEN` (ví dụ `openssl rand -hex 32`).
- `KYUC_B2_ACCESS_KEY_ID`, `KYUC_B2_SECRET_ACCESS_KEY` (chỉ dùng Backblaze B2; `KYUC_STORAGE_PROVIDERS=b2`).
- Tuỳ chọn: `GRAFANA_ADMIN_PASSWORD` (bỏ trống script tự sinh), `GHCR_USERNAME`, `GHCR_PULL_TOKEN`.
- Phần hostname (`KYUC_HOST_API`, `KYUC_HOST_FE`, `KYUC_HOST_GRAFANA`, `KYUC_HOST_ARGOCD`, `KYUC_PUBLIC_BASE_URL`, `KYUC_FRONTEND_URL`) đã đặt đúng quy ước service-prefixed; chỉ sửa nếu đổi domain.

`.env` đã bị ignore; `setup.sh` / `create-secrets.sh` đọc file này để tạo K8s Secret (`create-secrets.sh` từ chối nếu DSN/token/khóa còn placeholder `REPLACE_ME`/`change-me`). Vẫn hỗ trợ `.env.secrets` cũ: `setup.sh` ưu tiên `.env.secrets` nếu có, không thì dùng `.env`. Local dev dùng `.env.local` từ `.env.example` (không bắt buộc).

### 4.4 `deploy/k8s/base/configmap.yaml` (bắt buộc sửa theo tài khoản của bạn)

- `KYUC_B2_ENDPOINT`, `KYUC_B2_REGION`, `KYUC_B2_BUCKET`, `KYUC_B2_QUOTA_BYTES`.
- `KYUC_B2_QUOTA_BYTES` (mặc định 10 GiB); không còn `KYUC_R2_*`.
- `KYUC_STORAGE_PROVIDERS`: `b2` (chỉ Backblaze B2).
- `KYUC_FRONTEND_ORIGINS`: để `""` khi dùng Vercel rewrite `/api` same-origin (mặc định); chỉ điền danh sách origin (ví dụ `https://memory-saving-test1-fe.vucongtuanduong.dpdns.org,http://localhost:5173`) nếu dùng direct API mode — xem [frontend.md](frontend.md#7-chế-độ-direct-api-không-qua-vercel-rewrite).
- Giữ nguyên `KYUC_PUBLIC_BASE_URL=https://memory-saving-test1-api.vucongtuanduong.dpdns.org`, `KYUC_FRONTEND_URL=https://memory-saving-test1-fe.vucongtuanduong.dpdns.org` và `KYUC_COOKIE_SECURE: "true"` nếu dùng đúng domain đã chọn.
- Ingress Grafana (`deploy/k8s/observability/grafana/ingress.yaml` + `GF_SERVER_ROOT_URL`/`GF_SERVER_DOMAIN` trong `grafana/deployment.yaml`) và ArgoCD (`deploy/argocd/ingress.yaml`, `install.sh` tự set `ARGOCD_SERVER_INSECURE=true` + apply) đã đặt hostname service-prefixed; không cần sửa nếu giữ domain.

### 4.5 Domain / public hostname (chỉ sửa nếu đổi domain)

Repo đang đặt sẵn quy ước `memory-saving-test1-<service>.vucongtuanduong.dpdns.org`:
- API gateway: `memory-saving-test1-api.vucongtuanduong.dpdns.org`
- Frontend: `memory-saving-test1-fe.vucongtuanduong.dpdns.org`
- Grafana: `memory-saving-test1-grafana.vucongtuanduong.dpdns.org`
- ArgoCD: `memory-saving-test1-argocd.vucongtuanduong.dpdns.org`

Nếu giữ domain này, **không cần sửa gì**. Nếu đổi sang domain khác, sửa đồng bộ:

1. `host` trong 3 Ingress: `deploy/k8s/overlays/local/ingress.yaml` (API), `deploy/k8s/observability/grafana/ingress.yaml`, `deploy/argocd/ingress.yaml`.
2. `deploy/k8s/base/configmap.yaml` — `KYUC_PUBLIC_BASE_URL` (API host), `KYUC_FRONTEND_URL` (FE host, redirect `GET /`), giữ `https://` + `KYUC_COOKIE_SECURE=true`.
3. `deploy/k8s/observability/grafana/deployment.yaml` — `GF_SERVER_ROOT_URL`/`GF_SERVER_DOMAIN`.
4. `frontend/vercel.json` — `destination` của rewrite `/api/:path*` (hiện `https://memory-saving-test1-api.vucongtuanduong.dpdns.org/api/:path*`) + Vercel custom domain FE + Cloudflare DNS CNAME.
5. CORS bucket Backblaze B2 — origin FE, `http://localhost:5173` (và preview domain nếu cần).
6. Cloudflare Zero Trust — public hostname API/Grafana/ArgoCD trỏ về `http://127.0.0.1:80` (hoặc NodePort/port-forward `30566`).
7. `.env` / `.env.example` — các biến `KYUC_HOST_*`, `KYUC_PUBLIC_BASE_URL`, `KYUC_FRONTEND_URL`.

### 4.6 Cloudflare Tunnel (bạn tự làm, không có file trong repo)

- Bạn tự chạy `cloudflared tunnel run --token <TOKEN>` trên host với token của bạn; **token không nằm trong repo/cluster**.
- Public hostname trên Cloudflare Zero Trust (Service **HTTP** → `http://127.0.0.1:80`, hoặc `http://127.0.0.1:30566` nếu VM chặn cổng 80/port-forward):
  - `memory-saving-test1-api.vucongtuanduong.dpdns.org` → Traefik → `kyuc-api:8080`
  - `memory-saving-test1-grafana.vucongtuanduong.dpdns.org` → Traefik → `grafana:3000` (**bắt buộc Cloudflare Access**)
  - `memory-saving-test1-argocd.vucongtuanduong.dpdns.org` → Traefik → `argocd-server:80` (**bắt buộc Cloudflare Access**)
- `memory-saving-test1-fe.vucongtuanduong.dpdns.org` **không** trỏ vào Traefik: dùng Vercel custom domain + Cloudflare DNS CNAME → `cname.vercel-dns.com`.
- Giữ **Origin Host Header mặc định** (= public hostname) để Traefik khớp `host`.
- Nếu bật **Cloudflare Access** cho host API: tạo policy **bypass `/api/*`** để Vercel rewrite đi qua, hoặc dùng direct API mode; nếu không API sẽ bị 302 về trang Access. ArgoCD chạy insecure HTTP sau Traefik nên chỉ an toàn khi có Access + không mở inbound port 80.

### 4.7 Vercel (frontend, bắt buộc)

- Vercel → **Add New → Project** → Import đúng repo GitHub ở trên.
- **Root Directory**: `frontend`; Framework: Vite; Node 24; build `pnpm build`, output `dist` (theo `frontend/vercel.json`).
- **Custom domain**: Vercel → Settings → Domains → thêm `memory-saving-test1-fe.vucongtuanduong.dpdns.org`; Cloudflare DNS CNAME `memory-saving-test1-fe` → `cname.vercel-dns.com` (DNS-only/theo Vercel).
- Env: **không cần** ở chế độ mặc định (rewrite `/api` same-origin → API host `https://memory-saving-test1-api.vucongtuanduong.dpdns.org`). Chỉ đặt `VITE_API_BASE_URL=https://memory-saving-test1-api.vucongtuanduong.dpdns.org` nếu dùng direct API mode (kèm `KYUC_FRONTEND_ORIGINS` ở ConfigMap, ví dụ `https://memory-saving-test1-fe.vucongtuanduong.dpdns.org,http://localhost:5173`).
- **CORS bucket Backblaze B2**: thêm `https://memory-saving-test1-fe.vucongtuanduong.dpdns.org`, `http://localhost:5173`; thêm từng preview domain `https://<project>-<hash>.vercel.app` nếu upload trên preview. Chi tiết JSON: [runbook mục 3](runbook.md#3-bucket-backblaze-b2--cors).

### 4.8 Repo private & ArgoCD (chỉ khi repo GitHub private)

- ArgoCD cần repo credentials: UI **Settings → Repositories** hoặc tạo secret `argocd-repo-creds` trong namespace `argocd` (không nằm trong repo).
- GHCR package private: xem mục 4.2 (`.env`/`.env.secrets` + `create-secrets.sh`).

### 4.9 Local dev (không bắt buộc, không commit)

- `cp .env.example .env.local`, sửa DSN/RustFS; file đã ignore.
- `frontend/.env.local` nếu muốn đổi `VITE_API_PROXY_TARGET`; đã ignore.
- User local tạo bằng `./bin/kyuc createuser --email ban@example.com --name "Bạn"` (không lưu mật khẩu trong repo).

## 5. Những gì đã tự động (không cần sửa tay)

- `.github/workflows/ci.yml`: owner lấy từ `github.repository_owner`, image `ghcr.io/<owner>/kyuc`, tự bump `newName` + `newTag` trong overlay; frontend build bằng pnpm; không có username hardcode.
- `scripts/set-repo-url.sh`: đổi repoURL 3 file ArgoCD + `newName` GHCR trong 1 lệnh; chấp nhận HTTPS (có/không `.git`) và SSH `git@github.com:...`, validate URL sai và từ chối.
- `deploy/argocd/apps/*.yaml`, `root.yaml`: `repoURL` placeholder `https://github.com/OWNER/kyuc.git`; `targetRevision: main`; app-of-apps tự quản lý 2 app con.
- `deploy/k8s/overlays/local/kustomization.yaml`: `newName: ghcr.io/OWNER/kyuc`, `newTag: sha-0000000` (CI thay sau lần build đầu; `setup.sh` chỉ cảnh báo nếu còn placeholder).
- `setup.sh`: tự tạo secrets từ `.env.secrets` nếu có, không thì `.env`; cài ArgoCD + Ingress + insecure HTTP cho ArgoCD, chờ Synced/Healthy, có `--without-observability`; không quản lý cloudflared/token.
- `deploy/argocd/install.sh`: tự set `ARGOCD_SERVER_INSECURE=true` và apply `deploy/argocd/ingress.yaml`.
- `deploy/k8s/observability/grafana/`: có `ingress.yaml` + `GF_SERVER_ROOT_URL`/`GF_SERVER_DOMAIN` theo hostname Grafana.
- `frontend/vercel.json`: rewrite `/api` sang API host `memory-saving-test1-api...`, SPA fallback, headers; không chứa URL GitHub.
- `scripts/create-secrets.sh`: tạo namespace + Secret từ `.env`/`.env.secrets`, từ chối placeholder `REPLACE_ME`/`change-me`; không hardcode username.
- `.env`: đã tạo sẵn (gitignored) với placeholder + hostname chuẩn; không được commit.

## 6. Checklist sau khi bạn nhập tay xong (để tôi/ bạn kiểm tra)

```bash
# 1. Rà các URL GitHub/GHCR đang hardcode trong deploy/scripts/frontend/README
#    (chỉ nên còn placeholder OWNER/<owner>; docs có link tới github.com/FiloSottile/mkcert là hợp lệ)
rg -n 'github\\.com|ghcr\\.io' deploy/ scripts/ setup.sh .github/ frontend/ README.md \
  --glob '!frontend/node_modules/**' --glob '!frontend/dist/**'

# 2. Sau khi chạy set-repo-url.sh, deploy không còn OWNER placeholder và repoURL đúng repo của bạn
rg -n 'OWNER' deploy/argocd deploy/k8s/overlays/local/kustomization.yaml \
  || echo "OK: đã thay repo URL + image owner"
rg -n 'repoURL:|newName:' deploy/argocd deploy/k8s/overlays/local/kustomization.yaml

# 3. Kiểm tra file nhạy cảm không bị track (.env là file thật đã điền, phải bị ignore)
git check-ignore -v .env .env.local .env.secrets frontend/node_modules frontend/dist bin/kyuc 2>/dev/null || true
git status --short

# 4. Render lại manifests sau khi đổi repo URL
kubectl kustomize deploy/k8s/overlays/local >/dev/null && kubectl kustomize deploy/k8s/observability >/dev/null && echo "kustomize OK"

# 5. Trước khi setup cluster: CI xanh + đã có commit bump tag
gh run list --limit 5
git log --oneline -3
```

Nếu bạn gửi tôi URL repo GitHub thật (hoặc chạy `./scripts/set-repo-url.sh` rồi báo), tôi có thể kiểm tra lại các placeholder còn sót, render manifest, và rà `.gitignore` trước khi push.
