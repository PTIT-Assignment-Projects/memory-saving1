#!/usr/bin/env bash
# Cấu hình CORS cho bucket Backblaze B2 để FE upload ảnh trực tiếp bằng presigned PUT.
# Dùng: ./scripts/setup-b2-cors.sh [đường-dẫn-env]
# Mặc định đọc .env.secrets nếu có, không thì .env.
# Yêu cầu: Backblaze B2 CLI. Trên máy này binary tên `bbb2` (cài qua yay);
# có thể override bằng B2_CLI=b2 nếu dùng binary tên khác.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
cd "$REPO_ROOT"

B2_CLI="${B2_CLI:-bbb2}"
if ! command -v "$B2_CLI" >/dev/null 2>&1; then
  echo "Không thấy lệnh $B2_CLI. Cài Backblaze B2 CLI (yay) hoặc đặt B2_CLI=<binary>." >&2
  exit 1
fi

ENV_FILE="${1:-}"
if [ -z "$ENV_FILE" ]; then
  if [ -f .env.secrets ]; then
    ENV_FILE=".env.secrets"
  else
    ENV_FILE=".env"
  fi
fi
if [ ! -f "$ENV_FILE" ]; then
  echo "Không thấy file env: $ENV_FILE" >&2
  exit 1
fi

# Đọc .env theo dạng KEY=VALUE (không shell-source) để an toàn với ký tự &, $, ...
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

: "${KYUC_B2_ACCESS_KEY_ID:?missing env KYUC_B2_ACCESS_KEY_ID trong $ENV_FILE}"
: "${KYUC_B2_SECRET_ACCESS_KEY:?missing env KYUC_B2_SECRET_ACCESS_KEY trong $ENV_FILE}"
case "${KYUC_B2_ACCESS_KEY_ID}${KYUC_B2_SECRET_ACCESS_KEY}" in
  *REPLACE_ME*|*CHANGE_ME*|*change-me*)
    echo "Khóa B2 còn giá trị placeholder — điền khóa thật trong $ENV_FILE" >&2
    exit 1
    ;;
esac

BUCKET="${KYUC_B2_BUCKET:-image-mine}"
CORS_FILE="$REPO_ROOT/deploy/b2/cors.json"
ENDPOINT="${KYUC_B2_ENDPOINT:-https://s3.eu-central-003.backblazeb2.com}"
ORIGIN="${KYUC_FRONTEND_URL:-https://memory-saving-test1-fe.vucongtuanduong.dpdns.org}"

if [ ! -f "$CORS_FILE" ]; then
  echo "Không thấy file CORS: $CORS_FILE" >&2
  exit 1
fi

echo "==> Authorize Backblaze B2 CLI ($B2_CLI)"
if ! "$B2_CLI" account authorize "$KYUC_B2_ACCESS_KEY_ID" "$KYUC_B2_SECRET_ACCESS_KEY"; then
  echo "==> Thử cú pháp cũ: authorize-account"
  "$B2_CLI" authorize-account "$KYUC_B2_ACCESS_KEY_ID" "$KYUC_B2_SECRET_ACCESS_KEY"
fi

echo "==> Áp dụng CORS cho bucket $BUCKET (giữ allPrivate)"
"$B2_CLI" bucket update --cors-rules "$(cat "$CORS_FILE")" "$BUCKET" allPrivate

WAIT_SECONDS="${B2_CORS_WAIT_SECONDS:-65}"
echo "==> B2 cần ~1 phút để áp dụng CORS; chờ ${WAIT_SECONDS}s rồi kiểm tra preflight..."
sleep "$WAIT_SECONDS"

echo "==> Kiểm tra preflight OPTIONS (mong đợi 200/204 kèm Access-Control-Allow-Origin/Methods/Headers)"
curl -sS -i -X OPTIONS "${ENDPOINT%/}/${BUCKET}/x" \
  -H "Origin: ${ORIGIN}" \
  -H 'Access-Control-Request-Method: PUT' \
  -H 'Access-Control-Request-Headers: content-type'
