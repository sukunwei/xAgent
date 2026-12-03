package chatbi

import (
	"fmt"
	"strings"

	pg_query "github.com/pganalyze/pg_query_go/v6"
)

// A metric expression is either a physical expression of a MEASURE or a
// composition of other metrics for a METRIC.
//
// Both are read with the same parser: the expression is wrapped in a SELECT
// and the resulting tree is walked. A MEASURE may only mention columns and
// constants; a METRIC may only mention other metrics, columns and constants
// combined with arithmetic. A function call is never allowed, because an
// aggregation inside a metric definition would be applied twice.

// AnalyzeMetricExpr reads a metric expression and returns the names it
// mentions.
//
// The names are the columns of the expression, which for a METRIC are the
// technical names of the metrics it is built from.
func AnalyzeMetricExpr(expr string) ([]string, error) {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return nil, fmt.Errorf("expression is empty")
	}
	tree, err := pg_query.Parse("SELECT " + trimmed)
	if err != nil {
		return nil, fmt.Errorf("expression does not parse: %w", err)
	}
	if len(tree.Stmts) != 1 {
		return nil, fmt.Errorf("expression must be a single expression")
	}
	selectStmt := tree.Stmts[0].GetStmt().GetSelectStmt()
	if selectStmt == nil {
		return nil, fmt.Errorf("expression must be a single expression")
	}
	if len(selectStmt.GetTargetList()) != 1 {
		return nil, fmt.Errorf("expression must be a single expression")
	}
	if len(selectStmt.GetFromClause()) > 0 {
		return nil, fmt.Errorf("expression must not read from a table")
	}
	target := selectStmt.GetTargetList()[0].GetResTarget()
	if target == nil {
		return nil, fmt.Errorf("expression must be a single expression")
	}

	names := []string{}
	seen := map[string]bool{}
	if err := collectMetricNames(target.GetVal(), &names, seen); err != nil {
		return nil, err
	}
	return names, nil
}

// collectMetricNames walks an expression and collects the column names.
func collectMetricNames(node *pg_query.Node, names *[]string, seen map[string]bool) error {
	if node == nil {
		return nil
	}
	switch {
	case node.GetColumnRef() != nil:
		column := node.GetColumnRef()
		fields := column.GetFields()
		if len(fields) != 1 {
			return fmt.Errorf("expression must use unqualified names")
		}
		name := fields[0].GetString_()
		if name == nil {
			return fmt.Errorf("expression must use plain identifiers")
		}
		if !seen[name.GetSval()] {
			seen[name.GetSval()] = true
			*names = append(*names, name.GetSval())
		}
		return nil

	case node.GetAConst() != nil:
		return nil

	case node.GetAExpr() != nil:
		expression := node.GetAExpr()
		if expression.GetKind() != pg_query.A_Expr_Kind_AEXPR_OP {
			return fmt.Errorf("expression may only use arithmetic")
		}
		operator, err := operatorName(expression.GetName())
		if err != nil || !isArithmeticOperator(operator) {
			return fmt.Errorf("expression may only use arithmetic")
		}
		if err := collectMetricNames(expression.GetLexpr(), names, seen); err != nil {
			return err
		}
		return collectMetricNames(expression.GetRexpr(), names, seen)

	case node.GetTypeCast() != nil:
		return collectMetricNames(node.GetTypeCast().GetArg(), names, seen)

	default:
		return fmt.Errorf("expression holds an unsupported element: %s", describeNode(node))
	}
}

// isArithmeticOperator reports whether an operator is arithmetic.
func isArithmeticOperator(operator string) bool {
	switch operator {
	case "+", "-", "*", "/", "%":
		return true
	default:
		return false
	}
}

// ExpressionHasAggregate reports whether an expression contains an
// aggregation.
func ExpressionHasAggregate(expr string) bool {
	tree, err := pg_query.Parse("SELECT " + strings.TrimSpace(expr))
	if err != nil {
		// An expression that does not parse is rejected by the caller
		// anyway; treat it as suspicious here.
		return aggregatePattern.MatchString(expr)
	}
	if len(tree.Stmts) != 1 {
		return true
	}
	selectStmt := tree.Stmts[0].GetStmt().GetSelectStmt()
	if selectStmt == nil || len(selectStmt.GetTargetList()) != 1 {
		return true
	}
	return nodeHasAggregate(selectStmt.GetTargetList()[0].GetResTarget().GetVal())
}

