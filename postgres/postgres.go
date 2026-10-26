package postgres

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	db "github.com/plystra/data/database"
	"github.com/plystra/kernel/configuration"
	"github.com/plystra/kernel/invocation"
)

var (
	// ErrInvalidConfig reports an invalid provider configuration.
	ErrInvalidConfig = errors.New("invalid PostgreSQL configuration")
	// ErrState reports an invalid provider lifecycle transition.
	ErrState = errors.New("invalid PostgreSQL provider state")
)

// Config owns one PostgreSQL Resource instance. The URL is a Kernel Secret so
// credentials never enter generated artifacts or public provenance.
type Config struct {
	URL            configuration.Secret `yaml:"url" plystra:"required"`
	MaxConnections int32                `yaml:"max_connections" plystra:"required"`
	MinConnections int32                `yaml:"min_connections"`
	HealthTimeout  time.Duration        `yaml:"health_timeout" plystra-default:"5s"`
}

// Database owns one pool and shares it across every bound consumer.
type Database struct {
	mu     sync.RWMutex
	config Config
	pool   *pgxpool.Pool
	start  bool
}

//plystra:implements-resource data.database/v1
func New(config Config) (*Database, error) {
	if err := validateConfig(config); err != nil {
		return nil, err
	}
	return &Database{config: config}, nil
}

func validateConfig(config Config) error {
	if !config.URL.Valid() || config.MaxConnections <= 0 || config.MinConnections < 0 || config.MinConnections > config.MaxConnections || config.HealthTimeout <= 0 {
		return ErrInvalidConfig
	}
	parsed, err := url.Parse(string(config.URL.Bytes()))
	if err != nil || parsed.Scheme != "postgres" && parsed.Scheme != "postgresql" || parsed.Host == "" {
		return ErrInvalidConfig
	}
	return nil
}

// Start opens and health-checks the pool. Constructors only validate and store
// typed values; network acquisition belongs to this lifecycle hook.
func (provider *Database) Start(ctx context.Context) error {
	if provider == nil || ctx == nil {
		return ErrState
	}
	provider.mu.Lock()
	if provider.start || provider.pool != nil {
		provider.mu.Unlock()
		return ErrState
	}
	provider.start = true
	config := provider.config
	provider.mu.Unlock()

	poolConfig, err := pgxpool.ParseConfig(string(config.URL.Bytes()))
	if err != nil {
		provider.markStartFailed()
		return db.ErrBackend
	}
	poolConfig.MaxConns = config.MaxConnections
	poolConfig.MinConns = config.MinConnections
	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		provider.markStartFailed()
		return db.ErrBackend
	}
	healthContext, cancel := context.WithTimeout(ctx, config.HealthTimeout)
	err = pool.Ping(healthContext)
	cancel()
	if err != nil {
		pool.Close()
		provider.markStartFailed()
		return normalizeError(err, false)
	}

	provider.mu.Lock()
	provider.pool = pool
	provider.start = false
	provider.mu.Unlock()
	return nil
}

func (provider *Database) markStartFailed() {
	provider.mu.Lock()
	provider.start = false
	provider.mu.Unlock()
}

// Stop closes the shared pool and is safe after a failed or partial start.
func (provider *Database) Stop(_ context.Context) error {
	if provider == nil {
		return nil
	}
	provider.mu.Lock()
	if provider.start {
		provider.mu.Unlock()
		return ErrState
	}
	pool := provider.pool
	provider.pool = nil
	provider.mu.Unlock()
	if pool != nil {
		pool.Close()
	}
	return nil
}

// RetryCleanup is the construction-cleanup hook used by generated assembly.
func (provider *Database) RetryCleanup(ctx context.Context) error { return provider.Stop(ctx) }

// Health pings the already-started shared pool.
func (provider *Database) Health(ctx context.Context) error {
	pool, err := provider.currentPool()
	if err != nil {
		return err
	}
	if ctx == nil {
		return fmt.Errorf("%w: %w", db.ErrBackend, context.Canceled)
	}
	return normalizeError(pool.Ping(ctx), false)
}

