package chatbi

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// tableAlias is the alias the physical SQL gives to the semantic model's
// table. Everything the renderer produces for that table is qualified with
// it.
const tableAlias = "o"

// RenderResult is the physical SQL of a plan, with the warnings that came
// with it.
type RenderResult struct {
	// SQL is the physical query.
	SQL string
	// Warnings explain what the renderer had to assume.
	Warnings []string
	// Scope is the metric scope the query applied, empty when the metrics
	// carry none. It travels with the result so the card can say what the
	// numbers were counted over.
	Scope string
}

// RenderPlan turns a corrected plan into physical SQL.
//
// The renderer only knows the plan and the semantic model. It never sees the
// text the language model wrote, so there is no way for an unexpected
// fragment of that text to reach the database.
func RenderPlan(plan *SemanticPlan, candidates *Candidates, dialect Dialect) (*RenderResult, error) {
	if plan == nil || candidates == nil || candidates.Dataset == nil {
		return nil, fmt.Errorf("cannot render without a plan and a dataset")
	}
	dataset := candidates.Dataset

	metrics := map[string]*types.BiMetric{}
	for _, metric := range candidates.Metrics {
		metrics[metric.BizName] = metric
	}

	// The scope of the metrics in this query has to agree before anything is
	// rendered: one scope is applied once, and two different scopes would
	// silently apply one metric's definition to another.
	scope, scopeErr := resolveMetricScope(plan, candidates, metrics)
	if scopeErr != nil {
		return nil, scopeErr
	}

	selectedMetric := map[string]bool{}
	selectItems := make([]string, 0, len(plan.SelectItems))
	for _, item := range plan.SelectItems {
		if item.Kind == PlanItemMetric {
			selectedMetric[item.Name] = true
			expression, err := expandMetric(metrics[item.Name], metrics, dialect, 0)
			if err != nil {
				return nil, err
			}
			selectItems = append(selectItems,
				fmt.Sprintf("%s AS %s", expression, item.Name))
			continue
		}
		dimension := candidates.DimensionByName(item.Name)
		if dimension == nil {
			return nil, fmt.Errorf("dimension %q is not part of the candidate set", item.Name)
		}
		selectItems = append(selectItems, fmt.Sprintf("%s AS %s",
			physicalExpression(dimension.Expr, dialect), item.Name))
	}
	if len(selectItems) == 0 {
		return nil, fmt.Errorf("nothing to select")
	}

	where := []string{}
	for _, condition := range plan.Where {
		rendered, err := renderCondition(condition, candidates, metrics, dialect)
		if err != nil {
			return nil, err
		}
		where = append(where, rendered)
	}
	for _, timeRange := range plan.TimeRanges {
		dimension := candidates.DimensionByName(timeRange.Dimension)
		if dimension == nil {
			return nil, fmt.Errorf("time dimension %q is not part of the candidate set", timeRange.Dimension)
		}
		column := physicalExpression(dimension.Expr, dialect)
		where = append(where, fmt.Sprintf("%s >= %s", column, timeRange.Start))
		where = append(where, fmt.Sprintf("%s < %s", column, timeRange.End))
	}
	if scope != "" {
		qualified, err := qualifyColumns(scope, scopeColumns(scope), tableAlias)
		if err != nil {
			return nil, err
		}
		where = append(where, fmt.Sprintf("(%s)", qualified))
	}

	groupBy := []string{}
	for _, name := range plan.GroupBy {
		dimension := candidates.DimensionByName(name)
		if dimension == nil {
			return nil, fmt.Errorf("cannot group by %q: it is not a dimension", name)
		}
		groupBy = append(groupBy, physicalExpression(dimension.Expr, dialect))
	}

	having := []string{}
	for _, condition := range plan.Having {
		rendered, err := renderCondition(condition, candidates, metrics, dialect)
		if err != nil {
			return nil, err
		}
		having = append(having, rendered)
	}

	orderBy := []string{}
	for _, order := range plan.OrderBy {
		if metric, ok := metrics[order.Name]; ok {
			expression := order.Name
			if !selectedMetric[order.Name] {
				expanded, err := expandMetric(metric, metrics, dialect, 0)
				if err != nil {
					return nil, err
				}
				expression = expanded
			}
			orderBy = append(orderBy, expression)
		} else {
			dimension := candidates.DimensionByName(order.Name)
			if dimension == nil {
				return nil, fmt.Errorf("cannot order by %q", order.Name)
			}
			orderBy = append(orderBy, physicalExpression(dimension.Expr, dialect))
		}
		if order.Descending {
			orderBy[len(orderBy)-1] += " DESC"
		} else {
			orderBy[len(orderBy)-1] += " ASC"
		}
	}

	limit := plan.Limit
	if limit == 0 {
		limit = dataset.RowLimit
	}
	if limit <= 0 {
		limit = 1000
	}
	if dataset.RowLimit > 0 && limit > dataset.RowLimit {
		return nil, &LimitExceededError{Requested: limit, Allowed: dataset.RowLimit}
	}

	statements := []string{}
	statements = append(statements, "SELECT "+strings.Join(selectItems, ",\n       "))
	statements = append(statements, fmt.Sprintf("FROM %s %s",
		dialect.QuoteIdent(dataset.PhysicalTable), tableAlias))
	if len(where) > 0 {
		statements = append(statements, "WHERE "+strings.Join(where, "\n  AND "))
	}
	if len(groupBy) > 0 {
		statements = append(statements, "GROUP BY "+strings.Join(groupBy, ", "))
	}
	if len(having) > 0 {
		statements = append(statements, "HAVING "+strings.Join(having, "\n  AND "))
	}
	if len(orderBy) > 0 {
		statements = append(statements, "ORDER BY "+strings.Join(orderBy, ", "))
	}
	statements = append(statements, fmt.Sprintf("LIMIT %d", limit))

	return &RenderResult{
		SQL:   strings.Join(statements, "\n"),
		Scope: scope,
	}, nil
}

