package chatbi_test

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/application/service/chatbi"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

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

	pool, err := pgxpool.New(context.Background(), dsn)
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
	}()

	service, repo, _ := biTestService(t, "")
	// Point the datasource at the database of the test.
	datasources, err := repo.ListDatasources(ctx, 1)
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
	datasource.AllowedSchemas = types.JSON(`["public"]`)
	// The database of the test has no TLS.
	datasource.SSLMode = "disable"
	require.NoError(t, repo.UpdateDatasource(ctx, 1, datasource))

	answer := "SELECT region, gmv WHERE region = 'north' GROUP BY region"
	outcome, err := service.Query(ctx, chatbi.QueryRequest{
		TenantID:  1,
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
		TenantID:  1,
		Question:  "營收是多少",
		ChatModel: fixedChatModel{answer: answer},
	})
	require.NoError(t, err)
	require.Equal(t, chatbi.OutcomeClarify, outcome.Status)
	require.Empty(t, outcome.Rows, "a clarification carries no rows")
	require.NotEmpty(t, outcome.Message, "a clarification asks something")
}
