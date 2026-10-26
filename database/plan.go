package database

import (
	"fmt"
	"strings"
	"time"
)

const (
	// MaximumStatements bounds one atomic plan.
	MaximumStatements = 64
	// MaximumStatementBytes bounds one generated statement.
	MaximumStatementBytes = 1 << 20
	// MaximumStatementIDBytes bounds one member-local statement identity.
	MaximumStatementIDBytes = 128
	// MaximumInputs bounds one plan's bound input inventory.
	MaximumInputs = 1024
)

// Cardinality is the closed row-cardinality assertion for a query statement.
type Cardinality string

const (
	CardinalityNone       Cardinality = "none"
	CardinalityExactlyOne Cardinality = "exactly_one"
	CardinalityZeroOrOne  Cardinality = "zero_or_one"
	CardinalityMany       Cardinality = "many"
)

// AffectedRows is the closed inclusive assertion for a mutation statement.
type AffectedRows struct {
	Min       uint64
	Max       uint64
	Unbounded bool
	Set       bool
}

// ValueKind is the closed scalar vocabulary exchanged with a backend.
type ValueKind string

const (
	ValueNull      ValueKind = "null"
	ValueString    ValueKind = "string"
	ValueInt64     ValueKind = "int64"
	ValueUint64    ValueKind = "uint64"
	ValueUUID      ValueKind = "uuid"
	ValueTimestamp ValueKind = "timestamp"
	ValueFloat64   ValueKind = "float64"
	ValueBool      ValueKind = "bool"
	ValueBytes     ValueKind = "bytes"
)

// Argument is one typed parameter supplied to a generated statement.
type Argument struct {
	Kind      ValueKind
	String    string
	Int64     int64
	Uint64    uint64    `json:",omitempty"`
	UUID      [16]byte  `json:",omitzero"`
	Timestamp time.Time `json:",omitzero"`
	Float64   float64
	Bool      bool
	Bytes     []byte
	// FromInput replaces the literal payload with one named bound plan input.
	FromInput *InputReference `json:"from_input,omitempty"`
	// FromResult replaces the literal payload with one earlier typed result.
	// A reference argument carries its expected Kind and no literal payload.
	FromResult *ResultReference `json:"from_result,omitempty"`
}

// ResultReference selects a non-null column from an earlier exactly-one
// row-producing statement in the same plan. Column is zero-based.
type ResultReference struct {
	Statement string
	Column    uint32
}

// InputReference identifies one required bound scalar in the same plan.
type InputReference struct {
	ID string
}

func StringArgument(value string) Argument { return Argument{Kind: ValueString, String: value} }
func Int64Argument(value int64) Argument   { return Argument{Kind: ValueInt64, Int64: value} }
func Uint64Argument(value uint64) Argument { return Argument{Kind: ValueUint64, Uint64: value} }
func UUIDArgument(value [16]byte) Argument { return Argument{Kind: ValueUUID, UUID: value} }

// TimestampArgument uses UTC and PostgreSQL's microsecond precision.
func TimestampArgument(value time.Time) Argument {
	return Argument{Kind: ValueTimestamp, Timestamp: value.UTC().Truncate(time.Microsecond)}
}
func Float64Argument(value float64) Argument { return Argument{Kind: ValueFloat64, Float64: value} }
func BoolArgument(value bool) Argument       { return Argument{Kind: ValueBool, Bool: value} }
func BytesArgument(value []byte) Argument {
	return Argument{Kind: ValueBytes, Bytes: append([]byte{}, value...)}
}
func NullArgument() Argument { return Argument{Kind: ValueNull} }

// ResultArgument binds an argument to an earlier statement result. Plan.Validate
// checks its order, cardinality, column, type and complete closed shape.
func ResultArgument(kind ValueKind, statement string, column uint32) Argument {
	return Argument{Kind: kind, FromResult: &ResultReference{Statement: statement, Column: column}}
}

// InputArgument refers to a required non-null scalar in Plan.Inputs.
func InputArgument(kind ValueKind, input string) Argument {
	return Argument{Kind: kind, FromInput: &InputReference{ID: input}}
}