// Exec executes one validated plan in a SERIALIZABLE transaction.
func (provider *Database) Exec(ctx context.Context, plan db.Plan) (db.Result, error) {
	if ctx == nil {
		return db.Result{}, fmt.Errorf("%w: %w", db.ErrBackend, context.Canceled)
	}
	if err := plan.Validate(); err != nil {
		return db.Result{}, err
	}
	pool, err := provider.currentPool()
	if err != nil {
		return db.Result{}, err
	}
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable, AccessMode: pgx.ReadWrite})
	if err != nil {
		return db.Result{}, normalizeError(err, false)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	result := db.Result{Statements: make([]db.StatementResult, 0, len(plan.Statements))}
	previous := make(map[string]db.StatementResult, len(plan.Statements))
	for _, statement := range plan.Statements {
		arguments, err := resolveArguments(statement.Args, plan.Inputs, previous)
		if err != nil {
			return db.Result{}, &db.StatementError{StatementID: statement.ID, Err: normalizeError(err, false)}
		}
		statement.Args = arguments
		if statement.ReturnsRows {
			statementResult, err := queryStatement(ctx, tx, statement)
			if err != nil {
				return db.Result{}, &db.StatementError{StatementID: statement.ID, Err: normalizeError(err, false)}
			}
			result.Statements = append(result.Statements, statementResult)
			previous[statement.ID] = statementResult
			continue
		}
		tag, err := tx.Exec(ctx, statement.SQL, driverArguments(statement.Args)...)
		if err != nil {
			return db.Result{}, &db.StatementError{StatementID: statement.ID, Err: normalizeError(err, false)}
		}
		count := uint64(tag.RowsAffected())
		if !statement.Affected.Accepts(count) {
			return db.Result{}, &db.StatementError{StatementID: statement.ID, Err: fmt.Errorf("%w: affected rows", db.ErrBackend)}
		}
		result.Statements = append(result.Statements, db.StatementResult{AffectedRows: count})
	}
	if err := tx.Commit(ctx); err != nil {
		return db.Result{}, normalizeError(err, true)
	}
	return result, nil
}

func queryStatement(ctx context.Context, tx pgx.Tx, statement db.Statement) (db.StatementResult, error) {
	rows, err := tx.Query(ctx, statement.SQL, driverArguments(statement.Args)...)
	if err != nil {
		return db.StatementResult{}, err
	}
	defer rows.Close()
	var values [][]db.Value
	for rows.Next() {
		raw, err := rows.Values()
		if err != nil {
			return db.StatementResult{}, err
		}
		row := make([]db.Value, len(raw))
		for index, value := range raw {
			row[index], err = resultValue(value)
			if err != nil {
				return db.StatementResult{}, err
			}
		}
		values = append(values, row)
	}
	if err := rows.Err(); err != nil {
		return db.StatementResult{}, err
	}
	if err := validateRowCardinality(statement.Cardinality, len(values)); err != nil {
		return db.StatementResult{}, err
	}
	if err := validateResultColumns(statement.ResultColumns, values); err != nil {
		return db.StatementResult{}, err
	}
	result := db.StatementResult{Rows: values}
	if statement.Affected.Set {
		result.AffectedRows = uint64(rows.CommandTag().RowsAffected())
		if !statement.Affected.Accepts(result.AffectedRows) {
			return db.StatementResult{}, fmt.Errorf("%w: affected rows", db.ErrBackend)
		}
	}
	return result, nil
}

func resolveArguments(arguments []db.Argument, inputs map[string]db.Argument, previous map[string]db.StatementResult) ([]db.Argument, error) {
	resolved := make([]db.Argument, len(arguments))
	for index, argument := range arguments {
		if argument.FromInput != nil {
			value, exists := inputs[argument.FromInput.ID]
			if !exists || value.Kind != argument.Kind || value.FromInput != nil || value.FromResult != nil {
				return nil, fmt.Errorf("%w: unavailable plan input", db.ErrBackend)
			}
			resolved[index] = value
			continue
		}
		if argument.FromResult == nil {
			resolved[index] = argument
			continue
		}
		reference := argument.FromResult
		result, exists := previous[reference.Statement]
		if !exists || len(result.Rows) != 1 || uint64(reference.Column) >= uint64(len(result.Rows[0])) {
			return nil, fmt.Errorf("%w: unavailable statement result", db.ErrBackend)
		}
		value := result.Rows[0][reference.Column]
		if value.Kind != argument.Kind || value.FromResult != nil || value.FromInput != nil {
			return nil, fmt.Errorf("%w: statement result type", db.ErrBackend)
		}
		resolved[index] = value
	}
	return resolved, nil
}

func validateResultColumns(columns []db.ResultColumn, rows [][]db.Value) error {
	if len(columns) == 0 {
		return nil
	}
	for rowIndex, row := range rows {
		if len(row) != len(columns) {
			return fmt.Errorf("%w: result row %d width", db.ErrBackend, rowIndex)
		}
		for columnIndex, value := range row {
			column := columns[columnIndex]
			if value.Kind == db.ValueNull {
				if column.Nullable {
					continue
				}
				return fmt.Errorf("%w: result row %d nullability", db.ErrBackend, rowIndex)
			}
			if value.Kind != column.Kind {
				return fmt.Errorf("%w: result row %d type", db.ErrBackend, rowIndex)
			}
		}
	}
	return nil
}

func validateRowCardinality(cardinality db.Cardinality, count int) error {
	switch cardinality {
	case db.CardinalityExactlyOne:
		if count == 0 {
			return db.ErrNotFound
		}
		if count == 1 {
			return nil
		}
	case db.CardinalityZeroOrOne:
		if count <= 1 {
			return nil
		}
	case db.CardinalityMany:
		return nil
	}
	return fmt.Errorf("%w: row cardinality", db.ErrBackend)
}

