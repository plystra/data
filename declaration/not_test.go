package declaration_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/plystra/data/declaration"
)

func notMember() declaration.Member[declaration.NoAccess] {
	return declaration.Member[declaration.NoAccess]{Namespace: "records",
		Tables: []declaration.Table{{ID: "items", Columns: []declaration.Column{{ID: "id", Type: declaration.TypeInt64}}}},
		Queries: []declaration.Query{{ID: "list", Operation: declaration.OperationSelect, Table: declaration.Ref{Symbol: "items"},
			Predicate: declaration.Predicate{Kind: declaration.PredicateNot, Items: []declaration.Predicate{{Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Int64(1)}}},
		}},
	}
}

func TestNotNormalizationCopiesAndBindsIntent(t *testing.T) {
	member := notMember()
	model, err := member.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	before, err := member.Digest()
	if err != nil {
		t.Fatal(err)
	}
	model.Queries[0].Predicate.Items[0].Value.Int64 = 2
	if member.Queries[0].Predicate.Items[0].Value.Int64 != 1 {
		t.Fatal("normalized NOT aliases authored child")
	}
	changed, err := declaration.DigestModel(model)
	if err != nil || changed == before {
		t.Fatal("negated child did not bind digest", err)
	}
	member.Queries[0].Predicate = member.Queries[0].Predicate.Items[0]
	positive, err := member.Digest()
	if err != nil || positive == before {
		t.Fatal("NOT kind did not bind digest", err)
	}
	encoded, err := json.Marshal(notMember())
	if err != nil {
		t.Fatal(err)
	}
	var decoded declaration.Member[declaration.NoAccess]
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if digest, err := decoded.Digest(); err != nil || digest != before {
		t.Fatal("NOT JSON roundtrip changed intent", err)
	}
}

func TestNotUsesExistingNestingAndNodeBounds(t *testing.T) {
	member := notMember()
	leaf := member.Queries[0].Predicate.Items[0]
	predicate := leaf
	for i := 0; i < declaration.MaximumNesting; i++ {
		predicate = declaration.Predicate{Kind: declaration.PredicateNot, Items: []declaration.Predicate{predicate}}
	}
	member.Queries[0].Predicate = predicate
	if _, err := member.Normalize(); err != nil {
		t.Fatal("inclusive nesting boundary rejected", err)
	}
	member.Queries[0].Predicate = declaration.Predicate{Kind: declaration.PredicateNot, Items: []declaration.Predicate{predicate}}
	if _, err := member.Normalize(); !errors.Is(err, declaration.ErrLimit) {
		t.Fatal("excess NOT depth accepted", err)
	}
	items := make([]declaration.Predicate, declaration.MaximumNodes/4)
	for i := range items {
		items[i] = declaration.Predicate{Kind: declaration.PredicateNot, Items: []declaration.Predicate{leaf}}
	}
	member.Queries[0].Predicate = declaration.Predicate{Kind: declaration.PredicateAnd, Items: items}
	if _, err := member.Normalize(); !errors.Is(err, declaration.ErrLimit) {
		t.Fatal("NOT nodes escaped existing limit", err)
	}
}