// Value is one typed scalar returned by a generated query.
type Value = Argument

// ResultColumn describes one typed column returned by a query statement.
// Kind is the non-null backend value kind; Nullable controls whether NULL is
// accepted for that column.
type ResultColumn struct {
	Kind     ValueKind
	Nullable bool
}

// ExactAffectedRows creates an assertion for one exact mutation count.
func ExactAffectedRows(count uint64) AffectedRows {
	return AffectedRows{Min: count, Max: count, Set: true}
}

// AtLeastAffectedRows creates an assertion with no upper bound.
func AtLeastAffectedRows(min uint64) AffectedRows {
	return AffectedRows{Min: min, Unbounded: true, Set: true}
}

func (a AffectedRows) valid() bool {
	return a.Set && (a.Unbounded || a.Min <= a.Max)
}

func (a AffectedRows) accepts(count uint64) bool {
	return count >= a.Min && (a.Unbounded || count <= a.Max)
}

// Statement is one ordered query or mutation in an atomic plan. Generated
// Data access code supplies literal SQL and typed arguments; callers do not
// receive a transaction handle or a callback escape hatch.
type Statement struct {
	ID            string
	SQL           string
	Args          []Argument
	ReturnsRows   bool
	Cardinality   Cardinality
	Affected      AffectedRows
	ResultColumns []ResultColumn
}

// StatementResult contains only the result of one statement in the plan.
type StatementResult struct {
	Rows         [][]Value
	AffectedRows uint64
}

// Result is published only after the complete plan transaction commits.
type Result struct {
	Statements []StatementResult
}

// Plan is one finite ordered atomic database operation.
type Plan struct {
	Statements []Statement
	Inputs     map[string]Argument `json:"inputs,omitempty"`
}

// Validate checks all structural plan constraints before a transaction begins.
func (p Plan) Validate() error {
	if len(p.Statements) == 0 || len(p.Statements) > MaximumStatements {
		return fmt.Errorf("%w: statement count", ErrInvalidPlan)
	}
	if len(p.Inputs) > MaximumInputs {
		return fmt.Errorf("%w: input count", ErrInvalidPlan)
	}
	for id, input := range p.Inputs {
		if id == "" || len(id) > MaximumStatementIDBytes || strings.TrimSpace(id) != id || !validLiteral(input) {
			return fmt.Errorf("%w: input identity or scalar", ErrInvalidPlan)
		}
	}
	usedInputs := make(map[string]bool, len(p.Inputs))
	seen := make(map[string]struct{}, len(p.Statements))
	previous := make(map[string]Statement, len(p.Statements))
	for index, statement := range p.Statements {
		if err := validateStatement(index, statement, seen); err != nil {
			return err
		}
		for _, argument := range statement.Args {
			if argument.FromInput != nil {
				input, exists := p.Inputs[argument.FromInput.ID]
				if !exists || !validValueKind(argument.Kind) || input.Kind != argument.Kind || argument.FromResult != nil || !emptyPayload(argument) {
					return fmt.Errorf("%w: input reference", ErrInvalidPlan)
				}
				usedInputs[argument.FromInput.ID] = true
			}
			if argument.FromResult != nil {
				if err := validateResultReference(argument, previous); err != nil {
					return err
				}
			}
			if argument.FromInput == nil && argument.FromResult == nil && !validLiteral(argument) &&
				(argument.Kind != ValueNull || !emptyPayload(argument)) {
				return fmt.Errorf("%w: statement %s literal argument", ErrInvalidPlan, statement.ID)
			}
		}
		previous[statement.ID] = statement
	}
	if len(usedInputs) != len(p.Inputs) {
		return fmt.Errorf("%w: unused input", ErrInvalidPlan)
	}
	return nil
}

func emptyPayload(argument Argument) bool {
	return argument.String == "" && argument.Int64 == 0 && argument.Uint64 == 0 && argument.UUID == [16]byte{} && argument.Timestamp.IsZero() && argument.Float64 == 0 && !argument.Bool && argument.Bytes == nil
}

