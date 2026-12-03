package types

import "time"

// The Chat BI semantic layer. These rows are the only place a metric's
// meaning, a dimension's value map and a datasource's credentials live; the
// question-answering pipeline reads them and never invents them.
//
// Every table carries tenant_id and every repository query filters on it.

// BI dialect names. Only PostgresDialect is implemented in the MVP; the
// others are placeholders that report a clear "not implemented" error rather
// than degrading into a wrong answer.
const (
	BiDialectPostgres   = "postgres"
	BiDialectMySQL      = "mysql"
	BiDialectClickHouse = "clickhouse"
)

// BI metric definition kinds.
const (
	// BiMetricTypeAtomic is a metric that aggregates a physical column.
	BiMetricTypeAtomic = "ATOMIC"
	// BiMetricTypeDerived is a metric computed from other metrics.
	BiMetricTypeDerived = "DERIVED"

	// BiDefineTypeMeasure aggregates the expression named by agg.
	BiDefineTypeMeasure = "MEASURE"
	// BiDefineTypeMetric composes other metrics; no outer aggregation.
	BiDefineTypeMetric = "METRIC"
)

// BI dimension kinds.
const (
	BiDimTypeCategorical   = "categorical"
	BiDimTypeTime          = "time"
	BiDimTypePartitionTime = "partition_time"
	BiDimTypePrimaryKey    = "primary_key"
)

// BI semantic types.
const (
	BiSemanticTypeCategory = "CATEGORY"
	BiSemanticTypeDate     = "DATE"
	BiSemanticTypeNumber   = "NUMBER"
)

// BiStatusActive marks a row the question-answering path may use.
const BiStatusActive = "active"

// BiDatasource is one connection to an external business database.
type BiDatasource struct {
	ID       string `json:"id"        gorm:"type:varchar(36);primaryKey"`
	TenantID uint64 `json:"tenant_id" gorm:"not null"`
	Name     string `json:"name"      gorm:"type:varchar(128);not null"`
	// Dialect selects the SQL renderer. Postgres is the only implemented one.
	Dialect string `json:"dialect"     gorm:"type:varchar(32);not null;default:'postgres'"`
	Host    string `json:"host"        gorm:"type:varchar(255);not null"`
	Port    int    `json:"port"        gorm:"not null;default:5432"`
	DbName  string `json:"db_name"     gorm:"type:varchar(128);not null"`
	// Username is the login of the read-only business database account.
	Username string `json:"username" gorm:"type:varchar(128);not null"`
	// PasswordEncrypted holds the AES-GCM ciphertext. It never leaves the
	// server: the JSON tag keeps it out of every API response.
	PasswordEncrypted string `json:"-"                     gorm:"type:text;not null"`
	SSLMode           string `json:"ssl_mode"               gorm:"type:varchar(16);not null;default:'require'"`
	// AllowedSchemas lists the schemas a query may reach. The connection sets
	// search_path to exactly one of them per query.
	AllowedSchemas JSON       `json:"allowed_schemas" gorm:"type:jsonb;not null"`
	Status         string     `json:"status"          gorm:"type:varchar(32);not null;default:'active'"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	DeletedAt      *time.Time `json:"deleted_at,omitempty"`
}

// TableName pins the table name so GORM's pluralisation never guesses.
func (BiDatasource) TableName() string { return "bi_datasource" }

// BiDataset is one semantic model: a queryable business subject bound to a
// physical table.
type BiDataset struct {
	ID           string `json:"id"           gorm:"type:varchar(36);primaryKey"`
	TenantID     uint64 `json:"tenant_id"    gorm:"not null"`
	DatasourceID string `json:"datasource_id" gorm:"type:varchar(36);not null"`

	Name        string `json:"name"        gorm:"type:varchar(128);not null"`
	BizName     string `json:"biz_name"    gorm:"type:varchar(128);not null"`
	Domain      string `json:"domain"      gorm:"type:varchar(128);not null;default:''"`
	Description string `json:"description" gorm:"type:text;not null;default:''"`

	// ModelType is "table_query" in the MVP; a logical model would need
	// "sql_query", which the MVP does not accept.
	ModelType string `json:"model_type" gorm:"type:varchar(16);not null;default:'table_query'"`
	// PhysicalTable is the unqualified table name. The connection decides
	// the schema through search_path, because the shared SQL validator
	// refuses schema-qualified table names.
	PhysicalTable string `json:"table_name"  gorm:"column:table_name;type:varchar(255);not null"`
	SchemaName    string `json:"schema_name" gorm:"type:varchar(64);not null;default:'public'"`

	PrimaryKeys        JSON   `json:"primary_keys"          gorm:"type:jsonb;not null"`
	PartitionTimeField string `json:"partition_time_field" gorm:"type:varchar(128);not null;default:''"`
	// DefaultTimeRange is injected when a question carries no time condition.
	DefaultTimeRange JSON `json:"default_time_range" gorm:"type:jsonb;not null"`

	RowLimit  int        `json:"row_limit"  gorm:"not null;default:1000"`
	Status    string     `json:"status"     gorm:"type:varchar(32);not null;default:'active'"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	DeletedAt *time.Time `json:"deleted_at,omitempty"`
}

