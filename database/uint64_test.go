package database_test

import (
	"encoding/json"
	"errors"
	"math"
	"testing"

	"github.com/plystra/data/database"
)

func TestPlanUint64InputsAndResultReferences(t *testing.T) {
	for _, value := range []uint64{0, 1 << 63, math.MaxUint64} {
		argument := database.Uint64Argument(value)
		if argument.Kind != database.ValueUint64 || argument.Uint64 != value {
			t.Fatal("unsigned argument lost its value")
		}
		if err := inputPlan(argument).Validate(); err != nil {
			t.Fatalf("unsigned input rejected: %v", err)
		}
	}
	if err := referencePlan(database.ValueUint64).Validate(); err != nil {
		t.Fatalf("unsigned result reference rejected: %v", err)
	}
	for _, edit := range []func(*database.Plan){
		func(p *database.Plan) { p.Statements[0].Args[0].Uint64 = 1 },
		func(p *database.Plan) { p.Inputs["value"] = database.Argument{Kind: database.ValueInt64, Uint64: 1} },
		func(p *database.Plan) { p.Inputs["value"] = database.Argument{Kind: database.ValueUint64, Int64: 1} },
	} {
		plan := inputPlan(database.Uint64Argument(1))
		edit(&plan)
		if err := plan.Validate(); !errors.Is(err, database.ErrInvalidPlan) {
			t.Fatalf("mixed unsigned payload accepted: %v", err)
		}
	}
}

func TestUint64ArgumentPreservesExistingArtifactJSON(t *testing.T) {
	encoded, err := json.Marshal(database.Int64Argument(42))
	const previous = `{"Kind":"int64","String":"","Int64":42,"Float64":0,"Bool":false,"Bytes":null}`
	if err != nil || string(encoded) != previous {
		t.Fatalf("existing argument encoding changed: %s, %v", encoded, err)
	}
	encoded, err = json.Marshal(database.Uint64Argument(math.MaxUint64))
	var restored database.Argument
	if err != nil || json.Unmarshal(encoded, &restored) != nil || restored.Kind != database.ValueUint64 || restored.Uint64 != math.MaxUint64 {
		t.Fatal("unsigned argument JSON did not preserve all 64 bits")
	}
}
