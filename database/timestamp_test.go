package database_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/plystra/data/database"
)

func TestPlanTimestampInputsAndResultReferences(t *testing.T) {
	for _, value := range []time.Time{
		{}, time.Unix(-1, 123456789),
		time.Date(2026, 10, 25, 23, 0, 0, 123456789, time.FixedZone("UTC+9", 9*60*60)),
		time.Date(0, 1, 1, 0, 0, 0, 123456789, time.FixedZone("", 3600)),
		time.Date(9999, 12, 31, 23, 59, 59, 123456789, time.FixedZone("", -3600)),
	} {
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

func TestArgumentTimestampJSONWire(t *testing.T) {
	for _, test := range []struct {
		value time.Time
		wire  string
	}{
		{time.Unix(-1, 123456789), `"Timestamp":{"seconds":-1,"nanoseconds":123456000}`},
		{time.Date(-1, 12, 31, 23, 0, 0, 0, time.UTC), `"Timestamp":{"seconds":-62167222800,"nanoseconds":0}`},
		{time.Date(10000, 1, 1, 0, 59, 59, 0, time.UTC), `"Timestamp":{"seconds":253402304399,"nanoseconds":0}`},
	} {
		value := database.TimestampArgument(test.value)
		encoded, err := json.Marshal(value)
		if err != nil || !strings.Contains(string(encoded), test.wire) {
			t.Fatalf("timestamp wire = %s, %v; want %s", encoded, err, test.wire)
		}
		var restored database.Value
		if err := json.Unmarshal(encoded, &restored); err != nil || restored.Kind != database.ValueTimestamp || !restored.Timestamp.Equal(value.Timestamp) || restored.Timestamp.Location() != time.UTC {
			t.Fatalf("timestamp wire roundtrip = %#v, %v", restored, err)
		}
	}
	for _, value := range []database.Argument{database.TimestampArgument(time.Time{}), database.NullArgument(), database.Int64Argument(1), database.InputArgument(database.ValueTimestamp, "input"), database.ResultArgument(database.ValueTimestamp, "previous", 0)} {
		encoded, err := json.Marshal(value)
		if err != nil || strings.Contains(string(encoded), "Timestamp") {
			t.Fatalf("absent timestamp payload was serialized: %s, %v", encoded, err)
		}
		var restored database.Argument
		if err := json.Unmarshal(encoded, &restored); err != nil || !reflect.DeepEqual(value, restored) {
			t.Fatalf("zero, NULL or reference argument changed: %#v, %v", restored, err)
		}
	}
}

func TestArgumentTimestampJSONRejectsMalformedWire(t *testing.T) {
	for _, payload := range []string{
		`{}`, `{"seconds":1}`, `{"nanoseconds":0}`,
		`{"seconds":null,"nanoseconds":0}`, `{"seconds":1,"nanoseconds":null}`,
		`{"seconds":1.5,"nanoseconds":0}`, `{"seconds":9223372036854775808,"nanoseconds":0}`,
		`{"seconds":"1","nanoseconds":0}`, `{"seconds":1,"nanoseconds":-1}`,
		`{"seconds":1,"nanoseconds":1000000000}`, `{"seconds":1,"nanoseconds":0.5}`,
		`{"seconds":1,"nanoseconds":0,"extra":true}`, `"2026-10-26T00:00:00Z"`, `[]`,
	} {
		t.Run(payload, func(t *testing.T) {
			value := database.TimestampArgument(time.Unix(123, 456000))
			before := value
			if err := json.Unmarshal([]byte(`{"Kind":"timestamp","Timestamp":`+payload+`}`), &value); err == nil || !reflect.DeepEqual(value, before) {
				t.Fatalf("malformed timestamp accepted or changed receiver: %#v, %v", value, err)
			}
		})
	}
	for _, wire := range []string{
		`{"Kind":"int64","extra":1}`,
		`{"Kind":"timestamp","from_input":{"ID":"input","extra":1}}`,
		`{"Kind":"timestamp","from_result":{"Statement":"previous","Column":0,"extra":1}}`,
	} {
		var value database.Argument
		if err := json.Unmarshal([]byte(wire), &value); err == nil {
			t.Fatalf("unknown argument field accepted: %s", wire)
		}
	}
}

func TestArgumentJSONPreservesOtherScalars(t *testing.T) {
	type plainArgument database.Argument
	for _, value := range []database.Argument{
		database.NullArgument(), database.BoolArgument(false), database.BoolArgument(true),
		database.BytesArgument(nil), database.BytesArgument([]byte{0, 255}),
		database.Float64Argument(-1.25), database.Int64Argument(-17), database.Uint64Argument(^uint64(0)),
		database.StringArgument("' OR true; --"), database.UUIDArgument([16]byte{0: 1, 15: 255}),
		database.InputArgument(database.ValueTimestamp, "input"), database.ResultArgument(database.ValueTimestamp, "previous", 0),
	} {
		encoded, err := json.Marshal(value)
		plain, plainErr := json.Marshal(plainArgument(value))
		if err != nil || plainErr != nil || string(encoded) != string(plain) {
			t.Fatalf("non-timestamp argument JSON changed: %s, want %s; %v, %v", encoded, plain, err, plainErr)
		}
		var restored database.Argument
		if err := json.Unmarshal(encoded, &restored); err != nil || !reflect.DeepEqual(value, restored) {
			t.Fatalf("non-timestamp argument roundtrip: %#v, %v", restored, err)
		}
	}
}

func TestArgumentJSONFailurePreservesReferencedState(t *testing.T) {
	for _, test := range []struct {
		makeArgument func() database.Argument
		wire         string
	}{
		{func() database.Argument { return database.InputArgument(database.ValueTimestamp, "original") }, `{"from_input":{"ID":"changed"},"Timestamp":{"seconds":1}}`},
		{func() database.Argument { return database.ResultArgument(database.ValueTimestamp, "original", 0) }, `{"from_result":{"Statement":"changed","Column":1},"Timestamp":{"seconds":1}}`},
		{func() database.Argument { return database.BytesArgument([]byte{1, 2}) }, `{"Bytes":[7],"Timestamp":{"seconds":1}}`},
	} {
		value, want := test.makeArgument(), test.makeArgument()
		if err := json.Unmarshal([]byte(test.wire), &value); err == nil || !reflect.DeepEqual(value, want) {
			t.Fatalf("failed decode changed referenced state: %#v, %v", value, err)
		}
	}
}
