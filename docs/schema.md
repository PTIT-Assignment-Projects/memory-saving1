# Schema dữ liệu

Một database Neon (hoặc Postgres local) chứa **4 schema**, mỗi service sở hữu đúng một schema và một role:

| Schema | Service | Bảng | Migration |
| --- | --- | --- | --- |
| `gateway` | `kyuc-api` | `users`, `sessions` | `internal/gateway/migrations/` |
| `catalog` | `kyuc-catalog` | `assets`, `asset_locations`, `places`, `people`, `tags`, `memories`, `memory_assets`, `memory_people`, `memory_tags`, `outbox_events` | `internal/catalog/migrations/` |
| `media` | `kyuc-worker` | `jobs`, `job_attempts` | `internal/media/migrations/` |
| `search_backup` | `kyuc-search-backup` | `backup_runs`, `quota_snapshots` | `internal/searchbackup/migrations/` |

Mỗi schema có bảng `schema_migrations` riêng (version, filename, checksum) do lớp migrate tự quản lý, ngoài bảng `goose_db_version` của goose. Mọi bảng dùng khóa chính text ID tiền tố (`usr_`, `ses_`, `ast_`, `mem_`, `plc_`, `ppl_`, `tag_`, `evt_`, `job_`) sinh bởi `internal/platform/ids`, trừ bảng nối/log dùng `bigserial`.

## 1. ERD

```mermaid
erDiagram
  users {
    text id PK
    text email
    text password_hash
    text display_name
    timestamptz created_at
    timestamptz updated_at
  }
  sessions {
    text id PK
    text user_id FK
    timestamptz created_at
    timestamptz expires_at
    timestamptz revoked_at
    text user_agent
  }
  assets {
    text id PK
    char sha256
    text mime
    text ext
    bigint size_bytes
    text original_filename
    text status
    timestamptz taken_at
    text camera
    double gps_lat
    double gps_lon
    int width
    int height
    text verification_error
    timestamptz verified_at
    timestamptz created_at
    timestamptz updated_at
  }
  asset_locations {
    bigserial id PK
    text asset_id FK
    text provider
    text bucket
    text object_key
    text variant
    bigint size_bytes
    timestamptz created_at
  }
  memories {
    text id PK
    date date
    smallint year
    smallint month
    text note
    text place_id FK
    timestamptz created_at
    timestamptz updated_at
  }
  places {
    text id PK
    text name
    timestamptz created_at
  }
  people {
    text id PK
    text name
    timestamptz created_at
  }
  tags {
    text id PK
    text name
    timestamptz created_at
  }
  memory_assets {
    text memory_id PK
    text asset_id PK
    int position
  }
  memory_people {
    text memory_id PK
    text person_id PK
  }
  memory_tags {
    text memory_id PK
    text tag_id PK
  }
  outbox_events {
    text id PK
    text topic
    text aggregate_id
    jsonb payload
    timestamptz created_at
    timestamptz published_at
    int attempts
    timestamptz next_attempt_at
    text last_error
  }
  jobs {
    text id PK
    text event_id
    text kind
    jsonb payload
    text status
    int attempts
    int max_attempts
    timestamptz run_at
    timestamptz locked_at
    text locked_by
    text last_error
    timestamptz created_at
    timestamptz updated_at
  }
  job_attempts {
    bigserial id PK
    text job_id FK
    int attempt
    timestamptz started_at
    timestamptz finished_at
    text error
  }
  backup_runs {
    text id PK
    timestamptz started_at
    timestamptz finished_at
    text status
    text provider
    text bucket
    text object_key
    bigint size_bytes
    char sha256
    text error
    timestamptz restore_verified_at
  }
  quota_snapshots {
    bigserial id PK
    text provider
    bigint used_bytes
    bigint quota_bytes
    timestamptz captured_at
  }

  users ||--o{ sessions : "có"
  memories ||--o{ memory_assets : "gồm"
  assets ||--o{ memory_assets : "được dùng trong"
  assets ||--o{ asset_locations : "lưu tại"
  places ||--o{ memories : "diễn ra tại"
  memories ||--o{ memory_people : "có người"
  people ||--o{ memory_people : ""
  memories ||--o{ memory_tags : "có thẻ"
  tags ||--o{ memory_tags : ""
  jobs ||--o{ job_attempts : "các lần chạy"
```

