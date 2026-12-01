package chatbi

import (
	"fmt"
	"strconv"
	"strings"

	pg_query "github.com/pganalyze/pg_query_go/v6"
)

// S2SQL-Lite is the restricted representation the language model writes.
//
// It is a closed grammar: a select list of semantic element names, a
// condition tree, a group list, a having list, an order list and a limit.
// There is no FROM (the renderer adds it), no JOIN, no subquery, no WITH,
// no window function, no aggregation and no arithmetic.
//
// The grammar is checked here rather than by the shared SQL validator: that
// validator requires a table in the query and therefore rejects every valid
// S2SQL statement, and it does not reject JOINs at all. The grammar gate
// below is what keeps both out.

// ParseS2SQL parses an S2SQL-Lite statement into a semantic plan.
//
// Every deviation from the grammar is an error. The caller turns that error
// into a clarification, never into a partially understood query.
func ParseS2SQL(sql string) (*SemanticPlan, error) {
	trimmed := strings.TrimSpace(sql)
	trimmed = strings.TrimSuffix(trimmed, ";")
	if trimmed == "" {
		return nil, fmt.Errorf("s2sql is empty")
	}

	tree, err := pg_query.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("s2sql does not parse: %w", err)
	}
	if len(tree.Stmts) != 1 {
		return nil, fmt.Errorf("s2sql must hold exactly one statement, got %d", len(tree.Stmts))
	}
	stmt := tree.Stmts[0].GetStmt()
	if stmt == nil {
		return nil, fmt.Errorf("s2sql has no statement")
	}
	selectStmt := stmt.GetSelectStmt()
	if selectStmt == nil {
		return nil, fmt.Errorf("s2sql must be a SELECT statement")
	}

	if err := checkSelectShape(selectStmt); err != nil {
		return nil, err
	}

	plan := &SemanticPlan{}

	for _, target := range selectStmt.GetTargetList() {
		item, err := parseSelectItem(target)
		if err != nil {
			return nil, err
		}
		plan.SelectItems = append(plan.SelectItems, item)
	}
	if len(plan.SelectItems) == 0 {
		return nil, fmt.Errorf("s2sql selects nothing")
	}

	for _, group := range selectStmt.GetGroupClause() {
		name, err := parseBareColumn(group)
		if err != nil {
			return nil, fmt.Errorf("GROUP BY: %w", err)
		}
		plan.GroupBy = append(plan.GroupBy, name)
	}

	for _, sort := range selectStmt.GetSortClause() {
		order, err := parseSortItem(sort)
		if err != nil {
			return nil, err
		}
		plan.OrderBy = append(plan.OrderBy, order)
	}

	if where := selectStmt.GetWhereClause(); where != nil {
		condition, err := parseCondition(where)
		if err != nil {
			return nil, fmt.Errorf("WHERE: %w", err)
		}
		plan.Where = append(plan.Where, condition)
	}

	if having := selectStmt.GetHavingClause(); having != nil {
		condition, err := parseCondition(having)
		if err != nil {
			return nil, fmt.Errorf("HAVING: %w", err)
		}
		plan.Having = append(plan.Having, condition)
	}

	if limit := selectStmt.GetLimitCount(); limit != nil {
		value, err := parseLimit(limit)
		if err != nil {
			return nil, err
		}
		plan.Limit = value
	}

	return plan, nil
}

// checkSelectShape rejects every statement shape outside the grammar.
func checkSelectShape(selectStmt *pg_query.SelectStmt) error {
	if selectStmt.GetWithClause() != nil {
		return fmt.Errorf("s2sql must not use WITH")
	}
	if len(selectStmt.GetFromClause()) > 0 {
		return fmt.Errorf("s2sql must not use FROM; the semantic model supplies the table")
	}
	if selectStmt.GetOp() != pg_query.SetOperation_SETOP_NONE {
		return fmt.Errorf("s2sql must not use set operations")
	}
	if len(selectStmt.GetWindowClause()) > 0 {
		return fmt.Errorf("s2sql must not use window functions")
	}
	if len(selectStmt.GetDistinctClause()) > 0 {
		return fmt.Errorf("s2sql must not use DISTINCT")
	}
	if len(selectStmt.GetValuesLists()) > 0 {
		return fmt.Errorf("s2sql must not use VALUES")
	}
	if selectStmt.GetIntoClause() != nil {
		return fmt.Errorf("s2sql must not use INTO")
	}
	if len(selectStmt.GetLockingClause()) > 0 {
		return fmt.Errorf("s2sql must not lock rows")
	}
	return nil
}

