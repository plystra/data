package declaration_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/plystra/data/declaration"
)

func TestNormalizeValidatesDefaultScalarTypes(t *testing.T) {
	values := []declaration.Value{
		declaration.Bool(false), declaration.Bytes(""), declaration.Float64(0), declaration.Int64(0), declaration.Uint64(0),
		declaration.String(""), declaration.UUID("00000000-0000-0000-0000-000000000000"), declaration.Timestamp("0001-01-01T00:00:00Z"),
	}
	for _, column := range values {
		for _, value := range values {
			t.Run(string(column.Kind)+"/"+string(value.Kind), func(t *testing.T) {
				member := declaration.Member[declaration.NoAccess]{Namespace: "defaults", Tables: []declaration.Table{{ID: "records", Columns: []declaration.Column{{ID: "value", Type: column.Kind, Default: value}}}}}
				model, err := member.Normalize()
				if column.Kind == value.Kind {
					if err != nil || len(model.Tables) != 1 || model.Tables[0].Columns[0].Default != value {
						t.Fatal("matching default rejected or changed", err)
					}
					if digest, err := member.Digest(); err != nil || digest == "" {
						t.Fatal("matching default lost digest", err)
					}
					return
				}
				if !errors.Is(err, declaration.ErrInvalidSchema) || !errors.Is(err, declaration.ErrTypeMismatch) || !reflect.DeepEqual(model, declaration.Model{}) {
					t.Fatalf("mismatched default normalized: %#v, %v", model, err)
				}
				if digest, err := member.Digest(); !errors.Is(err, declaration.ErrInvalidSchema) || !errors.Is(err, declaration.ErrTypeMismatch) || digest != "" {
					t.Fatalf("mismatched default received digest %q, %v", digest, err)
				}
			})
		}
	}
}
