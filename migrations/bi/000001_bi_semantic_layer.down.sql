-- Rollback of the Chat BI semantic layer. The tables are independent of
-- upstream tables, so dropping them cannot affect the rest of WeKnora.
DROP INDEX IF EXISTS idx_bi_relation_to;
DROP INDEX IF EXISTS idx_bi_relation_from;
DROP TABLE IF EXISTS bi_relation;

DROP INDEX IF EXISTS idx_bi_dimension_tenant;
DROP INDEX IF EXISTS idx_bi_dimension_dataset;
DROP INDEX IF EXISTS uq_bi_dimension_dataset_biz;
DROP TABLE IF EXISTS bi_dimension;

DROP INDEX IF EXISTS idx_bi_metric_tenant;
DROP INDEX IF EXISTS idx_bi_metric_dataset;
DROP INDEX IF EXISTS uq_bi_metric_dataset_biz;
DROP TABLE IF EXISTS bi_metric;

DROP INDEX IF EXISTS idx_bi_dataset_tenant;
DROP INDEX IF EXISTS uq_bi_dataset_tenant_biz;
DROP TABLE IF EXISTS bi_dataset;

DROP INDEX IF EXISTS idx_bi_datasource_tenant;
DROP TABLE IF EXISTS bi_datasource;