// LimitExceededError is returned when a question asks for more rows than the
// semantic model allows.
//
// The query is refused rather than truncated: a truncated answer looks like a
// complete one.
type LimitExceededError struct {
	Requested int
	Allowed   int
}

// Error implements the error interface.
func (e *LimitExceededError) Error() string {
	return fmt.Sprintf("requested %d rows, but the semantic model allows at most %d", e.Requested, e.Allowed)
}

// resolveMetricScope reads the scope of every measure in the query.
//
// All of them have to carry the same scope, and the scope has to be present
// on all of them or on none of them. Anything else would apply one metric's
// definition to another metric, which changes the number without saying so.
func resolveMetricScope(
	plan *SemanticPlan,
	candidates *Candidates,
	metrics map[string]*types.BiMetric,
) (string, error) {
	used := map[string]bool{}
	for _, name := range plan.MetricNames() {
		used[name] = true
	}
	for _, order := range plan.OrderBy {
		if _, ok := metrics[order.Name]; ok {
			used[order.Name] = true
		}
	}
	for _, condition := range plan.Having {
		if condition != nil && condition.Dimension != "" {
			if _, ok := metrics[condition.Dimension]; ok {
				used[condition.Dimension] = true
			}
		}
	}

	scope := ""
	seen := false
	for _, name := range sortedKeys(used) {
		metric := metrics[name]
		if metric == nil || metric.DefineType != types.BiDefineTypeMeasure {
			continue
		}
		current := strings.TrimSpace(metric.FilterSQL)
		if !seen {
			scope = current
			seen = true
			continue
		}
		if current != scope {
			return "", NewClarifyError(
				"這次問到的指標口徑不一致，請分開問或先統一口徑。", nil,
				"指標口徑不一致",
			)
		}
	}
	return scope, nil
}

// sortedKeys returns the keys of a set in a stable order, so the rendering
// of a query does not depend on map iteration.
func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sortStrings(keys)
	return keys
}

// expandMetric renders a metric.
//
// A MEASURE becomes its aggregation over its expression. A METRIC becomes
// the expansion of the metrics it is built from, with no aggregation on top:
// the aggregation already happened inside the measures.
func expandMetric(
	metric *types.BiMetric,
	metrics map[string]*types.BiMetric,
	dialect Dialect,
	depth int,
) (string, error) {
	if metric == nil {
		return "", fmt.Errorf("metric is missing")
	}
	if depth > 16 {
		return "", fmt.Errorf("metric %q nests too deeply", metric.BizName)
	}
	if metric.DefineType == types.BiDefineTypeMeasure {
		return renderAggregation(metric.Agg, physicalExpression(metric.Expr, dialect)), nil
	}

	replacements := map[string]string{}
	for _, referenced := range ReferencedMetrics(metric.Expr) {
		child, ok := metrics[referenced]
		if !ok {
			return "", fmt.Errorf("metric %q refers to the unknown metric %q", metric.BizName, referenced)
		}
		expansion, err := expandMetric(child, metrics, dialect, depth+1)
		if err != nil {
			return "", err
		}
		replacements[referenced] = wrapComposite(expansion)
	}
	return substituteIdentifiers(metric.Expr, replacements), nil
}

