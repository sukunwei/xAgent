// Package chatbi_test holds the integration contract of the Chat BI module.
//
// The tests here are the executable form of the assumptions this module
// makes about the rest of WeKnora: the tool contract, the way a question is
// turned into a query, and the way the physical SQL is checked. When an
// upstream change breaks one of those assumptions, this is where the build
// fails.
//
// The design document is docs/dev/chat-bi-design.md.
package chatbi_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service/chatbi"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// fakeRetriever returns the elements it was given.
//
// It stands in for the vector and the keyword index, which need a database
// with pgvector and ParadeDB.
type fakeRetriever struct {
	sourceIDs []string
}

func (r fakeRetriever) VectorSearch(
	_ context.Context, _ uint64, _ string, _ int,
) ([]chatbi.ElementHit, error) {
	return r.hits(), nil
}

func (r fakeRetriever) KeywordSearch(
	_ context.Context, _ uint64, _ string, _ int,
) ([]chatbi.ElementHit, error) {
	return r.hits(), nil
}

func (r fakeRetriever) hits() []chatbi.ElementHit {
	hits := make([]chatbi.ElementHit, 0, len(r.sourceIDs))
	for _, sourceID := range r.sourceIDs {
		sourceType := int16(types.BiElementSourceTypeDimension)
		if strings.HasPrefix(sourceID, "metric:") {
			sourceType = types.BiElementSourceTypeMetric
		}
		hits = append(hits, chatbi.ElementHit{
			SourceID:   sourceID,
			SourceType: sourceType,
			Score:      1,
		})
	}
	return hits
}

// The tool contract.
//
// The tool is the only way into the module. Its name, its schema and its
// output shape are what the agent, the model output and the front end
// depend on.

// fixedChatModel answers with the semantic representation it was given.
type fixedChatModel struct {
	answer string
}

func (m fixedChatModel) Chat(
	_ context.Context, _ []chat.Message, _ *chat.ChatOptions,
) (*types.ChatResponse, error) {
	return &types.ChatResponse{Content: m.answer}, nil
}

func (m fixedChatModel) ChatStream(
	_ context.Context, _ []chat.Message, _ *chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	return nil, nil
}

func (m fixedChatModel) GetModelName() string { return "fixed" }

func (m fixedChatModel) GetModelID() string { return "fixed" }

func TestBIQueryToolContract(t *testing.T) {
	tool := tools.NewBIQueryTool(nil, "session-1", nil)

	require.Equal(t, "bi_query", tool.Name())

	// The parameters are a valid JSON schema with the question as the only
	// required field.
	var schema map[string]any
	require.NoError(t, json.Unmarshal(tool.Parameters(), &schema))
	require.Equal(t, "object", schema["type"])
	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok, "the schema has to describe the parameters")
	require.Contains(t, properties, "question")
	require.Contains(t, properties, "dataset_id")
	require.Contains(t, properties, "filters")
	required, ok := schema["required"].([]any)
	require.True(t, ok, "the schema has to name the required parameters")
	require.Contains(t, required, "question")

	// The description tells the agent what the tool does and what it does
	// not do.
	require.Contains(t, tool.Description(), "語義層")
	require.Contains(t, tool.Description(), "同比")
}

// The tool is only registered when the tenant has a semantic model.
//
// The contract is not "the tool works": it is "the model does not see a tool
// that cannot work", because a tool that always fails costs tokens and
// teaches the user nothing.
func TestBIQueryIsRegisteredOnlyWithASemanticModel(t *testing.T) {
	service, _, _ := biTestService(t, "SELECT gmv")
	service.SetAvailability(chatbi.Availability{
		FlagOn: true, DialectSupported: true, TablesExist: true,
	})

	ctx := context.Background()
	available := service.Available(ctx, biTestTenantID)
	require.True(t, available, "a tenant with a semantic model can ask questions")

	// A tenant without a semantic model cannot.
	available = service.Available(ctx, biTestTenantID+1)
	require.False(t, available, "a tenant without a semantic model cannot ask questions")
}

