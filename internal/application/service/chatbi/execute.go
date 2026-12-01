package chatbi

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

// The execution limits of the module.
//
// A datasource gets a small pool of its own, and the process as a whole gets
// a hard ceiling. Without the ceiling, a tenant with many datasources would
// open a connection per datasource until the database refuses new ones.
const (
	// MaxConnsPerDatasource is the pool size of one datasource.
	MaxConnsPerDatasource = 4
	// MaxTotalConns is the ceiling across every datasource of the process.
	MaxTotalConns = 20
	// StatementTimeout is how long one query may run.
	StatementTimeout = 30 * time.Second
)

// limitClausePattern finds a trailing row limit.
var limitClausePattern = regexp.MustCompile(`(?i)\blimit\s+\d+\s*$`)

// GuardPhysicalSQL checks the physical SQL before it reaches the database.
//
// The check reuses the shared SQL validator rather than writing a second
// one: the validator already knows how to reject a statement that is not a
// single SELECT, a subquery, a CTE or a call to a function outside the
// list. What the validator cannot do is keep the query to the semantic
// model's table, so the table list is passed in.
//
// The intermediate representation never comes here: it has no FROM clause,
// which the validator would reject.
func GuardPhysicalSQL(sql string, allowedTables []string) error {
	_, result := secutils.ValidateSQL(sql,
		secutils.WithSelectOnly(),
		secutils.WithSingleStatement(),
		secutils.WithNoSubqueries(),
		secutils.WithNoCTEs(),
		secutils.WithNoSystemColumns(),
		secutils.WithNoDangerousFunctions(),
		secutils.WithAllowedFunctions(AllowedFunctions...),
		secutils.WithAllowedTables(allowedTables...),
		secutils.WithInputValidation(6, 100_000),
	)
	if result == nil {
		return fmt.Errorf("BI query rejected by guard: no validation result")
	}
	if !result.Valid {
		if len(result.Errors) > 0 {
			return fmt.Errorf("BI query rejected by guard: %s", result.Errors[0].Message)
		}
		return fmt.Errorf("BI query rejected by guard")
	}
	return nil
}

// QueryResult is what a query returned.
type QueryResult struct {
	// Columns are the column names, in the order the database returned them.
	Columns []string
	// Rows are the values, one slice per row.
	Rows [][]any
	// ElapsedMS is how long the query took.
	ElapsedMS int64
	// Warnings explain what the guard or the renderer had to assume.
	Warnings []string
}

// Executor runs physical SQL against a datasource.
//
// It owns the connection pools and enforces the connection ceiling. The
// pools are kept for the life of the process: a datasource's pool is created
// the first time it is used and reused afterwards.
type Executor struct {
	mu    sync.Mutex
	pools map[string]*pgxpool.Pool
	// totalConns counts the connections the process has handed out.
	totalConns int
}

// NewExecutor creates an executor.
func NewExecutor() *Executor {
	return &Executor{pools: map[string]*pgxpool.Pool{}}
}

// Close releases every pool.
func (e *Executor) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	for id, pool := range e.pools {
		pool.Close()
		delete(e.pools, id)
	}
	e.totalConns = 0
}

// poolFor returns the pool of a datasource, creating it on first use.
func (e *Executor) poolFor(ctx context.Context, datasource *types.BiDatasource) (*pgxpool.Pool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if pool, ok := e.pools[datasource.ID]; ok {
		return pool, nil
	}
	if e.totalConns+MaxConnsPerDatasource > MaxTotalConns {
		return nil, fmt.Errorf(
			"the BI connection budget is exhausted (%d of %d in use); try again later",
			e.totalConns, MaxTotalConns)
	}

	password, err := secutils.DecryptStoredSecret(datasource.PasswordEncrypted)
	if err != nil {
		return nil, fmt.Errorf("the datasource password could not be read: %w", err)
	}
	// The keyword/value form is used rather than a URL: a password may hold
	// characters a URL would take for itself (an "@" ends the user info),
	// and the quoted form keeps the password as it is.
	connectionString := fmt.Sprintf(
		"host=%s port=%d user=%s password=%s dbname=%s sslmode=%s",
		datasource.Host, datasource.Port, datasource.Username,
		quoteConnectionValue(password), datasource.DbName, datasource.SSLMode)

	poolConfig, err := pgxpool.ParseConfig(connectionString)
	if err != nil {
		return nil, fmt.Errorf("the datasource connection could not be prepared: %w", err)
	}
	poolConfig.MaxConns = MaxConnsPerDatasource
	poolConfig.MaxConnLifetime = 30 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return nil, fmt.Errorf("the datasource could not be reached: %w", err)
	}
	e.pools[datasource.ID] = pool
	e.totalConns += MaxConnsPerDatasource
	logger.Infof(ctx, "Chat BI opened a connection pool for datasource %s", datasource.ID)
	return pool, nil
}

