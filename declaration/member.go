// Package declaration defines the closed, literal-friendly Data declaration
// model consumed by the Data compiler.
package declaration

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	MaximumNodes       = 65536
	MaximumImports     = 1024
	MaximumSymbolBytes = 128
	MaximumNesting     = 64
)

var (
	ErrInvalid       = errors.New("invalid Data declaration")
	ErrInvalidID     = errors.New("invalid Data declaration ID")
	ErrDuplicate     = errors.New("duplicate Data declaration symbol")
	ErrReference     = errors.New("invalid Data declaration reference")
	ErrLimit         = errors.New("Data declaration limit exceeded")
	ErrUnsupported   = errors.New("unsupported Data declaration value")
	ErrInvalidSchema = errors.New("invalid relational schema")
	// ErrTypeMismatch identifies a target scalar or nullability mismatch.
	// Such normalization errors also wrap ErrInvalidSchema.
	ErrTypeMismatch = errors.New("declaration type mismatch")
)

// NoAccess marks a migration-only member. It is intentionally a concrete type
// so the compiler can recognize declaration.Member[declaration.NoAccess].
type NoAccess struct{}

// Ref identifies a member-local symbol. Member is empty for a local reference
// and must name an explicit import for a cross-member reference.
type Ref struct {
	Member string `json:"member,omitempty"`
	Symbol string `json:"symbol"`
}

// Member is the root literal for one versioned Data member. Access is a type
// parameter rather than a runtime value; the compiler obtains its canonical
// Resource identity from the type-checked declaration.
type Member[Access any] struct {
	Namespace  string      `json:"namespace"`
	Imports    []string    `json:"imports,omitempty"`
	Tables     []Table     `json:"tables,omitempty"`
	Queries    []Query     `json:"queries,omitempty"`
	Plans      []Plan      `json:"plans,omitempty"`
	Migrations []Migration `json:"migrations,omitempty"`
	Access     Access      `json:"-"`
}

// Model is the normalized, access-independent representation of a member.
// Slices returned by Normalize and Model accessors are owned by the result.
type Model struct {
	Namespace  string      `json:"namespace"`
	Imports    []string    `json:"imports,omitempty"`
	Tables     []Table     `json:"tables,omitempty"`
	Queries    []Query     `json:"queries,omitempty"`
	Plans      []Plan      `json:"plans,omitempty"`
	Migrations []Migration `json:"migrations,omitempty"`
}

// ScalarType is the initial backend-independent scalar vocabulary.
type ScalarType string

const (
	TypeBool      ScalarType = "bool"
	TypeBytes     ScalarType = "bytes"
	TypeFloat64   ScalarType = "float64"
	TypeInt64     ScalarType = "int64"
	TypeString    ScalarType = "string"
	TypeTimestamp ScalarType = "timestamp"
	TypeUint64    ScalarType = "uint64"
	TypeUUID      ScalarType = "uuid"
)

// Value is a closed literal value used by defaults and query expressions. A
// query value may instead name one declared typed parameter.
type Value struct {
	Kind      ScalarType `json:"kind"`
	Set       bool       `json:"set"`
	Parameter string     `json:"parameter,omitempty"`
	String    string     `json:"string,omitempty"`
	Int64     int64      `json:"int64,omitempty"`
	Uint64    uint64     `json:"uint64,omitempty"`
	Float64   float64    `json:"float64,omitempty"`
	Bool      bool       `json:"bool,omitempty"`
	Bytes     string     `json:"bytes,omitempty"`
}

// ValidateLiteral validates a present scalar literal without parameter references
// or payload fields belonging to a different scalar kind.
func (value Value) ValidateLiteral() error {
	return validateClosedLiteral(value, value.Kind)
}

func String(value string) Value   { return Value{Kind: TypeString, Set: true, String: value} }
func Int64(value int64) Value     { return Value{Kind: TypeInt64, Set: true, Int64: value} }
func Uint64(value uint64) Value   { return Value{Kind: TypeUint64, Set: true, Uint64: value} }
func Float64(value float64) Value { return Value{Kind: TypeFloat64, Set: true, Float64: value} }
func Bool(value bool) Value       { return Value{Kind: TypeBool, Set: true, Bool: value} }
func Bytes(value string) Value    { return Value{Kind: TypeBytes, Set: true, Bytes: value} }

// UUID accepts the hyphenated 8-4-4-4-12 hexadecimal form, checked by Normalize.
func UUID(value string) Value { return Value{Kind: TypeUUID, Set: true, String: value} }

// Timestamp returns a finite RFC3339Nano literal, checked by Normalize.
func Timestamp(value string) Value { return Value{Kind: TypeTimestamp, Set: true, String: value} }

// Parameter is one named typed query input.
type Parameter struct {
	ID      string     `json:"id"`
	GoField string     `json:"go_field,omitempty"`
	Type    ScalarType `json:"type"`
}

// Assignment binds one column to a value or transforms its current UPDATE value.
type Assignment struct {
	Column        string            `json:"column"`
	Value         Value             `json:"value"`
	SetNull       bool              `json:"set_null,omitempty"`
	Increment     bool              `json:"increment,omitempty"`
	ReplacePrefix PrefixReplacement `json:"replace_prefix,omitzero"`
}

// PrefixReplacement replaces a matching text prefix and preserves other values.
type PrefixReplacement struct {
	Prefix Value `json:"prefix"`
	With   Value `json:"with"`
}

type ConflictAction string

const (
	ConflictDoNothing ConflictAction = "do-nothing"
	ConflictDoUpdate  ConflictAction = "do-update"
)

// Conflict describes the bounded PostgreSQL conflict behavior of an insert.
// Only a named primary-key or unique constraint on the target is supported.
type Conflict struct {
	Constraint    string         `json:"constraint"`
	Action        ConflictAction `json:"action"`
	UpdateColumns []string       `json:"update_columns,omitempty"`
}

// Table is one logical relational table.
type Table struct {
	ID          string       `json:"id"`
	Columns     []Column     `json:"columns,omitempty"`
	Constraints []Constraint `json:"constraints,omitempty"`
	Indexes     []Index      `json:"indexes,omitempty"`
}

// Column is one named table column.
type Column struct {
	ID       string     `json:"id"`
	Type     ScalarType `json:"type"`
	Nullable bool       `json:"nullable,omitempty"`
	Default  Value      `json:"default,omitempty"`
}

type ConstraintKind string

const (
	ConstraintPrimaryKey ConstraintKind = "primary-key"
	ConstraintUnique     ConstraintKind = "unique"
	ConstraintForeignKey ConstraintKind = "foreign-key"
	ConstraintCheck      ConstraintKind = "check"
)

// Constraint describes one logical table constraint.
type Constraint struct {
	ID              string         `json:"id"`
	Kind            ConstraintKind `json:"kind"`
	Columns         []string       `json:"columns"`
	ReferencedTable Ref            `json:"referenced_table,omitempty"`
	ReferencedCols  []string       `json:"referenced_columns,omitempty"`
	Check           Predicate      `json:"check,omitempty"`
}

// Omit an absent CHECK so existing immutable logical digests do not change.
func (constraint Constraint) MarshalJSON() ([]byte, error) {
	type plain Constraint
	var check *Predicate
	if hasHaving(constraint.Check) {
		check = &constraint.Check
	}
	return json.Marshal(struct {
		plain
		Check *Predicate `json:"check,omitempty"`
	}{plain(constraint), check})
}

// Index describes one logical index.
type Index struct {
	ID      string   `json:"id"`
	Columns []string `json:"columns"`
	Unique  bool     `json:"unique,omitempty"`
}

type OperationKind string

const (
	OperationSelect OperationKind = "select"
	OperationInsert OperationKind = "insert"
	OperationUpdate OperationKind = "update"
	OperationDelete OperationKind = "delete"
)

// Query is deterministic typed query intent. SQL text is deliberately absent.
type Query struct {
	ID              string        `json:"id"`
	Method          string        `json:"method,omitempty"`
	Cardinality     Cardinality   `json:"cardinality,omitempty"`
	Operation       OperationKind `json:"operation"`
	Distinct        bool          `json:"distinct,omitempty"`
	Table           Ref           `json:"table"`
	Joins           []Join        `json:"joins,omitempty"`
	Parameters      []Parameter   `json:"parameters,omitempty"`
	Assignments     []Assignment  `json:"assignments,omitempty"`
	Conflict        Conflict      `json:"conflict,omitempty"`
	Projection      []Projection  `json:"projection,omitempty"`
	GroupBy         []ColumnRef   `json:"group_by,omitempty"`
	Having          Predicate     `json:"having,omitempty"`
	Returning       []Projection  `json:"returning,omitempty"`
	Results         []ResultField `json:"results,omitempty"`
	Predicate       Predicate     `json:"predicate,omitempty"`
	Ordering        []Ordering    `json:"ordering,omitempty"`
	Limit           uint64        `json:"limit,omitempty"`
	HasLimit        bool          `json:"has_limit,omitempty"`
	LimitParameter  string        `json:"limit_parameter,omitempty"`
	Offset          uint64        `json:"offset,omitempty"`
	HasOffset       bool          `json:"has_offset,omitempty"`
	OffsetParameter string        `json:"offset_parameter,omitempty"`
}