// The question pipeline: a fixed question has to become a fixed query.
//
// The cases are the ones the design document names: one metric, a metric
// with a dimension, a derived metric and a time range.
func TestQuestionBecomesTheExpectedQuery(t *testing.T) {
	cases := []struct {
		name     string
		question string
		answer   string
		wantSQL  string
	}{
		{
			name:     "one metric",
			question: "上個月的成交總額",
			answer:   "SELECT gmv WHERE created_at = '@last_month'",
			wantSQL: `SELECT SUM(o.amount) AS gmv
FROM "orders" o
WHERE o.created_at >= date_trunc('month', current_date) - INTERVAL '1 month'
  AND o.created_at < date_trunc('month', current_date)
  AND (o.status = 'PAID')
LIMIT 1000`,
		},
		{
			name:     "a metric and a dimension",
			question: "上個月華北區的成交總額",
			answer: "SELECT region, gmv WHERE region = '華北' AND created_at = '@last_month' " +
				"GROUP BY region",
			wantSQL: `SELECT o.region_code AS region,
       SUM(o.amount) AS gmv
FROM "orders" o
WHERE o.region_code = 'north'
  AND o.created_at >= date_trunc('month', current_date) - INTERVAL '1 month'
  AND o.created_at < date_trunc('month', current_date)
  AND (o.status = 'PAID')
GROUP BY o.region_code
LIMIT 1000`,
		},
		{
			name:     "a derived metric",
			question: "上個月的淨成交額",
			answer:   "SELECT net_gmv WHERE created_at = '@last_month'",
			wantSQL: `SELECT SUM(o.amount) - SUM(o.refund) AS net_gmv
FROM "orders" o
WHERE o.created_at >= date_trunc('month', current_date) - INTERVAL '1 month'
  AND o.created_at < date_trunc('month', current_date)
LIMIT 1000`,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			service, _, _ := biTestService(t, testCase.answer)
			plan, err := service.Plan(context.Background(), chatbi.QueryRequest{
				TenantID:  biTestTenantID,
				Question:  testCase.question,
				ChatModel: fixedChatModel{answer: testCase.answer},
			})
			require.NoError(t, err)
			require.Equal(t, testCase.answer, plan.S2SQL)
			require.Equal(t, testCase.wantSQL, plan.SQL)
		})
	}
}

// The guard contract.
//
// The physical SQL goes through the shared validator. If upstream changes
// what that validator accepts, this test fails here rather than in a
// question somebody asked.
func TestGuardAcceptsThePhysicalQueriesAndRefusesTheRest(t *testing.T) {
	allowed := []string{"orders"}

	accepted := []string{
		`SELECT o.region_code AS region, SUM(o.amount) AS gmv FROM "orders" o ` +
			`WHERE o.region_code = 'north' GROUP BY o.region_code LIMIT 10`,
		`SELECT SUM(o.amount) AS gmv FROM "orders" o LIMIT 1000`,
	}
	for _, sql := range accepted {
		require.NoError(t, chatbi.GuardPhysicalSQL(sql, allowed), sql)
	}

	refused := []string{
		`SELECT * FROM (SELECT 1) x`,
		`WITH x AS (SELECT 1) SELECT * FROM x`,
		`SELECT * FROM customers`,
		`SELECT lower(o.status) FROM "orders" o`,
		`DELETE FROM "orders"`,
	}
	for _, sql := range refused {
		require.Error(t, chatbi.GuardPhysicalSQL(sql, allowed), sql)
	}
}

// The intermediate representation never reaches the guard.
//
// It has no FROM clause, which the validator would refuse. The grammar gate
// is the module's own.
func TestTheIntermediateRepresentationIsNotGuarded(t *testing.T) {
	_, err := chatbi.ParseS2SQL("SELECT region FROM orders")
	require.Error(t, err, "the intermediate representation has no FROM clause")

	plan, err := chatbi.ParseS2SQL("SELECT region WHERE region = 'north'")
	require.NoError(t, err)
	require.Len(t, plan.SelectItems, 1)
}

// The time tokens are the table of the design document. A change to it is a
// change to what the module promises.
func TestTheTimeTokenTable(t *testing.T) {
	expected := map[string][2]string{
		"@today":        {"current_date", "current_date + INTERVAL '1 day'"},
		"@yesterday":    {"current_date - INTERVAL '1 day'", "current_date"},
		"@last_7_days":  {"current_date - INTERVAL '7 days'", "current_date + INTERVAL '1 day'"},
		"@last_30_days": {"current_date - INTERVAL '30 days'", "current_date + INTERVAL '1 day'"},
		"@last_week": {"date_trunc('week', current_date) - INTERVAL '1 week'",
			"date_trunc('week', current_date)"},
		"@last_month": {"date_trunc('month', current_date) - INTERVAL '1 month'",
			"date_trunc('month', current_date)"},
		"@last_quarter": {"date_trunc('quarter', current_date) - INTERVAL '3 months'",
			"date_trunc('quarter', current_date)"},
		"@last_year": {"date_trunc('year', current_date) - INTERVAL '1 year'",
			"date_trunc('year', current_date)"},
		"@ytd": {"date_trunc('year', current_date)", "current_date + INTERVAL '1 day'"},
		"@mtd": {"date_trunc('month', current_date)", "current_date + INTERVAL '1 day'"},
	}
	for token, bounds := range expected {
		start, end, ok := chatbi.TimeTokenRange(token)
		require.True(t, ok, token)
		require.Equal(t, bounds[0], start, token)
		require.Equal(t, bounds[1], end, token)
	}
	require.Len(t, chatbi.TimeTokenNames(), len(expected))
}

// The migration independence: the BI migrations have their own version
// table, so an upstream migration with the same number cannot break them.
func TestTheMigrationsHaveTheirOwnVersionTable(t *testing.T) {
	source, err := os.ReadFile(filepath.Join(repoRoot(t), "internal", "application", "service",
		"chatbi", "migrate.go"))
	require.NoError(t, err)
	require.Contains(t, string(source), `biMigrationsTable = "bi_schema_migrations"`)
	require.Contains(t, string(source), `defaultBIMigrationsSource = "file://migrations/bi"`)
}