`outbox_events`, `backup_runs`, `quota_snapshots` là bảng độc lập (không FK).

## 2. Schema `gateway`

### `users`

| Cột | Kiểu | Ràng buộc | Ghi chú |
| --- | --- | --- | --- |
| `id` | `text` | PK | `usr_...` |
| `email` | `text` | NOT NULL | unique theo `lower(email)` qua index `users_email_lower_idx` |
| `password_hash` | `text` | NOT NULL | Argon2id PHC string (`$argon2id$v=19$m=19456,t=2,p=1$...`) |
| `display_name` | `text` | NOT NULL DEFAULT `''` | hiển thị trên UI |
| `created_at`, `updated_at` | `timestamptz` | NOT NULL DEFAULT `now()` | |

Index: `users_email_lower_idx UNIQUE (lower(email))`.

### `sessions`

| Cột | Kiểu | Ràng buộc | Ghi chú |
| --- | --- | --- | --- |
| `id` | `text` | PK | **SHA-256 hex của token phiên** (64 ký tự), không phải token thô |
| `user_id` | `text` | NOT NULL FK → `users(id)` ON DELETE CASCADE | |
| `created_at` | `timestamptz` | NOT NULL DEFAULT `now()` | |
| `expires_at` | `timestamptz` | NOT NULL | mặc định `now() + 720h` |
| `revoked_at` | `timestamptz` | NULL | logout/revoke |
| `user_agent` | `text` | NOT NULL DEFAULT `''` | cắt ngắn khi lưu |

Index: `sessions_user_id_idx (user_id)`, `sessions_expires_at_idx (expires_at)`.

Cookie/bearer chỉ chứa token 32 byte ngẫu nhiên (base64url); DB chỉ lưu `id` = SHA-256 hex của token (`auth.HashToken`), token thô không bao giờ nằm trong database hay log. Token hết hạn hoặc `revoked_at IS NOT NULL` bị từ chối.

## 3. Schema `catalog`

### `assets`

| Cột | Kiểu | Ràng buộc | Ghi chú |
| --- | --- | --- | --- |
| `id` | `text` | PK | `ast_...` |
| `sha256` | `char(64)` | NOT NULL, unique `assets_sha256_idx` | dedupe toàn cục theo nội dung |
| `mime` | `text` | NOT NULL | `image/jpeg`, `image/png`, `image/webp` |
| `ext` | `text` | NOT NULL | `jpg`, `png`, `webp` — dùng trong object key |
| `size_bytes` | `bigint` | NOT NULL CHECK ≥ 0 | cập nhật khi complete |
| `original_filename` | `text` | NOT NULL DEFAULT `''` | chỉ để hiển thị |
| `status` | `text` | NOT NULL DEFAULT `'pending'` CHECK IN (`pending`,`ready`,`verified`,`failed`) | vòng đời bên dưới |
| `taken_at` | `timestamptz` | NULL | từ EXIF `DateTimeOriginal` + offset |
| `camera` | `text` | NULL | Make + Model |
| `gps_lat`, `gps_lon` | `double precision` | NULL | từ EXIF GPS; luôn có cặp hoặc cùng NULL |
| `width`, `height` | `integer` | NULL | pixel |
| `verification_error` | `text` | NULL | lý do `failed` (cắt 500 ký tự) |
| `verified_at` | `timestamptz` | NULL | |
| `created_at`, `updated_at` | `timestamptz` | NOT NULL DEFAULT `now()` | |

Vòng đời `status`:

```text
presign (mới)        → pending
presign (đã failed)  → pending   (ResetAssetPending)
complete + Stat OK   → ready     (phát outbox asset.uploaded)
worker verify OK     → verified  (điền EXIF/GPS/dims)
worker verify lỗi    → failed    (verification_error)
complete khi đã ready/verified → giữ nguyên, không phát lại event
```

Chỉ asset `ready`/`verified` mới được gắn vào memory (asset `pending`/`failed` → 409 `asset_not_ready`).

### `asset_locations`

