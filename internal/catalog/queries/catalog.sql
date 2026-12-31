-- name: GetAssetBySHA256 :one
SELECT * FROM assets WHERE sha256 = $1;

-- name: GetAssetByID :one
SELECT * FROM assets WHERE id = $1;

-- name: GetAssetForUpdate :one
SELECT * FROM assets WHERE id = $1 FOR UPDATE;

-- name: InsertAsset :one
INSERT INTO assets (id, sha256, mime, ext, size_bytes, original_filename, status)
VALUES ($1, $2, $3, $4, $5, $6, 'pending')
RETURNING *;

-- name: ResetAssetPending :one
UPDATE assets
SET status = 'pending',
    size_bytes = $2,
    original_filename = $3,
    verification_error = NULL,
    updated_at = now()
WHERE id = $1
RETURNING *;

-- name: UpsertAssetLocation :one
INSERT INTO asset_locations (asset_id, provider, bucket, object_key, variant, size_bytes)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (asset_id, variant) DO UPDATE
SET provider = EXCLUDED.provider,
    bucket = EXCLUDED.bucket,
    object_key = EXCLUDED.object_key,
    size_bytes = EXCLUDED.size_bytes
RETURNING *;

-- name: GetAssetLocations :many
SELECT * FROM asset_locations WHERE asset_id = $1 ORDER BY variant;

-- name: UpdateLocationSize :exec
UPDATE asset_locations SET size_bytes = $3 WHERE asset_id = $1 AND variant = $2;

-- name: MarkAssetReady :one
UPDATE assets
SET status = CASE WHEN status = 'verified' THEN 'verified' ELSE 'ready' END,
    size_bytes = $2,
    updated_at = now()
WHERE id = $1
RETURNING *;

-- name: SetAssetVerified :one
UPDATE assets
SET status = 'verified',
    verified_at = now(),
    verification_error = NULL,
    taken_at = COALESCE($2::timestamptz, taken_at),
    camera = COALESCE(NULLIF($3::text, ''), camera),
    width = COALESCE(NULLIF($4::int, 0), width),
    height = COALESCE(NULLIF($5::int, 0), height),
    updated_at = now()
WHERE id = $1
RETURNING *;

-- name: SetAssetFailed :one
UPDATE assets
SET status = 'failed',
    verification_error = $2,
    updated_at = now()
WHERE id = $1
RETURNING *;

-- name: SetAssetGPS :exec
UPDATE assets
SET gps_lat = $2, gps_lon = $3, updated_at = now()
WHERE id = $1;

-- name: StorageUsageByProvider :many
SELECT provider, COALESCE(SUM(size_bytes), 0)::bigint AS used_bytes
FROM asset_locations
GROUP BY provider;

-- name: GetPlaceByID :one
SELECT * FROM places WHERE id = $1;

-- name: UpsertPlace :one
INSERT INTO places (id, name) VALUES ($1, $2)
ON CONFLICT (lower(name)) DO UPDATE SET name = places.name
RETURNING *;

-- name: UpsertPerson :one
INSERT INTO people (id, name) VALUES ($1, $2)
ON CONFLICT (lower(name)) DO UPDATE SET name = people.name
RETURNING *;

-- name: UpsertTag :one
INSERT INTO tags (id, name) VALUES ($1, $2)
ON CONFLICT (lower(name)) DO UPDATE SET name = tags.name
RETURNING *;

-- name: InsertMemory :one
INSERT INTO memories (id, date, note, place_id)
VALUES ($1, $2, $3, $4)
ON CONFLICT (id) DO UPDATE
SET date = EXCLUDED.date,
    note = EXCLUDED.note,
    place_id = EXCLUDED.place_id,
    updated_at = now()
RETURNING *;

-- name: GetMemoryByID :one
SELECT * FROM memories WHERE id = $1;

-- name: InsertMemoryAsset :exec
INSERT INTO memory_assets (memory_id, asset_id, position)
VALUES ($1, $2, $3)
ON CONFLICT (memory_id, asset_id) DO NOTHING;

-- name: InsertMemoryPerson :exec
INSERT INTO memory_people (memory_id, person_id)
VALUES ($1, $2)
ON CONFLICT (memory_id, person_id) DO NOTHING;

-- name: InsertMemoryTag :exec
INSERT INTO memory_tags (memory_id, tag_id)
VALUES ($1, $2)
ON CONFLICT (memory_id, tag_id) DO NOTHING;

-- name: ListMemoriesByDate :many
SELECT m.id, m.date, m.note, m.created_at, m.updated_at, p.id AS place_id, p.name AS place_name
FROM memories m
LEFT JOIN places p ON p.id = m.place_id
WHERE m.date = $1
ORDER BY m.created_at ASC, m.id ASC;

-- name: ListMemoryAssetRows :many
SELECT
    a.id AS asset_id,
    a.sha256,
    a.mime,
    a.size_bytes,
    a.status,
    a.taken_at,
    a.camera,
    a.gps_lat,
    a.gps_lon,
    a.width,
    a.height,
    a.created_at,
    a.updated_at,
    al.provider,
    al.bucket,
    al.object_key,
    al.variant,
    al.size_bytes AS variant_size_bytes
FROM memory_assets ma
JOIN assets a ON a.id = ma.asset_id
JOIN asset_locations al ON al.asset_id = a.id
WHERE ma.memory_id = $1
ORDER BY ma.position, a.created_at, al.variant;

-- name: ListMemoryPeople :many
SELECT p.id, p.name
FROM memory_people mp
JOIN people p ON p.id = mp.person_id
WHERE mp.memory_id = $1
ORDER BY p.name;

-- name: ListMemoryTags :many
SELECT t.id, t.name
FROM memory_tags mt
JOIN tags t ON t.id = mt.tag_id
WHERE mt.memory_id = $1
ORDER BY t.name;

-- name: InsertOutboxEvent :exec
INSERT INTO outbox_events (id, topic, aggregate_id, payload)
VALUES ($1, $2, $3, $4);

-- name: ClaimOutboxBatch :many
SELECT * FROM outbox_events
WHERE published_at IS NULL AND next_attempt_at <= now()
ORDER BY created_at
LIMIT $1
FOR UPDATE SKIP LOCKED;

-- name: MarkOutboxPublished :exec
UPDATE outbox_events
SET published_at = now(), attempts = attempts + 1, last_error = NULL
WHERE id = $1;

-- name: MarkOutboxFailed :exec
UPDATE outbox_events
SET attempts = attempts + 1, next_attempt_at = $2, last_error = $3
WHERE id = $1;

-- name: CountPendingOutbox :one
SELECT count(*)::bigint AS pending FROM outbox_events WHERE published_at IS NULL;

-- name: NextOutboxAttemptAt :one
SELECT MIN(next_attempt_at)::timestamptz AS next_attempt_at FROM outbox_events WHERE published_at IS NULL;
