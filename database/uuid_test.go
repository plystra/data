package database_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/plystra/data/database"
)

func TestPlanUUIDInputsAndResultReferences(t *testing.T) {
	for _, value := range [][16]byte{{}, {0: 1, 15: 255}} {
		argument := database.UUIDArgument(value)
		if argument.Kind != database.ValueUUID || argument.UUID != value {
			t.Fatal("UUID argument lost its bytes")
		}
		if err := inputPlan(argument).Validate(); err != nil {
			t.Fatalf("UUID input rejected: %v", err)
		}
		encoded, err := json.Marshal(argument)
		var restored database.Argument
		if err != nil || json.Unmarshal(encoded, &restored) != nil || restored.Kind != argument.Kind || restored.UUID != value {
			t.Fatal("UUID argument JSON did not preserve all bytes")
		}
	}
	if err := referencePlan(database.ValueUUID).Validate(); err != nil {
		t.Fatalf("UUID result reference rejected: %v", err)
	}
	for _, edit := range []func(*database.Plan){
		func(p *database.Plan) { p.Statements[0].Args[0].UUID[0] = 1 },
		func(p *database.Plan) {
			p.Inputs["value"] = database.Argument{Kind: database.ValueInt64, UUID: [16]byte{1}}
		},
		func(p *database.Plan) { p.Inputs["value"] = database.Argument{Kind: database.ValueUUID, Int64: 1} },
	} {
		plan := inputPlan(database.UUIDArgument([16]byte{1}))
		edit(&plan)
		if err := plan.Validate(); !errors.Is(err, database.ErrInvalidPlan) {
			t.Fatalf("mixed UUID payload accepted: %v", err)
		}
	}
}
