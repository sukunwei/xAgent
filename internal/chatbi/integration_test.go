package chatbi_test

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/application/service/chatbi"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

// datasetIDOf returns the id of the one dataset of the tenant.
func datasetIDOf(t *testing.T, repo interfaces.BiSemanticLayerRepository) string {
	t.Helper()
	datasets, err := repo.ListDatasets(context.Background(), biTestTenantID)
	require.NoError(t, err)
	require.NotEmpty(t, datasets)
	return datasets[0].ID
}

// numericText reads a number the database returned.
//
// A numeric column comes back as a pgtype.Numeric, a bigint as an int64 and
// a double as a float64; the test only cares that the number is the one the
// question asked for.
func numericText(t *testing.T, value any) string {
	t.Helper()
	switch typed := value.(type) {
	case pgtype.Numeric:
		converted, err := typed.Value()
		require.NoError(t, err)
		return fmt.Sprintf("%v", converted)
	case driver.Valuer:
		converted, err := typed.Value()
		require.NoError(t, err)
		return fmt.Sprintf("%v", converted)
	default:
		return fmt.Sprintf("%v", value)
	}
}

// The end-to-end test.
//
// It needs a PostgreSQL database with a business table in it, because the
// question has to reach the database and come back with rows. The test is
// skipped when the environment does not name one:
//
//	WEKNORA_BI_TEST_DSN="host=localhost port=5432 user=postgres password=... dbname=weknora_bi_test sslmode=disable" \
//	  go test ./internal/chatbi/...
func TestAQuestionReachesTheDatabase(t *testing.T) {
	dsn := os.Getenv("WEKNORA_BI_TEST_DSN")
	if dsn == "" {
		t.Skip("WEKNORA_BI_TEST_DSN is not set; skipping the database test")
	}

	// The test creates a business table and drops it again. It lives in a
	// schema of its own so it cannot take a table that is in use.
	schema := fmt.Sprintf("bi_integration_%d", time.Now().UnixNano()%100000)
	admin, err := pgxpool.New(context.Background(), dsn)
	require.NoError(t, err)
	_, err = admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
	require.NoError(t, err)
	_, err = admin.Exec(context.Background(), "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	admin.Close()

	pool, err := pgxpool.New(context.Background(), dsn+" search_path="+schema+",public")
	require.NoError(t, err)
	defer pool.Close()

	ctx := context.Background()
	_, err = pool.Exec(ctx, `DROP TABLE IF EXISTS orders`)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `
CREATE TABLE orders (
    id          serial PRIMARY KEY,
    region_code text,
    channel     text,
    amount      numeric,
    status      text,
    created_at  timestamp
)`)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `
INSERT INTO orders (region_code, channel, amount, status, created_at) VALUES
    ('north', 'app',  1000, 'PAID', now()),
    ('north', 'web',  2000, 'PAID', now()),
    ('central', 'app', 500, 'PENDING', now())`)
	require.NoError(t, err)
	defer func() {
		_, _ = pool.Exec(ctx, `DROP TABLE IF EXISTS orders`)
		_, _ = pool.Exec(ctx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
	}()

	service, repo, _ := biTestService(t, "")
	// Point the datasource at the database of the test.
	datasources, err := repo.ListDatasources(ctx, biTestTenantID)
	require.NoError(t, err)
	require.Len(t, datasources, 1)
	datasource := datasources[0]
	datasource.Host = pool.Config().ConnConfig.Host
	datasource.Port = int(pool.Config().ConnConfig.Port)
	datasource.Username = pool.Config().ConnConfig.User
	datasource.DbName = pool.Config().ConnConfig.Database
	datasource.PasswordEncrypted, err = secutils.EncryptAESGCM(
		pool.Config().ConnConfig.Password, secutils.GetAESKey())
	require.NoError(t, err)
	datasource.AllowedSchemas = types.JSON(`["` + schema + `"]`)
	// The database of the test has no TLS.
	datasource.SSLMode = "disable"
	require.NoError(t, repo.UpdateDatasource(ctx, biTestTenantID, datasource))

	// The business table lives in the scratch schema, so the semantic model
	// has to point there.
	dataset, err := repo.GetDataset(ctx, biTestTenantID, datasetIDOf(t, repo))
	require.NoError(t, err)
	require.NotNil(t, dataset)
	dataset.SchemaName = schema
	require.NoError(t, repo.UpdateDataset(ctx, biTestTenantID, dataset))

	answer := "SELECT region, gmv WHERE region = 'north' GROUP BY region"
	outcome, err := service.Query(ctx, chatbi.QueryRequest{
		TenantID:  biTestTenantID,
		Question:  "華北區的成交總額",
		ChatModel: fixedChatModel{answer: answer},
	})
	require.NoError(t, err)
	require.Equal(t, chatbi.OutcomeOK, outcome.Status, outcome.Message)
	require.Equal(t, answer, outcome.S2SQL)
	require.Equal(t, []string{"region", "gmv"}, outcome.Columns)
	require.Len(t, outcome.Rows, 1, "only the northern rows count")
	require.Equal(t, "north", outcome.Rows[0][0])
	require.Equal(t, "3000", numericText(t, outcome.Rows[0][1]),
		"the scope of the metric keeps the pending order out")
}

