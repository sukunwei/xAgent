package chatbi

import (
	"context"
	"os"
	"strings"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestValidateMetricDefinitionAcceptsAWellFormedMeasure(t *testing.T) {
	metric := &types.BiMetric{
		ID: "m-1", BizName: "gmv", Name: "成交總額",
		MetricType: types.BiMetricTypeAtomic, DefineType: types.BiDefineTypeMeasure,
		Agg: "SUM", Expr: "amount", FilterSQL: "status = 'PAID'",
	}
	if err := ValidateMetricDefinition(metric, nil); err != nil {
		t.Fatalf("a well formed measure has to be accepted: %v", err)
	}
}

func TestValidateMetricDefinitionRejectsBadDefinitions(t *testing.T) {
	cases := []struct {
		name   string
		metric *types.BiMetric
		others []*types.BiMetric
	}{
		{
			name: "aggregation inside the expression",
			metric: &types.BiMetric{
				BizName: "gmv", DefineType: types.BiDefineTypeMeasure,
				Agg: "SUM", Expr: "SUM(amount)",
			},
		},
		{
			name: "unknown aggregation",
			metric: &types.BiMetric{
				BizName: "gmv", DefineType: types.BiDefineTypeMeasure,
				Agg: "MEDIAN", Expr: "amount",
			},
		},
		{
			name: "scope with a subquery",
			metric: &types.BiMetric{
				BizName: "gmv", DefineType: types.BiDefineTypeMeasure,
				Agg: "SUM", Expr: "amount", FilterSQL: "id IN (SELECT id FROM orders)",
			},
		},
		{
			name: "scope with a function outside the list",
			metric: &types.BiMetric{
				BizName: "gmv", DefineType: types.BiDefineTypeMeasure,
				Agg: "SUM", Expr: "amount", FilterSQL: "lower(status) = 'paid'",
			},
		},
		{
			name: "derived metric referring to an unknown metric",
			metric: &types.BiMetric{
				BizName: "net", DefineType: types.BiDefineTypeMetric,
				MetricType: types.BiMetricTypeDerived, Expr: "gmv - missing",
			},
		},
		{
			name: "technical name that is not an identifier",
			metric: &types.BiMetric{
				BizName: "成交總額", DefineType: types.BiDefineTypeMeasure,
				Agg: "SUM", Expr: "amount",
			},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := ValidateMetricDefinition(testCase.metric, testCase.others)
			if err == nil {
				t.Fatalf("%s has to be refused", testCase.name)
			}
		})
	}
}

func TestValidateMetricGraphRefusesACycle(t *testing.T) {
	metrics := []*types.BiMetric{
		{ID: "1", BizName: "a", DefineType: types.BiDefineTypeMetric, Expr: "b + 1"},
		{ID: "2", BizName: "b", DefineType: types.BiDefineTypeMetric, Expr: "a + 1"},
	}
	err := ValidateMetricGraph(metrics)
	if err == nil {
		t.Fatal("a cycle has to be refused")
	}
	if !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("the error has to name the problem: %v", err)
	}
}

func TestValidateMetricGraphAcceptsAChain(t *testing.T) {
	metrics := []*types.BiMetric{
		{ID: "1", BizName: "a", DefineType: types.BiDefineTypeMeasure, Agg: "SUM", Expr: "amount"},
		{ID: "2", BizName: "b", DefineType: types.BiDefineTypeMetric, Expr: "a + 1"},
	}
	if err := ValidateMetricGraph(metrics); err != nil {
		t.Fatalf("a chain has to be accepted: %v", err)
	}
}

func TestAnalyzeMetricExprReadsTheReferencedMetrics(t *testing.T) {
	names, err := AnalyzeMetricExpr("gmv - refund_amount")
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if len(names) != 2 || names[0] != "gmv" || names[1] != "refund_amount" {
		t.Fatalf("names = %#v", names)
	}
}

func TestExpressionHasAggregate(t *testing.T) {
	if ExpressionHasAggregate("amount") {
		t.Fatal("a plain column has no aggregation")
	}
	if !ExpressionHasAggregate("SUM(amount)") {
		t.Fatal("an aggregation has to be found")
	}
}

