package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// BiSemanticLayerRepository stores the Chat BI semantic layer.
//
// Every statement filters on tenant_id. A row belonging to another tenant is
// invisible here, which is what makes a cross-tenant request read as "not
// found" rather than as a leak.
type BiSemanticLayerRepository struct {
	db *gorm.DB
}

// NewBiSemanticLayerRepository creates a repository backed by GORM.
func NewBiSemanticLayerRepository(db *gorm.DB) interfaces.BiSemanticLayerRepository {
	return &BiSemanticLayerRepository{db: db}
}

// biScope returns the query scoped to one tenant and the rows that are not
// soft-deleted.
func biScope(db *gorm.DB, tenantID uint64) *gorm.DB {
	return db.Where("tenant_id = ?", tenantID).Where("deleted_at IS NULL")
}

// CreateDatasource inserts a datasource row.
func (r *BiSemanticLayerRepository) CreateDatasource(ctx context.Context, row *types.BiDatasource) error {
	if row == nil {
		return errors.New("bi datasource row is nil")
	}
	if row.ID == "" {
		row.ID = uuid.NewString()
	}
	applyBiDatasourceDefaults(row)
	if err := r.db.WithContext(ctx).Create(row).Error; err != nil {
		return fmt.Errorf("create bi datasource: %w", err)
	}
	return nil
}

// applyBiDatasourceDefaults fills the columns the database declares NOT NULL
// with a default, so a caller that left them empty does not violate the
// constraint.
func applyBiDatasourceDefaults(row *types.BiDatasource) {
	if row.Dialect == "" {
		row.Dialect = types.BiDialectPostgres
	}
	if row.Port == 0 {
		row.Port = 5432
	}
	if row.SSLMode == "" {
		row.SSLMode = "require"
	}
	if len(row.AllowedSchemas) == 0 {
		row.AllowedSchemas = types.JSON(`["public"]`)
	}
	if row.Status == "" {
		row.Status = types.BiStatusActive
	}
}

// GetDatasource returns the row, or nil when it does not exist for the tenant.
func (r *BiSemanticLayerRepository) GetDatasource(
	ctx context.Context, tenantID uint64, id string,
) (*types.BiDatasource, error) {
	var row types.BiDatasource
	err := biScope(r.db.WithContext(ctx).Model(&types.BiDatasource{}), tenantID).
		Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get bi datasource: %w", err)
	}
	return &row, nil
}

// ListDatasources returns every datasource of the tenant.
func (r *BiSemanticLayerRepository) ListDatasources(
	ctx context.Context, tenantID uint64,
) ([]*types.BiDatasource, error) {
	var rows []*types.BiDatasource
	err := biScope(r.db.WithContext(ctx).Model(&types.BiDatasource{}), tenantID).
		Order("created_at DESC").Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("list bi datasources: %w", err)
	}
	return rows, nil
}

