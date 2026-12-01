-- Rollback of the semantic-element retrieval index.
DROP INDEX IF EXISTS bi_element_embedding_search_idx;
DROP INDEX IF EXISTS idx_bi_element_embedding_model;
DROP INDEX IF EXISTS idx_bi_element_embedding_tenant;
DROP TABLE IF EXISTS bi_element_embedding;
