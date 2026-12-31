#!/usr/bin/env bash
# setup.sh — dựng toàn bộ Ký Ức trên một máy k3s single node:
#   k3s (nếu chưa có) → namespaces + K8s Secrets → ArgoCD (pin v3.6.7, giới hạn RAM, Ingress)
#   → app-of-apps (kyuc + kyuc-observability) → chờ Synced/Healthy → in thông tin truy cập.
#
# Không quản lý cloudflared: bạn tự chạy cloudflared tunnel run với token của bạn.
# Public hostname (trỏ HTTP → Traefik http://127.0.0.1:80 hoặc NodePort/port-forward 30566):
#   API     memory-saving-test1-api.vucongtuanduong.dpdns.org
#   Grafana memory-saving-test1-grafana.vucongtuanduong.dpdns.org
#   ArgoCD  memory-saving-test1-argocd.vucongtuanduong.dpdns.org
#   FE      memory-saving-test1-fe.vucongtuanduong.dpdns.org  (Vercel custom domain, không qua Traefik)
#
# Dùng: ./setup.sh [--without-observability]
#   --without-observability   bỏ Application kyuc-observability (máy yếu)
# Yêu cầu: đã điền `.env` (hoặc `.env.secrets`): Neon DSN 4 role, KYUC_INTERNAL_TOKEN, khóa Backblaze B2,
#          đã sửa deploy/k8s/base/configmap.yaml (bucket/endpoint/quota) và đã push repo
#          lên GitHub để CI build image + bump newTag.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
cd "$SCRIPT_DIR"

GREEN='\033[0;32m'
YELLOW='\033[1;33m'
RED='\033[0;31m'
BLUE='\033[0;34m'
NC='\033[0m'

WITHOUT_OBSERVABILITY=0
for arg in "$@"; do
  case "$arg" in
    --without-observability|--no-observability) WITHOUT_OBSERVABILITY=1 ;;
    -h|--help)
      sed -n '2,17p' "$0" | sed 's/^# \{0,1\}//'
      exit 0
      ;;
    *) echo "Tham số không hợp lệ: $arg (xem --help)" >&2; exit 2 ;;
  esac
done

print_step() { echo -e "\n${GREEN}=== $1 ===${NC}"; }
print_success() { echo -e "${GREEN}✓ $1${NC}"; }
print_warn() { echo -e "${YELLOW}⚠ $1${NC}"; }
print_error() { echo -e "${RED}✗ $1${NC}" >&2; }
die() { print_error "$1"; exit 1; }

WARNINGS=0
warn() { print_warn "$1"; WARNINGS=$((WARNINGS + 1)); }

echo -e "${BLUE}============================================================${NC}"
echo -e "${BLUE}  Ký Ức — Setup k3s + ArgoCD + Observability${NC}"
echo -e "${BLUE}  API:     https://memory-saving-test1-api.vucongtuanduong.dpdns.org${NC}"
echo -e "${BLUE}  FE:      https://memory-saving-test1-fe.vucongtuanduong.dpdns.org (Vercel)${NC}"
echo -e "${BLUE}  Grafana: https://memory-saving-test1-grafana.vucongtuanduong.dpdns.org${NC}"
echo -e "${BLUE}  ArgoCD:  https://memory-saving-test1-argocd.vucongtuanduong.dpdns.org${NC}"
echo -e "${BLUE}  Cloudflared: bạn tự chạy trên host (repo không quản lý tunnel)${NC}"
echo -e "${BLUE}============================================================${NC}"

export PATH="/usr/local/bin:$PATH"
export KUBECONFIG="${KUBECONFIG:-$HOME/.kube/config}"

print_step "1. Kiểm tra công cụ và cấu hình"
for cmd in kubectl curl; do
  command -v "$cmd" >/dev/null 2>&1 || die "Thiếu $cmd. Cài kubectl/curl trước khi chạy setup."
done
ENV_FILE=""
if [ -f "$SCRIPT_DIR/.env.secrets" ]; then
  ENV_FILE="$SCRIPT_DIR/.env.secrets"
elif [ -f "$SCRIPT_DIR/.env" ]; then
  ENV_FILE="$SCRIPT_DIR/.env"
fi
[ -n "$ENV_FILE" ] || die "Thiếu .env (hoặc .env.secrets). Điền .env đã có sẵn (Neon DSN, KYUC_INTERNAL_TOKEN, khóa Backblaze B2) hoặc: cp .env.example .env.secrets && chmod 600 .env.secrets."
print_success "Đã có $(basename "$ENV_FILE")"

if grep -q 'newTag: sha-0000000' deploy/k8s/overlays/local/kustomization.yaml; then
  warn "Overlay còn newTag: sha-0000000 — chưa có image từ CI. Hãy push repo lên GitHub để CI build/push image + bump tag (nếu chưa push, ArgoCD sẽ ImagePullBackOff)."
fi

print_step "2. k3s"
if kubectl get nodes >/dev/null 2>&1; then
  print_success "k3s đang chạy: $(kubectl get nodes --no-headers | awk '{print $1}' | tr '\n' ' ')"
