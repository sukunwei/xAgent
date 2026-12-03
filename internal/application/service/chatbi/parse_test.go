package chatbi

import (
	"strings"
	"testing"
)

// The grammar gate is the first wall: whatever the model writes, only the
// restricted representation gets through.
func TestParseS2SQLAcceptsTheRestrictedGrammar(t *testing.T) {
	plan, err := ParseS2SQL("SELECT region, gmv WHERE region = 'north' GROUP BY region ORDER BY gmv DESC LIMIT 10")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(plan.SelectItems) != 2 {
		t.Fatalf("select items = %#v", plan.SelectItems)
	}
	if plan.SelectItems[0].Name != "region" || plan.SelectItems[1].Name != "gmv" {
		t.Fatalf("select items = %#v", plan.SelectItems)
	}
	if len(plan.GroupBy) != 1 || plan.GroupBy[0] != "region" {
		t.Fatalf("group by = %#v", plan.GroupBy)
	}
	if len(plan.OrderBy) != 1 || !plan.OrderBy[0].Descending {
		t.Fatalf("order by = %#v", plan.OrderBy)
	}
	if plan.Limit != 10 {
		t.Fatalf("limit = %d", plan.Limit)
	}
	if len(plan.Where) != 1 || plan.Where[0].Dimension != "region" {
		t.Fatalf("where = %#v", plan.Where)
	}
}

func TestParseS2SQLRejectsEverythingOutsideTheGrammar(t *testing.T) {
	cases := []struct {
		name string
		sql  string
	}{
		{"from", "SELECT region FROM orders"},
		{"join", "SELECT region FROM orders JOIN customers ON orders.id = customers.id"},
		{"subquery", "SELECT region WHERE id IN (SELECT id FROM orders)"},
		{"with", "WITH x AS (SELECT 1) SELECT region"},
		{"window", "SELECT region OVER () FROM orders"},
		{"star", "SELECT * FROM orders"},
		{"function", "SELECT SUM(gmv) FROM orders"},
		{"aggregate", "SELECT COUNT(gmv)"},
		{"arithmetic", "SELECT gmv + 1"},
		{"alias", "SELECT region AS r"},
		{"union", "SELECT region UNION SELECT channel"},
		{"distinct", "SELECT DISTINCT region"},
		{"qualified column", "SELECT o.region"},
		{"multiple statements", "SELECT region; SELECT channel"},
		{"not", "SELECT region WHERE NOT region = 'north'"},
		{"like", "SELECT region WHERE region LIKE 'north%'"},
		{"between", "SELECT region WHERE region BETWEEN 'a' AND 'b'"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := ParseS2SQL(testCase.sql); err == nil {
				t.Fatalf("%q has to be refused", testCase.sql)
			}
		})
	}
}

func TestParseS2SQLReadsConditionsAndTimeTokens(t *testing.T) {
	plan, err := ParseS2SQL("SELECT gmv WHERE region = 'north' AND created_at = '@last_month'")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(plan.Where) != 1 || plan.Where[0].Op != OpAnd {
		t.Fatalf("where = %#v", plan.Where)
	}
	if len(plan.Where[0].Children) != 2 {
		t.Fatalf("children = %#v", plan.Where[0].Children)
	}
	token := plan.Where[0].Children[1].Values[0]
	if token.Kind != LiteralTimeToken || token.Value != "@last_month" {
		t.Fatalf("time token = %#v", token)
	}
}

func TestParseS2SQLReadsInConditions(t *testing.T) {
	plan, err := ParseS2SQL("SELECT gmv WHERE region IN ('north', 'central')")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	condition := plan.Where[0]
	if condition.Op != OpIn || len(condition.Values) != 2 {
		t.Fatalf("condition = %#v", condition)
	}
}

func TestParseS2SQLRejectsAnEmptyStatement(t *testing.T) {
	if _, err := ParseS2SQL("   "); err == nil {
		t.Fatal("an empty statement has to be refused")
	}
}

// The field whitelist is the second wall: a name that is not part of the
// candidate set never reaches the renderer.
func TestCorrectPlanRefusesAHallucinatedField(t *testing.T) {
	candidates := testCandidates()
	plan, err := ParseS2SQL("SELECT region, revenue")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	_, _, err = CorrectPlan(plan, candidates, "SELECT region, revenue")
	clarify, ok := err.(*ClarifyError)
	if !ok {
		t.Fatalf("expected a clarification, got %T: %v", err, err)
	}
	if !strings.Contains(clarify.Question, "revenue") {
		t.Fatalf("the clarification has to name the field: %s", clarify.Question)
	}
}