// parseSelectItem reads one entry of the select list. It has to be a bare
// column reference: an alias, an expression or a star is outside the
// grammar.
func parseSelectItem(node *pg_query.Node) (PlanItem, error) {
	target := node.GetResTarget()
	if target == nil {
		return PlanItem{}, fmt.Errorf("select list may only hold column names")
	}
	if target.GetName() != "" {
		return PlanItem{}, fmt.Errorf("select list may not alias a column")
	}
	if len(target.GetIndirection()) > 0 {
		return PlanItem{}, fmt.Errorf("select list may not use array subscripts")
	}
	name, err := parseBareColumn(target.GetVal())
	if err != nil {
		return PlanItem{}, err
	}
	return PlanItem{Name: name}, nil
}

// parseBareColumn reads a single unqualified column name.
func parseBareColumn(node *pg_query.Node) (string, error) {
	if node == nil {
		return "", fmt.Errorf("expected a column name")
	}
	column := node.GetColumnRef()
	if column == nil {
		return "", fmt.Errorf("expected a column name, got %s", describeNode(node))
	}
	fields := column.GetFields()
	if len(fields) != 1 {
		return "", fmt.Errorf("column names must be unqualified")
	}
	name := fields[0].GetString_()
	if name == nil {
		return "", fmt.Errorf("column names must be plain identifiers")
	}
	return name.GetSval(), nil
}

// parseSortItem reads one ORDER BY entry.
func parseSortItem(node *pg_query.Node) (PlanOrder, error) {
	sortBy := node.GetSortBy()
	if sortBy == nil {
		return PlanOrder{}, fmt.Errorf("ORDER BY may only hold column names")
	}
	name, err := parseBareColumn(sortBy.GetNode())
	if err != nil {
		return PlanOrder{}, err
	}
	order := PlanOrder{Name: name}
	switch sortBy.GetSortbyDir() {
	case pg_query.SortByDir_SORTBY_DESC:
		order.Descending = true
	case pg_query.SortByDir_SORTBY_ASC, pg_query.SortByDir_SORTBY_DEFAULT:
	default:
		return PlanOrder{}, fmt.Errorf("ORDER BY may only use ASC or DESC")
	}
	return order, nil
}

// parseLimit reads the row limit.
func parseLimit(node *pg_query.Node) (int, error) {
	constant := node.GetAConst()
	if constant == nil {
		return 0, fmt.Errorf("LIMIT must be an integer")
	}
	integer := constant.GetIval()
	if integer == nil {
		return 0, fmt.Errorf("LIMIT must be an integer")
	}
	if integer.GetIval() < 0 {
		return 0, fmt.Errorf("LIMIT must not be negative")
	}
	return int(integer.GetIval()), nil
}

// parseCondition reads an expression into the condition tree.
func parseCondition(node *pg_query.Node) (*PlanCondition, error) {
	if node == nil {
		return nil, fmt.Errorf("empty condition")
	}
	if boolExpr := node.GetBoolExpr(); boolExpr != nil {
		switch boolExpr.GetBoolop() {
		case pg_query.BoolExprType_AND_EXPR, pg_query.BoolExprType_OR_EXPR:
		default:
			return nil, fmt.Errorf("only AND and OR are allowed in a condition")
		}
		op := OpAnd
		if boolExpr.GetBoolop() == pg_query.BoolExprType_OR_EXPR {
			op = OpOr
		}
		condition := &PlanCondition{Op: op}
		for _, arg := range boolExpr.GetArgs() {
			child, err := parseCondition(arg)
			if err != nil {
				return nil, err
			}
			condition.Children = append(condition.Children, child)
		}
		if len(condition.Children) == 0 {
			return nil, fmt.Errorf("empty condition group")
		}
		return condition, nil
	}

	expression := node.GetAExpr()
	if expression == nil {
		return nil, fmt.Errorf("a condition may only compare a column with a value, got %s",
			describeNode(node))
	}

	switch expression.GetKind() {
	case pg_query.A_Expr_Kind_AEXPR_OP:
		operator, err := comparisonOperator(expression.GetName())
		if err != nil {
			return nil, err
		}
		dimension, err := parseBareColumn(expression.GetLexpr())
		if err != nil {
			return nil, fmt.Errorf("the left side of a condition must be a column name: %w", err)
		}
		value, err := parseLiteral(expression.GetRexpr())
		if err != nil {
			return nil, err
		}
		return &PlanCondition{
			Op:        operator,
			Dimension: dimension,
			Values:    []PlanLiteral{value},
		}, nil

	case pg_query.A_Expr_Kind_AEXPR_IN:
		dimension, err := parseBareColumn(expression.GetLexpr())
		if err != nil {
			return nil, fmt.Errorf("the left side of an IN condition must be a column name: %w", err)
		}
		elements := inListElements(expression.GetRexpr())
		if len(elements) == 0 {
			return nil, fmt.Errorf("IN needs a list of values")
		}
		condition := &PlanCondition{Op: OpIn, Dimension: dimension}
		for _, element := range elements {
			value, err := parseLiteral(element)
			if err != nil {
				return nil, err
			}
			condition.Values = append(condition.Values, value)
		}
		if len(condition.Values) == 0 {
			return nil, fmt.Errorf("IN needs at least one value")
		}
		return condition, nil

	default:
		return nil, fmt.Errorf("unsupported operator in a condition")
	}
}

