package database_test

import (
	"errors"
	"testing"
	"time"

	"github.com/plystra/data/database"
)

func TestPlanValidateRequiresClosedAssertions(t *testing.T) {
	tests := []struct {
		name string
		plan database.Plan
		want error
	}{
		{name: "empty", plan: database.Plan{}},
		{name: "query without cardinality", plan: database.Plan{Statements: []database.Statement{{ID: "read", SQL: "SELECT 1", ReturnsRows: true}}}},
		{name: "unknown cardinality", plan: database.Plan{Statements: []database.Statement{{ID: "read", SQL: "SELECT 1", ReturnsRows: true, Cardinality: "other"}}}},
		{name: "unknown query argument", plan: database.Plan{Statements: []database.Statement{{ID: "read", SQL: "SELECT $1", ReturnsRows: true, Cardinality: database.CardinalityMany, Args: []database.Argument{{Kind: "other"}}}}}},
		{name: "empty mutation argument", plan: database.Plan{Statements: []database.Statement{{ID: "write", SQL: "INSERT INTO records VALUES ($1)", Affected: database.ExactAffectedRows(1), Args: []database.Argument{{}}}}}},
		{name: "query with null result kind", plan: database.Plan{Statements: []database.Statement{{ID: "read", SQL: "SELECT 1", ReturnsRows: true, Cardinality: database.CardinalityMany, ResultColumns: []database.ResultColumn{{Kind: database.ValueNull}}}}}},
		{name: "mutation without affected rows", plan: database.Plan{Statements: []database.Statement{{ID: "write", SQL: "UPDATE records SET value = $1", Affected: database.AffectedRows{}}}}},
		{name: "mutation with result columns", plan: database.Plan{Statements: []database.Statement{{ID: "write", SQL: "UPDATE records SET value = $1", Affected: database.ExactAffectedRows(1), ResultColumns: []database.ResultColumn{{Kind: database.ValueInt64}}}}}},
		{name: "duplicate ids", plan: database.Plan{Statements: []database.Statement{{ID: "write", SQL: "DELETE FROM records", Affected: database.ExactAffectedRows(1)}, {ID: "write", SQL: "DELETE FROM records", Affected: database.ExactAffectedRows(1)}}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := test.plan.Validate(); !errors.Is(err, database.ErrInvalidPlan) {
				t.Fatalf("Validate() error = %v, want ErrInvalidPlan", err)
			}
		})
	}
}

func TestPlanValidateAcceptsQueryAndMutation(t *testing.T) {
	plan := database.Plan{Statements: []database.Statement{
		{ID: "create", SQL: "INSERT INTO records (value) VALUES ($1)", Affected: database.ExactAffectedRows(1)},
		{ID: "read", SQL: "SELECT id, value FROM records", ReturnsRows: true, Cardinality: database.CardinalityMany},
	}}
	if err := plan.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if !database.ExactAffectedRows(2).Accepts(2) || database.ExactAffectedRows(2).Accepts(1) {
		t.Fatal("exact affected-row assertion is incorrect")
	}
	if !database.AtLeastAffectedRows(2).Accepts(9) || database.AtLeastAffectedRows(2).Accepts(1) {
		t.Fatal("unbounded affected-row assertion is incorrect")
	}
}

func TestPlanValidateAcceptsClosedArgumentKinds(t *testing.T) {
	arguments := []database.Argument{
		database.NullArgument(), database.StringArgument(""), database.StringArgument("text"),
		database.Int64Argument(0), database.Int64Argument(-1), database.Uint64Argument(0), database.Uint64Argument(^uint64(0)),
		database.UUIDArgument([16]byte{}), database.UUIDArgument([16]byte{1}),
		database.TimestampArgument(time.Time{}), database.TimestampArgument(time.Date(-1, 12, 31, 23, 0, 0, 0, time.UTC)),
		database.Float64Argument(0), database.Float64Argument(1.5), database.BoolArgument(false), database.BoolArgument(true),
		database.BytesArgument(nil), database.BytesArgument([]byte{}), database.BytesArgument([]byte{0}), {Kind: database.ValueBytes},
	}
	for _, cardinality := range []database.Cardinality{database.CardinalityExactlyOne, database.CardinalityZeroOrOne, database.CardinalityMany} {
		plan := database.Plan{Statements: []database.Statement{{
			ID: "read", SQL: "SELECT $1", ReturnsRows: true, Cardinality: cardinality,
			Args: arguments,
		}}}
		if err := plan.Validate(); err != nil {
			t.Fatal(err)
		}
	}
	if err := (database.Plan{Statements: []database.Statement{{ID: "write", SQL: "INSERT INTO records VALUES ($1)", Affected: database.ExactAffectedRows(1), Args: arguments}}}).Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestBytesArgumentOwnsNonNullScalar(t *testing.T) {
	for _, value := range [][]byte{nil, {}} {
		argument := database.BytesArgument(value)
		if argument.Kind != database.ValueBytes || argument.Bytes == nil || len(argument.Bytes) != 0 {
			t.Fatal("empty bytes must remain distinct from explicit NULL")
		}
	}
	value := []byte("original")
	argument := database.BytesArgument(value)
	value[0] = 'X'
	if string(argument.Bytes) != "original" {
		t.Fatal("argument aliases caller bytes")
	}
}

func TestPlanValidateRejectsMixedStatementLiteralPayloads(t *testing.T) {
	for _, kind := range []database.ValueKind{
		database.ValueNull, database.ValueString, database.ValueInt64, database.ValueUint64,
		database.ValueUUID, database.ValueTimestamp, database.ValueFloat64, database.ValueBool, database.ValueBytes,
	} {
		for _, payload := range []struct {
			kind database.ValueKind
			set  func(*database.Argument)
		}{
			{database.ValueString, func(a *database.Argument) { a.String = "unconsumed" }},
			{database.ValueInt64, func(a *database.Argument) { a.Int64 = 1 }},
			{database.ValueUint64, func(a *database.Argument) { a.Uint64 = 1 }},
			{database.ValueUUID, func(a *database.Argument) { a.UUID[0] = 1 }},
			{database.ValueTimestamp, func(a *database.Argument) { a.Timestamp = time.Unix(1, 0) }},
			{database.ValueFloat64, func(a *database.Argument) { a.Float64 = 1 }},
			{database.ValueBool, func(a *database.Argument) { a.Bool = true }},
			{database.ValueBytes, func(a *database.Argument) { a.Bytes = []byte{} }},
		} {
			if kind == payload.kind {
				continue
			}
			t.Run(string(kind)+"/"+string(payload.kind), func(t *testing.T) {
				argument := database.Argument{Kind: kind}
				payload.set(&argument)
				for _, returnsRows := range []bool{false, true} {
					statement := database.Statement{ID: "write", SQL: "INSERT INTO records VALUES ($1, $2)", Affected: database.ExactAffectedRows(1)}
					if returnsRows {
						statement = database.Statement{ID: "read", SQL: "SELECT $1, $2", ReturnsRows: true, Cardinality: database.CardinalityMany}
					}
					statement.Args = []database.Argument{database.Int64Argument(0), argument}
					if err := (database.Plan{Statements: []database.Statement{statement}}).Validate(); !errors.Is(err, database.ErrInvalidPlan) {
						t.Fatalf("mixed %s argument accepted (returns rows %t): %v", kind, returnsRows, err)
					}
				}
			})
		}
	}
}