func TestCorrectPlanReplacesAnAliasWithItsTechnicalName(t *testing.T) {
	candidates := testCandidates()
	plan, err := ParseS2SQL("SELECT 銷售地區")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	corrected, _, err := CorrectPlan(plan, candidates, "SELECT 銷售地區")
	if err != nil {
		t.Fatalf("correct: %v", err)
	}
	if corrected.SelectItems[0].Name != "region" {
		t.Fatalf("select item = %#v", corrected.SelectItems[0])
	}
}

func TestCorrectPlanRefusesAValueOutsideTheValueMap(t *testing.T) {
	candidates := testCandidates()
	plan, err := ParseS2SQL("SELECT gmv WHERE region = '華東'")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	_, _, err = CorrectPlan(plan, candidates, "SELECT gmv WHERE region = '華東'")
	clarify, ok := err.(*ClarifyError)
	if !ok {
		t.Fatalf("expected a clarification, got %T: %v", err, err)
	}
	if !strings.Contains(clarify.Question, "華東") {
		t.Fatalf("the clarification has to name the value: %s", clarify.Question)
	}
}

func TestCorrectPlanKeepsAValueWhenTheValueMapIsEmpty(t *testing.T) {
	candidates := testCandidates()
	plan, err := ParseS2SQL("SELECT gmv WHERE channel = 'app'")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	corrected, _, err := CorrectPlan(plan, candidates, "SELECT gmv WHERE channel = 'app'")
	if err != nil {
		t.Fatalf("correct: %v", err)
	}
	if corrected.Where[0].Values[0].Value != "app" {
		t.Fatalf("value = %#v", corrected.Where[0].Values[0])
	}
}

func TestCorrectPlanRefusesAnUnknownTimeToken(t *testing.T) {
	candidates := testCandidates()
	plan, err := ParseS2SQL("SELECT gmv WHERE created_at = '@last_fortnight'")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	_, _, err = CorrectPlan(plan, candidates, "SELECT gmv WHERE created_at = '@last_fortnight'")
	clarify, ok := err.(*ClarifyError)
	if !ok {
		t.Fatalf("expected a clarification, got %T: %v", err, err)
	}
	if !strings.Contains(clarify.Question, "@last_fortnight") {
		t.Fatalf("the clarification has to name the token: %s", clarify.Question)
	}
}

func TestCorrectPlanAddsAMissingDimensionToTheGroupList(t *testing.T) {
	candidates := testCandidates()
	plan, err := ParseS2SQL("SELECT region, channel, gmv")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	corrected, warnings, err := CorrectPlan(plan, candidates, "SELECT region, channel, gmv")
	if err != nil {
		t.Fatalf("correct: %v", err)
	}
	if len(corrected.GroupBy) != 2 {
		t.Fatalf("group by = %#v", corrected.GroupBy)
	}
	if len(warnings) == 0 {
		t.Fatal("the added group has to be reported")
	}
}

func TestCorrectPlanRefusesAnAggregateInTheSemanticQuery(t *testing.T) {
	candidates := testCandidates()
	plan, err := ParseS2SQL("SELECT gmv")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	_, _, err = CorrectPlan(plan, candidates, "SELECT SUM(gmv)")
	if _, ok := err.(*ClarifyError); !ok {
		t.Fatalf("expected a clarification, got %T: %v", err, err)
	}
}

func TestCorrectPlanKeepsTheOtherConditionsOfAGroup(t *testing.T) {
	candidates := testCandidates()
	plan, err := ParseS2SQL(
		"SELECT gmv WHERE region = 'north' AND created_at = '@last_month'")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	corrected, _, err := CorrectPlan(plan, candidates,
		"SELECT gmv WHERE region = 'north' AND created_at = '@last_month'")
	if err != nil {
		t.Fatalf("correct: %v", err)
	}
	if len(corrected.Where) != 1 {
		t.Fatalf("where = %#v", corrected.Where)
	}
	group := corrected.Where[0]
	if len(group.Children) != 1 || group.Children[0].Dimension != "region" {
		t.Fatalf("children = %#v", group.Children)
	}
	if len(corrected.TimeRanges) != 1 || corrected.TimeRanges[0].Dimension != "created_at" {
		t.Fatalf("time ranges = %#v", corrected.TimeRanges)
	}
}
