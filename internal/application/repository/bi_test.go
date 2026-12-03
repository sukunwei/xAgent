package repository

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/types"
)

// biTestRepository creates a repository over an in-memory database with the
// semantic layer tables.
func biTestRepository(t *testing.T) *BiSemanticLayerRepository {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&types.BiDatasource{},
		&types.BiDataset{},
		&types.BiMetric{},
		&types.BiDimension{},
		&types.BiRelation{},
	))
	return NewBiSemanticLayerRepository(db).(*BiSemanticLayerRepository)
}

// A row of another tenant has to be invisible, not merely refused.
func TestBiRepositoryKeepsTenantsApart(t *testing.T) {
	repo := biTestRepository(t)
	ctx := context.Background()

	datasource := &types.BiDatasource{
		TenantID: 1, Name: "warehouse", Dialect: types.BiDialectPostgres,
		Host: "db.internal", Port: 5432, DbName: "shop", Username: "reader",
		PasswordEncrypted: "enc:v1:secret", SSLMode: "require",
		AllowedSchemas: types.JSON(`["public"]`), Status: types.BiStatusActive,
	}
	require.NoError(t, repo.CreateDatasource(ctx, datasource))

	dataset := &types.BiDataset{
		TenantID: 1, DatasourceID: datasource.ID, Name: "電商營收", BizName: "orders",
		ModelType: "table_query", PhysicalTable: "orders", SchemaName: "public",
		PrimaryKeys: types.JSON(`["id"]`), DefaultTimeRange: types.JSON(`{}`),
		RowLimit: 1000, Status: types.BiStatusActive,
	}
	require.NoError(t, repo.CreateDataset(ctx, dataset))

	metric := &types.BiMetric{
		TenantID: 1, DatasetID: dataset.ID, Name: "成交總額", BizName: "gmv",
		MetricType: types.BiMetricTypeAtomic, DefineType: types.BiDefineTypeMeasure,
		Agg: "SUM", Expr: "amount", Alias: types.JSON(`["成交金額","銷售額"]`),
		RelateDimensions: types.JSON(`[]`), Status: types.BiStatusActive,
	}
	require.NoError(t, repo.CreateMetric(ctx, metric))

	// The owner sees the row.
	found, err := repo.GetMetric(ctx, 1, metric.ID)
	require.NoError(t, err)
	require.NotNil(t, found)
	require.Equal(t, "gmv", found.BizName)

	// Another tenant does not.
	found, err = repo.GetMetric(ctx, 2, metric.ID)
	require.NoError(t, err)
	require.Nil(t, found)

	metrics, err := repo.ListMetrics(ctx, 2, dataset.ID)
	require.NoError(t, err)
	require.Empty(t, metrics)

	// An update from another tenant changes nothing.
	metric.BizName = "stolen"
	require.Error(t, repo.UpdateMetric(ctx, 2, metric))
	found, err = repo.GetMetric(ctx, 1, metric.ID)
	require.NoError(t, err)
	require.Equal(t, "gmv", found.BizName)

	// A delete from another tenant changes nothing.
	require.Error(t, repo.DeleteMetric(ctx, 2, metric.ID))
	found, err = repo.GetMetric(ctx, 1, metric.ID)
	require.NoError(t, err)
	require.NotNil(t, found)
}

func TestBiRepositoryCountsActiveDatasets(t *testing.T) {
	repo := biTestRepository(t)
	ctx := context.Background()

	count, err := repo.CountActiveDatasets(ctx, 1)
	require.NoError(t, err)
	require.Equal(t, int64(0), count)

	dataset := &types.BiDataset{
		TenantID: 1, DatasourceID: "src-1", Name: "電商營收", BizName: "orders",
		ModelType: "table_query", PhysicalTable: "orders", SchemaName: "public",
		PrimaryKeys: types.JSON(`[]`), DefaultTimeRange: types.JSON(`{}`),
		RowLimit: 1000, Status: types.BiStatusActive,
	}
	require.NoError(t, repo.CreateDataset(ctx, dataset))

	count, err = repo.CountActiveDatasets(ctx, 1)
	require.NoError(t, err)
	require.Equal(t, int64(1), count)

	count, err = repo.CountActiveDatasets(ctx, 2)
	require.NoError(t, err)
	require.Equal(t, int64(0), count)

	require.NoError(t, repo.DeleteDataset(ctx, 1, dataset.ID))
	count, err = repo.CountActiveDatasets(ctx, 1)
	require.NoError(t, err)
	require.Equal(t, int64(0), count)
}

// The datasource password is never part of what the API hands back.
func TestBiDatasourceHidesItsPassword(t *testing.T) {
	datasource := types.BiDatasource{PasswordEncrypted: "enc:v1:secret"}
	encoded, err := json.Marshal(datasource)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "enc:v1:secret")
	require.NotContains(t, string(encoded), "password")
}
