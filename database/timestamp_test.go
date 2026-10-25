package database_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/plystra/data/database"
)

func TestPlanTimestampInputsAndResultReferences(t *testing.T) {
	for _, value := range []time.Time{{}, time.Unix(-1, 123456789), time.Date(2026, 10, 25, 23, 0, 0, 123456789, time.FixedZone("UTC+9", 9*60*60))} {
		argument := database.TimestampArgument(value)
		if argument.Kind != database.ValueTimestamp || !argument.Timestamp.Equal(value.Truncate(time.Microsecond)) || argument.Timestamp.Location() != time.UTC {
			t.Fatal("timestamp argument lost its instant or UTC microsecond shape")
		}
		if err := inputPlan(argument).Validate(); err != nil {
			t.Fatalf("timestamp input rejected: %v", err)
		}
		encoded, err := json.Marshal(argument)
		var restored database.Argument
		if err != nil || json.Unmarshal(encoded, &restored) != nil || restored.Kind != argument.Kind || !restored.Timestamp.Equal(argument.Timestamp) {
			t.Fatal("timestamp argument JSON did not preserve its instant")
		}
	}
	if err := referencePlan(database.ValueTimestamp).Validate(); err != nil {
		t.Fatalf("timestamp result reference rejected: %v", err)
	}
	for _, edit := range []func(*database.Plan){
		func(p *database.Plan) { p.Statements[0].Args[0].Timestamp = time.Unix(1, 0) },
		func(p *database.Plan) {
			p.Inputs["value"] = database.Argument{Kind: database.ValueInt64, Timestamp: time.Unix(1, 0)}
		},
		func(p *database.Plan) { p.Inputs["value"] = database.Argument{Kind: database.ValueTimestamp, Int64: 1} },
	} {
		plan := inputPlan(database.TimestampArgument(time.Unix(1, 0)))
		edit(&plan)
		if err := plan.Validate(); !errors.Is(err, database.ErrInvalidPlan) {
			t.Fatalf("mixed timestamp payload accepted: %v", err)
		}
	}
}