func validLiteral(argument Argument) bool {
	if !validValueKind(argument.Kind) || argument.FromResult != nil || argument.FromInput != nil {
		return false
	}
	switch argument.Kind {
	case ValueString:
		argument.String = ""
	case ValueInt64:
		argument.Int64 = 0
	case ValueUint64:
		argument.Uint64 = 0
	case ValueUUID:
		argument.UUID = [16]byte{}
	case ValueTimestamp:
		argument.Timestamp = time.Time{}
	case ValueFloat64:
		argument.Float64 = 0
	case ValueBool:
		argument.Bool = false
	case ValueBytes:
		argument.Bytes = nil
	}
	return emptyPayload(argument)
}

func validateStatement(index int, statement Statement, seen map[string]struct{}) error {
	if statement.ID == "" || len(statement.ID) > MaximumStatementIDBytes || strings.TrimSpace(statement.ID) != statement.ID {
		return fmt.Errorf("%w: statement %d identity", ErrInvalidPlan, index)
	}
	if _, exists := seen[statement.ID]; exists {
		return fmt.Errorf("%w: duplicate statement identity", ErrInvalidPlan)
	}
	seen[statement.ID] = struct{}{}
	if statement.SQL == "" || len(statement.SQL) > MaximumStatementBytes || strings.IndexByte(statement.SQL, 0) >= 0 {
		return fmt.Errorf("%w: statement %s SQL", ErrInvalidPlan, statement.ID)
	}
	for _, argument := range statement.Args {
		if argument.Kind != ValueNull && !validValueKind(argument.Kind) {
			return fmt.Errorf("%w: statement %s argument kind", ErrInvalidPlan, statement.ID)
		}
	}
	if statement.ReturnsRows {
		switch statement.Cardinality {
		case CardinalityExactlyOne, CardinalityZeroOrOne, CardinalityMany:
		default:
			return fmt.Errorf("%w: statement %s query cardinality", ErrInvalidPlan, statement.ID)
		}
		if statement.Affected != (AffectedRows{}) && !statement.Affected.valid() {
			return fmt.Errorf("%w: statement %s query assertion", ErrInvalidPlan, statement.ID)
		}
		for _, column := range statement.ResultColumns {
			if column.Kind == ValueNull || !validValueKind(column.Kind) {
				return fmt.Errorf("%w: statement %s result column", ErrInvalidPlan, statement.ID)
			}
		}
		return nil
	}
	if !cardinalityNone(statement.Cardinality) || !statement.Affected.valid() || len(statement.ResultColumns) != 0 {
		return fmt.Errorf("%w: statement %s mutation assertion", ErrInvalidPlan, statement.ID)
	}
	return nil
}

func validateResultReference(argument Argument, previous map[string]Statement) error {
	if !validValueKind(argument.Kind) || argument.FromInput != nil || !emptyPayload(argument) {
		return fmt.Errorf("%w: result reference carries a literal or invalid type", ErrInvalidPlan)
	}
	reference := argument.FromResult
	statement, exists := previous[reference.Statement]
	if !exists || !statement.ReturnsRows || statement.Cardinality != CardinalityExactlyOne || uint64(reference.Column) >= uint64(len(statement.ResultColumns)) {
		return fmt.Errorf("%w: result reference requires an earlier exactly-one typed result", ErrInvalidPlan)
	}
	column := statement.ResultColumns[reference.Column]
	if column.Nullable || column.Kind != argument.Kind {
		return fmt.Errorf("%w: result reference type or nullability", ErrInvalidPlan)
	}
	return nil
}

func validValueKind(value ValueKind) bool {
	switch value {
	case ValueString, ValueInt64, ValueUint64, ValueUUID, ValueTimestamp, ValueFloat64, ValueBool, ValueBytes:
		return true
	default:
		return false
	}
}

func cardinalityNone(value Cardinality) bool {
	return value == "" || value == CardinalityNone
}

// Accepts reports whether a row count satisfies this mutation assertion.
func (a AffectedRows) Accepts(count uint64) bool {
	return a.valid() && a.accepts(count)
}
