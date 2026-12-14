CREATE TABLE IF NOT EXISTS settings (
    key        TEXT PRIMARY KEY,
    value_json TEXT NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS media_assets (
    id         TEXT PRIMARY KEY,
    kind       TEXT NOT NULL,
    media_type TEXT NOT NULL,
    orig_name  TEXT NOT NULL DEFAULT '',
    rel_path   TEXT NOT NULL UNIQUE,
    sha256     TEXT NOT NULL DEFAULT '',
    bytes      INTEGER NOT NULL,
    width      INTEGER NOT NULL DEFAULT 0,
    height     INTEGER NOT NULL DEFAULT 0,
    frames     INTEGER NOT NULL DEFAULT 0,
    fps        REAL NOT NULL DEFAULT 0,
    duration_s REAL NOT NULL DEFAULT 0,
    has_audio  INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS jobs (
    id               TEXT PRIMARY KEY,
    mode             TEXT NOT NULL,
    status           TEXT NOT NULL,
    progress         INTEGER NOT NULL DEFAULT 0,
    stage            TEXT NOT NULL DEFAULT 'queued',
    profile_hash     TEXT NOT NULL DEFAULT '',
    execution_path   TEXT NOT NULL DEFAULT 'serve',
    spec_json        TEXT NOT NULL,
    cli_command      TEXT NOT NULL,
    output_media_id  TEXT REFERENCES media_assets(id) ON DELETE SET NULL,
    compare_media_id TEXT REFERENCES media_assets(id) ON DELETE SET NULL,
    metrics_json     TEXT NOT NULL DEFAULT '{}',
    error_msg        TEXT NOT NULL DEFAULT '',
    created_at       INTEGER NOT NULL,
    started_at       INTEGER,
    completed_at     INTEGER
);

CREATE INDEX IF NOT EXISTS idx_jobs_status_created ON jobs(status, created_at DESC);

CREATE TABLE IF NOT EXISTS recipes (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    mode        TEXT NOT NULL,
    params_json TEXT NOT NULL,
    pinned      INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS downloads (
    id               TEXT PRIMARY KEY,
    catalog_id       TEXT NOT NULL,
    hf_repo          TEXT NOT NULL,
    hf_path          TEXT NOT NULL,
    target_path      TEXT NOT NULL,
    part_path        TEXT NOT NULL DEFAULT '',
    status           TEXT NOT NULL,
    bytes_total      INTEGER NOT NULL DEFAULT 0,
    bytes_downloaded INTEGER NOT NULL DEFAULT 0,
    etag             TEXT NOT NULL DEFAULT '',
    accept_ranges    INTEGER NOT NULL DEFAULT 0,
    chunks_json      TEXT NOT NULL DEFAULT '[]',
    error_msg        TEXT NOT NULL DEFAULT '',
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL
);