| Cột | Kiểu | Ràng buộc | Ghi chú |
| --- | --- | --- | --- |
| `id` | `bigserial` | PK | |
| `asset_id` | `text` | NOT NULL FK → `assets(id)` ON DELETE CASCADE | |
| `provider` | `text` | NOT NULL | `b2` (mặc định; schema vẫn cho phép giá trị provider khác như `r2` nếu sau này thêm) |
| `bucket` | `text` | NOT NULL | |
| `object_key` | `text` | NOT NULL | `originals/sha256/aa/bb/<sha256>.<ext>` |
| `variant` | `text` | NOT NULL DEFAULT `'original'` | M2 thêm `thumb`, `preview` |
| `size_bytes` | `bigint` | NOT NULL CHECK ≥ 0 | |
| `created_at` | `timestamptz` | NOT NULL DEFAULT `now()` | |

Ràng buộc: `UNIQUE (asset_id, variant)` (mỗi asset 1 bản gốc), `UNIQUE (provider, bucket, object_key)`. Index `asset_locations_provider_idx (provider)` phục vụ tính `StorageUsageByProvider` cho router và gauge `kyuc_storage_used_bytes`.

### `places`, `people`, `tags`

Cùng cấu trúc: `id text PK`, `name text NOT NULL`, `created_at timestamptz NOT NULL DEFAULT now()`, unique index theo `lower(name)` (`places_name_lower_idx`, `people_name_lower_idx`, `tags_name_lower_idx`). Upsert theo tên chuẩn hóa, không tạo trùng khi khác hoa/thường.

### `memories`

| Cột | Kiểu | Ràng buộc | Ghi chú |
| --- | --- | --- | --- |
| `id` | `text` | PK | `mem_...` |
| `date` | `date` | NOT NULL | ngày của kỷ niệm (theo `KYUC_TIMEZONE`, mặc định `Asia/Ho_Chi_Minh`) |
| `year` | `smallint` | GENERATED ALWAYS AS `extract(year FROM date)::smallint` STORED | tự sinh, không ghi tay |
| `month` | `smallint` | GENERATED ALWAYS AS `extract(month FROM date)::smallint` STORED | tự sinh |
| `note` | `text` | NOT NULL DEFAULT `''` | |
| `place_id` | `text` | FK → `places(id)` ON DELETE SET NULL | |
| `created_at`, `updated_at` | `timestamptz` | NOT NULL DEFAULT `now()` | |

Index và lý do:

| Index | Cột | Phục vụ |
| --- | --- | --- |
| `memories_date_idx` | `(date)` | trang ngày `WHERE date = $1`, khoảng ngày cho lịch/month view |
| `memories_year_month_idx` | `(year, month, date)` | trang năm/tháng (M3): `WHERE year = ? AND month = ? ORDER BY date`, group theo năm/tháng không cần scan toàn bảng |

`year`/`month` là generated stored thay vì `EXTRACT` trong query để index dùng được và tránh phụ thuộc timezone khi tính. Vì là cột sinh từ `date`, không cần cập nhật khi đổi `date` (Postgres tự tính lại).

### Bảng nối

| Bảng | Khóa chính | Cột phụ | FK / hành vi |
| --- | --- | --- | --- |
| `memory_assets` | `(memory_id, asset_id)` | `position int NOT NULL DEFAULT 0` | memory CASCADE; asset **RESTRICT** (không xoá asset đang được dùng) |
| `memory_people` | `(memory_id, person_id)` | — | cả hai CASCADE |
| `memory_tags` | `(memory_id, tag_id)` | — | cả hai CASCADE |

Index `memory_assets_asset_idx (asset_id)` cho truy vấn "asset này thuộc kỷ niệm nào" và kiểm tra trước khi xoá.

### `outbox_events`

| Cột | Kiểu | Ràng buộc | Ghi chú |
| --- | --- | --- | --- |
| `id` | `text` | PK | `evt_...` |
| `topic` | `text` | NOT NULL | M1: `asset.uploaded` |
| `aggregate_id` | `text` | NOT NULL | asset id |
| `payload` | `jsonb` | NOT NULL | `AssetUploadedEvent` (asset_id, sha256, mime, size_bytes, provider, bucket, object_key) |
| `created_at` | `timestamptz` | NOT NULL DEFAULT `now()` | |
| `published_at` | `timestamptz` | NULL | set khi worker nhận thành công |
| `attempts` | `integer` | NOT NULL DEFAULT 0 | |
| `next_attempt_at` | `timestamptz` | NOT NULL DEFAULT `now()` | backoff 5s × 2^(n-1), cap 5m |
| `last_error` | `text` | NULL | cắt 500 ký tự |

