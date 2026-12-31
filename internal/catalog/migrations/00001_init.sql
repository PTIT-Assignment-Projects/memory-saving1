-- +goose Up
-- Catalog sở hữu siêu dữ liệu kỷ niệm, asset gốc, vị trí object, người, địa điểm, thẻ và outbox.
CREATE TABLE assets (
    id text PRIMARY KEY,
    sha256 char(64) NOT NULL,
    mime text NOT NULL,
    ext text NOT NULL,
    size_bytes bigint NOT NULL CHECK (size_bytes >= 0),
    original_filename text NOT NULL DEFAULT '',
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'ready', 'verified', 'failed')),
    taken_at timestamptz,
    camera text,
    gps_lat double precision,
    gps_lon double precision,
    width integer,
    height integer,
    verification_error text,
    verified_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX assets_sha256_idx ON assets (sha256);

CREATE TABLE asset_locations (
    id bigserial PRIMARY KEY,
    asset_id text NOT NULL REFERENCES assets (id) ON DELETE CASCADE,
    provider text NOT NULL,
    bucket text NOT NULL,
    object_key text NOT NULL,
    variant text NOT NULL DEFAULT 'original',
    size_bytes bigint NOT NULL CHECK (size_bytes >= 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (asset_id, variant),
    UNIQUE (provider, bucket, object_key)
);

CREATE INDEX asset_locations_provider_idx ON asset_locations (provider);

CREATE TABLE places (
    id text PRIMARY KEY,
    name text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX places_name_lower_idx ON places (lower(name));

CREATE TABLE people (
    id text PRIMARY KEY,
    name text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX people_name_lower_idx ON people (lower(name));

CREATE TABLE tags (
    id text PRIMARY KEY,
    name text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX tags_name_lower_idx ON tags (lower(name));

CREATE TABLE memories (
    id text PRIMARY KEY,
    date date NOT NULL,
    year smallint GENERATED ALWAYS AS (extract(year FROM date)::smallint) STORED,
    month smallint GENERATED ALWAYS AS (extract(month FROM date)::smallint) STORED,
    note text NOT NULL DEFAULT '',
    place_id text REFERENCES places (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Index theo ngày (day), tháng (month), năm (year):
-- memories_date_idx phục vụ truy vấn đúng một ngày và khoảng ngày.
-- memories_year_month_idx phục vụ trang năm/tháng (group theo năm/tháng).
CREATE INDEX memories_date_idx ON memories (date);
CREATE INDEX memories_year_month_idx ON memories (year, month, date);

CREATE TABLE memory_assets (
    memory_id text NOT NULL REFERENCES memories (id) ON DELETE CASCADE,
    asset_id text NOT NULL REFERENCES assets (id) ON DELETE RESTRICT,
    position integer NOT NULL DEFAULT 0,
    PRIMARY KEY (memory_id, asset_id)
);

CREATE INDEX memory_assets_asset_idx ON memory_assets (asset_id);

CREATE TABLE memory_people (
    memory_id text NOT NULL REFERENCES memories (id) ON DELETE CASCADE,
    person_id text NOT NULL REFERENCES people (id) ON DELETE CASCADE,
    PRIMARY KEY (memory_id, person_id)
);

CREATE TABLE memory_tags (
    memory_id text NOT NULL REFERENCES memories (id) ON DELETE CASCADE,
    tag_id text NOT NULL REFERENCES tags (id) ON DELETE CASCADE,
    PRIMARY KEY (memory_id, tag_id)
);

-- Transactional outbox: ghi cùng transaction với thay đổi dữ liệu, dispatcher đẩy sang worker.
CREATE TABLE outbox_events (
    id text PRIMARY KEY,
    topic text NOT NULL,
    aggregate_id text NOT NULL,
    payload jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    published_at timestamptz,
    attempts integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    last_error text
);

CREATE INDEX outbox_events_pending_idx ON outbox_events (next_attempt_at) WHERE published_at IS NULL;

-- +goose Down
DROP TABLE outbox_events;
DROP TABLE memory_tags;
DROP TABLE memory_people;
DROP TABLE memory_assets;
DROP TABLE memories;
DROP TABLE tags;
DROP TABLE people;
DROP TABLE places;
DROP TABLE asset_locations;
DROP TABLE assets;