// biTestService builds a service over an in-memory semantic layer.
//
// The semantic model is the one of the design document: an order table with
// a revenue metric, a refund metric, a derived metric and a region
// dimension.
// biTestTenantID is the tenant the fixture belongs to.
//
// It is not a real tenant: the fixture writes rows into the database, and a
// test tenant keeps them apart from the data of a running installation.
const biTestTenantID = 99001

func biTestService(
	t *testing.T, _ string,
) (*chatbi.ChatBIService, interfaces.BiSemanticLayerRepository, *gorm.DB) {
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

	repo := repository.NewBiSemanticLayerRepository(db)
	ctx := context.Background()

	datasource := &types.BiDatasource{
		TenantID: biTestTenantID, Name: "warehouse", Dialect: types.BiDialectPostgres,
		Host: "db", Port: 5432, DbName: "shop", Username: "reader",
		PasswordEncrypted: "enc:v1:x", SSLMode: "require",
		AllowedSchemas: types.JSON(`["public"]`), Status: types.BiStatusActive,
	}
	require.NoError(t, repo.CreateDatasource(ctx, datasource))

	dataset := &types.BiDataset{
		TenantID: biTestTenantID, DatasourceID: datasource.ID, Name: "電商營收", BizName: "orders",
		ModelType: "table_query", PhysicalTable: "orders", SchemaName: "public",
		PartitionTimeField: "created_at",
		DefaultTimeRange:   types.JSON(`{"agg":{"start":"-30d","end":"now"}}`),
		RowLimit:           1000, Status: types.BiStatusActive,
	}
	require.NoError(t, repo.CreateDataset(ctx, dataset))

	metrics := []*types.BiMetric{
		{
			TenantID: biTestTenantID, DatasetID: dataset.ID, Name: "成交總額", BizName: "gmv",
			MetricType: types.BiMetricTypeAtomic, DefineType: types.BiDefineTypeMeasure,
			Agg: "SUM", Expr: "amount", FilterSQL: "status = 'PAID'", Unit: "元",
			DataFormat: "#,##0.00",
			Alias:      types.JSON(`["成交金額","銷售額"]`), RelateDimensions: types.JSON(`[]`),
			Status: types.BiStatusActive,
		},
		{
			TenantID: biTestTenantID, DatasetID: dataset.ID, Name: "退款額", BizName: "refund_amount",
			MetricType: types.BiMetricTypeAtomic, DefineType: types.BiDefineTypeMeasure,
			Agg: "SUM", Expr: "refund", Alias: types.JSON(`[]`),
			RelateDimensions: types.JSON(`[]`), Status: types.BiStatusActive,
		},
		{
			TenantID: biTestTenantID, DatasetID: dataset.ID, Name: "淨成交額", BizName: "net_gmv",
			MetricType: types.BiMetricTypeDerived, DefineType: types.BiDefineTypeMetric,
			Expr: "gmv - refund_amount", Alias: types.JSON(`[]`),
			RelateDimensions: types.JSON(`[]`), Status: types.BiStatusActive,
		},
	}
	sourceIDs := []string{}
	for _, metric := range metrics {
		require.NoError(t, repo.CreateMetric(ctx, metric))
		sourceIDs = append(sourceIDs, "metric:"+metric.ID)
	}

	dimensions := []*types.BiDimension{
		{
			TenantID: biTestTenantID, DatasetID: dataset.ID, Name: "銷售地區", BizName: "region",
			DimType: types.BiDimTypeCategorical, SemanticType: types.BiSemanticTypeCategory,
			Expr: "region_code", Alias: types.JSON(`["地區","區域"]`),
			ValueMap:      types.JSON(`{"華北":["north","華北區"],"north":"north"}`),
			DefaultValues: types.JSON(`[]`), Status: types.BiStatusActive,
		},
		{
			TenantID: biTestTenantID, DatasetID: dataset.ID, Name: "下單時間", BizName: "created_at",
			DimType: types.BiDimTypeTime, SemanticType: types.BiSemanticTypeDate,
			Expr: "created_at", TimeGranularity: "month", Alias: types.JSON(`[]`),
			ValueMap: types.JSON(`{}`), DefaultValues: types.JSON(`[]`),
			Status: types.BiStatusActive,
		},
	}
	for _, dimension := range dimensions {
		require.NoError(t, repo.CreateDimension(ctx, dimension))
		sourceIDs = append(sourceIDs, "dimension:"+dimension.ID)
	}

	service := chatbi.NewChatBIService(repo, db, nil, nil)
	service.SetAvailability(chatbi.Availability{
		FlagOn: true, DialectSupported: true, TablesExist: true,
	})
	service.SetRetriever(fakeRetriever{sourceIDs: sourceIDs})
	return service, repo, db
}

// repoRoot returns the root of the repository.
func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok)
	return filepath.Join(filepath.Dir(file), "..", "..")
}