// The chart is a shape, not a picture.
//
// The front end draws the chart with its own chart component, so the backend
// sends the type and the two axes, named after the columns they read. It
// never sends an image.
//
// The axes are named rather than positional: the columns come back in the
// order the language model wrote them, so a chart that read them by
// position would draw the numbers as labels.
func TestTheChartIsAShapeNamedAfterItsColumns(t *testing.T) {
	service, _, _ := biTestService(t, "")
	plan, err := service.Plan(context.Background(), chatbi.QueryRequest{
		TenantID:  biTestTenantID,
		Question:  "各地區的成交總額",
		ChatModel: fixedChatModel{answer: "SELECT region, gmv GROUP BY region"},
	})
	require.NoError(t, err)

	require.Equal(t, "bar", plan.Chart.Type)
	require.Equal(t, "region", plan.Chart.X, "the horizontal axis names a dimension")
	require.Equal(t, "gmv", plan.Chart.Y, "the vertical axis names a metric")
	require.NotEmpty(t, plan.Chart.XLabel)
	require.NotEmpty(t, plan.Chart.YLabel)

	// The front end cannot tell a time column from a category column by its
	// name, so the recommendation says which role each column plays.
	require.Equal(t, "category", plan.Chart.XRole)
	require.Equal(t, "metric", plan.Chart.YRole)

	// The number format travels with it: the numbers on the chart have to
	// look the way the metric meant them.
	require.NotEmpty(t, plan.Chart.ValueFormat)

	// The chart travels as a shape: the payload holds the columns and the
	// rows, and nothing that looks like an image.
	encoded, err := json.Marshal(plan)
	require.NoError(t, err)
	for _, forbidden := range []string{`"image"`, `"png"`, `"svg"`, `"base64"`, `"chart_data"`} {
		require.NotContains(t, string(encoded), forbidden, "the result must not carry "+forbidden)
	}
}

// The clarification carries no chart.
//
// There are no rows, so there is nothing to draw and no condition to show.
func TestAClarificationCarriesNoChart(t *testing.T) {
	service, _, _ := biTestService(t, "")
	outcome, err := service.Query(context.Background(), chatbi.QueryRequest{
		TenantID:  biTestTenantID,
		Question:  "營收是多少",
		ChatModel: fixedChatModel{answer: "SELECT revenue FROM orders"},
	})
	require.NoError(t, err)
	require.Equal(t, chatbi.OutcomeClarify, outcome.Status)
	require.Empty(t, outcome.Chart.X)
	require.Empty(t, outcome.Chart.Y)
	require.Empty(t, outcome.Chart.Filters)
}

// The tool payload carries the display type the front end dispatches on.
func TestTheToolPayloadCarriesTheDisplayType(t *testing.T) {
	service, _, _ := biTestService(t, "")
	tool := tools.NewBIQueryTool(service, "session-1", nil)

	result, err := tool.Execute(context.Background(), json.RawMessage(
		`{"question": "營收是多少"}`))
	require.NoError(t, err)
	require.True(t, result.Success)

	require.Equal(t, "bi_query", result.Data["display_type"])
	require.Equal(t, "clarify", result.Data["status"])
	require.NotEmpty(t, result.Output, "a clarification asks the user something")
	require.NotContains(t, result.Data, "rows", "a clarification carries no rows")
	require.Contains(t, result.Data, "candidates")
}

// The clarification payload has no rows and asks the user something.
func TestAClarificationCarriesNoRows(t *testing.T) {
	service, _, _ := biTestService(t, "")
	// The model names a field that is not part of the semantic model.
	answer := "SELECT revenue FROM orders"

	outcome, err := service.Query(context.Background(), chatbi.QueryRequest{
		TenantID:  biTestTenantID,
		Question:  "營收是多少",
		ChatModel: fixedChatModel{answer: answer},
	})
	require.NoError(t, err)
	require.Equal(t, chatbi.OutcomeClarify, outcome.Status)
	require.Empty(t, outcome.Rows, "a clarification carries no rows")
	require.NotEmpty(t, outcome.Message, "a clarification asks something")
}
