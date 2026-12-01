package chatbi

import "strings"

// The semantic plan is the structured form of S2SQL-Lite. It is what the
// renderer consumes; the language model's text never reaches the physical
// SQL directly.
//
// The plan is deliberately small: a select list of semantic elements, a
// condition tree, a group list, a having list, an order list and a limit.
// Anything the grammar does not allow simply has no place to live here.

// Plan item kinds.
const (
	PlanItemMetric    = "metric"
	PlanItemDimension = "dimension"
)

// Comparison operators the grammar allows in a condition.
const (
	OpEqual        = "="
	OpNotEqual     = "!="
	OpGreater      = ">"
	OpGreaterEqual = ">="
	OpLess         = "<"
	OpLessEqual    = "<="
	OpIn           = "IN"
)

// Logical operators that combine conditions.
const (
	OpAnd = "AND"
	OpOr  = "OR"
)

// Literal kinds.
const (
	LiteralString = "string"
	LiteralNumber = "number"
	LiteralBool   = "bool"
	LiteralNull   = "null"
	// LiteralTimeToken is a relative time such as '@last_month'. The renderer
	// turns it into a range; the language model never picks a date itself.
	LiteralTimeToken = "time_token"
)

// PlanItem is one entry of the select list: a metric or a dimension,
// referenced by its technical name.
type PlanItem struct {
	// Name is the biz_name of the semantic element.
	Name string
	// Kind is PlanItemMetric or PlanItemDimension.
	Kind string
}

// PlanLiteral is a value in a condition.
type PlanLiteral struct {
	Kind  string
	Value string
}

// PlanCondition is a node of the condition tree.
//
// A node is either a group (Op is OpAnd or OpOr, with Children) or a
// comparison (Op is one of the comparison operators, with Dimension and
// Values).
type PlanCondition struct {
	Op string
	// Dimension is the technical name of the dimension being compared.
	Dimension string
	// Values holds the compared values. An IN condition has several.
	Values []PlanLiteral
	// Children are the operands of a group.
	Children []*PlanCondition
}

// PlanOrder is one ORDER BY entry.
type PlanOrder struct {
	// Name is the technical name of the metric or dimension.
	Name string
	// Descending is true for DESC.
	Descending bool
}

// SemanticPlan is the structured form of an S2SQL-Lite query.
type SemanticPlan struct {
	SelectItems []PlanItem
	Where       []*PlanCondition
	GroupBy     []string
	Having      []*PlanCondition
	OrderBy     []PlanOrder
	// TimeRanges are the resolved time windows applied to a dimension. A
	// question's own time condition becomes one; a question without a time
	// condition gets the dataset's default range.
	TimeRanges []TimeRange
	// Limit is the requested row limit. Zero means "not specified".
	Limit int
}

// TimeRange is a resolved time window over one dimension.
//
// The bounds are SQL expressions, not dates: they are computed in the
// database from current_date, never from the application clock.
type TimeRange struct {
	// Dimension is the technical name of the time dimension.
	Dimension string
	// Start is the inclusive lower bound.
	Start string
	// End is the exclusive upper bound.
	End string
	// Source is "token" for a range the question asked for and "default" for
	// the dataset's default range.
	Source string
}

// MetricNames returns the metric entries of the select list.
func (p *SemanticPlan) MetricNames() []string {
	names := make([]string, 0, len(p.SelectItems))
	for _, item := range p.SelectItems {
		if item.Kind == PlanItemMetric {
			names = append(names, item.Name)
		}
	}
	return names
}

// DimensionNames returns the dimension entries of the select list.
func (p *SemanticPlan) DimensionNames() []string {
	names := make([]string, 0, len(p.SelectItems))
	for _, item := range p.SelectItems {
		if item.Kind == PlanItemDimension {
			names = append(names, item.Name)
		}
	}
	return names
}

// HasConditionOn reports whether the plan says anything about the given
// dimension, either through a condition or through a resolved time range.
func (p *SemanticPlan) HasConditionOn(name string) bool {
	for _, condition := range p.Where {
		if conditionMentions(condition, name) {
			return true
		}
	}
	for _, timeRange := range p.TimeRanges {
		if timeRange.Dimension == name {
			return true
		}
	}
	return false
}

// conditionMentions walks the condition tree looking for a dimension.
func conditionMentions(condition *PlanCondition, name string) bool {
	if condition == nil {
		return false
	}
	if strings.EqualFold(condition.Dimension, name) {
		return true
	}
	for _, child := range condition.Children {
		if conditionMentions(child, name) {
			return true
		}
	}
	return false
}

// Clone returns a deep copy, so a correction step can rewrite one plan
// without touching the one the caller still holds.
func (p *SemanticPlan) Clone() *SemanticPlan {
	if p == nil {
		return nil
	}
	clone := &SemanticPlan{Limit: p.Limit}
	clone.SelectItems = append([]PlanItem(nil), p.SelectItems...)
	clone.GroupBy = append([]string(nil), p.GroupBy...)
	clone.OrderBy = append([]PlanOrder(nil), p.OrderBy...)
	clone.TimeRanges = append([]TimeRange(nil), p.TimeRanges...)
	clone.Where = cloneConditions(p.Where)
	clone.Having = cloneConditions(p.Having)
	return clone
}

func cloneConditions(conditions []*PlanCondition) []*PlanCondition {
	if conditions == nil {
		return nil
	}
	out := make([]*PlanCondition, 0, len(conditions))
	for _, condition := range conditions {
		if condition == nil {
			continue
		}
		copied := &PlanCondition{
			Op:        condition.Op,
			Dimension: condition.Dimension,
		}
		if condition.Values != nil {
			copied.Values = append([]PlanLiteral(nil), condition.Values...)
		}
		copied.Children = cloneConditions(condition.Children)
		out = append(out, copied)
	}
	return out
}
