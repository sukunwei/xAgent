package interfaces

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// BiSemanticLayerRepository is the storage contract of the Chat BI semantic
// layer.
//
// Every method takes the tenant it operates on. There is no method that
// reads or writes a row without a tenant, so a caller cannot accidentally
// reach another tenant's data.
type BiSemanticLayerRepository interface {
	// Datasources
	CreateDatasource(ctx context.Context, row *types.BiDatasource) error
	GetDatasource(ctx context.Context, tenantID uint64, id string) (*types.BiDatasource, error)
	ListDatasources(ctx context.Context, tenantID uint64) ([]*types.BiDatasource, error)
	UpdateDatasource(ctx context.Context, tenantID uint64, row *types.BiDatasource) error
	DeleteDatasource(ctx context.Context, tenantID uint64, id string) error

	// Datasets
	CreateDataset(ctx context.Context, row *types.BiDataset) error
	GetDataset(ctx context.Context, tenantID uint64, id string) (*types.BiDataset, error)
	ListDatasets(ctx context.Context, tenantID uint64) ([]*types.BiDataset, error)
	UpdateDataset(ctx context.Context, tenantID uint64, row *types.BiDataset) error
	DeleteDataset(ctx context.Context, tenantID uint64, id string) error
	// CountActiveDatasets reports whether the tenant has any semantic model
	// to ask questions about.
	CountActiveDatasets(ctx context.Context, tenantID uint64) (int64, error)

	// Metrics
	CreateMetric(ctx context.Context, row *types.BiMetric) error
	GetMetric(ctx context.Context, tenantID uint64, id string) (*types.BiMetric, error)
	ListMetrics(ctx context.Context, tenantID uint64, datasetID string) ([]*types.BiMetric, error)
	UpdateMetric(ctx context.Context, tenantID uint64, row *types.BiMetric) error
	DeleteMetric(ctx context.Context, tenantID uint64, id string) error

	// Dimensions
	CreateDimension(ctx context.Context, row *types.BiDimension) error
	GetDimension(ctx context.Context, tenantID uint64, id string) (*types.BiDimension, error)
	ListDimensions(ctx context.Context, tenantID uint64, datasetID string) ([]*types.BiDimension, error)
	UpdateDimension(ctx context.Context, tenantID uint64, row *types.BiDimension) error
	DeleteDimension(ctx context.Context, tenantID uint64, id string) error

	// Relations
	CreateRelation(ctx context.Context, row *types.BiRelation) error
	GetRelation(ctx context.Context, tenantID uint64, id string) (*types.BiRelation, error)
	ListRelations(ctx context.Context, tenantID uint64, datasetID string) ([]*types.BiRelation, error)
	UpdateRelation(ctx context.Context, tenantID uint64, row *types.BiRelation) error
	DeleteRelation(ctx context.Context, tenantID uint64, id string) error

	// Element embeddings
	//
	// ReplaceElementEmbeddings swaps the index rows of the given sources for
	// the new ones, in one transaction. The sources that are not listed keep
	// their rows, so a dataset can be reindexed on its own.
	ReplaceElementEmbeddings(
		ctx context.Context, tenantID uint64, sourceIDs []string, rows []*types.BiElementEmbedding,
	) error
	DeleteElementEmbeddings(ctx context.Context, tenantID uint64, sourceIDs []string) error
	CountElementEmbeddings(ctx context.Context, tenantID uint64) (int64, error)
}
