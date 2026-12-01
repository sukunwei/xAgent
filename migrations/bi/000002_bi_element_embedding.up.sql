-- Retrieval index for semantic elements.
--
-- Deliberately a separate table from `embeddings`: the embedding dimension
-- follows the tenant's model, and the existing BM25 index is bound to the
-- knowledge_* columns of `embeddings`.
--
-- No HNSW index is created here. The dimension is not known at migration
-- time (it depends on the tenant's embedding model), so the index is built
-- during reindex with the dimension actually in use.

CREATE EXTENSION IF NOT EXISTS vector;
CREATE EXTENSION IF NOT EXISTS pg_search;

CREATE TABLE IF NOT EXISTS bi_element_embedding (
    id                BIGSERIAL    PRIMARY KEY,
    tenant_id         BIGINT       NOT NULL,
    source_id         VARCHAR(64)  NOT NULL,   -- "metric:<metric_id>" / "dimension:<dimension_id>"
    source_type       SMALLINT     NOT NULL,   -- 1 = metric, 2 = dimension
    content           TEXT         NOT NULL,   -- natural-language description
    embedding_model_id VARCHAR(64) NOT NULL,   -- vectors of different models must not mix
    dimension         INT          NOT NULL,
    embedding         halfvec,
    created_at        TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ  NOT NULL DEFAULT now(),
    CONSTRAINT uq_bi_element_embedding UNIQUE (source_id, source_type)
);
CREATE INDEX IF NOT EXISTS idx_bi_element_embedding_tenant ON bi_element_embedding (tenant_id);
CREATE INDEX IF NOT EXISTS idx_bi_element_embedding_model  ON bi_element_embedding (embedding_model_id);

-- BM25 (ParadeDB pg_search) index. The Chinese tokenizer matches the one
-- the knowledge embeddings table already uses.
CREATE INDEX IF NOT EXISTS bi_element_embedding_search_idx ON bi_element_embedding
    USING bm25 (id, tenant_id, content)
    WITH (key_field = 'id',
          text_fields = '{"content": {"tokenizer": {"type": "chinese_lindera"}}}');
