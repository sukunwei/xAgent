package chatbi

import (
	"strings"

	pg_query "github.com/pganalyze/pg_query_go/v6"
)

// A metric's scope is written by whoever models the metric, without a table
// alias: "status = 'PAID'". The physical query has one table, so an
// unqualified column is unambiguous, but the rest of the query qualifies
// every column. The scope is qualified here so the whole statement reads
// the same way.
//
// The qualification walks the scope's parse tree to find the column names,
// then rewrites the text outside string literals. Rewriting the text rather
// than re-rendering the tree keeps whatever the model author wrote, and the
// guard checks the result anyway.

// scopeColumns returns the column names a scope expression mentions.
func scopeColumns(scope string) []string {
	trimmed := strings.TrimSpace(scope)
	if trimmed == "" {
		return nil
	}
	tree, err := pg_query.Parse("SELECT 1 WHERE " + trimmed)
	if err != nil {
		return nil
	}
	if len(tree.Stmts) != 1 {
		return nil
	}
	selectStmt := tree.Stmts[0].GetStmt().GetSelectStmt()
	if selectStmt == nil {
		return nil
	}
	names := []string{}
	seen := map[string]bool{}
	collectColumnNames(selectStmt.GetWhereClause(), &names, seen)
	return names
}

// collectColumnNames walks an expression and collects the column names.
func collectColumnNames(node *pg_query.Node, names *[]string, seen map[string]bool) {
	if node == nil {
		return
	}
	if column := node.GetColumnRef(); column != nil {
		fields := column.GetFields()
		if len(fields) == 1 {
			name := fields[0].GetString_()
			if name != nil && !seen[name.GetSval()] {
				seen[name.GetSval()] = true
				*names = append(*names, name.GetSval())
			}
		}
		return
	}
	if expression := node.GetAExpr(); expression != nil {
		collectColumnNames(expression.GetLexpr(), names, seen)
		collectColumnNames(expression.GetRexpr(), names, seen)
		return
	}
	if boolExpr := node.GetBoolExpr(); boolExpr != nil {
		for _, argument := range boolExpr.GetArgs() {
			collectColumnNames(argument, names, seen)
		}
		return
	}
	if call := node.GetFuncCall(); call != nil {
		for _, argument := range call.GetArgs() {
			collectColumnNames(argument, names, seen)
		}
		return
	}
	if cast := node.GetTypeCast(); cast != nil {
		collectColumnNames(cast.GetArg(), names, seen)
	}
}

// qualifyColumns prefixes the given columns with the table alias.
//
// Only the parts of the statement outside a string literal are rewritten, so
// a value that happens to read like a column name is left alone.
func qualifyColumns(sql string, columns []string, alias string) (string, error) {
	if len(columns) == 0 || alias == "" {
		return sql, nil
	}
	wanted := map[string]bool{}
	for _, column := range columns {
		wanted[column] = true
	}

	var builder strings.Builder
	runes := []rune(sql)
	for i := 0; i < len(runes); {
		char := runes[i]
		if char == '\'' {
			// Copy the string literal as it is, honouring the doubled quote.
			builder.WriteRune(char)
			i++
			for i < len(runes) {
				builder.WriteRune(runes[i])
				if runes[i] == '\'' {
					if i+1 < len(runes) && runes[i+1] == '\'' {
						i++
						builder.WriteRune(runes[i])
						i++
						continue
					}
					i++
					break
				}
				i++
			}
			continue
		}
		if isIdentifierStart(char) {
			start := i
			for i < len(runes) && isIdentifierPart(runes[i]) {
				i++
			}
			word := string(runes[start:i])
			if wanted[word] && !isQualified(runes, start) {
				builder.WriteString(alias + "." + word)
			} else {
				builder.WriteString(word)
			}
			continue
		}
		builder.WriteRune(char)
		i++
	}
	return builder.String(), nil
}

// isQualified reports whether the identifier at the given position already
// has a qualifier in front of it.
func isQualified(runes []rune, start int) bool {
	for i := start - 1; i >= 0; i-- {
		if runes[i] == ' ' || runes[i] == '\t' || runes[i] == '\n' {
			continue
		}
		return runes[i] == '.'
	}
	return false
}

// isIdentifierStart reports whether a rune can start an identifier.
func isIdentifierStart(char rune) bool {
	return char == '_' || (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z')
}

// isIdentifierPart reports whether a rune can continue an identifier.
func isIdentifierPart(char rune) bool {
	return isIdentifierStart(char) || (char >= '0' && char <= '9')
}