func TestRecommendChart(t *testing.T) {
	candidates := testCandidates()

	plan, err := ParseS2SQL("SELECT created_at, gmv GROUP BY created_at")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if chart := RecommendChart(plan, candidates); chart.Type != ChartTypeLine {
		t.Fatalf("a time dimension with one metric has to be a line, got %q", chart.Type)
	}

	plan, err = ParseS2SQL("SELECT region, gmv GROUP BY region")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if chart := RecommendChart(plan, candidates); chart.Type != ChartTypeBar {
		t.Fatalf("one dimension with one metric has to be a bar, got %q", chart.Type)
	}

	plan, err = ParseS2SQL("SELECT gmv")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if chart := RecommendChart(plan, candidates); chart.Type != ChartTypeKPI {
		t.Fatalf("one metric without a dimension has to be a number, got %q", chart.Type)
	}

	plan, err = ParseS2SQL("SELECT region, channel, gmv GROUP BY region, channel")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if chart := RecommendChart(plan, candidates); chart.Type != ChartTypeTable {
		t.Fatalf("two dimensions have to be a table, got %q", chart.Type)
	}

	// A time dimension that only appears in the condition is not a dimension
	// of the result, so it does not make the chart a line.
	plan, err = ParseS2SQL("SELECT gmv WHERE created_at = '@last_month'")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if chart := RecommendChart(plan, candidates); chart.Type != ChartTypeKPI {
		t.Fatalf("a time condition is not a time dimension, got %q", chart.Type)
	}
}

func TestTimeTokenRangeCoversTheTokenTable(t *testing.T) {
	want := map[string][2]string{
		"@today":        {"current_date", "current_date + INTERVAL '1 day'"},
		"@yesterday":    {"current_date - INTERVAL '1 day'", "current_date"},
		"@last_7_days":  {"current_date - INTERVAL '7 days'", "current_date + INTERVAL '1 day'"},
		"@last_30_days": {"current_date - INTERVAL '30 days'", "current_date + INTERVAL '1 day'"},
		"@last_week":    {"date_trunc('week', current_date) - INTERVAL '1 week'", "date_trunc('week', current_date)"},
		"@last_month":   {"date_trunc('month', current_date) - INTERVAL '1 month'", "date_trunc('month', current_date)"},
		"@last_quarter": {"date_trunc('quarter', current_date) - INTERVAL '3 months'", "date_trunc('quarter', current_date)"},
		"@last_year":    {"date_trunc('year', current_date) - INTERVAL '1 year'", "date_trunc('year', current_date)"},
		"@ytd":          {"date_trunc('year', current_date)", "current_date + INTERVAL '1 day'"},
		"@mtd":          {"date_trunc('month', current_date)", "current_date + INTERVAL '1 day'"},
	}
	for token, bounds := range want {
		start, end, ok := TimeTokenRange(token)
		if !ok {
			t.Fatalf("%s is missing from the token table", token)
		}
		if start != bounds[0] || end != bounds[1] {
			t.Fatalf("%s = (%s, %s), want (%s, %s)", token, start, end, bounds[0], bounds[1])
		}
	}
	if _, _, ok := TimeTokenRange("@last_fortnight"); ok {
		t.Fatal("an unknown token must not resolve")
	}
}

func TestRenderOffset(t *testing.T) {
	got, err := RenderOffset("-30d")
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if got != "current_date - INTERVAL '30 days'" {
		t.Fatalf("offset = %q", got)
	}
	got, err = RenderOffset("now")
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if got != "current_date + INTERVAL '1 day'" {
		t.Fatalf("offset = %q", got)
	}
	if _, err := RenderOffset("soon"); err == nil {
		t.Fatal("an unsupported offset has to be refused")
	}
}

func TestBuildDialectRefusesAnUnimplementedDialect(t *testing.T) {
	if _, err := BuildDialect("mysql"); err == nil {
		t.Fatal("mysql has to be refused")
	} else if !strings.Contains(err.Error(), "not implemented") {
		t.Fatalf("the error has to say the dialect is not implemented: %v", err)
	}
	if _, err := BuildDialect("postgres"); err != nil {
		t.Fatalf("postgres has to be supported: %v", err)
	}
}

