CREATE TABLE artifacts (
	id                INTEGER PRIMARY KEY AUTOINCREMENT,
	merge_base_sha    TEXT NOT NULL,
	head_sha          TEXT NOT NULL,
	extractor_version TEXT NOT NULL,
	schema_version    TEXT NOT NULL,
	payload           TEXT NOT NULL,
	created_at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
	updated_at        TEXT,
	UNIQUE (merge_base_sha, head_sha, extractor_version, schema_version)
);
CREATE TABLE runs (
	id              INTEGER PRIMARY KEY AUTOINCREMENT,
	repo_root       TEXT NOT NULL,
	base_ref        TEXT NOT NULL,
	head_ref        TEXT NOT NULL,
	base_tip_sha    TEXT,
	merge_base_sha  TEXT,
	head_sha        TEXT,
	status          TEXT NOT NULL DEFAULT 'running'
		CHECK (status IN ('running', 'ok', 'failed')),
	cache_hit       INTEGER NOT NULL DEFAULT 0,
	extractor_version TEXT,
	artifact_id     INTEGER REFERENCES artifacts(id),
	created_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
	finished_at     TEXT
);
CREATE INDEX idx_runs_created_at ON runs (created_at DESC);
CREATE INDEX idx_runs_repo_root  ON runs (repo_root);
CREATE TABLE steps (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	run_id     INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
	name       TEXT NOT NULL,
	status     TEXT NOT NULL DEFAULT 'running'
		CHECK (status IN ('running', 'ok', 'failed')),
	started_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
	finished_at TEXT,
	duration_ms INTEGER,
	error      TEXT,
	UNIQUE (run_id, name)
);
CREATE INDEX idx_steps_run_id ON steps (run_id);
