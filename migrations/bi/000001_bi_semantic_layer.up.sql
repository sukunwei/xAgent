-- Chat BI semantic layer.
--
-- These tables live in their own migration directory (migrations/bi/) with
-- their own version table (bi_schema_migrations). They are deliberately NOT
-- part of migrations/versioned/: the upstream directory is loaded as one
-- unit by golang-migrate, and a version number that collides with an
-- upstream migration would make the whole application fail to migrate.
--
-- Every table carries tenant_id. The BI module reads and writes through a
-- repository that always filters on it.

-- Datasource: one connection to an external business database. Several
-- datasets may share one datasource.
CREATE TABLE IF NOT EXISTS bi_datasource (
    id                VARCHAR(36)  PRIMARY KEY,
    tenant_id         BIGINT       NOT NULL,
    name              VARCHAR(128) NOT NULL,
    dialect           VARCHAR(32)  NOT NULL DEFAULT 'postgres',  -- postgres | mysql | clickhouse
    host              VARCHAR(255) NOT NULL,
    port              INT          NOT NULL DEFAULT 5432,
    db_name           VARCHAR(128) NOT NULL,
    username          VARCHAR(128) NOT NULL,
    password_encrypted TEXT        NOT NULL,  -- utils.EncryptAESGCM(pw, utils.GetAESKey())
    ssl_mode          VARCHAR(16)  NOT NULL DEFAULT 'require',   -- disable | require | verify-full
    allowed_schemas   JSONB        NOT NULL DEFAULT '["public"]'::jsonb,
        -- Schemas a query may reach. Physical SQL always uses unqualified
        -- names and the connection sets search_path to exactly one of them.
    status            VARCHAR(32)  NOT NULL DEFAULT 'active',     -- active | inactive
    created_at        TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ  NOT NULL DEFAULT now(),
    deleted_at        TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_bi_datasource_tenant ON bi_datasource (tenant_id) WHERE deleted_at IS NULL;

-- Dataset: one semantic model, bound to one physical table of one datasource.
CREATE TABLE IF NOT EXISTS bi_dataset (
    id                   VARCHAR(36)  PRIMARY KEY,
    tenant_id            BIGINT       NOT NULL,
    datasource_id        VARCHAR(36)  NOT NULL,

    name                 VARCHAR(128) NOT NULL,
    biz_name             VARCHAR(128) NOT NULL,
    domain               VARCHAR(128),
    description          TEXT,

    model_type           VARCHAR(16)  NOT NULL DEFAULT 'table_query',
    table_name           VARCHAR(255) NOT NULL,          -- unqualified table name
    schema_name          VARCHAR(64)  NOT NULL DEFAULT 'public',

    primary_keys         JSONB        NOT NULL DEFAULT '[]'::jsonb,
    partition_time_field VARCHAR(128),
    default_time_range   JSONB        NOT NULL DEFAULT '{}'::jsonb,
        -- {"agg":{"start":"-30d","end":"now"},"detail":{"start":"-7d","end":"now"}}

    row_limit            INT          NOT NULL DEFAULT 1000,
    status               VARCHAR(32)  NOT NULL DEFAULT 'active',
    created_at           TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ  NOT NULL DEFAULT now(),
    deleted_at           TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_bi_dataset_tenant_biz
    ON bi_dataset (tenant_id, biz_name) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_bi_dataset_tenant ON bi_dataset (tenant_id) WHERE deleted_at IS NULL;

-- Metric: the single source of truth for an aggregation's meaning.
CREATE TABLE IF NOT EXISTS bi_metric (
    id                VARCHAR(36)  PRIMARY KEY,
    tenant_id         BIGINT       NOT NULL,
    dataset_id        VARCHAR(36)  NOT NULL,

    name              VARCHAR(128) NOT NULL,
    biz_name          VARCHAR(128) NOT NULL,
    description       TEXT,

    metric_type       VARCHAR(16)  NOT NULL DEFAULT 'ATOMIC',   -- ATOMIC | DERIVED
    define_type       VARCHAR(16)  NOT NULL DEFAULT 'MEASURE',  -- MEASURE | METRIC
    agg               VARCHAR(32)  NOT NULL DEFAULT 'SUM',
    expr              TEXT         NOT NULL,
    filter_sql        TEXT,
    unit              VARCHAR(32),
    data_format       VARCHAR(64),

    alias             JSONB        NOT NULL DEFAULT '[]'::jsonb,
    relate_dimensions JSONB        NOT NULL DEFAULT '[]'::jsonb,
    sort_order        INT          NOT NULL DEFAULT 0,

    -- Kept for a later phase. The MVP neither reads nor renders them.
    ratio_type        VARCHAR(16),
    ratio_base_metric VARCHAR(128),
    ratio_granularity VARCHAR(16),

    status            VARCHAR(32)  NOT NULL DEFAULT 'active',
    created_at        TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ  NOT NULL DEFAULT now(),
    deleted_at        TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_bi_metric_dataset_biz
    ON bi_metric (tenant_id, dataset_id, biz_name) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_bi_metric_dataset ON bi_metric (dataset_id) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_bi_metric_tenant  ON bi_metric (tenant_id)  WHERE deleted_at IS NULL;

-- Dimension: a groupable field, with the value map that turns what a user
-- said into the value stored in the physical table.
CREATE TABLE IF NOT EXISTS bi_dimension (
    id               VARCHAR(36)  PRIMARY KEY,
    tenant_id        BIGINT       NOT NULL,
    dataset_id       VARCHAR(36)  NOT NULL,

    name             VARCHAR(128) NOT NULL,
    biz_name         VARCHAR(128) NOT NULL,
    description      TEXT,

    dim_type         VARCHAR(32)  NOT NULL DEFAULT 'categorical',
        -- categorical | time | partition_time | primary_key
    semantic_type    VARCHAR(32)  NOT NULL DEFAULT 'CATEGORY',  -- CATEGORY | DATE | NUMBER
    expr             TEXT         NOT NULL,
    data_type        VARCHAR(32),
    time_granularity VARCHAR(16),
    is_primary       BOOLEAN      NOT NULL DEFAULT false,

    alias            JSONB        NOT NULL DEFAULT '[]'::jsonb,
    value_map        JSONB        NOT NULL DEFAULT '{}'::jsonb,
        -- {"華北":["north","華北區"],"north":"north"}
    default_values   JSONB        NOT NULL DEFAULT '[]'::jsonb,

    sort_order       INT          NOT NULL DEFAULT 0,
    status           VARCHAR(32)  NOT NULL DEFAULT 'active',
    created_at       TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ  NOT NULL DEFAULT now(),
    deleted_at       TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_bi_dimension_dataset_biz
    ON bi_dimension (tenant_id, dataset_id, biz_name) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_bi_dimension_dataset ON bi_dimension (dataset_id) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_bi_dimension_tenant  ON bi_dimension (tenant_id)  WHERE deleted_at IS NULL;

-- Relation: the truth source for a later phase's cross-dataset JOIN. The MVP
-- stores it but never reads it while answering a question.
CREATE TABLE IF NOT EXISTS bi_relation (
    id              VARCHAR(36)  PRIMARY KEY,
    tenant_id       BIGINT       NOT NULL,
    from_dataset_id VARCHAR(36)  NOT NULL,
    to_dataset_id   VARCHAR(36)  NOT NULL,
    join_type       VARCHAR(16)  NOT NULL DEFAULT 'inner join',
    join_conditions JSONB        NOT NULL DEFAULT '[]'::jsonb,
        -- [{"leftField":"orders.customer_id","operator":"=","rightField":"customers.id"}]
    description     TEXT,
    created_at      TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ  NOT NULL DEFAULT now(),
    deleted_at      TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_bi_relation_from ON bi_relation (from_dataset_id);
CREATE INDEX IF NOT EXISTS idx_bi_relation_to   ON bi_relation (to_dataset_id);