// UpdateDatasource writes the mutable fields of a datasource.
func (r *BiSemanticLayerRepository) UpdateDatasource(
	ctx context.Context, tenantID uint64, row *types.BiDatasource,
) error {
	if row == nil {
		return errors.New("bi datasource row is nil")
	}
	updates := map[string]interface{}{
		"name":       row.Name,
		"dialect":    row.Dialect,
		"host":       row.Host,
		"port":       row.Port,
		"db_name":    row.DbName,
		"username":   row.Username,
		"ssl_mode":   row.SSLMode,
		"status":     row.Status,
		"updated_at": time.Now(),
	}
	if len(row.AllowedSchemas) > 0 {
		updates["allowed_schemas"] = row.AllowedSchemas
	}
	// An empty ciphertext means "keep the stored password"; the API never
	// sends the plaintext back.
	if row.PasswordEncrypted != "" {
		updates["password_encrypted"] = row.PasswordEncrypted
	}
	res := biScope(r.db.WithContext(ctx).Model(&types.BiDatasource{}), tenantID).
		Where("id = ?", row.ID).Updates(updates)
	if res.Error != nil {
		return fmt.Errorf("update bi datasource: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// DeleteDatasource soft-deletes a datasource.
func (r *BiSemanticLayerRepository) DeleteDatasource(ctx context.Context, tenantID uint64, id string) error {
	now := time.Now()
	res := biScope(r.db.WithContext(ctx).Model(&types.BiDatasource{}), tenantID).
		Where("id = ?", id).
		Updates(map[string]interface{}{"deleted_at": now, "updated_at": now})
	if res.Error != nil {
		return fmt.Errorf("delete bi datasource: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// CreateDataset inserts a dataset row.
func (r *BiSemanticLayerRepository) CreateDataset(ctx context.Context, row *types.BiDataset) error {
	if row == nil {
		return errors.New("bi dataset row is nil")
	}
	if row.ID == "" {
		row.ID = uuid.NewString()
	}
	applyBiDatasetDefaults(row)
	if err := r.db.WithContext(ctx).Create(row).Error; err != nil {
		return fmt.Errorf("create bi dataset: %w", err)
	}
	return nil
}

func applyBiDatasetDefaults(row *types.BiDataset) {
	if row.ModelType == "" {
		row.ModelType = "table_query"
	}
	if row.SchemaName == "" {
		row.SchemaName = "public"
	}
	if len(row.PrimaryKeys) == 0 {
		row.PrimaryKeys = types.JSON(`[]`)
	}
	if len(row.DefaultTimeRange) == 0 {
		row.DefaultTimeRange = types.JSON(`{}`)
	}
	if row.RowLimit == 0 {
		row.RowLimit = 1000
	}
	if row.Status == "" {
		row.Status = types.BiStatusActive
	}
}

// GetDataset returns the row, or nil when it does not exist for the tenant.
func (r *BiSemanticLayerRepository) GetDataset(
	ctx context.Context, tenantID uint64, id string,
) (*types.BiDataset, error) {
	var row types.BiDataset
	err := biScope(r.db.WithContext(ctx).Model(&types.BiDataset{}), tenantID).
		Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get bi dataset: %w", err)
	}
	return &row, nil
}

// ListDatasets returns every dataset of the tenant.
func (r *BiSemanticLayerRepository) ListDatasets(
	ctx context.Context, tenantID uint64,
) ([]*types.BiDataset, error) {
	var rows []*types.BiDataset
	err := biScope(r.db.WithContext(ctx).Model(&types.BiDataset{}), tenantID).
		Order("created_at DESC").Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("list bi datasets: %w", err)
	}
	return rows, nil
}

// UpdateDataset writes the mutable fields of a dataset.
func (r *BiSemanticLayerRepository) UpdateDataset(
	ctx context.Context, tenantID uint64, row *types.BiDataset,
) error {
	if row == nil {
		return errors.New("bi dataset row is nil")
	}
	updates := map[string]interface{}{
		"datasource_id":        row.DatasourceID,
		"name":                 row.Name,
		"biz_name":             row.BizName,
		"domain":               row.Domain,
		"description":          row.Description,
		"model_type":           row.ModelType,
		"table_name":           row.PhysicalTable,
		"schema_name":          row.SchemaName,
		"partition_time_field": row.PartitionTimeField,
		"row_limit":            row.RowLimit,
		"status":               row.Status,
		"updated_at":           time.Now(),
	}
	if len(row.PrimaryKeys) > 0 {
		updates["primary_keys"] = row.PrimaryKeys
	}
	if len(row.DefaultTimeRange) > 0 {
		updates["default_time_range"] = row.DefaultTimeRange
	}
	res := biScope(r.db.WithContext(ctx).Model(&types.BiDataset{}), tenantID).
		Where("id = ?", row.ID).Updates(updates)
	if res.Error != nil {
		return fmt.Errorf("update bi dataset: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// DeleteDataset soft-deletes a dataset.
func (r *BiSemanticLayerRepository) DeleteDataset(ctx context.Context, tenantID uint64, id string) error {
	now := time.Now()
	res := biScope(r.db.WithContext(ctx).Model(&types.BiDataset{}), tenantID).
		Where("id = ?", id).
		Updates(map[string]interface{}{"deleted_at": now, "updated_at": now})
	if res.Error != nil {
		return fmt.Errorf("delete bi dataset: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// CountActiveDatasets counts the tenant's usable semantic models.
func (r *BiSemanticLayerRepository) CountActiveDatasets(ctx context.Context, tenantID uint64) (int64, error) {
	var count int64
	err := biScope(r.db.WithContext(ctx).Model(&types.BiDataset{}), tenantID).
		Where("status = ?", types.BiStatusActive).Count(&count).Error
	if err != nil {
		return 0, fmt.Errorf("count bi datasets: %w", err)
	}
	return count, nil
}

// CreateMetric inserts a metric row.
func (r *BiSemanticLayerRepository) CreateMetric(ctx context.Context, row *types.BiMetric) error {
	if row == nil {
		return errors.New("bi metric row is nil")
	}
	if row.ID == "" {
		row.ID = uuid.NewString()
	}
	applyBiMetricDefaults(row)
	if err := r.db.WithContext(ctx).Create(row).Error; err != nil {
		return fmt.Errorf("create bi metric: %w", err)
	}
	return nil
}

func applyBiMetricDefaults(row *types.BiMetric) {
	if row.MetricType == "" {
		row.MetricType = types.BiMetricTypeAtomic
	}
	if row.DefineType == "" {
		row.DefineType = types.BiDefineTypeMeasure
	}
	if row.Agg == "" {
		row.Agg = "SUM"
	}
	if len(row.Alias) == 0 {
		row.Alias = types.JSON(`[]`)
	}
	if len(row.RelateDimensions) == 0 {
		row.RelateDimensions = types.JSON(`[]`)
	}
	if row.Status == "" {
		row.Status = types.BiStatusActive
	}
}

// GetMetric returns the row, or nil when it does not exist for the tenant.
func (r *BiSemanticLayerRepository) GetMetric(
	ctx context.Context, tenantID uint64, id string,
) (*types.BiMetric, error) {
	var row types.BiMetric
	err := biScope(r.db.WithContext(ctx).Model(&types.BiMetric{}), tenantID).
		Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get bi metric: %w", err)
	}
	return &row, nil
}

// ListMetrics returns the metrics of one dataset.
func (r *BiSemanticLayerRepository) ListMetrics(
	ctx context.Context, tenantID uint64, datasetID string,
) ([]*types.BiMetric, error) {
	var rows []*types.BiMetric
	err := biScope(r.db.WithContext(ctx).Model(&types.BiMetric{}), tenantID).
		Where("dataset_id = ?", datasetID).
		Order("sort_order ASC, created_at ASC").Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("list bi metrics: %w", err)
	}
	return rows, nil
}

// UpdateMetric writes the mutable fields of a metric.
func (r *BiSemanticLayerRepository) UpdateMetric(
	ctx context.Context, tenantID uint64, row *types.BiMetric,
) error {
	if row == nil {
		return errors.New("bi metric row is nil")
	}
	updates := map[string]interface{}{
		"name":              row.Name,
		"biz_name":          row.BizName,
		"description":       row.Description,
		"metric_type":       row.MetricType,
		"define_type":       row.DefineType,
		"agg":               row.Agg,
		"expr":              row.Expr,
		"filter_sql":        row.FilterSQL,
		"unit":              row.Unit,
		"data_format":       row.DataFormat,
		"sort_order":        row.SortOrder,
		"ratio_type":        row.RatioType,
		"ratio_base_metric": row.RatioBaseMetric,
		"ratio_granularity": row.RatioGranularity,
		"status":            row.Status,
		"updated_at":        time.Now(),
	}
	if len(row.Alias) > 0 {
		updates["alias"] = row.Alias
	}
	if len(row.RelateDimensions) > 0 {
		updates["relate_dimensions"] = row.RelateDimensions
	}
	res := biScope(r.db.WithContext(ctx).Model(&types.BiMetric{}), tenantID).
		Where("id = ?", row.ID).Updates(updates)
	if res.Error != nil {
		return fmt.Errorf("update bi metric: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// DeleteMetric soft-deletes a metric.
func (r *BiSemanticLayerRepository) DeleteMetric(ctx context.Context, tenantID uint64, id string) error {
	now := time.Now()
	res := biScope(r.db.WithContext(ctx).Model(&types.BiMetric{}), tenantID).
		Where("id = ?", id).
		Updates(map[string]interface{}{"deleted_at": now, "updated_at": now})
	if res.Error != nil {
		return fmt.Errorf("delete bi metric: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// CreateDimension inserts a dimension row.
func (r *BiSemanticLayerRepository) CreateDimension(ctx context.Context, row *types.BiDimension) error {
	if row == nil {
		return errors.New("bi dimension row is nil")
	}
	if row.ID == "" {
		row.ID = uuid.NewString()
	}
	applyBiDimensionDefaults(row)
	if err := r.db.WithContext(ctx).Create(row).Error; err != nil {
		return fmt.Errorf("create bi dimension: %w", err)
	}
	return nil
}

func applyBiDimensionDefaults(row *types.BiDimension) {
	if row.DimType == "" {
		row.DimType = types.BiDimTypeCategorical
	}
	if row.SemanticType == "" {
		row.SemanticType = types.BiSemanticTypeCategory
	}
	if len(row.Alias) == 0 {
		row.Alias = types.JSON(`[]`)
	}
	if len(row.ValueMap) == 0 {
		row.ValueMap = types.JSON(`{}`)
	}
	if len(row.DefaultValues) == 0 {
		row.DefaultValues = types.JSON(`[]`)
	}
	if row.Status == "" {
		row.Status = types.BiStatusActive
	}
}

// GetDimension returns the row, or nil when it does not exist for the tenant.
func (r *BiSemanticLayerRepository) GetDimension(
	ctx context.Context, tenantID uint64, id string,
) (*types.BiDimension, error) {
	var row types.BiDimension
	err := biScope(r.db.WithContext(ctx).Model(&types.BiDimension{}), tenantID).
		Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get bi dimension: %w", err)
	}
	return &row, nil
}

// ListDimensions returns the dimensions of one dataset.
func (r *BiSemanticLayerRepository) ListDimensions(
	ctx context.Context, tenantID uint64, datasetID string,
) ([]*types.BiDimension, error) {
	var rows []*types.BiDimension
	err := biScope(r.db.WithContext(ctx).Model(&types.BiDimension{}), tenantID).
		Where("dataset_id = ?", datasetID).
		Order("sort_order ASC, created_at ASC").Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("list bi dimensions: %w", err)
	}
	return rows, nil
}

// UpdateDimension writes the mutable fields of a dimension.
func (r *BiSemanticLayerRepository) UpdateDimension(
	ctx context.Context, tenantID uint64, row *types.BiDimension,
) error {
	if row == nil {
		return errors.New("bi dimension row is nil")
	}
	updates := map[string]interface{}{
		"name":             row.Name,
		"biz_name":         row.BizName,
		"description":      row.Description,
		"dim_type":         row.DimType,
		"semantic_type":    row.SemanticType,
		"expr":             row.Expr,
		"data_type":        row.DataType,
		"time_granularity": row.TimeGranularity,
		"is_primary":       row.IsPrimary,
		"sort_order":       row.SortOrder,
		"status":           row.Status,
		"updated_at":       time.Now(),
	}
	if len(row.Alias) > 0 {
		updates["alias"] = row.Alias
	}
	if len(row.ValueMap) > 0 {
		updates["value_map"] = row.ValueMap
	}
	if len(row.DefaultValues) > 0 {
		updates["default_values"] = row.DefaultValues
	}
	res := biScope(r.db.WithContext(ctx).Model(&types.BiDimension{}), tenantID).
		Where("id = ?", row.ID).Updates(updates)
	if res.Error != nil {
		return fmt.Errorf("update bi dimension: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// DeleteDimension soft-deletes a dimension.
func (r *BiSemanticLayerRepository) DeleteDimension(ctx context.Context, tenantID uint64, id string) error {
	now := time.Now()
	res := biScope(r.db.WithContext(ctx).Model(&types.BiDimension{}), tenantID).
		Where("id = ?", id).
		Updates(map[string]interface{}{"deleted_at": now, "updated_at": now})
	if res.Error != nil {
		return fmt.Errorf("delete bi dimension: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// CreateRelation inserts a relation row.
func (r *BiSemanticLayerRepository) CreateRelation(ctx context.Context, row *types.BiRelation) error {
	if row == nil {
		return errors.New("bi relation row is nil")
	}
	if row.ID == "" {
		row.ID = uuid.NewString()
	}
	if row.JoinType == "" {
		row.JoinType = "inner join"
	}
	if len(row.JoinConditions) == 0 {
		row.JoinConditions = types.JSON(`[]`)
	}
	if err := r.db.WithContext(ctx).Create(row).Error; err != nil {
		return fmt.Errorf("create bi relation: %w", err)
	}
	return nil
}

// GetRelation returns the row, or nil when it does not exist for the tenant.
func (r *BiSemanticLayerRepository) GetRelation(
	ctx context.Context, tenantID uint64, id string,
) (*types.BiRelation, error) {
	var row types.BiRelation
	err := biScope(r.db.WithContext(ctx).Model(&types.BiRelation{}), tenantID).
		Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get bi relation: %w", err)
	}
	return &row, nil
}

// ListRelations returns the relations touching one dataset.
func (r *BiSemanticLayerRepository) ListRelations(
	ctx context.Context, tenantID uint64, datasetID string,
) ([]*types.BiRelation, error) {
	var rows []*types.BiRelation
	err := biScope(r.db.WithContext(ctx).Model(&types.BiRelation{}), tenantID).
		Where("from_dataset_id = ? OR to_dataset_id = ?", datasetID, datasetID).
		Order("created_at ASC").Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("list bi relations: %w", err)
	}
	return rows, nil
}

// UpdateRelation writes the mutable fields of a relation.
func (r *BiSemanticLayerRepository) UpdateRelation(
	ctx context.Context, tenantID uint64, row *types.BiRelation,
) error {
	if row == nil {
		return errors.New("bi relation row is nil")
	}
	updates := map[string]interface{}{
		"from_dataset_id": row.FromDatasetID,
		"to_dataset_id":   row.ToDatasetID,
		"join_type":       row.JoinType,
		"description":     row.Description,
		"updated_at":      time.Now(),
	}
	if len(row.JoinConditions) > 0 {
		updates["join_conditions"] = row.JoinConditions
	}
	res := biScope(r.db.WithContext(ctx).Model(&types.BiRelation{}), tenantID).
		Where("id = ?", row.ID).Updates(updates)
	if res.Error != nil {
		return fmt.Errorf("update bi relation: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// DeleteRelation soft-deletes a relation.
func (r *BiSemanticLayerRepository) DeleteRelation(ctx context.Context, tenantID uint64, id string) error {
	now := time.Now()
	res := biScope(r.db.WithContext(ctx).Model(&types.BiRelation{}), tenantID).
		Where("id = ?", id).
		Updates(map[string]interface{}{"deleted_at": now, "updated_at": now})
	if res.Error != nil {
		return fmt.Errorf("delete bi relation: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// ReplaceElementEmbeddings swaps the index rows of the given sources for the
// new ones, in one transaction.
//
// Only the listed sources are replaced, so reindexing one dataset leaves the
// index of the other datasets alone. Replacing rather than merging keeps the
// index consistent with the semantic model.
func (r *BiSemanticLayerRepository) ReplaceElementEmbeddings(
	ctx context.Context, tenantID uint64, sourceIDs []string, rows []*types.BiElementEmbedding,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if len(sourceIDs) > 0 {
			if err := tx.Where("tenant_id = ? AND source_id IN ?", tenantID, sourceIDs).
				Delete(&types.BiElementEmbedding{}).Error; err != nil {
				return fmt.Errorf("clear bi element embeddings: %w", err)
			}
		}
		if len(rows) == 0 {
			return nil
		}
		if err := tx.Create(&rows).Error; err != nil {
			return fmt.Errorf("write bi element embeddings: %w", err)
		}
		return nil
	})
}

// DeleteElementEmbeddings removes the index rows of the given sources.
func (r *BiSemanticLayerRepository) DeleteElementEmbeddings(
	ctx context.Context, tenantID uint64, sourceIDs []string,
) error {
	if len(sourceIDs) == 0 {
		return nil
	}
	err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND source_id IN ?", tenantID, sourceIDs).
		Delete(&types.BiElementEmbedding{}).Error
	if err != nil {
		return fmt.Errorf("delete bi element embeddings: %w", err)
	}
	return nil
}

// CountElementEmbeddings counts the tenant's index rows.
func (r *BiSemanticLayerRepository) CountElementEmbeddings(ctx context.Context, tenantID uint64) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&types.BiElementEmbedding{}).
		Where("tenant_id = ?", tenantID).Count(&count).Error
	if err != nil {
		return 0, fmt.Errorf("count bi element embeddings: %w", err)
	}
	return count, nil
}