// nodeHasAggregate walks an expression looking for a function call.
func nodeHasAggregate(node *pg_query.Node) bool {
	if node == nil {
		return false
	}
	switch {
	case node.GetFuncCall() != nil:
		return true
	case node.GetAExpr() != nil:
		expression := node.GetAExpr()
		return nodeHasAggregate(expression.GetLexpr()) || nodeHasAggregate(expression.GetRexpr())
	case node.GetTypeCast() != nil:
		return nodeHasAggregate(node.GetTypeCast().GetArg())
	case node.GetAArrayExpr() != nil:
		for _, element := range node.GetAArrayExpr().GetElements() {
			if nodeHasAggregate(element) {
				return true
			}
		}
	default:
		return false
	}
	return false
}

// ReferencedMetrics returns the technical names of the metrics a METRIC
// expression is built from.
//
// It is used at modelling time to build the dependency graph, and at
// question time to check that a referenced metric still exists.
func ReferencedMetrics(expr string) []string {
	names, err := AnalyzeMetricExpr(expr)
	if err != nil {
		return nil
	}
	return names
}

// ValidateFilterSQL checks a metric's scope expression.
//
// The scope is applied to the outer WHERE, so it has to be a plain
// predicate: no subquery, no join, no statement of its own, and only
// functions the guard allows.
func ValidateFilterSQL(filterSQL string) error {
	trimmed := strings.TrimSpace(filterSQL)
	if trimmed == "" {
		return nil
	}
	tree, err := pg_query.Parse("SELECT 1 WHERE " + trimmed)
	if err != nil {
		return fmt.Errorf("scope expression does not parse: %w", err)
	}
	if len(tree.Stmts) != 1 {
		return fmt.Errorf("scope expression must be a single predicate")
	}
	selectStmt := tree.Stmts[0].GetStmt().GetSelectStmt()
	if selectStmt == nil {
		return fmt.Errorf("scope expression must be a predicate")
	}
	if selectStmt.GetWithClause() != nil {
		return fmt.Errorf("scope expression must not use WITH")
	}
	if len(selectStmt.GetFromClause()) > 0 {
		return fmt.Errorf("scope expression must not read from a table")
	}
	where := selectStmt.GetWhereClause()
	if where == nil {
		return fmt.Errorf("scope expression must be a predicate")
	}
	if where.GetSubLink() != nil {
		return fmt.Errorf("scope expression must not use a subquery")
	}
	if err := checkFilterFunctions(where); err != nil {
		return err
	}
	return nil
}

// checkFilterFunctions walks a predicate and checks every function it calls.
func checkFilterFunctions(node *pg_query.Node) error {
	if node == nil {
		return nil
	}
	if call := node.GetFuncCall(); call != nil {
		name := funcCallName(call)
		if !allowedFunctionSet[name] {
			return fmt.Errorf("scope expression uses the function %q, which is not allowed", name)
		}
		for _, argument := range call.GetArgs() {
			if err := checkFilterFunctions(argument); err != nil {
				return err
			}
		}
		return nil
	}
	if expression := node.GetAExpr(); expression != nil {
		if err := checkFilterFunctions(expression.GetLexpr()); err != nil {
			return err
		}
		return checkFilterFunctions(expression.GetRexpr())
	}
	if boolExpr := node.GetBoolExpr(); boolExpr != nil {
		for _, argument := range boolExpr.GetArgs() {
			if err := checkFilterFunctions(argument); err != nil {
				return err
			}
		}
		return nil
	}
	if cast := node.GetTypeCast(); cast != nil {
		return checkFilterFunctions(cast.GetArg())
	}
	return nil
}

// funcCallName reads the name of a function call.
func funcCallName(call *pg_query.FuncCall) string {
	names := call.GetFuncname()
	if len(names) == 0 {
		return ""
	}
	last := names[len(names)-1].GetString_()
	if last == nil {
		return ""
	}
	return strings.ToLower(last.GetSval())
}