func (query Query) MarshalJSON() ([]byte, error) {
	type plain Query
	var having *Predicate
	if hasHaving(query.Having) {
		having = &query.Having
	}
	return json.Marshal(struct {
		plain
		Having *Predicate `json:"having,omitempty"`
	}{plain(query), having})
}

// ColumnRef identifies one column on a table explicitly present in a query.
type ColumnRef struct {
	Table  Ref    `json:"table"`
	Column string `json:"column"`
}

type JoinKind string

const (
	JoinInner JoinKind = "inner"
	JoinLeft  JoinKind = "left"
)

// JoinCondition is one equality between already introduced and newly joined tables.
type JoinCondition struct {
	Left  ColumnRef `json:"left"`
	Right ColumnRef `json:"right"`
}

// Join requires On and every And equality to match before retaining a joined row.
type Join struct {
	Kind  JoinKind        `json:"kind"`
	Table Ref             `json:"table"`
	On    JoinCondition   `json:"on"`
	And   []JoinCondition `json:"and,omitempty"`
}

type AggregateKind string

const (
	AggregateCount AggregateKind = "count"
	AggregateMin   AggregateKind = "min"
	AggregateMax   AggregateKind = "max"
	AggregateSum   AggregateKind = "sum"
)

type Projection struct {
	Table     Ref           `json:"table,omitempty"`
	Column    string        `json:"column,omitempty"`
	Alias     string        `json:"alias,omitempty"`
	Aggregate AggregateKind `json:"aggregate,omitempty"`
	Distinct  bool          `json:"distinct,omitempty"`
}

// ResultField maps one named query output to a typed result field.
type ResultField struct {
	ID       string     `json:"id"`
	GoField  string     `json:"go_field,omitempty"`
	Source   string     `json:"source"`
	Type     ScalarType `json:"type"`
	Nullable bool       `json:"nullable,omitempty"`
}

type PredicateKind string

const (
	PredicateEqual        PredicateKind = "equal"
	PredicateNotEqual     PredicateKind = "not-equal"
	PredicateLess         PredicateKind = "less"
	PredicateLessEqual    PredicateKind = "less-equal"
	PredicateGreater      PredicateKind = "greater"
	PredicateGreaterEqual PredicateKind = "greater-equal"
	PredicateStartsWith   PredicateKind = "starts-with"
	PredicateContains     PredicateKind = "contains"
	PredicateEndsWith     PredicateKind = "ends-with"
	PredicateIsNull       PredicateKind = "is-null"
	PredicateIsNotNull    PredicateKind = "is-not-null"
	PredicateAnd          PredicateKind = "and"
	PredicateOr           PredicateKind = "or"
	PredicateNot          PredicateKind = "not"
)

type Predicate struct {
	Kind  PredicateKind `json:"kind"`
	Left  ColumnRef     `json:"left,omitempty"`
	Right ColumnRef     `json:"right,omitempty"`
	Value Value         `json:"value,omitempty"`
	Items []Predicate   `json:"items,omitempty"`
}

type OrderingDirection string

const (
	OrderingAscending  OrderingDirection = "asc"
	OrderingDescending OrderingDirection = "desc"
)

type Ordering struct {
	Table     Ref               `json:"table,omitempty"`
	Column    string            `json:"column"`
	Direction OrderingDirection `json:"direction"`
}

// Plan is one ordered atomic statement plan.
type Plan struct {
	ID         string          `json:"id"`
	Method     string          `json:"method,omitempty"`
	Parameters []Parameter     `json:"parameters,omitempty"`
	Statements []PlanStatement `json:"statements"`
	Outputs    []PlanOutput    `json:"outputs,omitempty"`
}

// PlanOutput maps one retained statement result to an authored result field.
type PlanOutput struct {
	Statement string `json:"statement"`
	Result    string `json:"result"`
	GoField   string `json:"go_field"`
}

type PlanStatement struct {
	ID          string        `json:"id"`
	Query       Ref           `json:"query"`
	Cardinality Cardinality   `json:"cardinality"`
	Affected    AffectedRows  `json:"affected,omitempty"`
	Bindings    []PlanBinding `json:"bindings,omitempty"`
}

// PlanBinding supplies one query parameter from a plan parameter, a closed
// literal Value, or a non-null result of a strictly earlier exactly-one
// statement. Sources are exclusive; result references require both fields.
type PlanBinding struct {
	Parameter     string `json:"parameter"`
	FromParameter string `json:"from_parameter,omitempty"`
	FromStatement string `json:"from_statement,omitempty"`
	FromResult    string `json:"from_result,omitempty"`
	Value         Value  `json:"value,omitzero"`
}

type Cardinality string

const (
	CardinalityNone       Cardinality = "none"
	CardinalityExactlyOne Cardinality = "exactly_one"
	CardinalityZeroOrOne  Cardinality = "zero_or_one"
	CardinalityMany       Cardinality = "many"
)

type AffectedRows struct {
	Set       bool   `json:"set"`
	Min       uint64 `json:"min"`
	Max       uint64 `json:"max,omitempty"`
	Unbounded bool   `json:"unbounded,omitempty"`
}

// Migration is immutable logical migration intent.
type Migration struct {
	ID           string               `json:"id"`
	Version      uint64               `json:"version"`
	Predecessors []Ref                `json:"predecessors,omitempty"`
	Snapshot     []MigrationSchema    `json:"snapshot"`
	Operations   []MigrationOperation `json:"operations"`
}

// MigrationSchema freezes the namespace and table definitions used by one
// migration. An empty Member identifies the owning member; other members must
// be explicit imports. It never resolves through the current schema inventory.
type MigrationSchema struct {
	Member    string  `json:"member,omitempty"`
	Namespace string  `json:"namespace"`
	Tables    []Table `json:"tables"`
}

type MigrationOperationKind string

const (
	MigrationCreateTable   MigrationOperationKind = "create-table"
	MigrationAddColumn     MigrationOperationKind = "add-column"
	MigrationCreateIndex   MigrationOperationKind = "create-index"
	MigrationAddConstraint MigrationOperationKind = "add-constraint"
)

type MigrationOperation struct {
	Kind       MigrationOperationKind `json:"kind"`
	Table      Ref                    `json:"table"`
	Column     Column                 `json:"column,omitempty"`
	Index      Index                  `json:"index,omitempty"`
	Constraint Constraint             `json:"constraint,omitempty"`
}

func (operation MigrationOperation) MarshalJSON() ([]byte, error) {
	type plain MigrationOperation
	var constraint *Constraint
	if constraintSet(operation.Constraint) {
		constraint = &operation.Constraint
	}
	return json.Marshal(struct {
		plain
		Constraint *Constraint `json:"constraint,omitempty"`
	}{plain(operation), constraint})
}

// Normalize validates the closed model and returns a deterministic copy.
func (m Member[Access]) Normalize() (Model, error) {
	if err := checkExpressionBounds(m.Tables, m.Migrations); err != nil {
		return Model{}, err
	}
	model := Model{
		Namespace:  m.Namespace,
		Imports:    append([]string(nil), m.Imports...),
		Tables:     cloneTables(m.Tables),
		Queries:    cloneQueries(m.Queries),
		Plans:      clonePlans(m.Plans),
		Migrations: cloneMigrations(m.Migrations),
	}
	if err := validateModel(&model); err != nil {
		return Model{}, err
	}
	sort.Strings(model.Imports)
	sort.Slice(model.Tables, func(i, j int) bool { return model.Tables[i].ID < model.Tables[j].ID })
	sort.Slice(model.Queries, func(i, j int) bool { return model.Queries[i].ID < model.Queries[j].ID })
	sort.Slice(model.Plans, func(i, j int) bool { return model.Plans[i].ID < model.Plans[j].ID })
	sort.Slice(model.Migrations, func(i, j int) bool {
		if model.Migrations[i].Version != model.Migrations[j].Version {
			return model.Migrations[i].Version < model.Migrations[j].Version
		}
		return model.Migrations[i].ID < model.Migrations[j].ID
	})
	for i := range model.Tables {
		sort.Slice(model.Tables[i].Columns, func(a, b int) bool { return model.Tables[i].Columns[a].ID < model.Tables[i].Columns[b].ID })
		sort.Slice(model.Tables[i].Constraints, func(a, b int) bool { return model.Tables[i].Constraints[a].ID < model.Tables[i].Constraints[b].ID })
		sort.Slice(model.Tables[i].Indexes, func(a, b int) bool { return model.Tables[i].Indexes[a].ID < model.Tables[i].Indexes[b].ID })
	}
	for i := range model.Queries {
		sort.Slice(model.Queries[i].Parameters, func(a, b int) bool { return model.Queries[i].Parameters[a].ID < model.Queries[i].Parameters[b].ID })
		sort.Slice(model.Queries[i].Assignments, func(a, b int) bool {
			return model.Queries[i].Assignments[a].Column < model.Queries[i].Assignments[b].Column
		})
		sort.Strings(model.Queries[i].Conflict.UpdateColumns)
	}
	for i := range model.Plans {
		plan := &model.Plans[i]
		sort.Slice(plan.Parameters, func(a, b int) bool { return plan.Parameters[a].ID < plan.Parameters[b].ID })
		for j := range plan.Statements {
			bindings := plan.Statements[j].Bindings
			sort.Slice(bindings, func(a, b int) bool { return bindings[a].Parameter < bindings[b].Parameter })
		}
	}
	for i := range model.Migrations {
		for j := range model.Migrations[i].Snapshot {
			snapshot := &model.Migrations[i].Snapshot[j]
			normalizeTables(snapshot.Tables)
		}
		sort.Slice(model.Migrations[i].Snapshot, func(a, b int) bool {
			return model.Migrations[i].Snapshot[a].Member < model.Migrations[i].Snapshot[b].Member
		})
		sort.Slice(model.Migrations[i].Predecessors, func(a, b int) bool {
			return refKey(model.Migrations[i].Predecessors[a]) < refKey(model.Migrations[i].Predecessors[b])
		})
	}
	return model, nil
}

