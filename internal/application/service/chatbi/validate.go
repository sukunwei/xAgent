package chatbi

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// AllowedFunctions are the functions a physical BI query may call.
//
// The list is explicit rather than the shared "safe functions" set: the
// shared set contains a batch of string functions this module never emits,
// and it does not contain the ones a later phase would need. Only the
// functions the renderer actually produces belong here.
var AllowedFunctions = []string{
	"count",
	"sum",
	"avg",
	"min",
	"max",
	"coalesce",
	"nullif",
	"date_trunc",
	"extract",
	"date_part",
	"current_date",
	"current_timestamp",
}

// allowedFunctionSet is the lookup form of AllowedFunctions.
var allowedFunctionSet = func() map[string]bool {
	set := make(map[string]bool, len(AllowedFunctions))
	for _, name := range AllowedFunctions {
		set[strings.ToLower(name)] = true
	}
	return set
}()

// AllowedAggregationFunctions are the aggregations a metric may name.
var AllowedAggregationFunctions = []string{
	"SUM", "AVG", "MAX", "MIN", "COUNT", "COUNT_DISTINCT",
}

// IsAllowedAggregation reports whether an aggregation may be used by a
// metric definition.
func IsAllowedAggregation(agg string) bool {
	upper := strings.ToUpper(strings.TrimSpace(agg))
	for _, allowed := range AllowedAggregationFunctions {
		if upper == allowed {
			return true
		}
	}
	return false
}

// ValidationError explains why a definition was refused.
type ValidationError struct {
	// Field names the column at fault, when the problem belongs to one.
	Field string
	// Message is the reason, written for the person who is editing the
	// model.
	Message string
}

// Error implements the error interface.
func (e *ValidationError) Error() string {
	if e.Field == "" {
		return e.Message
	}
	return e.Field + ": " + e.Message
}

// ValidateMetricDefinition checks one metric definition.
//
// The checks run when the metric is written, not when a question is asked:
// a definition that would produce a wrong number must never reach the
// question-answering path.
func ValidateMetricDefinition(
	metric *types.BiMetric,
	datasetMetrics []*types.BiMetric,
) error {
	if metric == nil {
		return &ValidationError{Message: "metric is nil"}
	}
	if strings.TrimSpace(metric.BizName) == "" {
		return &ValidationError{Field: "biz_name", Message: "technical name is required"}
	}
	if !isPlainIdentifier(metric.BizName) {
		return &ValidationError{
			Field:   "biz_name",
			Message: "technical name must be an ASCII identifier starting with a letter or underscore",
		}
	}
	if metric.DefineType != types.BiDefineTypeMeasure && metric.DefineType != types.BiDefineTypeMetric {
		return &ValidationError{
			Field:   "define_type",
			Message: "define type must be MEASURE or METRIC",
		}
	}
	if metric.MetricType != types.BiMetricTypeAtomic && metric.MetricType != types.BiMetricTypeDerived {
		return &ValidationError{
			Field:   "metric_type",
			Message: "metric type must be ATOMIC or DERIVED",
		}
	}
	if strings.TrimSpace(metric.Expr) == "" {
		return &ValidationError{Field: "expr", Message: "expression is required"}
	}

	if metric.DefineType == types.BiDefineTypeMeasure {
		if !IsAllowedAggregation(metric.Agg) {
			return &ValidationError{
				Field:   "agg",
				Message: fmt.Sprintf("aggregation %q is not supported", metric.Agg),
			}
		}
		if ExpressionHasAggregate(metric.Expr) {
			return &ValidationError{
				Field:   "expr",
				Message: "a measure's expression must not contain an aggregation; the agg column decides it",
			}
		}
		if _, err := AnalyzeMetricExpr(metric.Expr); err != nil {
			return &ValidationError{Field: "expr", Message: err.Error()}
		}
	} else {
		if strings.TrimSpace(metric.Agg) != "" && !IsAllowedAggregation(metric.Agg) {
			return &ValidationError{
				Field:   "agg",
				Message: fmt.Sprintf("aggregation %q is not supported", metric.Agg),
			}
		}
		if ExpressionHasAggregate(metric.Expr) {
			return &ValidationError{
				Field:   "expr",
				Message: "a derived metric's expression must not contain an aggregation",
			}
		}
		referenced, err := AnalyzeMetricExpr(metric.Expr)
		if err != nil {
			return &ValidationError{Field: "expr", Message: err.Error()}
		}
		known := map[string]bool{}
		for _, other := range datasetMetrics {
			if other.ID == metric.ID {
				continue
			}
			known[other.BizName] = true
		}
		for _, name := range referenced {
			if !known[name] {
				return &ValidationError{
					Field:   "expr",
					Message: fmt.Sprintf("referenced metric %q does not exist in this dataset", name),
				}
			}
		}
	}

	if err := ValidateFilterSQL(metric.FilterSQL); err != nil {
		return &ValidationError{Field: "filter_sql", Message: err.Error()}
	}
	return nil
}