Index `outbox_events_pending_idx ON outbox_events (next_attempt_at) WHERE published_at IS NULL` — partial index chỉ chứa event chưa gửi, nhỏ và nhanh dù bảng có nhiều event cũ. Có thể dọn event đã published > 30 ngày bằng job M5.

## 4. Schema `media`

### `jobs`

| Cột | Kiểu | Ràng buộc | Ghi chú |
| --- | --- | --- | --- |
| `id` | `text` | PK | `job_...` |
| `event_id` | `text` | NOT NULL UNIQUE | idempotency theo outbox event id |
| `kind` | `text` | NOT NULL | M1: `verify_asset` |
| `payload` | `jsonb` | NOT NULL | payload event `asset.uploaded` |
| `status` | `text` | NOT NULL DEFAULT `'queued'` CHECK IN (`queued`,`running`,`done`,`dead`) | |
| `attempts` | `integer` | NOT NULL DEFAULT 0 | tăng khi claim |
| `max_attempts` | `integer` | NOT NULL DEFAULT 5 | |
| `run_at` | `timestamptz` | NOT NULL DEFAULT `now()` | thời điểm được phép chạy |
| `locked_at` | `timestamptz` | NULL | quá 5 phút → requeue khi worker khởi động |
| `locked_by` | `text` | NULL | `hostname-pid-...` |
| `last_error` | `text` | NULL | |
| `created_at`, `updated_at` | `timestamptz` | NOT NULL DEFAULT `now()` | |

Index: `jobs_claim_idx ON jobs (run_at) WHERE status = 'queued'` (partial, phục vụ `ClaimJob ... FOR UPDATE SKIP LOCKED`), `jobs_status_idx (status)` (gauge `kyuc_jobs{status}`).

Backoff: `retry_delay = 10s × 2^(attempts-1)`, cap 10 phút. `attempts >= max_attempts` → `dead` (alert). `RequeueStaleJobs` chạy lúc worker start: job `running` có `locked_at < now() - 5 minutes` trở lại `queued`.

### `job_attempts`

| Cột | Kiểu | Ràng buộc |
| --- | --- | --- |
| `id` | `bigserial` | PK |
| `job_id` | `text` | NOT NULL FK → `jobs(id)` ON DELETE CASCADE |
| `attempt` | `integer` | NOT NULL |
| `started_at` | `timestamptz` | NOT NULL |
| `finished_at` | `timestamptz` | NULL |
| `error` | `text` | NULL |

Index `job_attempts_job_idx (job_id)`. Dùng để debug job lỗi nhiều lần; có thể prune định kỳ ở M5.

## 5. Schema `search_backup` (M5)

### `backup_runs`

`id text PK`, `started_at timestamptz NOT NULL DEFAULT now()`, `finished_at timestamptz`, `status text CHECK IN ('running','success','failed') DEFAULT 'running'`, `provider text`, `bucket text`, `object_key text`, `size_bytes bigint`, `sha256 char(64)`, `error text`, `restore_verified_at timestamptz`. Index `backup_runs_started_idx (started_at DESC)`.

### `quota_snapshots`

`id bigserial PK`, `provider text NOT NULL`, `used_bytes bigint NOT NULL`, `quota_bytes bigint NOT NULL`, `captured_at timestamptz NOT NULL DEFAULT now()`. Index `quota_snapshots_provider_idx (provider, captured_at DESC)` — lịch sử dung lượng theo provider, phục vụ biểu đồ xu hướng và cảnh báo sớm ở M5.

## 6. Migration: quy tắc và cơ chế

### Cấu trúc file

```text
internal/<service>/migrations/00001_init.sql
-- +goose Up
...
-- +goose Down
...
```

- Tên bắt buộc `NNNNN_ten_migration.sql` (5 chữ số, snake_case), đánh số liên tục từ `00001` cho từng service.
- Bắt buộc có cả `-- +goose Up` và `-- +goose Down`, Up trước Down.
- SQL nhúng vào binary bằng `//go:embed migrations/*.sql` (xem `internal/<svc>/migrations.go`), không cần đọc file lúc runtime.

### Cơ chế bảo vệ

