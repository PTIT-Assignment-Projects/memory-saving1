#!/usr/bin/env bash
# Tạo Kubernetes Secret cho Ký Ức từ biến môi trường hoặc file env (không commit).
# Dùng: ./scripts/create-secrets.sh [đường-dẫn-env]
# Mặc định: .env.secrets nếu có, không thì .env.
set -euo pipefail

if [ "${1:-}" != "" ]; then
  ENV_FILE="$1"
elif [ -f .env.secrets ]; then
  ENV_FILE=".env.secrets"
else
  ENV_FILE=".env"
fi
if [ ! -f "$ENV_FILE" ]; then
  echo "Không thấy file env: $ENV_FILE (tạo từ .env.example hoặc dùng .env đã có sẵn)" >&2
  exit 1
fi
# Đọc .env theo dạng KEY=VALUE thay vì shell-source: DSN Neon thường có '&'
# (?sslmode=require&channel_binding=require); nếu source trực tiếp, '&' không quote
# sẽ chạy nền phép gán và biến bị rỗng.
load_env_file() {
  local file="$1" line key value
  while IFS= read -r line || [ -n "$line" ]; do
    line="${line%$'\r'}"
    line="${line#"${line%%[![:space:]]*}"}"
    [ -z "$line" ] && continue
    case "$line" in \#*) continue ;; esac
    case "$line" in
      export[[:space:]]*)
        line="${line#export}"
        line="${line#"${line%%[![:space:]]*}"}"
        ;;
    esac
    if [[ ! "$line" =~ ^([A-Za-z_][A-Za-z0-9_]*)[[:space:]]*=(.*)$ ]]; then
      echo "Dòng không hợp lệ trong $file (cần KEY=VALUE): ${line%%=*}" >&2
      exit 1
    fi
    key="${BASH_REMATCH[1]}"
    value="${BASH_REMATCH[2]}"
    value="${value#"${value%%[![:space:]]*}"}"
    if [[ "$value" == \'*\' ]]; then
      value="${value#\'}"
      value="${value%\'}"
    elif [[ "$value" == \"*\" ]]; then
      value="${value#\"}"
      value="${value%\"}"
    else
      value="${value%%[[:space:]]#*}"
      value="${value%"${value##*[![:space:]]}"}"
    fi
    printf -v "$key" '%s' "$value"
    export "$key"
  done < "$file"
}

load_env_file "$ENV_FILE"

command -v kubectl >/dev/null || { echo "cần kubectl" >&2; exit 1; }

require() {
  local name="$1"
  if [ -z "${!name:-}" ]; then
    echo "missing env $name" >&2
    exit 1
  fi
  case "${!name}" in
    *REPLACE_ME*|*CHANGE_ME*|*change-me*)
      echo "env $name còn giá trị placeholder — điền giá trị thật trong $ENV_FILE" >&2
      exit 1
      ;;
  esac
}

require_no_placeholder_if_set() {
  local name="$1"
  local value="${!name:-}"
  if [ -n "$value" ]; then
    case "$value" in
      *REPLACE_ME*|*CHANGE_ME*|*change-me*)
        echo "env $name còn giá trị placeholder — điền giá trị thật hoặc bỏ trống trong $ENV_FILE" >&2
        exit 1
        ;;
    esac
  fi
}

kubectl create namespace kyuc --dry-run=client -o yaml | kubectl apply -f - >/dev/null
kubectl create namespace observability --dry-run=client -o yaml | kubectl apply -f - >/dev/null

secret() {
  local name="$1" ns="$2"
  shift 2
  local args=()
  for kv in "$@"; do
    args+=("--from-literal=$kv")
  done
  kubectl -n "$ns" create secret generic "$name" "${args[@]}" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
  echo "secret $ns/$name ok"
}

require KYUC_GATEWAY_DATABASE_URL
require KYUC_CATALOG_DATABASE_URL
require KYUC_MEDIA_DATABASE_URL
require KYUC_SEARCH_BACKUP_DATABASE_URL
require KYUC_INTERNAL_TOKEN
require_no_placeholder_if_set KYUC_B2_ACCESS_KEY_ID
require_no_placeholder_if_set KYUC_B2_SECRET_ACCESS_KEY

secret kyuc-gateway-db kyuc "database-url=${KYUC_GATEWAY_DATABASE_URL}"
secret kyuc-catalog-db kyuc "database-url=${KYUC_CATALOG_DATABASE_URL}"
secret kyuc-media-db kyuc "database-url=${KYUC_MEDIA_DATABASE_URL}"
secret kyuc-search-backup-db kyuc "database-url=${KYUC_SEARCH_BACKUP_DATABASE_URL}"
secret kyuc-internal kyuc "token=${KYUC_INTERNAL_TOKEN}"
secret kyuc-storage kyuc \
  "b2-access-key-id=${KYUC_B2_ACCESS_KEY_ID:-}" \
  "b2-secret-access-key=${KYUC_B2_SECRET_ACCESS_KEY:-}"

if [ -n "${GRAFANA_ADMIN_PASSWORD:-}" ]; then
  grafana_pw="$GRAFANA_ADMIN_PASSWORD"
else
  grafana_pw="$(openssl rand -base64 18 2>/dev/null || head -c 24 /dev/urandom | base64)"
  echo "Grafana admin password (lưu lại ngay): ${grafana_pw}"
fi
secret grafana-admin observability "password=${grafana_pw}"

if [ -n "${GHCR_PULL_TOKEN:-}" ] && [ -n "${GHCR_USERNAME:-}" ]; then
  kubectl -n kyuc create secret docker-registry kyuc-ghcr \
    --docker-server=ghcr.io \
    --docker-username="${GHCR_USERNAME}" \
    --docker-password="${GHCR_PULL_TOKEN}" \
    --dry-run=client -o yaml | kubectl apply -f - >/dev/null
  echo "secret kyuc/kyuc-ghcr ok (chỉ cần nếu GHCR package để private)"
fi