// TableName pins the table name so GORM's pluralisation never guesses.
func (BiDataset) TableName() string { return "bi_dataset" }

// BiMetric is the single source of truth for what a number means.
type BiMetric struct {
	ID        string `json:"id"         gorm:"type:varchar(36);primaryKey"`
	TenantID  uint64 `json:"tenant_id"  gorm:"not null"`
	DatasetID string `json:"dataset_id" gorm:"type:varchar(36);not null"`

	Name        string `json:"name"        gorm:"type:varchar(128);not null"`
	BizName     string `json:"biz_name"    gorm:"type:varchar(128);not null"`
	Description string `json:"description" gorm:"type:text;not null;default:''"`

	// MetricType is ATOMIC or DERIVED; DefineType is MEASURE or METRIC.
	MetricType string `json:"metric_type" gorm:"type:varchar(16);not null;default:'ATOMIC'"`
	DefineType string `json:"define_type" gorm:"type:varchar(16);not null;default:'MEASURE'"`
	// Agg is the aggregation of a MEASURE. A METRIC carries none.
	Agg string `json:"agg" gorm:"type:varchar(32);not null;default:'SUM'"`
	// Expr is the physical expression of a MEASURE, or the metric expression
	// of a METRIC. It never contains an aggregation.
	Expr string `json:"expr" gorm:"type:text;not null"`
	// FilterSQL is the metric's scope. It is applied once, and only when
	// every measure in the query carries the same one.
	FilterSQL string `json:"filter_sql" gorm:"type:text;not null;default:''"`

	Unit             string `json:"unit"         gorm:"type:varchar(32);not null;default:''"`
	DataFormat       string `json:"data_format"  gorm:"type:varchar(64);not null;default:''"`
	Alias            JSON   `json:"alias"        gorm:"type:jsonb;not null"`
	RelateDimensions JSON   `json:"relate_dimensions" gorm:"type:jsonb;not null"`
	SortOrder        int    `json:"sort_order"   gorm:"not null;default:0"`

	// Ratio fields are reserved for a later phase. The MVP neither reads nor
	// renders them, and a question about year-over-year is answered with a
	// clarification instead of a number.
	RatioType        string `json:"ratio_type"         gorm:"type:varchar(16);not null;default:''"`
	RatioBaseMetric  string `json:"ratio_base_metric"  gorm:"type:varchar(128);not null;default:''"`
	RatioGranularity string `json:"ratio_granularity"  gorm:"type:varchar(16);not null;default:''"`

	Status    string     `json:"status"    gorm:"type:varchar(32);not null;default:'active'"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	DeletedAt *time.Time `json:"deleted_at,omitempty"`
}

// TableName pins the table name so GORM's pluralisation never guesses.
func (BiMetric) TableName() string { return "bi_metric" }

// BiDimension is a groupable field, with the value map that turns what a
// user said into the value stored in the physical table.
type BiDimension struct {
	ID        string `json:"id"         gorm:"type:varchar(36);primaryKey"`
	TenantID  uint64 `json:"tenant_id"  gorm:"not null"`
	DatasetID string `json:"dataset_id" gorm:"type:varchar(36);not null"`

	Name        string `json:"name"        gorm:"type:varchar(128);not null"`
	BizName     string `json:"biz_name"    gorm:"type:varchar(128);not null"`
	Description string `json:"description" gorm:"type:text;not null;default:''"`

	// DimType is categorical, time, partition_time or primary_key.
	DimType string `json:"dim_type" gorm:"type:varchar(32);not null;default:'categorical'"`
	// SemanticType is CATEGORY, DATE or NUMBER.
	SemanticType string `json:"semantic_type" gorm:"type:varchar(32);not null;default:'CATEGORY'"`
	// Expr is the physical expression, for example "region_code".
	Expr string `json:"expr" gorm:"type:text;not null"`
	// DataType is the physical type, for example "varchar" or "date".
	DataType string `json:"data_type" gorm:"type:varchar(32);not null;default:''"`
	// TimeGranularity is day, week, month, quarter or year for a time dimension.
	TimeGranularity string `json:"time_granularity" gorm:"type:varchar(16);not null;default:''"`
	IsPrimary       bool   `json:"is_primary"       gorm:"not null;default:false"`

	Alias JSON `json:"alias" gorm:"type:jsonb;not null"`
	// ValueMap maps what a user may say to the physical value. An array value
	// means "alias"; its first entry is the physical value.
	ValueMap JSON `json:"value_map" gorm:"type:jsonb;not null"`
	// DefaultValues are the values used when a question names no value.
	DefaultValues JSON `json:"default_values" gorm:"type:jsonb;not null"`

	SortOrder int        `json:"sort_order" gorm:"not null;default:0"`
	Status    string     `json:"status"     gorm:"type:varchar(32);not null;default:'active'"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	DeletedAt *time.Time `json:"deleted_at,omitempty"`
}