// wrapComposite puts parentheses around an expression that needs them.
//
// A function call binds tightly enough to stand on its own; an expression
// with an operator at the top level does not, and would change meaning when
// it is substituted into a larger expression.
func wrapComposite(expression string) string {
	depth := 0
	for _, char := range expression {
		switch char {
		case '(':
			depth++
		case ')':
			depth--
		case '+', '-', '*', '/', '%':
			if depth == 0 {
				return "(" + expression + ")"
			}
		}
	}
	return expression
}

// renderAggregation renders an aggregation over an expression.
func renderAggregation(agg string, expression string) string {
	switch strings.ToUpper(strings.TrimSpace(agg)) {
	case "COUNT_DISTINCT":
		return fmt.Sprintf("COUNT(DISTINCT %s)", expression)
	case "", "SUM":
		return fmt.Sprintf("SUM(%s)", expression)
	default:
		return fmt.Sprintf("%s(%s)", strings.ToUpper(strings.TrimSpace(agg)), expression)
	}
}

// identifierPattern finds the identifiers of an expression.
var identifierPattern = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)

// substituteIdentifiers replaces the identifiers of an expression with the
// given SQL, leaving everything else alone.
//
// It is used to expand a derived metric: the expression names other metrics,
// and each name becomes the SQL of that metric.
func substituteIdentifiers(expression string, replacements map[string]string) string {
	return identifierPattern.ReplaceAllStringFunc(expression, func(match string) string {
		if replacement, ok := replacements[match]; ok {
			return replacement
		}
		return match
	})
}

// simpleIdentifier reports whether an expression is a plain column name, and
// therefore can be qualified with the table alias.
var simpleIdentifierPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// physicalExpression renders a physical expression of the semantic model.
//
// A plain column name is qualified with the table alias; anything else is
// used as it is, because the model author wrote it on purpose.
func physicalExpression(expression string, dialect Dialect) string {
	trimmed := strings.TrimSpace(expression)
	if simpleIdentifierPattern.MatchString(trimmed) {
		return tableAlias + "." + trimmed
	}
	return trimmed
}

// renderCondition renders one condition of the plan.
func renderCondition(
	condition *PlanCondition,
	candidates *Candidates,
	metrics map[string]*types.BiMetric,
	dialect Dialect,
) (string, error) {
	if condition == nil {
		return "", fmt.Errorf("empty condition")
	}
	switch condition.Op {
	case OpAnd, OpOr:
		parts := make([]string, 0, len(condition.Children))
		for _, child := range condition.Children {
			rendered, err := renderCondition(child, candidates, metrics, dialect)
			if err != nil {
				return "", err
			}
			parts = append(parts, rendered)
		}
		if len(parts) == 0 {
			return "", fmt.Errorf("empty condition group")
		}
		joiner := " AND "
		if condition.Op == OpOr {
			joiner = " OR "
		}
		if len(parts) == 1 {
			// A group of one is the condition itself.
			return parts[0], nil
		}
		return "(" + strings.Join(parts, joiner) + ")", nil
	}

	left, err := conditionLeftSide(condition.Dimension, candidates, metrics, dialect)
	if err != nil {
		return "", err
	}
	if condition.Op == OpIn {
		values := make([]string, 0, len(condition.Values))
		for _, value := range condition.Values {
			rendered, err := renderLiteral(value, dialect)
			if err != nil {
				return "", err
			}
			values = append(values, rendered)
		}
		return fmt.Sprintf("%s IN (%s)", left, strings.Join(values, ", ")), nil
	}
	if len(condition.Values) != 1 {
		return "", fmt.Errorf("a comparison needs exactly one value")
	}
	right, err := renderLiteral(condition.Values[0], dialect)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s %s %s", left, condition.Op, right), nil
}

// conditionLeftSide renders the column or metric a condition compares.
func conditionLeftSide(
	name string,
	candidates *Candidates,
	metrics map[string]*types.BiMetric,
	dialect Dialect,
) (string, error) {
	if metric, ok := metrics[name]; ok {
		return expandMetric(metric, metrics, dialect, 0)
	}
	dimension := candidates.DimensionByName(name)
	if dimension == nil {
		return "", fmt.Errorf("%q is not part of the candidate set", name)
	}
	return physicalExpression(dimension.Expr, dialect), nil
}

// renderLiteral renders a value of a condition.
func renderLiteral(literal PlanLiteral, dialect Dialect) (string, error) {
	switch literal.Kind {
	case LiteralString:
		return dialect.QuoteLiteral(literal.Value), nil
	case LiteralNumber:
		return literal.Value, nil
	case LiteralBool:
		return strings.ToUpper(literal.Value), nil
	case LiteralNull:
		return "NULL", nil
	case LiteralTimeToken:
		return "", fmt.Errorf("a time token must be resolved before rendering")
	default:
		return "", fmt.Errorf("unsupported value")
	}
}
