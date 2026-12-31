#!/usr/bin/env bash
# Đổi repoURL trong ArgoCD Applications và image name trong overlay local theo repo GitHub của bạn.
# Dùng: ./scripts/set-repo-url.sh https://github.com/<owner>/<repo>.git
# Chấp nhận URL không có .git hoặc dạng git@github.com:<owner>/<repo>.git.
set -euo pipefail

usage() {
  echo "usage: $0 https://github.com/<owner>/<repo>.git" >&2
}

REPO_URL="${1:-}"
if [ -z "$REPO_URL" ]; then
  usage
  exit 2
fi
REPO_URL="${REPO_URL%/}"
case "$REPO_URL" in
  git@github.com:*) REPO_URL="https://github.com/${REPO_URL#git@github.com:}" ;;
esac
REPO_URL="${REPO_URL%.git}.git"
if ! [[ "$REPO_URL" =~ ^https://github\.com/([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)\.git$ ]]; then
  echo "URL không hợp lệ: $1" >&2
  usage
  exit 2
fi
OWNER="${BASH_REMATCH[1]}"
OWNER_LC="$(echo "$OWNER" | tr '[:upper:]' '[:lower:]')"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"

for f in \
  "$ROOT/deploy/argocd/root.yaml" \
  "$ROOT/deploy/argocd/apps/kyuc.yaml" \
  "$ROOT/deploy/argocd/apps/observability.yaml"; do
  sed -i -E "s#repoURL: https://github.com/[^ ]+#repoURL: ${REPO_URL}#" "$f"
done
sed -i -E "s#newName: ghcr.io/[^/]+/kyuc#newName: ghcr.io/${OWNER_LC}/kyuc#" \
  "$ROOT/deploy/k8s/overlays/local/kustomization.yaml"
echo "repoURL -> ${REPO_URL}"
echo "image   -> ghcr.io/${OWNER_LC}/kyuc"