else
  if [ -f /etc/rancher/k3s/k3s.yaml ]; then
    echo "  k3s đã cài nhưng chưa kết nối được — thử khởi động service..."
    sudo systemctl start k3s 2>/dev/null || true
    sleep 5
  else
    echo "  Chưa có k3s — cài bản single node (tắt cloud-controller, helm-controller, network-policy)..."
    K3S_FLAGS="server --disable-cloud-controller --disable-helm-controller --disable-network-policy --write-kubeconfig-mode 644"
    if [ "$(id -u)" -eq 0 ]; then
      curl -sfL https://get.k3s.io | INSTALL_K3S_EXEC="$K3S_FLAGS" sh - \
        || die "Cài k3s thất bại. Xem log ở trên hoặc cài tay theo docs/runbook.md mục 4."
    else
      curl -sfL https://get.k3s.io | sudo INSTALL_K3S_EXEC="$K3S_FLAGS" sh - \
        || die "Cài k3s thất bại (cần sudo). Xem log ở trên hoặc cài tay theo docs/runbook.md mục 4."
    fi
  fi
  if ! kubectl get nodes >/dev/null 2>&1 && [ -r /etc/rancher/k3s/k3s.yaml ]; then
    export KUBECONFIG=/etc/rancher/k3s/k3s.yaml
  fi
  if [ -r /etc/rancher/k3s/k3s.yaml ] && [ ! -f "$HOME/.kube/config" ]; then
    mkdir -p "$HOME/.kube"
    sudo cp /etc/rancher/k3s/k3s.yaml "$HOME/.kube/config"
    sudo chown "$(id -u):$(id -g)" "$HOME/.kube/config"
    chmod 600 "$HOME/.kube/config"
    export KUBECONFIG="$HOME/.kube/config"
  fi
  kubectl wait --for=condition=Ready node --all --timeout=180s \
    || die "Node k3s chưa Ready sau 180s. Kiểm tra: sudo systemctl status k3s; sudo journalctl -u k3s -n 100"
  print_success "k3s sẵn sàng: $(kubectl get nodes --no-headers | awk '{print $1}' | tr '\n' ' ')"
fi

print_step "3. Namespaces + K8s Secrets (từ $(basename "$ENV_FILE"))"
bash "$SCRIPT_DIR/scripts/create-secrets.sh" "$ENV_FILE"
print_success "Secrets và namespace kyuc/observability đã tạo"

print_step "4. Cài ArgoCD + bootstrap app-of-apps"
bash "$SCRIPT_DIR/deploy/argocd/install.sh"
kubectl -n argocd rollout status deployment/argocd-server --timeout=300s >/dev/null 2>&1 \
  || warn "argocd-server chưa rollout xong sau 300s — kiểm tra: kubectl -n argocd get pods"
print_success "ArgoCD đã cài"

if [ "$WITHOUT_OBSERVABILITY" = "1" ]; then
  print_step "5. Bỏ observability (--without-observability)"
  for _ in $(seq 1 12); do
    kubectl -n argocd get application kyuc-root >/dev/null 2>&1 && break
    sleep 5
  done
  kubectl -n argocd patch application kyuc-root --type merge \
    -p '{"spec":{"source":{"directory":{"exclude":"observability.yaml"}}}}' >/dev/null 2>&1 || true
  kubectl -n argocd delete application kyuc-observability --ignore-not-found --wait=false >/dev/null 2>&1 || true
  print_success "Đã bỏ qua kyuc-observability"
fi

print_step "6. Chờ ArgoCD sync (lần đầu có thể mất vài phút: pull image + migrate Neon)"
wait_app() {
  local name="$1" timeout="${2:-480}" elapsed=0 status=""
  while [ "$elapsed" -lt "$timeout" ]; do
    status="$(kubectl -n argocd get application "$name" -o jsonpath='{.status.sync.status}/{.status.health.status}' 2>/dev/null || true)"
    if [ "$status" = "Synced/Healthy" ]; then
      print_success "$name: Synced/Healthy"
      return 0
    fi
    if [ $((elapsed % 30)) -eq 0 ]; then
      echo "  $name: ${status:-chưa có Application} (đã chờ ${elapsed}s)"
    fi
    sleep 5
    elapsed=$((elapsed + 5))
  done
  print_warn "$name chưa Healthy sau ${timeout}s (trạng thái: ${status:-không có Application})"
  return 1
}

wait_app kyuc 480 || WARNINGS=$((WARNINGS + 1))
if [ "$WITHOUT_OBSERVABILITY" != "1" ]; then
  wait_app kyuc-observability 480 || WARNINGS=$((WARNINGS + 1))
fi

if [ "$WARNINGS" -gt 0 ]; then
  echo ""
  echo -e "${YELLOW}Chẩn đoán nhanh:${NC}"
  kubectl -n argocd get applications 2>/dev/null || true
  echo "--- pods kyuc ---"
  kubectl -n kyuc get pods,jobs 2>/dev/null || true
  if [ "$WITHOUT_OBSERVABILITY" != "1" ]; then
    echo "--- pods observability ---"
    kubectl -n observability get pods,pvc 2>/dev/null || true
  fi
  echo "  Gợi ý: kubectl -n argocd describe application kyuc; kubectl -n kyuc describe pod -l app.kubernetes.io/component=api"
  echo "  Nếu ImagePullBackOff: kiểm tra CI đã push image + bump newTag; GHCR private cần secret kyuc-ghcr."
  echo "  Nếu migrate Job fail: kiểm tra Neon role/schema + DSN trong .env (hoặc .env.secrets) rồi chạy lại scripts/create-secrets.sh."
