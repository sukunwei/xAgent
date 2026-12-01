package chatbi

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
)

// The tool is registered on the first request, not from the second one on.
//
// The availability is detected lazily, so the check has to trigger the
// detection itself. A service that answered "not available" until something
// else asked would leave the question-answering tool unregistered forever.
//
// The test needs a PostgreSQL database, because only PostgreSQL can hold the
// semantic layer:
//
//	WEKNORA_BI_TEST_DSN="host=127.0.0.1 port=5432 user=postgres password=... dbname=weknora_bi_test sslmode=disable" \
//	  go test ./internal/application/service/chatbi/...
func TestTheFirstRequestFindsTheSemanticLayer(t *testing.T) {
	dsn := os.Getenv("WEKNORA_BI_TEST_DSN")
	if dsn == "" {
		t.Skip("WEKNORA_BI_TEST_DSN is not set; skipping the database test")
	}
	t.Setenv(ChatBIEnabledEnvVar, "true")

	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.BiDataset{}))

	repo := repository.NewBiSemanticLayerRepository(db)
	service := &ChatBIService{repo: repo, db: db, executor: NewExecutor()}

	// The detection has not run yet.
	require.False(t, service.availability.Active())

	// The tenant has a semantic model. The row is removed first, so a
	// second run of the test starts from the same place.
	require.NoError(t, db.Where("id = ?", "ds-availability").
		Delete(&types.BiDataset{}).Error)
	require.NoError(t, db.Create(&types.BiDataset{
		ID: "ds-availability", TenantID: 7, DatasourceID: "src-1",
		Name: "電商營收", BizName: "orders", ModelType: "table_query",
		PhysicalTable: "orders", SchemaName: "public",
		PrimaryKeys: types.JSON(`[]`), DefaultTimeRange: types.JSON(`{}`),
		RowLimit: 1000, Status: types.BiStatusActive,
	}).Error)

	// The first check finds the semantic layer and the semantic model.
	require.True(t, service.Available(context.Background(), 7),
		"the first request has to find the semantic layer")
	require.False(t, service.Available(context.Background(), 8),
		"a tenant without a semantic model cannot ask questions")
}
