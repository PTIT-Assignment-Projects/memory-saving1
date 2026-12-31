#!/usr/bin/env bash
# Cài ArgoCD bản pin, giảm tài nguyên cho máy 7.6 GB và bootstrap app-of-apps.
# Chạy: ./deploy/argocd/install.sh
set -euo pipefail

ARGOCD_VERSION="${ARGOCD_VERSION:-v3.6.7}"
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../.." && pwd)"

command -v kubectl >/dev/null || { echo "cần kubectl" >&2; exit 1; }

echo "==> Cài ArgoCD ${ARGOCD_VERSION} (non-HA, single node)"
kubectl create namespace argocd --dry-run=client -o yaml | kubectl apply -f -
kubectl apply -n argocd --server-side --force-conflicts \
  -f "https://raw.githubusercontent.com/argoproj/argo-cd/${ARGOCD_VERSION}/manifests/install.yaml"

echo "==> Giới hạn tài nguyên ArgoCD (ngân sách ~900 MiB; request tổng 448Mi, limit tổng 800Mi)"
# ArgoCD 2.x dùng StatefulSet, 3.x chuyển sang Deployment cho application-controller.
kubectl -n argocd set resources statefulset/argocd-application-controller \
  --requests=cpu=50m,memory=192Mi --limits=cpu=300m,memory=320Mi 2>/dev/null || true
kubectl -n argocd set resources deployment/argocd-application-controller \
  --requests=cpu=50m,memory=192Mi --limits=cpu=300m,memory=320Mi 2>/dev/null || true
kubectl -n argocd set resources deployment/argocd-repo-server \
  --requests=cpu=50m,memory=128Mi --limits=cpu=300m,memory=224Mi
kubectl -n argocd set resources deployment/argocd-server \
  --requests=cpu=20m,memory=64Mi --limits=cpu=200m,memory=128Mi
kubectl -n argocd set resources deployment/argocd-redis \
  --requests=cpu=20m,memory=32Mi --limits=cpu=100m,memory=64Mi
kubectl -n argocd set resources deployment/argocd-dex-server \
  --requests=cpu=10m,memory=32Mi --limits=cpu=100m,memory=64Mi

# Không dùng notifications (không có template/subscription) và ApplicationSet (apps là manifest tĩnh).
# Scale về 0 thay vì xoá để sống sót khi cài lại install.yaml.
kubectl -n argocd scale deployment/argocd-notifications-controller --replicas=0 2>/dev/null || true
kubectl -n argocd scale deployment/argocd-applicationset-controller --replicas=0 2>/dev/null || true

# TLS kết thúc ở Cloudflare edge; Traefik → argocd-server qua HTTP (port 80 → 8080).
# Insecure chỉ nên dùng khi Ingress được bảo vệ bằng Cloudflare Access (xem docs/cloudflare-tunnel.md).
kubectl -n argocd set env deployment/argocd-server ARGOCD_SERVER_INSECURE=true

echo "==> Chờ argocd-server rollout"
kubectl -n argocd rollout status deployment/argocd-server --timeout=300s || true

echo "==> Tạo Ingress cho ArgoCD (memory-saving-test1-argocd.vucongtuanduong.dpdns.org)"
kubectl apply -f "${SCRIPT_DIR}/ingress.yaml"

echo "==> Bootstrap app-of-apps (kyuc-root)"
kubectl apply -f "${REPO_ROOT}/deploy/argocd/root.yaml"

echo
echo "ArgoCD đã cài. Lấy mật khẩu admin:"
echo "  kubectl -n argocd get secret argocd-initial-admin-secret -o jsonpath='{.data.password}' | base64 -d; echo"
echo "Mở UI:"
echo "  - Qua Cloudflare Tunnel (khuyến nghị, bật Cloudflare Access trước):"
echo "      https://memory-saving-test1-argocd.vucongtuanduong.dpdns.org  (user: admin)"
echo "  - Port-forward HTTP (argocd-server đang chạy insecure):"
echo "      kubectl -n argocd port-forward svc/argocd-server 8080:80"
echo "      http://localhost:8080  (user: admin)"
echo
echo "Kiểm tra apps: kubectl -n argocd get applications"
echo "Lưu ý: sửa OWNER trong deploy/argocd/*.yaml bằng ./scripts/set-repo-url.sh trước khi push lên GitHub."
