package chatbi

import (
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

// The fixture is the semantic model of one shop: an order table with a
// revenue metric, a refund metric, a derived metric and three dimensions.
func testCandidates() *Candidates {
	dataset := &types.BiDataset{
		ID:                 "ds-1",
		TenantID:           1,
		DatasourceID:       "src-1",
		Name:               "電商營收",
		BizName:            "orders",
		Domain:             "電商",
		ModelType:          "table_query",
		PhysicalTable:      "orders",
		SchemaName:         "public",
		PartitionTimeField: "created_at",
		DefaultTimeRange:   types.JSON(`{"agg":{"start":"-30d","end":"now"}}`),
		RowLimit:           1000,
		Status:             types.BiStatusActive,
	}
	metrics := []*types.BiMetric{
		{
			ID: "m-gmv", TenantID: 1, DatasetID: dataset.ID,
			Name: "成交總額", BizName: "gmv", MetricType: types.BiMetricTypeAtomic,
			DefineType: types.BiDefineTypeMeasure, Agg: "SUM", Expr: "amount",
			FilterSQL: "status = 'PAID'", Unit: "元",
			Alias: types.JSON(`["成交金額","銷售額"]`), Status: types.BiStatusActive,
		},
		{
			ID: "m-count", TenantID: 1, DatasetID: dataset.ID,
			Name: "訂單數", BizName: "order_count", MetricType: types.BiMetricTypeAtomic,
			DefineType: types.BiDefineTypeMeasure, Agg: "COUNT", Expr: "id",
			Alias: types.JSON(`["單量"]`), Status: types.BiStatusActive,
		},
		{
			ID: "m-refund", TenantID: 1, DatasetID: dataset.ID,
			Name: "退款額", BizName: "refund_amount", MetricType: types.BiMetricTypeAtomic,
			DefineType: types.BiDefineTypeMeasure, Agg: "SUM", Expr: "refund",
			Alias: types.JSON(`[]`), Status: types.BiStatusActive,
		},
		{
			ID: "m-net", TenantID: 1, DatasetID: dataset.ID,
			Name: "淨成交額", BizName: "net_gmv", MetricType: types.BiMetricTypeDerived,
			DefineType: types.BiDefineTypeMetric, Expr: "gmv - refund_amount",
			Alias: types.JSON(`[]`), Status: types.BiStatusActive,
		},
	}
	dimensions := []*types.BiDimension{
		{
			ID: "d-region", TenantID: 1, DatasetID: dataset.ID,
			Name: "銷售地區", BizName: "region", DimType: types.BiDimTypeCategorical,
			SemanticType: types.BiSemanticTypeCategory, Expr: "region_code",
			Alias:    types.JSON(`["地區","區域"]`),
			ValueMap: types.JSON(`{"華北":["north","華北區"],"north":"north","華中":"central"}`),
			Status:   types.BiStatusActive,
		},
		{
			ID: "d-channel", TenantID: 1, DatasetID: dataset.ID,
			Name: "渠道", BizName: "channel", DimType: types.BiDimTypeCategorical,
			SemanticType: types.BiSemanticTypeCategory, Expr: "channel",
			Alias: types.JSON(`[]`), ValueMap: types.JSON(`{}`), Status: types.BiStatusActive,
		},
		{
			ID: "d-created", TenantID: 1, DatasetID: dataset.ID,
			Name: "下單時間", BizName: "created_at", DimType: types.BiDimTypeTime,
			SemanticType: types.BiSemanticTypeDate, Expr: "created_at",
			TimeGranularity: "month", Alias: types.JSON(`[]`), ValueMap: types.JSON(`{}`),
			Status: types.BiStatusActive,
		},
	}
	return &Candidates{Dataset: dataset, Metrics: metrics, Dimensions: dimensions}
}

// renderGolden runs a statement through the whole pipeline and returns the
// physical SQL.
func renderGolden(t *testing.T, s2sql string) string {
	t.Helper()
	candidates := testCandidates()
	plan, err := ParseS2SQL(s2sql)
	if err != nil {
		t.Fatalf("parse %q: %v", s2sql, err)
	}
	corrected, _, err := CorrectPlan(plan, candidates, s2sql)
	if err != nil {
		t.Fatalf("correct %q: %v", s2sql, err)
	}
	rendered, err := RenderPlan(corrected, candidates, PostgresDialect{})
	if err != nil {
		t.Fatalf("render %q: %v", s2sql, err)
	}
	return rendered.SQL
}

func TestRenderGoldenMetricWithDimensionAndTime(t *testing.T) {
	s2sql := "SELECT region, channel, gmv " +
		"WHERE region = '華北' AND created_at = '@last_month' " +
		"GROUP BY region, channel ORDER BY gmv DESC LIMIT 10"

	want := `SELECT o.region_code AS region,
       o.channel AS channel,
       SUM(o.amount) AS gmv
FROM "orders" o
WHERE o.region_code = 'north'
  AND o.created_at >= date_trunc('month', current_date) - INTERVAL '1 month'
  AND o.created_at < date_trunc('month', current_date)
  AND (o.status = 'PAID')
GROUP BY o.region_code, o.channel
ORDER BY gmv DESC
LIMIT 10`

	got := renderGolden(t, s2sql)
	if got != want {
		t.Fatalf("physical SQL\n got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderGoldenSingleMetric(t *testing.T) {
	want := `SELECT SUM(o.amount) AS gmv
FROM "orders" o
WHERE o.created_at >= current_date - INTERVAL '30 days'
  AND o.created_at < current_date + INTERVAL '1 day'
  AND (o.status = 'PAID')
LIMIT 1000`

	got := renderGolden(t, "SELECT gmv")
	if got != want {
		t.Fatalf("physical SQL\n got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderGoldenDerivedMetricExpandsChildren(t *testing.T) {
	want := `SELECT SUM(o.amount) - SUM(o.refund) AS net_gmv
FROM "orders" o
WHERE o.created_at >= current_date - INTERVAL '30 days'
  AND o.created_at < current_date + INTERVAL '1 day'
LIMIT 1000`

	got := renderGolden(t, "SELECT net_gmv")
	if got != want {
		t.Fatalf("physical SQL\n got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderGoldenTimeRangeUsesDatabaseDate(t *testing.T) {
	got := renderGolden(t, "SELECT gmv WHERE created_at = '@last_month'")
	if strings.Contains(got, "now()") {
		t.Fatalf("the range must be computed in the database, not from now(): %s", got)
	}
	if !strings.Contains(got, "date_trunc('month', current_date) - INTERVAL '1 month'") {
		t.Fatalf("the range must follow the token table: %s", got)
	}
}

func TestRenderGoldenDefaultTimeRangeIsInjected(t *testing.T) {
	candidates := testCandidates()
	plan, err := ParseS2SQL("SELECT gmv")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	corrected, warnings, err := CorrectPlan(plan, candidates, "SELECT gmv")
	if err != nil {
		t.Fatalf("correct: %v", err)
	}
	if len(warnings) == 0 {
		t.Fatal("the injected default range has to be reported")
	}
	rendered, err := RenderPlan(corrected, candidates, PostgresDialect{})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if !strings.Contains(rendered.SQL, "current_date - INTERVAL '30 days'") {
		t.Fatalf("the default range was not injected: %s", rendered.SQL)
	}
}

func TestRenderRefusesMetricsWithDifferentScopes(t *testing.T) {
	candidates := testCandidates()
	plan, err := ParseS2SQL("SELECT gmv, order_count")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	corrected, _, err := CorrectPlan(plan, candidates, "SELECT gmv, order_count")
	if err != nil {
		t.Fatalf("correct: %v", err)
	}
	_, err = RenderPlan(corrected, candidates, PostgresDialect{})
	if err == nil {
		t.Fatal("two metrics with different scopes must not be rendered together")
	}
	clarify, ok := err.(*ClarifyError)
	if !ok {
		t.Fatalf("the failure must be a clarification, got %T: %v", err, err)
	}
	if clarify.Question == "" {
		t.Fatal("a clarification has to ask something")
	}
}

func TestRenderRefusesLimitAboveTheRowLimit(t *testing.T) {
	candidates := testCandidates()
	candidates.Dataset.RowLimit = 100
	plan, err := ParseS2SQL("SELECT gmv LIMIT 500")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	corrected, _, err := CorrectPlan(plan, candidates, "SELECT gmv LIMIT 500")
	if err != nil {
		t.Fatalf("correct: %v", err)
	}
	_, err = RenderPlan(corrected, candidates, PostgresDialect{})
	var limitErr *LimitExceededError
	if err == nil {
		t.Fatal("a limit above the row limit must be refused")
	}
	if !asLimitError(err, &limitErr) {
		t.Fatalf("expected a limit error, got %T: %v", err, err)
	}
}

// asLimitError reports whether the error is a limit error.
func asLimitError(err error, target **LimitExceededError) bool {
	limitErr, ok := err.(*LimitExceededError)
	if ok {
		*target = limitErr
	}
	return ok
}
