CREATE SCHEMA IF NOT EXISTS import_meta;

CREATE TABLE IF NOT EXISTS import_meta.migration_items (
    source_instance text NOT NULL,
    old_model text NOT NULL,
    old_id text NOT NULL,
    new_kind text NOT NULL,
    new_id bigint CHECK (new_id > 0) NOT NULL,
    input_hash text NOT NULL,
    disposition text NOT NULL,
    mapping_version text NOT NULL,
    PRIMARY KEY(source_instance, old_model, old_id, new_kind)
);

CREATE TABLE IF NOT EXISTS import_meta.legacy_artifacts (
    id bigint CHECK (id > 0) PRIMARY KEY,
    project_id bigint CHECK (project_id > 0) NOT NULL,
    target_id bigint CHECK (target_id > 0),
    asset_id bigint CHECK (asset_id > 0) NOT NULL,
    snapshot_known boolean NOT NULL DEFAULT false CHECK(NOT snapshot_known)
);

CREATE TABLE IF NOT EXISTS import_meta.term_base_merge_archive (
    original_term_id bigint CHECK (original_term_id > 0) PRIMARY KEY,
    original_term_base_id bigint CHECK (original_term_base_id > 0) NOT NULL,
    project_set_id bigint CHECK (project_set_id > 0) NOT NULL,
    original_project_id bigint CHECK (original_project_id > 0),
    retained_term_id bigint CHECK (retained_term_id > 0) NOT NULL,
    term_snapshot jsonb NOT NULL,
    reason text NOT NULL,
    archived_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS import_meta.translation_merge_archive (
    original_translation_id bigint CHECK (original_translation_id > 0) PRIMARY KEY,
    retained_translation_id bigint CHECK (retained_translation_id > 0) NOT NULL,
    project_id bigint CHECK (project_id > 0) NOT NULL,
    source_id bigint CHECK (source_id > 0) NOT NULL,
    target_id bigint CHECK (target_id > 0) NOT NULL,
    translation_snapshot jsonb NOT NULL,
    archived_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS import_meta.asset_origins (
    asset_id bigint CHECK (asset_id > 0) PRIMARY KEY,
    legacy_md5 text NOT NULL
);

CREATE TABLE IF NOT EXISTS import_meta.translation_history_origins (
    history_id bigint CHECK (history_id > 0) PRIMARY KEY,
    migration_ref jsonb NOT NULL
);

-- Evidence keeps historical identities after online objects are deleted. There are
-- deliberately no foreign keys to application tables and no runtime grants here.