// TableName pins the table name so GORM's pluralisation never guesses.
func (BiDimension) TableName() string { return "bi_dimension" }

// BiRelation is the truth source for a later phase's cross-dataset JOIN. The
// MVP stores it but never reads it while answering a question.
type BiRelation struct {
	ID            string `json:"id"         gorm:"type:varchar(36);primaryKey"`
	TenantID      uint64 `json:"tenant_id"  gorm:"not null"`
	FromDatasetID string `json:"from_dataset_id" gorm:"type:varchar(36);not null"`
	ToDatasetID   string `json:"to_dataset_id"   gorm:"type:varchar(36);not null"`
	// JoinType is inner join, left join or right join.
	JoinType string `json:"join_type" gorm:"type:varchar(16);not null;default:'inner join'"`
	// JoinConditions is a list of {"leftField","operator","rightField"}.
	JoinConditions JSON       `json:"join_conditions" gorm:"type:jsonb;not null"`
	Description    string     `json:"description"     gorm:"type:text;not null;default:''"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	DeletedAt      *time.Time `json:"deleted_at,omitempty"`
}

// TableName pins the table name so GORM's pluralisation never guesses.
func (BiRelation) TableName() string { return "bi_relation" }

// Bi element source types stored in bi_element_embedding.
const (
	BiElementSourceTypeMetric    int16 = 1
	BiElementSourceTypeDimension int16 = 2
)

// BiElementEmbedding is the retrieval index row for one semantic element.
//
// It is a separate table from the knowledge embeddings because the vector
// dimension follows the tenant's embedding model, and because the existing
// BM25 index is bound to the knowledge_* columns of that table.
type BiElementEmbedding struct {
	ID       int64  `json:"id"         gorm:"primaryKey;autoIncrement"`
	TenantID uint64 `json:"tenant_id"  gorm:"not null"`
	// SourceID is "metric:<id>" or "dimension:<id>".
	SourceID string `json:"source_id"   gorm:"type:varchar(64);not null"`
	// SourceType is 1 for a metric, 2 for a dimension.
	SourceType int16 `json:"source_type" gorm:"not null"`
	// Content is the natural-language description used for both BM25 and
	// vector retrieval.
	Content string `json:"content" gorm:"type:text;not null"`
	// EmbeddingModelID records which model produced the vector. Vectors from
	// different models are not comparable, so a model change invalidates
	// them rather than silently scoring nonsense.
	EmbeddingModelID string `json:"embedding_model_id" gorm:"type:varchar(64);not null"`
	// Dimension is the vector width, used to pick the right index.
	Dimension int `json:"dimension" gorm:"not null"`
	// Embedding is the vector itself.
	Embedding any       `json:"-" gorm:"type:halfvec"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName pins the table name so GORM's pluralisation never guesses.
func (BiElementEmbedding) TableName() string { return "bi_element_embedding" }
