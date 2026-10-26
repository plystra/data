package declaration_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"github.com/plystra/data/declaration"
)

func TestNormalizeCompositeJoinCopiesConditions(t *testing.T) {
	base, target := declaration.Ref{Symbol: "records"}, declaration.Ref{Symbol: "labels"}
	member := declaration.Member[access]{Namespace: "records",
		Tables: []declaration.Table{{ID: "records"}, {ID: "labels"}},
		Queries: []declaration.Query{{ID: "list", Operation: declaration.OperationSelect, Table: base,
			Joins: []declaration.Join{{Kind: declaration.JoinLeft, Table: target,
				On:  declaration.JoinCondition{Left: declaration.ColumnRef{Table: base, Column: "id"}, Right: declaration.ColumnRef{Table: target, Column: "id"}},
				And: []declaration.JoinCondition{{Left: declaration.ColumnRef{Table: base, Column: "tenant"}, Right: declaration.ColumnRef{Table: target, Column: "tenant"}}},
			}},
		}},
	}
	model, err := member.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	digest, err := declaration.DigestModel(model)
	if err != nil {
		t.Fatal(err)
	}
	member.Queries[0].Joins[0].And[0].Left.Column = "other"
	if model.Queries[0].Joins[0].And[0].Left.Column != "tenant" {
		t.Fatal("normalized join retained authored condition storage")
	}
	model.Queries[0].Joins[0].And[0].Right.Column = "changed"
	if member.Queries[0].Joins[0].And[0].Right.Column != "tenant" {
		t.Fatal("authored join retained normalized condition storage")
	}
	changed, err := declaration.DigestModel(model)
	if err != nil || digest == changed {
		t.Fatal("join conjunction was not included in the logical digest", err)
	}
	encoded, err := json.Marshal(model.Queries[0].Joins[0])
	if err != nil || !bytes.Contains(encoded, []byte(`"and"`)) {
		t.Fatal("composite conditions missing from JSON", err)
	}
	var restored declaration.Join
	if err := json.Unmarshal(encoded, &restored); err != nil || restored.And[0].Right.Column != "changed" {
		t.Fatal("join conjunction failed JSON round trip", err)
	}
	model.Queries[0].Joins[0].And = nil
	encoded, err = json.Marshal(model.Queries[0].Joins[0])
	if err != nil || bytes.Contains(encoded, []byte(`"and"`)) {
		t.Fatal("single-key join gained conjunction metadata", err)
	}
}

func TestCompositeJoinConditionsCountTowardNodeLimit(t *testing.T) {
	member := declaration.Member[access]{Namespace: "records", Queries: []declaration.Query{{ID: "list", Operation: declaration.OperationSelect,
		Table: declaration.Ref{Symbol: "records"}, Joins: []declaration.Join{{And: make([]declaration.JoinCondition, declaration.MaximumNodes/3)}},
	}}}
	if _, err := member.Normalize(); !errors.Is(err, declaration.ErrLimit) {
		t.Fatalf("additional join conditions escaped node limit: %v", err)
	}
}