| Lớp | Ở đâu | Chặn gì |
| --- | --- | --- |
| `migrate.Load` | lúc chạy `kyuc migrate` | tên file sai, thiếu marker, version không liên tục |
| Checksum `schema_migrations` | `migrate.Up` trước khi chạy goose | migration đã áp dụng bị sửa nội dung → lỗi `migration 00001_init.sql was modified after being applied` |
| Version cao hơn binary | `migrate.Up` sau khi chạy | DB đã áp migration mới hơn binary hiện tại (chống deploy lùi code mà không lùi schema) |
| `scripts/check-migrations.sh` | local + CI job `migration-guard` trên PR | sửa/xoá/rename migration đã merge; migration mới phải có version lớn hơn max của base |
| CI job `migrations` | GitHub Actions | chạy up → down 0 → up lại cho cả 4 service trên Postgres sạch; thử sửa migration đã áp và yêu cầu fail |
| ArgoCD PreSync hook | `migration-job.yaml` | migration chạy xong trước khi Deployment rollout; Job có `backoffLimit`, `ttlSecondsAfterFinished`, chạy lại khi sync |

`migrate --service all` chạy lần lượt gateway, catalog, media, search-backup; `--down-to N` để rollback (chỉ dùng khi thật cần, vì Down có thể mất dữ liệu).

### Quy tắc tiến hoá schema (expand-contract)

Migration đã merge/áp dụng **không bao giờ sửa**. Thay đổi phá vỡ tương thích làm theo 3 bước, mỗi bước một migration/deploy riêng:

1. **Expand**: thêm cột/bảng/index mới (nullable hoặc có default), code mới ghi cả cũ lẫn mới, code cũ vẫn đọc được.
2. **Migrate**: backfill dữ liệu (theo batch nhỏ để không giữ kết nối Neon lâu), chuyển code đọc sang cột mới; deploy và theo dõi.
3. **Contract**: sau khi chắc chắn không còn code nào dùng cột cũ (ít nhất 1 release), thêm migration xoá cột/index cũ.

Ví dụ đổi tên `camera` → `camera_model`: thêm `camera_model` → code ghi cả hai, đọc `COALESCE(camera_model, camera)` → backfill → bỏ ghi `camera` → migration xoá `camera`.

Index lớn: tạo bằng `CREATE INDEX CONCURRENTLY` (goose cần `-- +goose NO TRANSACTION` cho migration đó) để không lock ghi. Với dữ liệu cá nhân ở M1, bảng còn nhỏ nên index thường chấp nhận được; ghi chú để dùng khi bảng lớn dần.

### sqlc

`sqlc.yaml` sinh code cho 3 service (`gatewaydb`, `catalogdb`, `mediadb`); `search-backup` M1 chỉ có migration, chưa có query. Schema nguồn của sqlc là thư mục migration (sqlc hiểu `-- +goose Up`). CI chạy `sqlc generate` và `git diff --exit-code` để đảm bảo code sinh khớp query. Không sửa tay file trong `internal/*/db/`.

Thêm query mới: sửa `internal/<svc>/queries/*.sql` → `make sqlc` (cần sqlc v1.32.0, khớp CI) → commit cả query và code sinh.

### Neon: role, schema, quyền

Xem SQL tạo role/schema trong [runbook](runbook.md#2-neon-tạo-schema-và-role). Tóm tắt: mỗi service một role login, một schema do role đó sở hữu; `migrate` tạo schema nếu chưa có (khi role có quyền `CREATE` trên database) hoặc dùng schema đã tạo sẵn; `search_path` do code đặt cố định. Không cấp quyền chéo schema. DSN dùng `sslmode=require` với Neon.

## 7. Dung lượng ước tính (Neon Free ~1 GB)

| Bảng | 1 bản ghi | 10.000 bản ghi | Ghi chú |
| --- | --- | --- | --- |
| `assets` | ~300 B | ~3 MB | ảnh không nằm trong DB |
| `asset_locations` | ~150 B | ~1.5 MB | |
| `memories` | ~200 B | ~2 MB | |
| `memory_assets` | ~40 B | ~0.4 MB | |
| `outbox_events` | ~400 B | ~4 MB | nên prune event đã publish > 30 ngày ở M5 |
| `jobs` | ~500 B | ~5 MB | |
| `job_attempts` | ~100 B | ~1 MB | |
| `sessions` | ~150 B | nhỏ | xoá session hết hạn định kỳ khi login (M2) |

10.000 ảnh + kỷ niệm chỉ tốn vài chục MB metadata, còn xa giới hạn 1 GB; phần lớn dung lượng Neon dành cho WAL/index/overhead. Ảnh gốc nằm ở Backblaze B2 (10 GB free).
