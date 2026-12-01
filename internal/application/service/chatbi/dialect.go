package chatbi

import (
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// A dialect renders the physical SQL of one database family.
//
// The semantic representation is dialect-neutral: it is parsed with the
// PostgreSQL parser but only uses constructs every SQL family shares. The
// differences show up here, in date functions, identifiers and literals.
type Dialect interface {
	// Name is the dialect's identifier, as stored in bi_datasource.dialect.
	Name() string
	// QuoteIdent quotes an identifier so a table or column name with a
	// reserved word still works.
	QuoteIdent(identifier string) string
	// QuoteLiteral quotes a string literal.
	QuoteLiteral(value string) string
	// CurrentDateExpr is the expression for the database's current date.
	CurrentDateExpr() string
	// DateTruncExpr truncates a date expression to a calendar part.
	DateTruncExpr(part string, expr string) string
	// IntervalExpr renders an interval literal.
	IntervalExpr(amount int, unit string) string
}

// PostgresDialect renders PostgreSQL SQL.
type PostgresDialect struct{}

// Name identifies the dialect.
func (PostgresDialect) Name() string { return types.BiDialectPostgres }

// QuoteIdent quotes an identifier with double quotes.
func (PostgresDialect) QuoteIdent(identifier string) string {
	return `"` + strings.ReplaceAll(identifier, `"`, `""`) + `"`
}

// QuoteLiteral quotes a string literal with single quotes.
func (PostgresDialect) QuoteLiteral(value string) string {
	return `'` + strings.ReplaceAll(value, `'`, `''`) + `'`
}

// CurrentDateExpr is PostgreSQL's current_date.
func (PostgresDialect) CurrentDateExpr() string { return "current_date" }

// DateTruncExpr is PostgreSQL's date_trunc.
func (PostgresDialect) DateTruncExpr(part string, expr string) string {
	return fmt.Sprintf("date_trunc('%s', %s)", part, expr)
}

// IntervalExpr renders a PostgreSQL interval literal.
func (PostgresDialect) IntervalExpr(amount int, unit string) string {
	return fmt.Sprintf("INTERVAL '%s'", intervalLiteral(amount, unit))
}

// BuildDialect returns the dialect for a datasource.
//
// Only PostgreSQL is implemented. An unimplemented dialect is an explicit
// error rather than a best-effort fallback: a wrong number is worse than no
// number, and a silent degradation would look like a working feature.
func BuildDialect(name string) (Dialect, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", types.BiDialectPostgres:
		return PostgresDialect{}, nil
	case types.BiDialectMySQL, types.BiDialectClickHouse:
		return nil, fmt.Errorf("dialect %q is not implemented in MVP", name)
	default:
		return nil, fmt.Errorf("unknown dialect %q", name)
	}
}
