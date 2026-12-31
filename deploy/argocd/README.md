# ArgoCD cho Ký Ức

Mô hình: **một monorepo, một image `kyuc`**, Git là nguồn chân lý duy nhất.

- `deploy/argocd/root.yaml` — app-of-apps `kyuc-root`, sync thư mục `deploy/argocd/apps/`.
- `deploy/argocd/apps/kyuc.yaml` — sync `deploy/k8s/overlays/local` vào namespace `kyuc`
  (gồm 4 Deployment, 4 Service, 4 PreSync migration Job và Ingress).
- `deploy/argocd/apps/observability.yaml` — sync `deploy/k8s/observability` vào namespace `observability`.
- `deploy/argocd/ingress.yaml` — Ingress Traefik HTTP cho `memory-saving-test1-argocd.vucongtuanduong.dpdns.org`
  → `argocd-server:80` (argocd-server chạy `ARGOCD_SERVER_INSECURE=true`; bảo vệ bằng Cloudflare Access).
- `deploy/argocd/install.sh` — cài ArgoCD pin `v3.6.7`, giới hạn RAM, tắt notifications/ApplicationSet,
  đặt `ARGOCD_SERVER_INSECURE=true`, apply `ingress.yaml` rồi apply `root.yaml`.
- `./setup.sh` (thư mục gốc repo) — dựng một lệnh: k3s (nếu chưa có) → `create-secrets.sh` →
  `install.sh` → chờ `kyuc`/`kyuc-observability` Synced + Healthy; `--without-observability` bỏ
  Application observability. Không quản lý cloudflared/token (người vận hành tự chạy trên host).

## Luồng CI/CD

```
push main → GitHub Actions (test + migration up/down + sqlc + frontend build + manifests + build image)
          → push ghcr.io/<owner>/kyuc:sha-<short>
          → commit "chore(deploy): pin kyuc image to sha-<short> [skip ci]" vào
            deploy/k8s/overlays/local/kustomization.yaml
          → ArgoCD thấy Git đổi → PreSync chạy 4 migration Job → sync Deployments
          → rollout image mới; rollback = git revert commit bump tag
```

Frontend React (`frontend/`) deploy độc lập trên Vercel (Root Directory `frontend`, rewrite `/api`
→ gateway); không đi qua image GHCR/ArgoCD, CI chỉ kiểm tra `pnpm install --frozen-lockfile && pnpm build`.

Không dùng ArgoCD Image Updater: thêm một controller (~80–120 MiB RAM) trong khi workflow
đã có sẵn `GITHUB_TOKEN` để bump tag; commit bump còn cho audit trail và rollback bằng
`git revert` đúng như yêu cầu.

## Kiểm tra nhanh

```bash
kubectl -n argocd get applications
kubectl -n argocd get application kyuc -o jsonpath='{.status.sync.status}{" "}{.status.health.status}{"\n"}'
kubectl -n kyuc get pods,jobs
kubectl -n kyuc logs job/kyuc-migrate-catalog
```

Chi tiết cài đặt, secret, TLS và domain thật: xem `docs/runbook.md`.