fi

echo ""
echo -e "${BLUE}============================================================${NC}"
if [ "$WARNINGS" -eq 0 ]; then
  echo -e "${BLUE}  SETUP HOÀN TẤT${NC}"
else
  echo -e "${BLUE}  SETUP XONG (có ${WARNINGS} cảnh báo)${NC}"
fi
echo -e "${BLUE}============================================================${NC}"
echo ""
echo -e "${YELLOW}🌐 Cloudflare Tunnel — bạn tự chạy cloudflared trên host với token của bạn:${NC}"
echo "  Trong Cloudflare Zero Trust → Networks → Tunnels, thêm các Public Hostname (Service: HTTP):"
echo "    memory-saving-test1-api.vucongtuanduong.dpdns.org      → http://127.0.0.1:80  (API gateway; GET / redirect sang FE)"
echo "    memory-saving-test1-grafana.vucongtuanduong.dpdns.org  → http://127.0.0.1:80  (BẬT Cloudflare Access!)"
echo "    memory-saving-test1-argocd.vucongtuanduong.dpdns.org   → http://127.0.0.1:80  (BẬT Cloudflare Access!)"
echo "  FE: memory-saving-test1-fe.vucongtuanduong.dpdns.org → Vercel custom domain (CNAME cname.vercel-dns.com, không qua Traefik)"
echo "  Nếu VM chặn cổng 80: dùng NodePort hoặc kubectl -n kube-system port-forward svc/traefik 30566:80 --address 127.0.0.1"
echo "  Kiểm tra:    curl -sS -H 'Host: memory-saving-test1-api.vucongtuanduong.dpdns.org' http://127.0.0.1:80/healthz"
echo "               curl -sS https://memory-saving-test1-api.vucongtuanduong.dpdns.org/healthz"
TRAEFIK_PORT="$(kubectl -n kube-system get svc traefik -o jsonpath='{.spec.ports[?(@.name=="web")].nodePort}' 2>/dev/null || true)"
if [ -n "$TRAEFIK_PORT" ]; then
  echo "  Traefik web NodePort hiện tại: $TRAEFIK_PORT"
fi
echo ""
echo -e "${YELLOW}🖥️  ArgoCD / Grafana:${NC}"
echo "  ArgoCD:  https://memory-saving-test1-argocd.vucongtuanduong.dpdns.org (user: admin; bật Cloudflare Access trước)"
echo "           kubectl -n argocd get secret argocd-initial-admin-secret -o jsonpath='{.data.password}' | base64 -d; echo"
echo "           Port-forward dự phòng (argocd-server chạy insecure HTTP): kubectl -n argocd port-forward svc/argocd-server 8080:80 → http://localhost:8080"
if [ "$WITHOUT_OBSERVABILITY" != "1" ]; then
  echo "  Grafana: https://memory-saving-test1-grafana.vucongtuanduong.dpdns.org (user: admin; bật Cloudflare Access trước)"
  echo "           kubectl -n observability get secret grafana-admin -o jsonpath='{.data.password}' | base64 -d; echo"
  echo "           Port-forward dự phòng: kubectl -n observability port-forward svc/grafana 3000:3000 → http://localhost:3000"
else
  echo "  Grafana: bỏ qua vì chạy --without-observability"
fi
echo ""
echo -e "${YELLOW}⚛️  Frontend (React + Ant Design, deploy Vercel):${NC}"
echo "  Vercel → Import repo → Root Directory: frontend → Framework: Vite (vercel.json rewrite /api → https://memory-saving-test1-api.vucongtuanduong.dpdns.org/api/*)"
echo "  Vercel → Settings → Domains: thêm memory-saving-test1-fe.vucongtuanduong.dpdns.org; Cloudflare DNS CNAME → cname.vercel-dns.com"
echo "  Thêm origin vào CORS bucket Backblaze B2: https://memory-saving-test1-fe..., http://localhost:5173 (và preview domain nếu cần)"
echo "  Local dev: cd frontend && pnpm install && pnpm dev  (http://localhost:5173, proxy /api → localhost:8080)"
echo ""
echo -e "${YELLOW}💡 Kiểm tra nhanh:${NC}"
echo "  kubectl get pods -A"
echo "  kubectl -n argocd get applications"
echo "  kubectl top nodes && kubectl top pods -A --sort-by=memory | head -20"
echo ""
if [ "$WARNINGS" -eq 0 ]; then
  print_success "Hệ thống đã sẵn sàng! (Cloudflared chạy phía bạn; xem docs/cloudflare-tunnel.md)"
else
  print_warn "Setup xong nhưng còn $WARNINGS cảnh báo ở trên — xem log/chẩn đoán trước khi dùng."
fi