func driverArguments(arguments []db.Argument) []any {
	values := make([]any, len(arguments))
	for index, argument := range arguments {
		switch argument.Kind {
		case db.ValueNull:
			values[index] = nil
		case db.ValueString:
			values[index] = argument.String
		case db.ValueInt64:
			values[index] = argument.Int64
		case db.ValueUint64:
			values[index] = argument.Uint64
		case db.ValueUUID:
			values[index] = pgtype.UUID{Bytes: argument.UUID, Valid: true}
		case db.ValueTimestamp:
			values[index] = pgtype.Timestamptz{Time: argument.Timestamp, Valid: true}
		case db.ValueFloat64:
			values[index] = argument.Float64
		case db.ValueBool:
			values[index] = argument.Bool
		case db.ValueBytes:
			values[index] = argument.Bytes
			if argument.Bytes == nil {
				values[index] = []byte{}
			}
		}
	}
	return values
}

func resultValue(value any) (db.Value, error) {
	switch typed := value.(type) {
	case nil:
		return db.NullArgument(), nil
	case string:
		return db.StringArgument(typed), nil
	case []byte:
		return db.BytesArgument(typed), nil
	case [16]byte:
		return db.UUIDArgument(typed), nil
	case time.Time:
		return db.TimestampArgument(typed), nil
	case int64:
		return db.Int64Argument(typed), nil
	case int32:
		return db.Int64Argument(int64(typed)), nil
	case float64:
		return db.Float64Argument(typed), nil
	case bool:
		return db.BoolArgument(typed), nil
	case pgtype.Numeric:
		if !typed.Valid {
			return db.NullArgument(), nil
		}
		if !typed.NaN && typed.InfinityModifier == pgtype.Finite && typed.Int != nil {
			// Use pgx's exact decimal rendering: scale-zero NUMERIC values may
			// have a positive exponent after its trailing-zero reduction.
			encoded, err := typed.Value()
			if text, ok := encoded.(string); err == nil && ok {
				if value, err := strconv.ParseUint(text, 10, 64); err == nil {
					return db.Uint64Argument(value), nil
				}
			}
		}
		return db.Value{}, fmt.Errorf("%w: unsupported unsigned numeric result", db.ErrBackend)
	default:
		return db.Value{}, fmt.Errorf("%w: unsupported result value", db.ErrBackend)
	}
}

func (provider *Database) currentPool() (*pgxpool.Pool, error) {
	if provider == nil {
		return nil, db.ErrUnavailable
	}
	provider.mu.RLock()
	pool := provider.pool
	provider.mu.RUnlock()
	if pool == nil {
		return nil, db.ErrUnavailable
	}
	return pool, nil
}

func normalizeError(err error, commit bool) (normalized error) {
	defer func() {
		if errors.Is(normalized, db.ErrResultUnknown) {
			normalized = invocation.NewResultUnknown(normalized)
		}
	}()
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		if commit {
			return fmt.Errorf("%w: %w", db.ErrResultUnknown, context.Canceled)
		}
		return fmt.Errorf("%w: %w", db.ErrBackend, context.Canceled)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		if commit {
			return fmt.Errorf("%w: %w", db.ErrResultUnknown, context.DeadlineExceeded)
		}
		return fmt.Errorf("%w: %w", db.ErrTimeout, context.DeadlineExceeded)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return db.ErrNotFound
	}
	// Keep only the safe category, never a wrapper's backend details.
	for _, category := range []error{db.ErrResultUnknown, db.ErrInvalidPlan, db.ErrNotFound, db.ErrConflict, db.ErrForeignKey, db.ErrConcurrent, db.ErrUnavailable, db.ErrTimeout, db.ErrResourceExhausted, db.ErrBackend} {
		if errors.Is(err, category) {
			return category
		}
	}
	if errors.Is(err, pgx.ErrTxCommitRollback) {
		return db.ErrBackend
	}
	var pgError *pgconn.PgError
	if errors.As(err, &pgError) {
		if commit && strings.HasPrefix(pgError.Code, "08") {
			return db.ErrResultUnknown
		}
		switch pgError.Code {
		case "2201W", "2201X":
			return db.ErrInvalidPlan
		case "23505", "23P01":
			return db.ErrConflict
		case "23503":
			return db.ErrForeignKey
		case "40001", "40P01":
			return db.ErrConcurrent
		case "40003":
			return db.ErrResultUnknown
		case "55P03":
			return db.ErrConcurrent
		case "57014":
			return db.ErrTimeout
		case "57P01", "57P02", "57P03":
			return db.ErrUnavailable
		case "53300":
			return db.ErrResourceExhausted
		}
		if strings.HasPrefix(pgError.Code, "53") {
			return db.ErrResourceExhausted
		}
		if strings.HasPrefix(pgError.Code, "08") {
			return db.ErrUnavailable
		}
	}
	if commit {
		return db.ErrResultUnknown
	}
	return db.ErrBackend
}