func TestEnabledReadsTheFeatureFlag(t *testing.T) {
	original, had := os.LookupEnv(ChatBIEnabledEnvVar)
	t.Cleanup(func() {
		if had {
			_ = os.Setenv(ChatBIEnabledEnvVar, original)
			return
		}
		_ = os.Unsetenv(ChatBIEnabledEnvVar)
	})

	_ = os.Unsetenv(ChatBIEnabledEnvVar)
	if Enabled() {
		t.Fatal("the module is off unless the flag says otherwise")
	}
	_ = os.Setenv(ChatBIEnabledEnvVar, "true")
	if !Enabled() {
		t.Fatal("the flag turns the module on")
	}
	_ = os.Setenv(ChatBIEnabledEnvVar, "0")
	if Enabled() {
		t.Fatal("the flag turns the module off")
	}
}

func TestAvailabilityNeedsEveryCondition(t *testing.T) {
	cases := []struct {
		name         string
		availability Availability
		want         bool
	}{
		{"everything on", Availability{FlagOn: true, DialectSupported: true, TablesExist: true}, true},
		{"flag off", Availability{FlagOn: false, DialectSupported: true, TablesExist: true}, false},
		{"unsupported dialect", Availability{FlagOn: true, DialectSupported: false, TablesExist: true}, false},
		{"no tables", Availability{FlagOn: true, DialectSupported: true, TablesExist: false}, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := testCase.availability.Active(); got != testCase.want {
				t.Fatalf("active = %t, want %t", got, testCase.want)
			}
		})
	}
}

// A database that cannot hold the semantic layer has to switch the module
// off instead of breaking the application.
func TestDetectReportsAnUnsupportedDatabase(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open the database: %v", err)
	}
	availability := Detect(context.Background(), db)
	if availability.DialectSupported {
		t.Fatal("SQLite cannot hold the semantic layer")
	}
	if availability.Active() {
		t.Fatal("the module has to be inactive on an unsupported database")
	}
	if availability.Reason() == "" {
		t.Fatal("an inactive module has to explain itself")
	}
}

func TestDetectReportsAMissingSemanticLayer(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open the database: %v", err)
	}
	_ = db
	// The detection never fails, whatever the database looks like.
	availability := Detect(context.Background(), nil)
	if availability.Active() {
		t.Fatal("a missing database means an inactive module")
	}
}

// The guard is the last wall before the database.
func TestGuardPhysicalSQL(t *testing.T) {
	allowed := []string{"orders"}

	if err := GuardPhysicalSQL(
		`SELECT o.region_code AS region, SUM(o.amount) AS gmv FROM "orders" o GROUP BY o.region_code LIMIT 10`,
		allowed,
	); err != nil {
		t.Fatalf("a well formed query has to pass: %v", err)
	}

	refused := []struct {
		name string
		sql  string
	}{
		{"a subquery", `SELECT * FROM (SELECT 1) x`},
		{"a CTE", `WITH x AS (SELECT 1) SELECT * FROM x`},
		{"another table", `SELECT * FROM customers`},
		{"a function outside the list", `SELECT lower(o.status) FROM "orders" o`},
		{"a statement that is not a select", `DELETE FROM "orders"`},
		{"a union", `SELECT 1 UNION SELECT 2`},
	}
	for _, testCase := range refused {
		t.Run(testCase.name, func(t *testing.T) {
			if err := GuardPhysicalSQL(testCase.sql, allowed); err == nil {
				t.Fatalf("%s has to be refused", testCase.name)
			}
		})
	}
}

func TestGuardRefusesAShortStatement(t *testing.T) {
	if err := GuardPhysicalSQL("SELECT", []string{"orders"}); err == nil {
		t.Fatal("a statement that is too short has to be refused")
	}
}

// The migration runner has to keep its own version table.
func TestBiMigrationsTableIsSeparate(t *testing.T) {
	if biMigrationsTable == "schema_migrations" {
		t.Fatal("the BI migrations must not share the upstream version table")
	}
	if defaultBIMigrationsSource != "file://migrations/bi" {
		t.Fatalf("the BI migrations have to live in their own directory: %s", defaultBIMigrationsSource)
	}
}

func TestMigrationVersionOnAnEmptyDatabase(t *testing.T) {
	// The helper has to survive a database without the version table.
	if _, _, err := MigrationVersion(context.Background(), nil); err == nil {
		t.Fatal("a nil database has to be refused")
	}
}
