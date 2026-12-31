#!/usr/bin/env bash
# Kiểm tra migration: đặt tên, marker goose, đánh số liên tục, và không sửa/xoá migration đã merge.
# CI: BASE_REF=origin/main ./scripts/check-migrations.sh
set -euo pipefail

BASE_REF="${BASE_REF:-}"
fail=0
err() { echo "::error::$*" >&2; fail=1; }

for dir in internal/*/migrations; do
  [ -d "$dir" ] || continue
  expected=1
  while IFS= read -r file; do
    base="$(basename "$file")"
    if [[ ! "$base" =~ ^([0-9]{5})_[a-z0-9_]+\.sql$ ]]; then
      err "$file: tên file phải có dạng 00001_ten_migration.sql"
      continue
    fi
    ver=$((10#${BASH_REMATCH[1]}))
    if [ "$ver" -ne "$expected" ]; then
      err "$dir/$base: version phải liên tục từ 1 (mong đợi $(printf '%05d' "$expected"))"
    fi
    expected=$((ver + 1))
    if ! grep -q '^-- +goose Up' "$file"; then err "$file: thiếu -- +goose Up"; continue; fi
    if ! grep -q '^-- +goose Down' "$file"; then err "$file: thiếu -- +goose Down"; continue; fi
    up_line=$(grep -n '^-- +goose Up' "$file" | head -1 | cut -d: -f1)
    down_line=$(grep -n '^-- +goose Down' "$file" | head -1 | cut -d: -f1)
    if [ "$up_line" -ge "$down_line" ]; then
      err "$file: -- +goose Up phải đứng trước -- +goose Down"
    fi
  done < <(find "$dir" -maxdepth 1 -name '*.sql' | sort)
done

check_new_version() {
  local path="$1" ref="$2" svc base_max new_ver
  svc="$(echo "$path" | cut -d/ -f2)"
  base_max=$(git ls-tree -r --name-only "$ref" -- "internal/$svc/migrations" 2>/dev/null | sed -n 's#.*/\([0-9]\{5\}\)_.*#\1#p' | sort -n | tail -1)
  new_ver=$(basename "$path" | sed -n 's/^\([0-9]\{5\}\)_.*/\1/p')
  if [ -n "$base_max" ] && [ -n "$new_ver" ] && [ "$((10#$new_ver))" -le "$((10#$base_max))" ]; then
    err "$path: version $new_ver phải lớn hơn version đã merge lớn nhất ($base_max) của service $svc"
  fi
}

# Kiểm tra thay đổi chưa commit so với HEAD (chạy local trước khi commit/push).
if git rev-parse --verify --quiet HEAD >/dev/null 2>&1; then
  while IFS=$'\t' read -r status path _oldpath; do
    [ -n "${status:-}" ] || continue
    case "$status" in
      M|D|R*|C*)
        err "Migration đã có trong Git không được sửa/xoá: $path (status $status). Hãy thêm migration mới thay vì sửa file cũ."
        ;;
      A)
        check_new_version "$path" HEAD
        ;;
    esac
  done < <(git diff --name-status --find-renames HEAD -- 'internal/*/migrations/*.sql')
  while IFS= read -r path; do
    [ -n "${path:-}" ] || continue
    check_new_version "$path" HEAD
  done < <(git ls-files --others --exclude-standard -- 'internal/' | grep -E '^internal/[^/]+/migrations/[^/]+\.sql$' || true)
fi

if [ -n "$BASE_REF" ]; then
  if ! git rev-parse --verify --quiet "$BASE_REF" >/dev/null; then
    err "BASE_REF=$BASE_REF không tồn tại (cần git fetch base branch trước)"
  else
    while IFS=$'\t' read -r status path _oldpath; do
      [ -n "${status:-}" ] || continue
      case "$status" in
        M|D|R*|C*)
          err "Migration đã merge không được sửa/xoá: $path (status $status). Hãy thêm migration mới thay vì sửa file cũ."
          ;;
        A)
          check_new_version "$path" "$BASE_REF"
          ;;
      esac
    done < <(git diff --name-status --find-renames "${BASE_REF}"...HEAD -- 'internal/*/migrations/*.sql')
  fi
fi

if [ "$fail" -ne 0 ]; then
  echo "Migration check FAILED" >&2
  exit 1
fi
echo "Migration check OK"
