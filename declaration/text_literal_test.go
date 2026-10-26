package declaration_test

import (
	"errors"
	"testing"

	"github.com/plystra/data/declaration"
)

func TestNormalizeStaticTextLiterals(t *testing.T) {
	for _, text := range []string{"", "O'Reilly\\path\n\t", "\u4f60\u597d", "\x00", "prefix\x00suffix", "\xff"} {
		valid := text != "\x00" && text != "prefix\x00suffix" && text != "\xff"
		for _, location := range []string{"default", "assignment", "predicate", "check", "plan", "local snapshot", "imported snapshot", "add column"} {
			t.Run(location+"/"+text, func(t *testing.T) {
				member := staticTextMember(text, location)
				_, err := member.Normalize()
				if valid {
					if err != nil {
						t.Fatal(err)
					}
					return
				}
				if !errors.Is(err, declaration.ErrInvalidSchema) {
					t.Fatalf("invalid static text accepted: %v", err)
				}
				if _, err := member.Digest(); !errors.Is(err, declaration.ErrInvalidSchema) {
					t.Fatalf("invalid static text received a digest: %v", err)
				}
			})
		}
	}
}

func staticTextMember(text, location string) declaration.Member[declaration.NoAccess] {
	value := declaration.String(text)
	member := uuidLiteralMember(declaration.String("valid"))
	member.Tables[0].Columns[0].Type = declaration.TypeString
	switch location {
	case "default":
		member.Tables[0].Columns[0].Default = value
	case "assignment":
		member.Queries[0].Assignments[0].Value = value
	case "predicate":
		member.Queries[1].Predicate.Value = value
	case "check":
		member.Tables[0].Constraints[0].Check.Value = value
	case "plan":
		return literalPlanMember(value)
	default:
		schema := declaration.MigrationSchema{Namespace: "texts", Tables: []declaration.Table{{ID: "records", Columns: []declaration.Column{{ID: "value", Type: declaration.TypeString, Default: value}}}}}
		operation := declaration.MigrationOperation{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: "records"}}
		member = declaration.Member[declaration.NoAccess]{Namespace: "texts"}
		if location == "imported snapshot" {
			member.Imports = []string{"other.records/v1"}
			schema.Member, operation.Table.Member = member.Imports[0], member.Imports[0]
		}
		if location == "add column" {
			schema.Tables[0].Columns[0].Default = declaration.Value{}
			operation.Kind = declaration.MigrationAddColumn
			operation.Column = declaration.Column{ID: "extra", Type: declaration.TypeString, Default: value}
		}
		member.Migrations = []declaration.Migration{{ID: "initial", Version: 1, Snapshot: []declaration.MigrationSchema{schema}, Operations: []declaration.MigrationOperation{operation}}}
	}
	return member
}
