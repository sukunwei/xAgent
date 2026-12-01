package chatbi

import (
	"github.com/Tencent/WeKnora/internal/types"
)

// Chart types the recommendation can return.
const (
	ChartTypeLine  = "line"
	ChartTypeBar   = "bar"
	ChartTypeKPI   = "kpi"
	ChartTypeTable = "table"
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
		spec := ChartSpec{Type: ChartTypeKPI, Y: metrics[0]}
		if metric != nil {
			spec.YLabel = metric.Name
		}
		return spec
	}
	if len(dimensions) > 1 {
		return ChartSpec{Type: ChartTypeTable}
	}

	dimension := candidates.DimensionByName(dimensions[0])
	if dimension == nil {
		return ChartSpec{Type: ChartTypeTable}
	}
	spec := ChartSpec{X: dimension.BizName, XLabel: dimension.Name, Y: metrics[0]}
	if metric != nil {
		spec.YLabel = metric.Name
	}
	if isTimeDimension(dimension) {
		spec.Type = ChartTypeLine
	} else {
		spec.Type = ChartTypeBar
	}
	return spec
}

// dimensionIsTime reports whether a dimension holds time values.
func dimensionIsTime(dimension *types.BiDimension) bool {
	return isTimeDimension(dimension)
}