// Execute runs a physical query against a datasource.
//
// The query is guarded before it runs, the connection is read-only, the
// statement has a timeout, and the search path is limited to the one schema
// of the semantic model.
func (e *Executor) Execute(
	ctx context.Context,
	datasource *types.BiDatasource,
	dataset *types.BiDataset,
	sql string,
) (*QueryResult, error) {
	dialect, err := BuildDialect(datasource.Dialect)
	if err != nil {
		return nil, err
	}
	if err := checkSchemaAllowed(datasource, dataset); err != nil {
		return nil, err
	}
	if err := GuardPhysicalSQL(sql, []string{dataset.PhysicalTable}); err != nil {
		return nil, err
	}
	statement := sql
	if !limitClausePattern.MatchString(strings.TrimSpace(statement)) {
		limit := dataset.RowLimit
		if limit <= 0 {
			limit = 1000
		}
		statement = fmt.Sprintf("%s LIMIT %d", statement, limit)
	}

	pool, err := e.poolFor(ctx, datasource)
	if err != nil {
		return nil, err
	}

	connection, err := pool.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("the datasource could not be reached: %w", err)
	}
	defer connection.Release()

	settings := []string{
		"SET default_transaction_read_only = on",
		fmt.Sprintf("SET statement_timeout = '%dms'", StatementTimeout.Milliseconds()),
		fmt.Sprintf("SET search_path TO %s", dialect.QuoteIdent(dataset.SchemaName)),
	}
	for _, setting := range settings {
		if _, err := connection.Exec(ctx, setting); err != nil {
			return nil, fmt.Errorf("the datasource could not be configured: %w", err)
		}
	}

	started := time.Now()
	rows, err := connection.Query(ctx, statement)
	if err != nil {
		return nil, fmt.Errorf("the query failed: %w", err)
	}
	defer rows.Close()

	fields := rows.FieldDescriptions()
	columns := make([]string, 0, len(fields))
	for _, field := range fields {
		columns = append(columns, field.Name)
	}

	result := &QueryResult{Columns: columns, Rows: [][]any{}}
	for rows.Next() {
		values, err := rows.Values()
		if err != nil {
			return nil, fmt.Errorf("the result could not be read: %w", err)
		}
		result.Rows = append(result.Rows, values)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("the result could not be read: %w", err)
	}
	result.ElapsedMS = time.Since(started).Milliseconds()
	return result, nil
}

// quoteConnectionValue quotes a value of the connection string.
//
// The single quotes keep a password with spaces, quotes or an "@" whole.
func quoteConnectionValue(value string) string {
	escaped := strings.ReplaceAll(value, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `'`, `\'`)
	return "'" + escaped + "'"
}

// checkSchemaAllowed refuses a schema that the datasource does not allow.
func checkSchemaAllowed(datasource *types.BiDatasource, dataset *types.BiDataset) error {
	allowed := decodeStringList(datasource.AllowedSchemas)
	if len(allowed) == 0 {
		allowed = []string{"public"}
	}
	schema := dataset.SchemaName
	if schema == "" {
		schema = "public"
	}
	for _, candidate := range allowed {
		if candidate == schema {
			return nil
		}
	}
	return fmt.Errorf("schema %q is not in the datasource's allowed list", schema)
}