// inListElements reads the values of an IN condition.
//
// The parser keeps the list either as a list node or as an array
// expression, depending on the version, so both are read.
func inListElements(node *pg_query.Node) []*pg_query.Node {
	if node == nil {
		return nil
	}
	if list := node.GetList(); list != nil {
		return list.GetItems()
	}
	if array := node.GetAArrayExpr(); array != nil {
		return array.GetElements()
	}
	return nil
}

// comparisonOperator reads the operator of a comparison and keeps only the
// ones the grammar allows.
func comparisonOperator(name []*pg_query.Node) (string, error) {
	if len(name) != 1 {
		return "", fmt.Errorf("unsupported operator")
	}
	operator := name[0].GetString_()
	if operator == nil {
		return "", fmt.Errorf("unsupported operator")
	}
	switch operator.GetSval() {
	case "=", "!=", ">", ">=", "<", "<=":
		return operator.GetSval(), nil
	default:
		return "", fmt.Errorf("unsupported operator %q", operator.GetSval())
	}
}

// operatorName reads the operator of an expression, whatever it is.
func operatorName(name []*pg_query.Node) (string, error) {
	if len(name) != 1 {
		return "", fmt.Errorf("unsupported operator")
	}
	operator := name[0].GetString_()
	if operator == nil {
		return "", fmt.Errorf("unsupported operator")
	}
	return operator.GetSval(), nil
}

// parseLiteral reads a constant value.
func parseLiteral(node *pg_query.Node) (PlanLiteral, error) {
	constant := node.GetAConst()
	if constant == nil {
		return PlanLiteral{}, fmt.Errorf("a condition may only compare against a value, got %s",
			describeNode(node))
	}
	if constant.GetIsnull() {
		return PlanLiteral{Kind: LiteralNull, Value: "NULL"}, nil
	}
	if value := constant.GetSval(); value != nil {
		text := value.GetSval()
		if strings.HasPrefix(text, "@") {
			return PlanLiteral{Kind: LiteralTimeToken, Value: text}, nil
		}
		return PlanLiteral{Kind: LiteralString, Value: text}, nil
	}
	if value := constant.GetIval(); value != nil {
		return PlanLiteral{Kind: LiteralNumber, Value: strconv.FormatInt(int64(value.GetIval()), 10)}, nil
	}
	if value := constant.GetFval(); value != nil {
		return PlanLiteral{Kind: LiteralNumber, Value: value.GetFval()}, nil
	}
	if value := constant.GetBoolval(); value != nil {
		return PlanLiteral{Kind: LiteralBool, Value: strconv.FormatBool(value.GetBoolval())}, nil
	}
	return PlanLiteral{}, fmt.Errorf("unsupported value")
}

// describeNode names the kind of an AST node, so a grammar failure says what
// it found instead of just that it failed.
func describeNode(node *pg_query.Node) string {
	if node == nil {
		return "nothing"
	}
	switch {
	case node.GetFuncCall() != nil:
		return "a function call"
	case node.GetColumnRef() != nil:
		return "a column reference"
	case node.GetAExpr() != nil:
		return "an expression"
	case node.GetBoolExpr() != nil:
		return "a boolean expression"
	case node.GetTypeCast() != nil:
		return "a cast"
	case node.GetSubLink() != nil:
		return "a subquery"
	case node.GetAConst() != nil:
		return "a constant"
	case node.GetResTarget() != nil:
		return "a select entry"
	default:
		return "an unsupported expression"
	}
}
