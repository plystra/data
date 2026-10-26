package compiler_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func compositeJoinMembers(imported bool) []compiler.SchemaMember {
	base := declaration.Ref{Symbol: "records"}
	target := declaration.Ref{Symbol: "labels"}
	if imported {
		target.Member = "labels.member/v1"
	}
	owner := compiler.SchemaMember{MemberID: "records.member/v1", Resource: "database.primary", Model: declaration.Model{
		Namespace: "records", Tables: []declaration.Table{{ID: "records", Columns: []declaration.Column{
			{ID: "id", Type: declaration.TypeInt64}, {ID: "tenant", Type: declaration.TypeString}, {ID: "zone", Type: declaration.TypeInt64, Nullable: true},
		}}}, Queries: []declaration.Query{{ID: "read", Operation: declaration.OperationSelect, Table: base,
			Joins: []declaration.Join{{Kind: declaration.JoinLeft, Table: target,
				On: declaration.JoinCondition{Left: declaration.ColumnRef{Table: base, Column: "id"}, Right: declaration.ColumnRef{Table: target, Column: "id"}},
				And: []declaration.JoinCondition{
					{Left: declaration.ColumnRef{Table: base, Column: "tenant"}, Right: declaration.ColumnRef{Table: target, Column: "tenant"}},
					{Left: declaration.ColumnRef{Table: base, Column: "zone"}, Right: declaration.ColumnRef{Table: target, Column: "zone"}},
				}}},
			Projection: []declaration.Projection{{Column: "id"}, {Table: target, Column: "label"}},
			Results:    []declaration.ResultField{{ID: "id", Source: "id", Type: declaration.TypeInt64}, {ID: "label", Source: "label", Type: declaration.TypeString, Nullable: true}},
		}},
	}}
	labels := declaration.Table{ID: "labels", Columns: []declaration.Column{
		{ID: "id", Type: declaration.TypeInt64}, {ID: "tenant", Type: declaration.TypeString}, {ID: "zone", Type: declaration.TypeInt64, Nullable: true}, {ID: "label", Type: declaration.TypeString},
	}}
	if !imported {
		owner.Model.Tables = append(owner.Model.Tables, labels)
		return []compiler.SchemaMember{owner}
	}
	owner.Model.Imports = []string{target.Member}
	return []compiler.SchemaMember{owner, {MemberID: target.Member, Resource: owner.Resource, Model: declaration.Model{Namespace: "labels", Tables: []declaration.Table{labels}}}}
}

func TestCompileCompositeEqualityJoin(t *testing.T) {
	for _, imported := range []bool{false, true} {
		for _, kind := range []declaration.JoinKind{declaration.JoinInner, declaration.JoinLeft} {
			members := compositeJoinMembers(imported)
			members[0].Model.Queries[0].Joins[0].Kind = kind
			members[0].Model.Queries[0].Results[1].Nullable = kind == declaration.JoinLeft
			first, err := compiler.CompileQueries(members)
			if err != nil || len(first) != 1 {
				t.Fatalf("imported=%t kind=%s: %#v, %v", imported, kind, first, err)
			}
			want := `ON "t0"."id" = "t1"."id" AND "t0"."tenant" = "t1"."tenant" AND "t0"."zone" = "t1"."zone";`
			if !strings.Contains(first[0].SQL, want) {
				t.Fatalf("composite ON lost a condition: %s", first[0].SQL)
			}
			second, err := compiler.CompileQueries(members)
			if err != nil || !reflect.DeepEqual(first, second) {
				t.Fatal("composite join changed on repetition", err)
			}
			members[0].Model.Queries[0].Joins[0].And = nil
			basic, err := compiler.CompileQueries(members)
			if err != nil || basic[0].Digest == first[0].Digest || strings.Contains(basic[0].SQL, " AND ") {
				t.Fatal("composite join conditions were not bound to SQL/digest", err)
			}
		}
	}
}

func TestCompositeEqualityJoinRejectsInvalidConditions(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func([]compiler.SchemaMember)
	}{
		{"missing ON", func(m []compiler.SchemaMember) { m[0].Model.Queries[0].Joins[0].On = declaration.JoinCondition{} }},
		{"empty extra condition", func(m []compiler.SchemaMember) { m[0].Model.Queries[0].Joins[0].And[0] = declaration.JoinCondition{} }},
		{"unintroduced left", func(m []compiler.SchemaMember) { m[0].Model.Queries[0].Joins[0].And[0].Left.Table.Symbol = "future" }},
		{"self left", func(m []compiler.SchemaMember) {
			m[0].Model.Queries[0].Joins[0].And[0].Left.Table = m[0].Model.Queries[0].Joins[0].Table
		}},
		{"wrong right table", func(m []compiler.SchemaMember) {
			m[0].Model.Queries[0].Joins[0].And[0].Right.Table = m[0].Model.Queries[0].Table
		}},
		{"missing left column", func(m []compiler.SchemaMember) { m[0].Model.Queries[0].Joins[0].And[0].Left.Column = "missing" }},
		{"missing right column", func(m []compiler.SchemaMember) { m[0].Model.Queries[0].Joins[0].And[0].Right.Column = "missing" }},
		{"mismatched scalar", func(m []compiler.SchemaMember) { m[1].Model.Tables[0].Columns[1].Type = declaration.TypeInt64 }},
		{"cross Resource", func(m []compiler.SchemaMember) { m[1].Resource = "database.other" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			members := compositeJoinMembers(true)
			test.edit(members)
			artifacts, err := compiler.CompileQueries(members)
			if !errors.Is(err, compiler.ErrQueryCompilation) || len(artifacts) != 0 {
				t.Fatalf("invalid join returned artifacts: %#v, %v", artifacts, err)
			}
		})
	}
}

func TestCompositeEqualityJoinCanUseEarlierJoinKeys(t *testing.T) {
	members := compositeJoinMembers(true)
	query := &members[0].Model.Queries[0]
	prior := query.Joins[0].Table
	next := declaration.Ref{Symbol: "next"}
	members[0].Model.Tables = append(members[0].Model.Tables, declaration.Table{ID: "next", Columns: []declaration.Column{{ID: "id", Type: declaration.TypeInt64}, {ID: "tenant", Type: declaration.TypeString}}})
	query.Joins = append(query.Joins, declaration.Join{Kind: declaration.JoinLeft, Table: next,
		On:  declaration.JoinCondition{Left: declaration.ColumnRef{Table: prior, Column: "id"}, Right: declaration.ColumnRef{Table: next, Column: "id"}},
		And: []declaration.JoinCondition{{Left: declaration.ColumnRef{Table: query.Table, Column: "tenant"}, Right: declaration.ColumnRef{Table: next, Column: "tenant"}}},
	})
	artifacts, err := compiler.CompileQueries(members)
	if err != nil || len(artifacts) != 1 || !strings.Contains(artifacts[0].SQL, `LEFT JOIN "records"."next" AS "t2" ON "t1"."id" = "t2"."id" AND "t0"."tenant" = "t2"."tenant";`) {
		t.Fatalf("earlier joined key rejected: %#v, %v", artifacts, err)
	}
}