// ValidateMetricGraph refuses a set of metrics whose references form a
// cycle.
//
// A cycle would make the expansion of a derived metric loop forever, so it
// is caught when the model is written rather than when a question is asked.
func ValidateMetricGraph(metrics []*types.BiMetric) error {
	dependencies := map[string][]string{}
	for _, metric := range metrics {
		if metric.DefineType != types.BiDefineTypeMetric {
			continue
		}
		dependencies[metric.BizName] = ReferencedMetrics(metric.Expr)
	}

	// Depth-first search with a visiting set; a back edge is a cycle.
	const (
		unvisited = 0
		visiting  = 1
		done      = 2
	)
	state := map[string]int{}
	var stack []string

	var visit func(name string) error
	visit = func(name string) error {
		switch state[name] {
		case visiting:
			cycle := append(append([]string{}, stack...), name)
			return &ValidationError{
				Field:   "expr",
				Message: fmt.Sprintf("metric references form a cycle: %s", strings.Join(cycle, " -> ")),
			}
		case done:
			return nil
		}
		state[name] = visiting
		stack = append(stack, name)
		for _, dependency := range dependencies[name] {
			if _, exists := dependencies[dependency]; !exists {
				continue
			}
			if err := visit(dependency); err != nil {
				return err
			}
		}
		stack = stack[:len(stack)-1]
		state[name] = done
		return nil
	}

	names := make([]string, 0, len(dependencies))
	for name := range dependencies {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := visit(name); err != nil {
			return err
		}
	}
	return nil
}

// ValidateDimensionDefinition checks one dimension definition.
func ValidateDimensionDefinition(dimension *types.BiDimension) error {
	if dimension == nil {
		return &ValidationError{Message: "dimension is nil"}
	}
	if strings.TrimSpace(dimension.BizName) == "" {
		return &ValidationError{Field: "biz_name", Message: "technical name is required"}
	}
	if !isPlainIdentifier(dimension.BizName) {
		return &ValidationError{
			Field:   "biz_name",
			Message: "technical name must be an ASCII identifier starting with a letter or underscore",
		}
	}
	if strings.TrimSpace(dimension.Expr) == "" {
		return &ValidationError{Field: "expr", Message: "physical expression is required"}
	}
	switch dimension.DimType {
	case types.BiDimTypeCategorical, types.BiDimTypeTime,
		types.BiDimTypePartitionTime, types.BiDimTypePrimaryKey:
	default:
		return &ValidationError{
			Field:   "dim_type",
			Message: "dimension type must be categorical, time, partition_time or primary_key",
		}
	}
	return nil
}

// ValidateDatasetDefinition checks one dataset definition.
func ValidateDatasetDefinition(dataset *types.BiDataset) error {
	if dataset == nil {
		return &ValidationError{Message: "dataset is nil"}
	}
	if strings.TrimSpace(dataset.BizName) == "" {
		return &ValidationError{Field: "biz_name", Message: "technical name is required"}
	}
	if !isPlainIdentifier(dataset.BizName) {
		return &ValidationError{
			Field:   "biz_name",
			Message: "technical name must be an ASCII identifier starting with a letter or underscore",
		}
	}
	if dataset.ModelType != "table_query" {
		return &ValidationError{
			Field:   "model_type",
			Message: "only the table_query model is supported",
		}
	}
	if strings.TrimSpace(dataset.PhysicalTable) == "" {
		return &ValidationError{Field: "table_name", Message: "physical table is required"}
	}
	if strings.Contains(dataset.PhysicalTable, ".") {
		return &ValidationError{
			Field:   "table_name",
			Message: "the table name must be unqualified; the schema comes from the connection's search_path",
		}
	}
	if dataset.RowLimit < 0 {
		return &ValidationError{Field: "row_limit", Message: "row limit must not be negative"}
	}
	return nil
}

// isPlainIdentifier reports whether a name is a plain ASCII identifier.
//
// The semantic representation is parsed by the PostgreSQL parser and the
// physical SQL never quotes a semantic name, so a name that is not a plain
// identifier could not survive the round trip.
func isPlainIdentifier(name string) bool {
	if name == "" {
		return false
	}
	for i, char := range name {
		switch {
		case char >= 'a' && char <= 'z':
		case char >= 'A' && char <= 'Z':
		case char == '_':
		case char >= '0' && char <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}
