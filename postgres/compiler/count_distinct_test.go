package compiler_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestCompileQueriesCountDistinct(t *testing.T) {
	member := ungroupedHavingMember()
	member.Model.Queries[0].Projection[0].Column = "id"
	encoded, err := json.Marshal(member.Model)
	if err != nil {
		t.Fatal(err)
	}
	encoded = bytes.ReplaceAll(encoded, []byte(`"aggregate":"count"`), []byte(`"aggregate":"count","distinct":true`))
	if err := json.Unmarshal(encoded, &member.Model); err != nil {
		t.Fatal(err)
	}
	encoded, err = json.Marshal(member.Model)
	if err != nil {
		t.Fatal(err)
	}
	artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member})
	if err != nil || len(artifacts) != 1 {
		t.Fatalf("COUNT DISTINCT rejected: %#v, %v", artifacts, err)
	}
	if !strings.Contains(artifacts[0].SQL, `SELECT COUNT(DISTINCT "id") AS "rows"`) || !strings.Contains(artifacts[0].SQL, `HAVING COUNT(DISTINCT "id") = $1;`) {
		t.Fatalf("aggregate input was not deduplicated: %s", artifacts[0].SQL)
	}
	repeated, err := compiler.CompileQueries([]compiler.SchemaMember{member})
	if err != nil || !reflect.DeepEqual(artifacts, repeated) {
		t.Fatal("COUNT DISTINCT changed on repetition", err)
	}
	after, err := json.Marshal(member.Model)
	if err != nil || !bytes.Equal(encoded, after) {
		t.Fatal("COUNT DISTINCT compilation changed its input", err)
	}
	digest, err := declaration.DigestModel(member.Model)
	if err != nil {
		t.Fatal(err)
	}
	member.Model.Queries[0].Projection[0].Distinct = false
	plainDigest, err := declaration.DigestModel(member.Model)
	plain, compileErr := compiler.CompileQueries([]compiler.SchemaMember{member})
	if err != nil || compileErr != nil || digest == plainDigest || plain[0].Digest == artifacts[0].Digest || strings.Contains(plain[0].SQL, "DISTINCT") {
		t.Fatal("aggregate DISTINCT did not bind logical and SQL identities", err, compileErr)
	}
	plainJSON, err := json.Marshal(member.Model)
	if err != nil || bytes.Contains(plainJSON, []byte(`"distinct"`)) {
		t.Fatal("ordinary count gained a DISTINCT JSON field", err)
	}
}

func TestCompileQueriesCountDistinctScalarsAndImportedTargets(t *testing.T) {
	for _, scalar := range []declaration.ScalarType{declaration.TypeBool, declaration.TypeBytes, declaration.TypeFloat64, declaration.TypeInt64, declaration.TypeUint64, declaration.TypeString, declaration.TypeUUID, declaration.TypeTimestamp} {
		for _, imported := range []bool{false, true} {
			member := ungroupedHavingMember()
			member.Model.Tables[0].Columns[1].Type = scalar
			member.Model.Queries[0].Projection[0].Column = "score"
			member.Model.Queries[0].Projection[0].Distinct = true
			members := []compiler.SchemaMember{member}
			if imported {
				target := compiler.SchemaMember{MemberID: "storage.records/v1", Resource: member.Resource, Model: declaration.Model{Namespace: "storage", Tables: member.Model.Tables}}
				members[0].Model.Tables = nil
				members[0].Model.Imports = []string{target.MemberID}
				members[0].Model.Queries[0].Table.Member = target.MemberID
				members = append(members, target)
			}
			artifacts, err := compiler.CompileQueries(members)
			if err != nil || len(artifacts) != 1 || !strings.Contains(artifacts[0].SQL, `COUNT(DISTINCT "score")`) {
				t.Fatalf("%s imported=%t: %#v, %v", scalar, imported, artifacts, err)
			}
		}
	}
}

func TestCountDistinctRejectsInvalidIntent(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func(*declaration.Query)
	}{
		{"star", func(q *declaration.Query) { q.Projection[0].Column = "" }},
		{"ordinary", func(q *declaration.Query) { q.Projection[0].Aggregate = "" }},
		{"minimum", func(q *declaration.Query) {
			q.Projection[0].Aggregate = declaration.AggregateMin
			q.Results[0].Nullable = true
		}},
		{"maximum", func(q *declaration.Query) {
			q.Projection[0].Aggregate = declaration.AggregateMax
			q.Results[0].Nullable = true
		}},
		{"sum", func(q *declaration.Query) {
			q.Projection[0].Aggregate = declaration.AggregateSum
			q.Results[0].Nullable = true
			q.Results[0].Type = declaration.TypeFloat64
		}},
		{"missing column", func(q *declaration.Query) { q.Projection[0].Column = "missing" }},
		{"missing alias", func(q *declaration.Query) { q.Projection[0].Alias = "" }},
		{"nullable count", func(q *declaration.Query) { q.Results[0].Nullable = true }},
		{"wrong result", func(q *declaration.Query) { q.Results[0].Type = declaration.TypeUint64 }},
		{"unintroduced table", func(q *declaration.Query) { q.Projection[0].Table.Symbol = "other" }},
		{"mutation returning", func(q *declaration.Query) {
			q.Operation = declaration.OperationDelete
			q.Predicate = declaration.Predicate{Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Int64(1)}
			q.Parameters, q.Having = nil, declaration.Predicate{}
			q.Returning, q.Projection = q.Projection, nil
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			member := ungroupedHavingMember()
			query := &member.Model.Queries[0]
			query.Projection[0].Column, query.Projection[0].Distinct = "id", true
			test.edit(query)
			artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member})
			if !errors.Is(err, compiler.ErrQueryCompilation) || len(artifacts) != 0 {
				t.Fatalf("invalid DISTINCT intent returned artifacts: %#v, %v", artifacts, err)
			}
		})
	}
}

func TestCountDistinctRejectsOtherwiseValidNonaggregateOutputs(t *testing.T) {
	for _, operation := range []declaration.OperationKind{declaration.OperationSelect, declaration.OperationInsert, declaration.OperationUpdate, declaration.OperationDelete} {
		t.Run(string(operation), func(t *testing.T) {
			member := ungroupedHavingMember()
			query := &member.Model.Queries[0]
			*query = declaration.Query{ID: "ordinary", Operation: operation, Table: declaration.Ref{Symbol: "items"},
				Results: []declaration.ResultField{{ID: "id", Source: "id", Type: declaration.TypeInt64}},
			}
			projection := declaration.Projection{Column: "id"}
			if operation == declaration.OperationSelect {
				query.Projection = []declaration.Projection{projection}
			} else {
				query.Returning = []declaration.Projection{projection}
			}
			if operation == declaration.OperationInsert || operation == declaration.OperationUpdate {
				query.Assignments = []declaration.Assignment{{Column: "id", Value: declaration.Int64(1)}}
			}
			if operation == declaration.OperationUpdate || operation == declaration.OperationDelete {
				query.Predicate = declaration.Predicate{Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Int64(1)}
			}
			if artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member}); err != nil || len(artifacts) != 1 {
				t.Fatalf("ordinary output control is not valid: %#v, %v", artifacts, err)
			}
			if operation == declaration.OperationSelect {
				query.Projection[0].Distinct = true
			} else {
				query.Returning[0].Distinct = true
			}
			if artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member}); !errors.Is(err, compiler.ErrQueryCompilation) || len(artifacts) != 0 {
				t.Fatalf("nonaggregate DISTINCT returned artifacts: %#v, %v", artifacts, err)
			}
		})
	}
}
