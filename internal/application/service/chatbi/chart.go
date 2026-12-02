package chatbi

import (
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// Chart types the recommendation can return.
const (
	ChartTypeLine  = "line"
	ChartTypeBar   = "bar"
	ChartTypeKPI   = "kpi"
	ChartTypeTable = "table"
	ChartTypePie   = "pie"
)

// The roles a column plays in the result.
//
// The roles are what lets the front end tell a trend from a distribution
// without guessing from the column names: a time column makes a line, a
// category column makes a bar or a pie, a metric column makes the value.
const (
	ChartRoleTime     = "time"
	ChartRoleCategory = "category"
	ChartRoleMetric   = "metric"
)

// ChartSpec is the chart the front end should draw for a result.
//
// The recommendation is made by rules, not by a model: the shape of the
// query decides the shape of the chart, and a model in the loop would only
// make the same decision less predictably.
type ChartSpec struct {
	// Type is one of line, bar, kpi or table.
	Type string `json:"type"`
	// X is the dimension the chart groups by, for line and bar charts.
	X string `json:"x,omitempty"`
	// Y is the metric the chart plots.
	Y string `json:"y,omitempty"`
	// XLabel is the display name of the dimension.
	XLabel string `json:"x_label,omitempty"`
	// YLabel is the display name of the metric.
	YLabel string `json:"y_label,omitempty"`
	// XRole is the role of the horizontal axis: time or category.
	XRole string `json:"x_role,omitempty"`
	// YRole is the role of the vertical axis: metric.
	YRole string `json:"y_role,omitempty"`
	// ValueFormat is the number format of the metric, as the metric defines
	// it ("#,##0.00" and the like). The front end formats the numbers with
	// it, so the number on the chart looks the way the metric meant it.
	ValueFormat string `json:"value_format,omitempty"`
	// ValueUnit is the unit of the metric.
	ValueUnit string `json:"value_unit,omitempty"`
	// Filters are the conditions the query actually used, so the card can
	// say what it looked at.
	Filters []ChartFilter `json:"filters,omitempty"`
}

// ChartFilter is one condition the query used.
type ChartFilter struct {
	// Kind is "dimension" for a condition on a dimension and "scope" for
	// the scope of a metric.
	Kind string `json:"kind"`
	// Dimension is the technical name of the dimension, empty for a scope.
	Dimension string `json:"dimension,omitempty"`
	// Label is the display name of the condition.
	Label string `json:"label"`
	// Value is the value the condition used.
	Value string `json:"value"`
}

// RecommendChart picks the chart for a query.
//
// The rules are:
//
//   - a time dimension in the group list with one metric: a line
//   - one categorical dimension with one metric: a bar
//   - one metric and no dimension: a number
//   - anything else: a table
//
// A time dimension that only appears in the condition is not a dimension of
// the result, so it never turns the chart into a line.
func RecommendChart(plan *SemanticPlan, candidates *Candidates) ChartSpec {
	if plan == nil {
		return ChartSpec{Type: ChartTypeTable}
	}
	// The kinds are resolved here rather than trusted from the plan: the
	// chart is recommended from the same semantic model the query was
	// rendered from.
	metrics := []string{}
	dimensions := []string{}
	for _, item := range plan.SelectItems {
		if candidates != nil && candidates.MetricByName(item.Name) != nil {
			metrics = append(metrics, item.Name)
			continue
		}
		dimensions = append(dimensions, item.Name)
	}

	if len(metrics) != 1 {
		return ChartSpec{Type: ChartTypeTable}
	}
	metric := candidates.MetricByName(metrics[0])

	if len(dimensions) == 0 {
		spec := ChartSpec{Type: ChartTypeKPI, Y: metrics[0], YRole: ChartRoleMetric}
		applyMetricFormat(&spec, metric)
		return spec
	}
	if len(dimensions) > 1 {
		return ChartSpec{Type: ChartTypeTable}
	}

	dimension := candidates.DimensionByName(dimensions[0])
	if dimension == nil {
		return ChartSpec{Type: ChartTypeTable}
	}
	spec := ChartSpec{X: dimension.BizName, XLabel: dimension.Name, Y: metrics[0], YRole: ChartRoleMetric}
	applyMetricFormat(&spec, metric)
	if isTimeDimension(dimension) {
		spec.Type = ChartTypeLine
		spec.XRole = ChartRoleTime
	} else {
		spec.Type = ChartTypeBar
		spec.XRole = ChartRoleCategory
	}
	return spec
}

// applyMetricFormat copies the number format and the unit of the metric into
// the chart recommendation.
func applyMetricFormat(spec *ChartSpec, metric *types.BiMetric) {
	if metric == nil {
		return
	}
	spec.YLabel = metric.Name
	spec.ValueFormat = metric.DataFormat
	spec.ValueUnit = metric.Unit
}

// ChartFilters lists the conditions the query used.
//
// The front end has no semantic model, so it cannot work out that the
// metric was scoped to "status = 'PAID'" or that the question was about
// one region. The conditions travel with the result.
func ChartFilters(plan *SemanticPlan, candidates *Candidates, scope string) []ChartFilter {
	filters := []ChartFilter{}
	if plan == nil {
		return filters
	}
	for _, condition := range plan.Where {
		for _, filter := range conditionFilters(condition, candidates) {
			filters = append(filters, filter)
		}
	}
	if strings.TrimSpace(scope) != "" {
		filters = append(filters, ChartFilter{
			Kind:  "scope",
			Label: "口徑",
			Value: scope,
		})
	}
	return filters
}

// conditionFilters turns one condition into the filters it represents.
func conditionFilters(condition *PlanCondition, candidates *Candidates) []ChartFilter {
	if condition == nil {
		return nil
	}
	filters := []ChartFilter{}
	label := condition.Dimension
	if candidates != nil {
		if dimension := candidates.DimensionByName(condition.Dimension); dimension != nil {
			label = dimension.Name
		}
	}
	for _, value := range condition.Values {
		filters = append(filters, ChartFilter{
			Kind:      "dimension",
			Dimension: condition.Dimension,
			Label:     label,
			Value:     value.Value,
		})
	}
	for _, child := range condition.Children {
		filters = append(filters, conditionFilters(child, candidates)...)
	}
	return filters
}

// dimensionIsTime reports whether a dimension holds time values.
func dimensionIsTime(dimension *types.BiDimension) bool {
	return isTimeDimension(dimension)
}
