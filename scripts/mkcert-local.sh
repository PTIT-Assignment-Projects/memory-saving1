#!/usr/bin/env bash
# Tạo TLS cert local bằng mkcert và đưa vào Kubernetes Secret cho Traefik.
# Dùng: ./scripts/mkcert-local.sh [host] [namespace] [secret-name]
set -euo pipefail

HOST="${1:-memory-saving-test1-api.vucongtuanduong.dpdns.org}"
NS="${2:-kyuc}"
SECRET="${3:-kyuc-local-tls}"

command -v kubectl >/dev/null || { echo "cần kubectl" >&2; exit 1; }
if ! command -v mkcert >/dev/null; then
  echo "Chưa có mkcert. Cài: https://github.com/FiloSottile/mkcert — hoặc dùng kubectl port-forward svc/kyuc-api 8080:8080 (HTTP localhost)." >&2
  exit 1
fi

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
mkcert -install >/dev/null 2>&1 || true
mkcert -cert-file "$tmp/tls.crt" -key-file "$tmp/tls.key" "$HOST" >/dev/null
kubectl create namespace "$NS" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
kubectl -n "$NS" create secret tls "$SECRET" \
  --cert="$tmp/tls.crt" --key="$tmp/tls.key" \
  --dry-run=client -o yaml | kubectl apply -f - >/dev/null
echo "Đã tạo secret $NS/$SECRET cho $HOST."
echo "Thêm vào /etc/hosts nếu chưa có: 127.0.0.1 $HOST"