// Digest returns a domain-separated digest of the normalized member model.
func (m Member[Access]) Digest() (string, error) {
	model, err := m.Normalize()
	if err != nil {
		return "", err
	}
	return DigestModel(model)
}

// DigestModel returns a domain-separated digest of an already normalized
// logical model. Callers should prefer Member.Digest when they have a root.
func DigestModel(model Model) (string, error) {
	payload, err := json.Marshal(model)
	if err != nil {
		return "", fmt.Errorf("%w: marshal normalized model: %v", ErrInvalid, err)
	}
	sum := sha256.Sum256(append([]byte("plystra.data.logical-model/v1\x00"), payload...))
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func cloneTables(tables []Table) []Table {
	result := make([]Table, len(tables))
	for i, table := range tables {
		result[i] = table
		result[i].Columns = append([]Column(nil), table.Columns...)
		for column := range result[i].Columns {
			result[i].Columns[column].Default.Bytes = table.Columns[column].Default.Bytes
		}
		result[i].Constraints = make([]Constraint, len(table.Constraints))
		for constraint, value := range table.Constraints {
			result[i].Constraints[constraint] = cloneConstraint(value)
		}
		result[i].Indexes = make([]Index, len(table.Indexes))
		for index, value := range table.Indexes {
			result[i].Indexes[index] = value
			result[i].Indexes[index].Columns = append([]string(nil), value.Columns...)
		}
	}
	return result
}

func cloneQueries(queries []Query) []Query {
	result := make([]Query, len(queries))
	for i, query := range queries {
		result[i] = query
		result[i].Joins = append([]Join(nil), query.Joins...)
		for join := range query.Joins {
			result[i].Joins[join].And = append([]JoinCondition(nil), query.Joins[join].And...)
		}
		result[i].Parameters = append([]Parameter(nil), query.Parameters...)
		result[i].Assignments = make([]Assignment, len(query.Assignments))
		for assignment := range query.Assignments {
			result[i].Assignments[assignment] = query.Assignments[assignment]
		}
		result[i].Conflict.UpdateColumns = append([]string(nil), query.Conflict.UpdateColumns...)
		result[i].Projection = append([]Projection(nil), query.Projection...)
		result[i].GroupBy = append([]ColumnRef(nil), query.GroupBy...)
		result[i].Having = clonePredicate(query.Having)
		result[i].Returning = append([]Projection(nil), query.Returning...)
		result[i].Results = append([]ResultField(nil), query.Results...)
		result[i].Ordering = append([]Ordering(nil), query.Ordering...)
		result[i].Predicate = clonePredicate(query.Predicate)
	}
	return result
}

func cloneConstraint(constraint Constraint) Constraint {
	constraint.Columns = append([]string(nil), constraint.Columns...)
	constraint.ReferencedCols = append([]string(nil), constraint.ReferencedCols...)
	constraint.Check = clonePredicate(constraint.Check)
	return constraint
}

func clonePredicate(predicate Predicate) Predicate {
	if predicate.Items != nil {
		items := predicate.Items
		predicate.Items = make([]Predicate, len(items))
		for i, item := range items {
			predicate.Items[i] = clonePredicate(item)
		}
	}
	return predicate
}

func clonePlans(plans []Plan) []Plan {
	result := make([]Plan, len(plans))
	for i, plan := range plans {
		result[i] = plan
		result[i].Parameters = append([]Parameter(nil), plan.Parameters...)
		result[i].Statements = append([]PlanStatement(nil), plan.Statements...)
		for j, statement := range plan.Statements {
			result[i].Statements[j].Bindings = append([]PlanBinding(nil), statement.Bindings...)
		}
		result[i].Outputs = append([]PlanOutput(nil), plan.Outputs...)
	}
	return result
}

func cloneMigrations(migrations []Migration) []Migration {
	result := make([]Migration, len(migrations))
	for i, migration := range migrations {
		result[i] = migration
		result[i].Predecessors = append([]Ref(nil), migration.Predecessors...)
		result[i].Snapshot = make([]MigrationSchema, len(migration.Snapshot))
		for j, snapshot := range migration.Snapshot {
			result[i].Snapshot[j] = snapshot
			result[i].Snapshot[j].Tables = cloneTables(snapshot.Tables)
		}
		result[i].Operations = make([]MigrationOperation, len(migration.Operations))
		for operation, value := range migration.Operations {
			result[i].Operations[operation] = value
			result[i].Operations[operation].Column.Default.Bytes = value.Column.Default.Bytes
			result[i].Operations[operation].Index.Columns = append([]string(nil), value.Index.Columns...)
			result[i].Operations[operation].Constraint = cloneConstraint(value.Constraint)
		}
	}
	return result
}

func validateModel(model *Model) error {
	if !validNamespace(model.Namespace) {
		return fmt.Errorf("%w: namespace %q", ErrInvalidSchema, model.Namespace)
	}
	if len(model.Imports) > MaximumImports {
		return ErrLimit
	}
	imports := make(map[string]struct{}, len(model.Imports))
	for _, imported := range model.Imports {
		if !validMemberID(imported) || imported == model.Namespace {
			return fmt.Errorf("%w: import %q", ErrInvalidID, imported)
		}
		if _, exists := imports[imported]; exists {
			return fmt.Errorf("%w: import %q", ErrDuplicate, imported)
		}
		imports[imported] = struct{}{}
	}
	if nodeCount(*model) > MaximumNodes {
		return ErrLimit
	}
	symbols := map[string]string{}
	tables := make(map[string]Table, len(model.Tables))
	for _, table := range model.Tables {
		if err := addSymbol(symbols, table.ID, "table"); err != nil {
			return err
		}
		tables[table.ID] = table
		if err := validateTable(table); err != nil {
			return err
		}
		for _, constraint := range table.Constraints {
			if constraint.Kind == ConstraintPrimaryKey {
				for _, id := range constraint.Columns {
					column, _ := tableColumn(table, id)
					if column.Nullable {
						return fmt.Errorf("%w: table %q primary key %q column %q is nullable", ErrInvalidSchema, table.ID, constraint.ID, id)
					}
				}
			}
		}
		for _, column := range table.Columns {
			if column.Default.Set {
				if err := column.Default.ValidateLiteral(); err != nil {
					return fmt.Errorf("table %s column %s default: %w", table.ID, column.ID, err)
				}
				if column.Default.Kind != column.Type {
					return fmt.Errorf("%w: %w: table %s column %s default requires %s", ErrInvalidSchema, ErrTypeMismatch, table.ID, column.ID, column.Type)
				}
			}
		}
	}
	queries := make(map[string]Query, len(model.Queries))
	methods := make(map[string]string)
	for _, query := range model.Queries {
		if err := addSymbol(symbols, query.ID, "query"); err != nil {
			return err
		}
		if err := addAccessMethod(methods, query.Method, "query "+query.ID); err != nil {
			return err
		}
		queries[query.ID] = query
		if err := validateQuery(query, imports, tables); err != nil {
			return err
		}
	}
	for _, plan := range model.Plans {
		if err := addSymbol(symbols, plan.ID, "plan"); err != nil {
			return err
		}
		if err := addAccessMethod(methods, plan.Method, "plan "+plan.ID); err != nil {
			return err
		}
		if err := validatePlan(plan, imports, queries); err != nil {
			return err
		}
	}
	for _, migration := range model.Migrations {
		if err := addSymbol(symbols, migration.ID, "migration"); err != nil {
			return err
		}
		if migration.Version == 0 || len(migration.Operations) == 0 {
			return fmt.Errorf("%w: migration %q", ErrInvalidSchema, migration.ID)
		}
		for _, predecessor := range migration.Predecessors {
			if err := validateRef(predecessor, imports); err != nil {
				return err
			}
		}
		for _, predecessor := range migration.Predecessors {
			if predecessor.Member == "" {
				if _, exists := symbols[predecessor.Symbol]; !exists {
					return fmt.Errorf("%w: migration %q", ErrReference, predecessor.Symbol)
				}
			}
		}
		if err := validateMigrationSnapshot(migration, imports); err != nil {
			return err
		}
	}
	return nil
}

func validateTable(table Table) error {
	if !validSymbol(table.ID) {
		return fmt.Errorf("%w: table %q", ErrInvalidID, table.ID)
	}
	columns := map[string]struct{}{}
	for _, column := range table.Columns {
		if !validSymbol(column.ID) || !validScalar(column.Type) {
			return fmt.Errorf("%w: column %q", ErrInvalidSchema, column.ID)
		}
		if _, exists := columns[column.ID]; exists {
			return fmt.Errorf("%w: column %q", ErrDuplicate, column.ID)
		}
		columns[column.ID] = struct{}{}
		if err := validateValue(column.Default); err != nil {
			return err
		}
	}
	constraints := map[string]struct{}{}
	primaryKey := ""
	for _, constraint := range table.Constraints {
		if !validSymbol(constraint.ID) {
			return fmt.Errorf("%w: constraint %q", ErrInvalidSchema, constraint.ID)
		}
		if _, exists := constraints[constraint.ID]; exists {
			return fmt.Errorf("%w: constraint %q", ErrDuplicate, constraint.ID)
		}
		constraints[constraint.ID] = struct{}{}
		if constraint.Kind == ConstraintPrimaryKey {
			if primaryKey != "" {
				return fmt.Errorf("%w: table %q has multiple primary keys (%q and %q)", ErrInvalidSchema, table.ID, primaryKey, constraint.ID)
			}
			primaryKey = constraint.ID
		}
		if constraint.Kind == ConstraintCheck {
			if len(constraint.Columns) != 0 || constraint.ReferencedTable != (Ref{}) || len(constraint.ReferencedCols) != 0 {
				return fmt.Errorf("%w: CHECK has non-CHECK fields", ErrInvalidSchema)
			}
			if err := validateCheck(table, constraint.Check); err != nil {
				return err
			}
			continue
		}
		if hasHaving(constraint.Check) || len(constraint.Columns) == 0 {
			return fmt.Errorf("%w: non-CHECK constraint fields", ErrInvalidSchema)
		}
		if constraint.Kind != ConstraintPrimaryKey && constraint.Kind != ConstraintUnique && constraint.Kind != ConstraintForeignKey {
			return fmt.Errorf("%w: constraint %q", ErrUnsupported, constraint.Kind)
		}
		keyColumns := map[string]struct{}{}
		for _, column := range constraint.Columns {
			if _, exists := columns[column]; !exists {
				return fmt.Errorf("%w: constraint column %q", ErrReference, column)
			}
			if constraint.Kind == ConstraintPrimaryKey || constraint.Kind == ConstraintUnique {
				if _, exists := keyColumns[column]; exists {
					return fmt.Errorf("%w: table %q constraint %q repeats key column %q", ErrInvalidSchema, table.ID, constraint.ID, column)
				}
				keyColumns[column] = struct{}{}
			}
		}
		if constraint.Kind == ConstraintForeignKey {
			if err := validateRef(constraint.ReferencedTable, nil); err != nil || len(constraint.ReferencedCols) == 0 {
				return fmt.Errorf("%w: foreign key %q", ErrReference, constraint.ID)
			}
		}
	}
	for _, index := range table.Indexes {
		if !validSymbol(index.ID) || len(index.Columns) == 0 {
			return fmt.Errorf("%w: index %q", ErrInvalidSchema, index.ID)
		}
		for _, column := range index.Columns {
			if _, exists := columns[column]; !exists {
				return fmt.Errorf("%w: index column %q", ErrReference, column)
			}
		}
	}
	return nil
}

func constraintSet(constraint Constraint) bool {
	return constraint.ID != "" || constraint.Kind != "" || len(constraint.Columns) != 0 || constraint.ReferencedTable != (Ref{}) || len(constraint.ReferencedCols) != 0 || hasHaving(constraint.Check)
}

// Bound new expression trees before recursive copying, including cyclic slice
// graphs passed directly through the public Go API rather than source literals.
func checkExpressionBounds(tables []Table, migrations []Migration) error {
	nodes := 0
	var visit func(Predicate, int) error
	visit = func(predicate Predicate, depth int) error {
		nodes++
		if nodes > MaximumNodes || depth > MaximumNesting {
			return ErrLimit
		}
		for _, item := range predicate.Items {
			if err := visit(item, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	visitTables := func(tables []Table) error {
		for _, table := range tables {
			for _, constraint := range table.Constraints {
				if err := visit(constraint.Check, 0); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := visitTables(tables); err != nil {
		return err
	}
	for _, migration := range migrations {
		for _, snapshot := range migration.Snapshot {
			if err := visitTables(snapshot.Tables); err != nil {
				return err
			}
		}
		for _, operation := range migration.Operations {
			if err := visit(operation.Constraint.Check, 0); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateCheck(table Table, predicate Predicate) error {
	base := Ref{Symbol: table.ID}
	if err := validatePredicate(predicate, nil, nil, map[string]struct{}{refKey(base): {}}, base, 0); err != nil {
		return err
	}
	var visit func(Predicate) error
	visit = func(item Predicate) error {
		if item.Kind == "" {
			return fmt.Errorf("%w: empty CHECK expression", ErrInvalidSchema)
		}
		if item.Kind == PredicateStartsWith || item.Kind == PredicateContains || item.Kind == PredicateEndsWith || item.Kind == PredicateNot {
			return fmt.Errorf("%w: %s requires a query predicate", ErrUnsupported, item.Kind)
		}
		if item.Kind == PredicateAnd || item.Kind == PredicateOr {
			for _, child := range item.Items {
				if err := visit(child); err != nil {
					return err
				}
			}
			return nil
		}
		left, exists := tableColumn(table, item.Left.Column)
		if !exists {
			return fmt.Errorf("%w: CHECK column", ErrReference)
		}
		if item.Kind == PredicateIsNull || item.Kind == PredicateIsNotNull {
			return nil
		}
		if predicateColumnSet(item.Right) {
			right, exists := tableColumn(table, item.Right.Column)
			if !exists || left.Type != right.Type {
				return fmt.Errorf("%w: CHECK column types", ErrReference)
			}
			return nil
		}
		if err := validateClosedLiteral(item.Value, left.Type); err != nil {
			return fmt.Errorf("CHECK literal: %w", err)
		}
		return nil
	}
	return visit(predicate)
}

func validateQuery(query Query, imports map[string]struct{}, tables map[string]Table) error {
	hasLimit := query.HasLimit || query.LimitParameter != ""
	hasOffset := query.HasOffset || query.OffsetParameter != ""
	if !validSymbol(query.ID) || !validOperation(query.Operation) || query.Table.Symbol == "" {
		return fmt.Errorf("%w: query %q", ErrInvalidSchema, query.ID)
	}
	if query.Distinct && query.Operation != OperationSelect {
		return fmt.Errorf("%w: DISTINCT requires SELECT", ErrInvalidSchema)
	}
	if query.Method != "" {
		outputs := query.Projection
		if query.Operation != OperationSelect {
			outputs = query.Returning
		}
		if len(outputs) == 0 && (query.Operation == OperationSelect || query.Cardinality != CardinalityNone) {
			return fmt.Errorf("%w: directly callable query %q requires a result cardinality", ErrUnsupported, query.ID)
		}
		if len(outputs) != 0 &&
			(query.Cardinality != CardinalityExactlyOne && query.Cardinality != CardinalityZeroOrOne && query.Cardinality != CardinalityMany) {
			return fmt.Errorf("%w: directly callable query %q requires typed results and cardinality", ErrUnsupported, query.ID)
		}
	} else if query.Cardinality != "" {
		return fmt.Errorf("%w: query %q has cardinality without an access method", ErrInvalidSchema, query.ID)
	}
	const maxQueryBound uint64 = 1<<63 - 1
	if (!query.HasLimit && query.Limit != 0) || (!query.HasOffset && query.Offset != 0) || query.Limit > maxQueryBound || query.Offset > maxQueryBound {
		return fmt.Errorf("%w: query limit or offset", ErrInvalidSchema)
	}
	if err := validateRef(query.Table, imports); err != nil {
		return err
	}
	if query.Table.Member == "" {
		if _, exists := tables[query.Table.Symbol]; !exists {
			return fmt.Errorf("%w: table %q", ErrReference, query.Table.Symbol)
		}
	}
	parameters := make(map[string]ScalarType, len(query.Parameters))
	if len(query.Joins) != 0 && query.Operation != OperationSelect {
		return fmt.Errorf("%w: joins require select query", ErrInvalidSchema)
	}
	introduced := map[string]struct{}{refKey(query.Table): {}}
	for _, join := range query.Joins {
		if join.Kind != JoinInner && join.Kind != JoinLeft {
			return fmt.Errorf("%w: join kind %q", ErrUnsupported, join.Kind)
		}
		if err := validateRef(join.Table, imports); err != nil {
			return err
		}
		if join.Table.Member == "" {
			if _, exists := tables[join.Table.Symbol]; !exists {
				return fmt.Errorf("%w: join table %q", ErrReference, join.Table.Symbol)
			}
		}
		key := refKey(join.Table)
		if _, exists := introduced[key]; exists {
			return fmt.Errorf("%w: join table %q", ErrDuplicate, join.Table.Symbol)
		}
		for _, condition := range append([]JoinCondition{join.On}, join.And...) {
			if err := validateRef(condition.Left.Table, imports); err != nil {
				return err
			}
			if _, exists := introduced[refKey(condition.Left.Table)]; !exists || !validSymbol(condition.Left.Column) {
				return fmt.Errorf("%w: join left column %q", ErrReference, condition.Left.Column)
			}
			if condition.Right.Table != join.Table || !validSymbol(condition.Right.Column) {
				return fmt.Errorf("%w: join right column %q", ErrReference, condition.Right.Column)
			}
		}
		introduced[key] = struct{}{}
	}
	parameterFields := make(map[string]struct{}, len(query.Parameters))
	for _, parameter := range query.Parameters {
		if !validSymbol(parameter.ID) || !validScalar(parameter.Type) {
			return fmt.Errorf("%w: query parameter %q", ErrInvalidSchema, parameter.ID)
		}
		if query.Method != "" {
			if !validExportedGoName(parameter.GoField) {
				return fmt.Errorf("%w: query parameter %q Go field", ErrInvalidID, parameter.ID)
			}
			if _, exists := parameterFields[parameter.GoField]; exists {
				return fmt.Errorf("%w: query parameter Go field %q", ErrDuplicate, parameter.GoField)
			}
			parameterFields[parameter.GoField] = struct{}{}
		}
		if _, exists := parameters[parameter.ID]; exists {
			return fmt.Errorf("%w: query parameter %q", ErrDuplicate, parameter.ID)
		}
		parameters[parameter.ID] = parameter.Type
	}
	if query.LimitParameter != "" {
		if query.HasLimit || query.Limit != 0 || parameters[query.LimitParameter] != TypeInt64 {
			return fmt.Errorf("%w: query limit requires one int64 parameter and no literal bound", ErrInvalidSchema)
		}
	}
	if query.OffsetParameter != "" {
		if query.HasOffset || query.Offset != 0 || parameters[query.OffsetParameter] != TypeInt64 {
			return fmt.Errorf("%w: query offset requires one int64 parameter and no literal bound", ErrInvalidSchema)
		}
	}
	switch query.Operation {
	case OperationSelect:
		if len(query.Assignments) != 0 || len(query.Returning) != 0 {
			return fmt.Errorf("%w: select query assignments", ErrInvalidSchema)
		}
	case OperationInsert:
		if len(query.Predicate.Items) != 0 || query.Predicate.Kind != "" || len(query.Ordering) != 0 || len(query.GroupBy) != 0 || hasLimit || hasOffset || len(query.Projection) != 0 {
			return fmt.Errorf("%w: insert query shape", ErrInvalidSchema)
		}
	case OperationUpdate:
		if len(query.Assignments) == 0 || query.Predicate.Kind == "" || len(query.Ordering) != 0 || len(query.GroupBy) != 0 || hasLimit || hasOffset || len(query.Projection) != 0 {
			return fmt.Errorf("%w: update query shape", ErrInvalidSchema)
		}
	case OperationDelete:
		if len(query.Assignments) != 0 || query.Predicate.Kind == "" || len(query.Ordering) != 0 || len(query.GroupBy) != 0 || hasLimit || hasOffset || len(query.Projection) != 0 {
			return fmt.Errorf("%w: delete query shape", ErrInvalidSchema)
		}
	}
	if query.Conflict.Action != "" || query.Conflict.Constraint != "" || len(query.Conflict.UpdateColumns) != 0 {
		if query.Operation != OperationInsert || !validSymbol(query.Conflict.Constraint) ||
			(query.Conflict.Action != ConflictDoNothing && query.Conflict.Action != ConflictDoUpdate) ||
			(query.Conflict.Action == ConflictDoNothing && len(query.Conflict.UpdateColumns) != 0) ||
			(query.Conflict.Action == ConflictDoUpdate && len(query.Conflict.UpdateColumns) == 0) {
			return fmt.Errorf("%w: query conflict", ErrInvalidSchema)
		}
		if query.Table.Member == "" {
			found := false
			for _, constraint := range tables[query.Table.Symbol].Constraints {
				if constraint.ID == query.Conflict.Constraint && (constraint.Kind == ConstraintPrimaryKey || constraint.Kind == ConstraintUnique) {
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("%w: conflict constraint %q", ErrReference, query.Conflict.Constraint)
			}
		}
	}
	seenAssignments := make(map[string]struct{}, len(query.Assignments))
	for _, assignment := range query.Assignments {
		if !validSymbol(assignment.Column) {
			return fmt.Errorf("%w: query assignment %q", ErrInvalidSchema, assignment.Column)
		}
		if _, exists := seenAssignments[assignment.Column]; exists {
			return fmt.Errorf("%w: query assignment %q", ErrDuplicate, assignment.Column)
		}
		seenAssignments[assignment.Column] = struct{}{}
		switch {
		case assignment.SetNull:
			if assignment.Value != (Value{}) || assignment.Increment || assignment.ReplacePrefix != (PrefixReplacement{}) {
				return fmt.Errorf("%w: NULL assignment %s carries another value", ErrInvalidSchema, assignment.Column)
			}
		case assignment.ReplacePrefix != (PrefixReplacement{}):
			if query.Operation != OperationUpdate || assignment.Increment || assignment.Value != (Value{}) {
				return fmt.Errorf("%w: prefix replacement assignment %s", ErrInvalidSchema, assignment.Column)
			}
			for _, value := range []Value{assignment.ReplacePrefix.Prefix, assignment.ReplacePrefix.With} {
				if value.Kind != TypeString {
					return fmt.Errorf("%w: prefix replacement requires string operands", ErrInvalidSchema)
				}
				if err := validateQueryValue(value, parameters); err != nil {
					return fmt.Errorf("%w: prefix replacement assignment %s: %v", ErrInvalidSchema, assignment.Column, err)
				}
			}
		case assignment.Increment:
			if query.Operation != OperationUpdate || assignment.Value != (Value{}) {
				return fmt.Errorf("%w: increment assignment %s", ErrInvalidSchema, assignment.Column)
			}
		default:
			if err := validateQueryValue(assignment.Value, parameters); err != nil {
				return fmt.Errorf("%w: assignment %s: %v", ErrInvalidSchema, assignment.Column, err)
			}
		}
		if query.Table.Member == "" {
			column, found := tableColumn(tables[query.Table.Symbol], assignment.Column)
			if !found {
				return fmt.Errorf("%w: assignment column %q", ErrReference, assignment.Column)
			}
			switch {
			case assignment.SetNull:
				if !column.Nullable {
					return fmt.Errorf("%w: %w: NULL assignment %s requires a nullable column", ErrInvalidSchema, ErrTypeMismatch, assignment.Column)
				}
			case assignment.Increment:
				if column.Type != TypeInt64 || column.Nullable {
					return fmt.Errorf("%w: %w: increment assignment %s requires non-null int64", ErrInvalidSchema, ErrTypeMismatch, assignment.Column)
				}
			case assignment.ReplacePrefix != (PrefixReplacement{}):
				if column.Type != TypeString {
					return fmt.Errorf("%w: %w: prefix replacement assignment %s requires a string column", ErrInvalidSchema, ErrTypeMismatch, assignment.Column)
				}
			case column.Type != assignment.Value.Kind:
				return fmt.Errorf("%w: %w: assignment %s requires %s", ErrInvalidSchema, ErrTypeMismatch, assignment.Column, column.Type)
			}
		}
	}
	seenUpdates := make(map[string]struct{}, len(query.Conflict.UpdateColumns))
	for _, column := range query.Conflict.UpdateColumns {
		if !validSymbol(column) {
			return fmt.Errorf("%w: conflict update column %q", ErrInvalidSchema, column)
		}
		if _, exists := seenUpdates[column]; exists {
			return fmt.Errorf("%w: conflict update column %q", ErrDuplicate, column)
		}
		seenUpdates[column] = struct{}{}
		if _, exists := seenAssignments[column]; !exists {
			return fmt.Errorf("%w: conflict update column %q has no insert assignment", ErrReference, column)
		}
		if query.Table.Member == "" {
			found := false
			for _, targetColumn := range tables[query.Table.Symbol].Columns {
				if targetColumn.ID == column {
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("%w: conflict update column %q", ErrReference, column)
			}
		}
	}
	outputs := query.Projection
	if query.Operation != OperationSelect {
		outputs = query.Returning
	}
	if len(query.Results) != len(outputs) {
		return fmt.Errorf("%w: query result mapping", ErrInvalidSchema)
	}
	aggregateOutputs := 0
	for _, projection := range outputs {
		if projection.Aggregate != "" {
			aggregateOutputs++
		}
	}
	if aggregateOutputs != 0 && len(query.GroupBy) == 0 && aggregateOutputs != len(outputs) {
		return fmt.Errorf("%w: aggregate query projection", ErrUnsupported)
	}
	if len(query.GroupBy) != 0 && (query.Operation != OperationSelect || aggregateOutputs == 0 || len(outputs) != len(query.GroupBy)+aggregateOutputs) {
		return fmt.Errorf("%w: grouped query shape", ErrUnsupported)
	}
	havingPresent := hasHaving(query.Having)
	if havingPresent && (query.Operation != OperationSelect || aggregateOutputs == 0) {
		return fmt.Errorf("%w: having query shape", ErrUnsupported)
	}
	if havingPresent && query.Having.Kind == "" {
		return fmt.Errorf("%w: having predicate kind", ErrInvalidSchema)
	}
	if aggregateOutputs == 0 && len(query.GroupBy) != 0 {
		return fmt.Errorf("%w: grouped query aggregate", ErrUnsupported)
	}
	if aggregateOutputs != 0 && len(query.Results) != len(outputs) {
		return fmt.Errorf("%w: aggregate query result mapping", ErrInvalidSchema)
	}
	if aggregateOutputs != 0 {
		for _, projection := range outputs {
			if projection.Aggregate == "" {
				continue
			}
			var result ResultField
			found := false
			for _, candidate := range query.Results {
				if candidate.Source == projection.Alias {
					result = candidate
					found = true
					break
				}
			}
			wantNullable := projection.Aggregate == AggregateMin || projection.Aggregate == AggregateMax || projection.Aggregate == AggregateSum
			wantType := TypeInt64
			if projection.Aggregate == AggregateSum {
				wantType = TypeFloat64
			}
			if !found || result.Type != wantType || result.Nullable != wantNullable {
				return fmt.Errorf("%w: aggregate query result type", ErrInvalidSchema)
			}
		}
	}
	if aggregateOutputs != 0 && len(query.GroupBy) == 0 && (len(query.Ordering) != 0 || hasLimit || hasOffset) {
		return fmt.Errorf("%w: aggregate query modifiers", ErrUnsupported)
	}
	for _, projection := range outputs {
		if projection.Distinct && (projection.Aggregate != AggregateCount || projection.Column == "") {
			return fmt.Errorf("%w: distinct aggregate requires COUNT over one column", ErrUnsupported)
		}
		if projection.Aggregate == "" {
			if !validSymbol(projection.Column) {
				return fmt.Errorf("%w: query projection %q", ErrInvalidSchema, projection.Column)
			}
		} else {
			if query.Operation != OperationSelect || (projection.Aggregate != AggregateCount && projection.Aggregate != AggregateMin && projection.Aggregate != AggregateMax && projection.Aggregate != AggregateSum) {
				return fmt.Errorf("%w: query aggregate %q", ErrUnsupported, projection.Aggregate)
			}
			if projection.Column != "" && !validSymbol(projection.Column) {
				return fmt.Errorf("%w: query aggregate column %q", ErrInvalidSchema, projection.Column)
			}
			if (projection.Aggregate == AggregateMin || projection.Aggregate == AggregateMax || projection.Aggregate == AggregateSum) && projection.Column == "" {
				return fmt.Errorf("%w: %s aggregate column", ErrInvalidSchema, projection.Aggregate)
			}
			if (projection.Aggregate == AggregateMin || projection.Aggregate == AggregateMax || projection.Aggregate == AggregateSum) && projection.Table.Member == "" {
				target := query.Table.Symbol
				if projection.Table.Symbol != "" {
					target = projection.Table.Symbol
				}
				if table, exists := tables[target]; exists {
					for _, column := range table.Columns {
						wantType := TypeInt64
						if projection.Aggregate == AggregateSum {
							wantType = TypeFloat64
						}
						if column.ID == projection.Column && column.Type != wantType {
							return fmt.Errorf("%w: %s aggregate column type", ErrInvalidSchema, projection.Aggregate)
						}
					}
				}
			}
			if projection.Column == "" && (projection.Table.Member != "" || projection.Table.Symbol != "") {
				return fmt.Errorf("%w: count star table", ErrInvalidSchema)
			}
			if projection.Alias == "" {
				return fmt.Errorf("%w: aggregate projection alias", ErrInvalidSchema)
			}
		}
		if projection.Alias != "" && !validSymbol(projection.Alias) {
			return fmt.Errorf("%w: query projection %q", ErrInvalidSchema, projection.Column)
		}
		if projection.Table.Member != "" || projection.Table.Symbol != "" {
			if err := validateRef(projection.Table, imports); err != nil {
				return err
			}
			if _, exists := introduced[refKey(projection.Table)]; !exists {
				return fmt.Errorf("%w: query projection table %q", ErrReference, projection.Table.Symbol)
			}
		}
	}
	if len(query.GroupBy) != 0 {
		for index, group := range query.GroupBy {
			if err := validatePredicateColumn(group, imports, introduced, query.Table); err != nil {
				return fmt.Errorf("group by: %w", err)
			}
			for _, previous := range query.GroupBy[:index] {
				if sameColumnRef(previous, group, query.Table) {
					return fmt.Errorf("%w: group by column", ErrDuplicate)
				}
			}
			matched := false
			for _, projection := range outputs {
				if projection.Aggregate == "" && sameColumnRef(ColumnRef{Table: projection.Table, Column: projection.Column}, group, query.Table) {
					matched = true
					break
				}
			}
			if !matched {
				return fmt.Errorf("%w: group by projection", ErrReference)
			}
		}
	}
	if havingPresent {
		outputsByName := make(map[string]struct{}, len(outputs))
		for _, projection := range outputs {
			name := projection.Column
			if projection.Alias != "" {
				name = projection.Alias
			}
			outputsByName[name] = struct{}{}
		}
		if err := validateHavingPredicate(query.Having, parameters, outputsByName, 0); err != nil {
			return err
		}
	}
	outputNames := make(map[string]struct{}, len(outputs))
	if len(query.Results) != 0 {
		for _, projection := range outputs {
			name := projection.Column
			if projection.Alias != "" {
				name = projection.Alias
			}
			if _, exists := outputNames[name]; exists {
				return fmt.Errorf("%w: query output %q", ErrDuplicate, name)
			}
			outputNames[name] = struct{}{}
		}
		resultIDs := make(map[string]struct{}, len(query.Results))
		resultSources := make(map[string]struct{}, len(query.Results))
		resultFields := make(map[string]struct{}, len(query.Results))
		for _, result := range query.Results {
			if !validSymbol(result.ID) || !validSymbol(result.Source) || !validScalar(result.Type) {
				return fmt.Errorf("%w: query result %q", ErrInvalidSchema, result.ID)
			}
			if query.Method != "" {
				if !validExportedGoName(result.GoField) {
					return fmt.Errorf("%w: query result %q Go field", ErrInvalidID, result.ID)
				}
				if _, exists := resultFields[result.GoField]; exists {
					return fmt.Errorf("%w: query result Go field %q", ErrDuplicate, result.GoField)
				}
				resultFields[result.GoField] = struct{}{}
			}
			if _, exists := resultIDs[result.ID]; exists {
				return fmt.Errorf("%w: query result %q", ErrDuplicate, result.ID)
			}
			resultIDs[result.ID] = struct{}{}
			if _, exists := resultSources[result.Source]; exists {
				return fmt.Errorf("%w: query result source %q", ErrDuplicate, result.Source)
			}
			resultSources[result.Source] = struct{}{}
			if _, exists := outputNames[result.Source]; !exists {
				return fmt.Errorf("%w: query result source %q", ErrReference, result.Source)
			}
		}
	}
	if err := validatePredicate(query.Predicate, imports, parameters, introduced, query.Table, 0); err != nil {
		return err
	}
	for _, ordering := range query.Ordering {
		if !validSymbol(ordering.Column) || ordering.Direction != OrderingAscending && ordering.Direction != OrderingDescending {
			return fmt.Errorf("%w: query ordering %q", ErrInvalidSchema, ordering.Column)
		}
		if len(query.GroupBy) != 0 {
			if ordering.Table != (Ref{}) {
				return fmt.Errorf("%w: grouped ordering cannot name a table", ErrUnsupported)
			}
			if _, exists := outputNames[ordering.Column]; !exists {
				return fmt.Errorf("%w: grouped ordering output %q", ErrReference, ordering.Column)
			}
			continue
		}
		if ordering.Table.Member != "" || ordering.Table.Symbol != "" {
			if err := validateRef(ordering.Table, imports); err != nil {
				return err
			}
			if _, exists := introduced[refKey(ordering.Table)]; !exists {
				return fmt.Errorf("%w: query ordering table %q", ErrReference, ordering.Table.Symbol)
			}
		}
		if query.Distinct {
			projected := len(query.Projection) == 0 && (ordering.Table == (Ref{}) || ordering.Table == query.Table)
			for _, projection := range query.Projection {
				if projection.Aggregate == "" && sameColumnRef(ColumnRef{Table: projection.Table, Column: projection.Column}, ColumnRef{Table: ordering.Table, Column: ordering.Column}, query.Table) {
					projected = true
					break
				}
			}
			if !projected {
				return fmt.Errorf("%w: DISTINCT ordering column %q must be projected", ErrUnsupported, ordering.Column)
			}
		}
	}
	if len(query.GroupBy) != 0 && (hasLimit || hasOffset) {
		for _, group := range query.GroupBy {
			output := ""
			for _, projection := range query.Projection {
				if projection.Aggregate == "" && sameColumnRef(ColumnRef{Table: projection.Table, Column: projection.Column}, group, query.Table) {
					output = projection.Column
					if projection.Alias != "" {
						output = projection.Alias
					}
					break
				}
			}
			ordered := false
			for _, ordering := range query.Ordering {
				if ordering.Column == output {
					ordered = true
					break
				}
			}
			if !ordered {
				return fmt.Errorf("%w: paged grouped query must order by every grouping output", ErrUnsupported)
			}
		}
	}
	if query.Method != "" {
		if err := validateQueryParameterCoverage(query); err != nil {
			return err
		}
	}
	return nil
}

func validateQueryParameterCoverage(query Query) error {
	used := make(map[string]struct{}, len(query.Parameters))
	if query.LimitParameter != "" {
		used[query.LimitParameter] = struct{}{}
	}
	if query.OffsetParameter != "" {
		used[query.OffsetParameter] = struct{}{}
	}
	for _, assignment := range query.Assignments {
		for _, value := range []Value{assignment.Value, assignment.ReplacePrefix.Prefix, assignment.ReplacePrefix.With} {
			if value.Parameter != "" {
				used[value.Parameter] = struct{}{}
			}
		}
	}
	var visitPredicate func(Predicate)
	visitPredicate = func(predicate Predicate) {
		if predicate.Value.Parameter != "" {
			used[predicate.Value.Parameter] = struct{}{}
		}
		for _, item := range predicate.Items {
			visitPredicate(item)
		}
	}
	visitPredicate(query.Predicate)
	visitPredicate(query.Having)
	for _, parameter := range query.Parameters {
		if _, exists := used[parameter.ID]; !exists {
			return fmt.Errorf("%w: query %q has unused parameter %q", ErrInvalidSchema, query.ID, parameter.ID)
		}
	}
	return nil
}

func validatePredicate(predicate Predicate, imports map[string]struct{}, parameters map[string]ScalarType, introduced map[string]struct{}, base Ref, depth int) error {
	if predicate.Kind == "" {
		if depth != 0 {
			return fmt.Errorf("%w: empty nested predicate", ErrInvalidSchema)
		}
		if predicate.Left != (ColumnRef{}) || predicate.Right != (ColumnRef{}) || predicate.Value != (Value{}) || predicate.Items != nil {
			return fmt.Errorf("%w: predicate has fields without a kind", ErrInvalidSchema)
		}
		return nil
	}
	if depth > MaximumNesting {
		return ErrLimit
	}
	switch predicate.Kind {
	case PredicateNot:
		if predicate.Left != (ColumnRef{}) || predicate.Right != (ColumnRef{}) || predicate.Value != (Value{}) || len(predicate.Items) != 1 || predicate.Items[0].Kind == "" {
			return fmt.Errorf("%w: not requires exactly one nonempty predicate and no direct operands", ErrInvalidSchema)
		}
		return validatePredicate(predicate.Items[0], imports, parameters, introduced, base, depth+1)
	case PredicateStartsWith, PredicateContains, PredicateEndsWith:
		if predicate.Items != nil || predicate.Right != (ColumnRef{}) || predicate.Value.Kind != TypeString {
			return fmt.Errorf("%w: %s requires one text value and no other operands", ErrInvalidSchema, predicate.Kind)
		}
		if err := validatePredicateColumn(predicate.Left, imports, introduced, base); err != nil {
			return err
		}
		return validateQueryValue(predicate.Value, parameters)
	case PredicateEqual, PredicateNotEqual, PredicateLess, PredicateLessEqual, PredicateGreater, PredicateGreaterEqual:
		if predicate.Items != nil {
			return fmt.Errorf("%w: predicate comparison has nested items", ErrInvalidSchema)
		}
		if err := validatePredicateColumn(predicate.Left, imports, introduced, base); err != nil {
			return err
		}
		rightSet := predicateColumnSet(predicate.Right)
		if rightSet == predicate.Value.Set {
			return fmt.Errorf("%w: predicate requires exactly one right operand", ErrInvalidSchema)
		}
		if rightSet {
			if predicate.Value != (Value{}) {
				return fmt.Errorf("%w: predicate comparison has an unused value", ErrInvalidSchema)
			}
			return validatePredicateColumn(predicate.Right, imports, introduced, base)
		}
		return validateQueryValue(predicate.Value, parameters)
	case PredicateIsNull, PredicateIsNotNull:
		if predicate.Items != nil {
			return fmt.Errorf("%w: null predicate has nested items", ErrInvalidSchema)
		}
		if err := validatePredicateColumn(predicate.Left, imports, introduced, base); err != nil {
			return err
		}
		if predicate.Right != (ColumnRef{}) || predicate.Value != (Value{}) {
			return fmt.Errorf("%w: null predicate has an operand", ErrInvalidSchema)
		}
	case PredicateAnd, PredicateOr:
		if predicate.Left != (ColumnRef{}) || predicate.Right != (ColumnRef{}) || predicate.Value != (Value{}) {
			return fmt.Errorf("%w: boolean predicate has operands", ErrInvalidSchema)
		}
		if len(predicate.Items) < 2 {
			return fmt.Errorf("%w: predicate requires two items", ErrInvalidSchema)
		}
		for _, item := range predicate.Items {
			if err := validatePredicate(item, imports, parameters, introduced, base, depth+1); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("%w: predicate %q", ErrUnsupported, predicate.Kind)
	}
	return nil
}

func validateHavingPredicate(predicate Predicate, parameters map[string]ScalarType, outputs map[string]struct{}, depth int) error {
	if depth > MaximumNesting {
		return ErrLimit
	}
	validateOutput := func(ref ColumnRef) error {
		if ref.Table.Member != "" || ref.Table.Symbol != "" {
			return fmt.Errorf("%w: having columns cannot name a table", ErrUnsupported)
		}
		if !validSymbol(ref.Column) {
			return fmt.Errorf("%w: having column %q", ErrReference, ref.Column)
		}
		if _, exists := outputs[ref.Column]; !exists {
			return fmt.Errorf("%w: having output %q", ErrReference, ref.Column)
		}
		return nil
	}
	switch predicate.Kind {
	case PredicateEqual, PredicateNotEqual, PredicateLess, PredicateLessEqual, PredicateGreater, PredicateGreaterEqual:
		if predicate.Items != nil {
			return fmt.Errorf("%w: having comparison has nested items", ErrInvalidSchema)
		}
		if err := validateOutput(predicate.Left); err != nil {
			return err
		}
		rightSet := predicateColumnSet(predicate.Right)
		if rightSet == predicate.Value.Set {
			return fmt.Errorf("%w: having requires exactly one right operand", ErrInvalidSchema)
		}
		if rightSet {
			if predicate.Value != (Value{}) {
				return fmt.Errorf("%w: having comparison has an unused value", ErrInvalidSchema)
			}
			return validateOutput(predicate.Right)
		}
		return validateQueryValue(predicate.Value, parameters)
	case PredicateIsNull, PredicateIsNotNull:
		if predicate.Items != nil {
			return fmt.Errorf("%w: having null predicate has nested items", ErrInvalidSchema)
		}
		if err := validateOutput(predicate.Left); err != nil {
			return err
		}
		if predicate.Right != (ColumnRef{}) || predicate.Value != (Value{}) {
			return fmt.Errorf("%w: having null predicate has an operand", ErrInvalidSchema)
		}
	case PredicateAnd, PredicateOr:
		if predicate.Left != (ColumnRef{}) || predicate.Right != (ColumnRef{}) || predicate.Value != (Value{}) {
			return fmt.Errorf("%w: having boolean predicate has operands", ErrInvalidSchema)
		}
		if len(predicate.Items) < 2 {
			return fmt.Errorf("%w: having predicate requires two items", ErrInvalidSchema)
		}
		for _, item := range predicate.Items {
			if err := validateHavingPredicate(item, parameters, outputs, depth+1); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("%w: having predicate %q", ErrUnsupported, predicate.Kind)
	}
	return nil
}

func hasHaving(predicate Predicate) bool {
	return predicate.Kind != "" || predicate.Left != (ColumnRef{}) || predicate.Right != (ColumnRef{}) || predicate.Value != (Value{}) || predicate.Items != nil
}

func validatePredicateColumn(ref ColumnRef, imports map[string]struct{}, introduced map[string]struct{}, base Ref) error {
	if ref.Table.Member == "" && ref.Table.Symbol == "" {
		ref.Table = base
	}
	if err := validateRef(ref.Table, imports); err != nil {
		return err
	}
	if _, exists := introduced[refKey(ref.Table)]; !exists {
		return fmt.Errorf("%w: predicate table %q", ErrReference, ref.Table.Symbol)
	}
	if !validSymbol(ref.Column) {
		return fmt.Errorf("%w: predicate column %q", ErrReference, ref.Column)
	}
	return nil
}

func sameColumnRef(left, right ColumnRef, base Ref) bool {
	if left.Table.Member == "" && left.Table.Symbol == "" {
		left.Table = base
	}
	if right.Table.Member == "" && right.Table.Symbol == "" {
		right.Table = base
	}
	return left == right
}

func predicateColumnSet(ref ColumnRef) bool {
	return ref.Table.Member != "" || ref.Table.Symbol != "" || ref.Column != ""
}

func validateClosedLiteral(value Value, kind ScalarType) error {
	if !value.Set || value.Parameter != "" || value.Kind != kind {
		return fmt.Errorf("%w: requires a matching closed literal", ErrInvalidSchema)
	}
	if err := validateValue(value); err != nil {
		return err
	}
	closed := Value{Kind: kind, Set: true}
	switch kind {
	case TypeBool:
		closed.Bool = value.Bool
	case TypeBytes:
		if _, err := hex.DecodeString(value.Bytes); err != nil {
			return fmt.Errorf("%w: bytes literal is not hexadecimal", ErrInvalidSchema)
		}
		closed.Bytes = value.Bytes
	case TypeFloat64:
		if math.IsNaN(value.Float64) || math.IsInf(value.Float64, 0) {
			return fmt.Errorf("%w: literal must be finite", ErrInvalidSchema)
		}
		closed.Float64 = value.Float64
	case TypeInt64:
		closed.Int64 = value.Int64
	case TypeUint64:
		closed.Uint64 = value.Uint64
	case TypeString, TypeUUID, TypeTimestamp:
		closed.String = value.String
	default:
		return fmt.Errorf("%w: literal type %q", ErrUnsupported, kind)
	}
	if value != closed {
		return fmt.Errorf("%w: literal has ignored fields", ErrInvalidSchema)
	}
	return nil
}

func validateValue(value Value) error {
	if value.Parameter != "" {
		return fmt.Errorf("%w: parameter reference is not a literal", ErrUnsupported)
	}
	if !value.Set {
		return nil
	}
	if !validScalar(value.Kind) {
		return fmt.Errorf("%w: value kind %q", ErrUnsupported, value.Kind)
	}
	if value.Kind == TypeUUID {
		if len(value.String) != 36 || value.String[8] != '-' || value.String[13] != '-' || value.String[18] != '-' || value.String[23] != '-' {
			return fmt.Errorf("%w: UUID literal must use 8-4-4-4-12 hexadecimal form", ErrInvalidSchema)
		}
		if decoded, err := hex.DecodeString(strings.ReplaceAll(value.String, "-", "")); err != nil || len(decoded) != 16 {
			return fmt.Errorf("%w: UUID literal contains invalid hexadecimal digits", ErrInvalidSchema)
		}
		if value != (Value{Kind: TypeUUID, Set: true, String: value.String}) {
			return fmt.Errorf("%w: UUID literal has ignored fields", ErrInvalidSchema)
		}
	}
	if value.Kind == TypeTimestamp {
		if _, err := time.Parse(time.RFC3339Nano, value.String); err != nil {
			return fmt.Errorf("%w: timestamp literal must be a finite RFC3339Nano value", ErrInvalidSchema)
		}
		if value != (Value{Kind: TypeTimestamp, Set: true, String: value.String}) {
			return fmt.Errorf("%w: timestamp literal has ignored fields", ErrInvalidSchema)
		}
	}
	if value.Kind == TypeString && !utf8.ValidString(value.String) {
		return fmt.Errorf("%w: value is not UTF-8", ErrInvalidSchema)
	}
	if value.Kind == TypeString && strings.ContainsRune(value.String, 0) {
		return fmt.Errorf("%w: text literal contains NUL", ErrInvalidSchema)
	}
	return nil
}

func validateQueryValue(value Value, parameters map[string]ScalarType) error {
	if !value.Set {
		return fmt.Errorf("%w: query value is missing", ErrInvalidSchema)
	}
	if value.Parameter == "" {
		return value.ValidateLiteral()
	}
	if !validSymbol(value.Parameter) || !validScalar(value.Kind) {
		return fmt.Errorf("%w: invalid parameter reference", ErrInvalidSchema)
	}
	if expected, exists := parameters[value.Parameter]; !exists || expected != value.Kind {
		return fmt.Errorf("%w: parameter %q type", ErrReference, value.Parameter)
	}
	if value.String != "" || value.Int64 != 0 || value.Uint64 != 0 || value.Float64 != 0 || value.Bool || value.Bytes != "" {
		return fmt.Errorf("%w: parameter reference carries literal data", ErrInvalidSchema)
	}
	return nil
}

func validateRef(ref Ref, imports map[string]struct{}) error {
	if !validSymbol(ref.Symbol) {
		return fmt.Errorf("%w: symbol %q", ErrReference, ref.Symbol)
	}
	if ref.Member != "" {
		if !validMemberID(ref.Member) {
			return fmt.Errorf("%w: member %q", ErrReference, ref.Member)
		}
		if imports != nil {
			if _, ok := imports[ref.Member]; !ok {
				return fmt.Errorf("%w: member %q is not imported", ErrReference, ref.Member)
			}
		}
	}
	return nil
}

func addSymbol(symbols map[string]string, value, kind string) error {
	if !validSymbol(value) {
		return fmt.Errorf("%w: %s %q", ErrInvalidID, kind, value)
	}
	if previous, exists := symbols[value]; exists {
		return fmt.Errorf("%w: %q is both %s and %s", ErrDuplicate, value, previous, kind)
	}
	symbols[value] = kind
	return nil
}

func nodeCount(model Model) int {
	count := 1 + len(model.Imports) + len(model.Tables) + len(model.Queries) + len(model.Plans) + len(model.Migrations)
	for _, table := range model.Tables {
		count += len(table.Columns) + len(table.Constraints) + len(table.Indexes)
		for _, constraint := range table.Constraints {
			count += predicateCount(constraint.Check)
		}
	}
	for _, query := range model.Queries {
		conflictNodes := 0
		if query.Conflict.Constraint != "" || query.Conflict.Action != "" || len(query.Conflict.UpdateColumns) != 0 {
			conflictNodes = 1
		}
		count += len(query.Joins)*4 + len(query.Parameters) + len(query.Assignments) + conflictNodes + len(query.Conflict.UpdateColumns) + len(query.Projection) + len(query.GroupBy) + len(query.Returning) + len(query.Results) + len(query.Ordering) + predicateCount(query.Predicate) + predicateCount(query.Having)
		for _, join := range query.Joins {
			count += len(join.And) * 3
		}
		for _, assignment := range query.Assignments {
			if assignment.ReplacePrefix != (PrefixReplacement{}) {
				count += 3
			}
		}
	}
	for _, plan := range model.Plans {
		count += len(plan.Parameters) + len(plan.Statements) + len(plan.Outputs)
		for _, statement := range plan.Statements {
			count += len(statement.Bindings)
		}
	}
	for _, migration := range model.Migrations {
		count += len(migration.Predecessors) + len(migration.Operations)
		for _, operation := range migration.Operations {
			count += predicateCount(operation.Constraint.Check)
		}
		for _, snapshot := range migration.Snapshot {
			count += 1 + len(snapshot.Tables)
			for _, table := range snapshot.Tables {
				count += len(table.Columns) + len(table.Constraints) + len(table.Indexes)
				for _, constraint := range table.Constraints {
					count += predicateCount(constraint.Check)
				}
			}
		}
	}
	return count
}

func predicateCount(predicate Predicate) int {
	count := 0
	for _, item := range predicate.Items {
		count += 1 + predicateCount(item)
	}
	if predicate.Kind != "" {
		count++
	}
	return count
}

func validOperation(value OperationKind) bool {
	return value == OperationSelect || value == OperationInsert || value == OperationUpdate || value == OperationDelete
}

func validScalar(value ScalarType) bool {
	switch value {
	case TypeBool, TypeBytes, TypeFloat64, TypeInt64, TypeString, TypeTimestamp, TypeUint64, TypeUUID:
		return true
	default:
		return false
	}
}

func validMemberID(value string) bool {
	name, version, ok := strings.Cut(value, "/v")
	if !ok || name == "" || version == "" || strings.HasPrefix(version, "0") {
		return false
	}
	if _, err := strconv.ParseUint(version, 10, 64); err != nil {
		return false
	}
	segments := strings.Split(name, ".")
	if len(segments) < 2 {
		return false
	}
	for _, segment := range segments {
		if !validSegment(segment) {
			return false
		}
	}
	return true
}

func validNamespace(value string) bool {
	if value == "" || len(value) > 63 || !utf8.ValidString(value) || value[0] < 'a' || value[0] > 'z' {
		return false
	}
	for _, character := range value[1:] {
		if character != '_' && (character < 'a' || character > 'z') && (character < '0' || character > '9') {
			return false
		}
	}
	return true
}

func validSymbol(value string) bool {
	if value == "" || len(value) > MaximumSymbolBytes || value[0] < 'a' || value[0] > 'z' {
		return false
	}
	for _, part := range strings.Split(value, "-") {
		if part == "" || (part[0] < 'a' || part[0] > 'z') && (part[0] < '0' || part[0] > '9') {
			return false
		}
		for _, character := range part[1:] {
			if (character < 'a' || character > 'z') && (character < '0' || character > '9') {
				return false
			}
		}
	}
	return true
}

func addAccessMethod(methods map[string]string, method, owner string) error {
	if method == "" {
		return nil
	}
	if !validExportedGoName(method) {
		return fmt.Errorf("%w: access method %q", ErrInvalidID, method)
	}
	if previous, exists := methods[method]; exists {
		return fmt.Errorf("%w: access method %q belongs to both %s and %s", ErrDuplicate, method, previous, owner)
	}
	methods[method] = owner
	return nil
}

func validExportedGoName(value string) bool {
	first, _ := utf8.DecodeRuneInString(value)
	return len(value) <= MaximumSymbolBytes && token.IsIdentifier(value) && unicode.IsUpper(first)
}

func validSegment(value string) bool {
	if value == "" || value[0] < 'a' || value[0] > 'z' {
		return false
	}
	for _, character := range value[1:] {
		if character != '-' && (character < 'a' || character > 'z') && (character < '0' || character > '9') {
			return false
		}
	}
	return true
}

func refKey(ref Ref) string { return ref.Member + "\x00" + ref.Symbol }
