package declaration_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/plystra/data/declaration"
)

func TestNormalizeImportedPlanAndValidateResolvedQueries(t *testing.T) {
	member := boundPlanMember()
	foreign := member.Queries[1]
	member.Queries = append(member.Queries[:1], member.Queries[2:]...)
	member.Imports = []string{"credentials.member/v1"}
	member.Plans[0].Statements[1].Query.Member = member.Imports[0]
	model, err := member.Normalize()
	if err != nil {
		t.Fatal("explicit imported query did not normalize", err)
	}
	queries := map[declaration.Ref]declaration.Query{{Member: member.Imports[0], Symbol: foreign.ID}: foreign}
	for _, query := range model.Queries {
		queries[declaration.Ref{Symbol: query.ID}] = query
	}
	plan := model.Plans[0]
	want, err := member.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.ValidateQueries(queries); err != nil {
		t.Fatal("resolved plan rejected", err)
	}
	before, err := member.Digest()
	if err != nil {
		t.Fatal(err)
	}
	member.Plans[0].Statements[1].Query.Member = "other.member/v1"
	member.Imports = []string{"other.member/v1"}
	if after, err := member.Digest(); err != nil || after == before {
		t.Fatal("query member identity did not bind logical digest", err)
	}
	if !reflect.DeepEqual(plan, want.Plans[0]) {
		t.Fatal("query validation mutated plan")
	}
}

func TestValidateImportedPlanRejectsIncompleteContracts(t *testing.T) {
	foreign := declaration.Ref{Member: "credentials.member/v1", Symbol: "create-credential"}
	for _, test := range []struct {
		name string
		edit func(*declaration.Plan, map[declaration.Ref]declaration.Query)
		want error
	}{
		{"missing descriptor", func(_ *declaration.Plan, queries map[declaration.Ref]declaration.Query) { delete(queries, foreign) }, declaration.ErrReference},
		{"wrong descriptor", func(_ *declaration.Plan, queries map[declaration.Ref]declaration.Query) {
			q := queries[foreign]
			q.ID = "other"
			queries[foreign] = q
		}, declaration.ErrInvalidSchema},
		{"empty descriptor", func(_ *declaration.Plan, queries map[declaration.Ref]declaration.Query) {
			q := queries[foreign]
			q.Operation = ""
			queries[foreign] = q
		}, declaration.ErrInvalidSchema},
		{"missing binding", func(p *declaration.Plan, _ map[declaration.Ref]declaration.Query) {
			p.Statements[1].Bindings = p.Statements[1].Bindings[:2]
		}, declaration.ErrInvalidSchema},
		{"duplicate binding", func(p *declaration.Plan, _ map[declaration.Ref]declaration.Query) {
			p.Statements[1].Bindings = append(p.Statements[1].Bindings, p.Statements[1].Bindings[0])
		}, declaration.ErrDuplicate},
		{"input type", func(p *declaration.Plan, _ map[declaration.Ref]declaration.Query) {
			p.Statements[1].Bindings[1].FromParameter = "name"
		}, declaration.ErrReference},
		{"literal type", func(p *declaration.Plan, _ map[declaration.Ref]declaration.Query) {
			p.Statements[1].Bindings[0] = declaration.PlanBinding{Parameter: "account", Value: declaration.String("wrong")}
		}, declaration.ErrInvalidSchema},
		{"missing assertion", func(p *declaration.Plan, _ map[declaration.Ref]declaration.Query) {
			p.Statements[1].Affected = declaration.AffectedRows{}
		}, declaration.ErrInvalidSchema},
		{"missing output", func(p *declaration.Plan, _ map[declaration.Ref]declaration.Query) { p.Outputs[1].Result = "missing" }, declaration.ErrReference},
		{"nullable result binding", func(p *declaration.Plan, queries map[declaration.Ref]declaration.Query) {
			q := queries[foreign]
			q.Results[0].Nullable = true
			queries[foreign] = q
			p.Statements[2].Bindings[0] = declaration.PlanBinding{Parameter: "id", FromStatement: "credential", FromResult: "id"}
		}, declaration.ErrReference},
		{"wrong result type", func(p *declaration.Plan, queries map[declaration.Ref]declaration.Query) {
			q := queries[foreign]
			q.Results[0].Type = declaration.TypeString
			queries[foreign] = q
			p.Statements[2].Bindings[0] = declaration.PlanBinding{Parameter: "id", FromStatement: "credential", FromResult: "id"}
		}, declaration.ErrReference},
		{"forward reference", func(p *declaration.Plan, _ map[declaration.Ref]declaration.Query) {
			p.Statements[1].Bindings[0].FromStatement = "finish"
		}, declaration.ErrReference},
		{"self reference", func(p *declaration.Plan, _ map[declaration.Ref]declaration.Query) {
			p.Statements[1].Bindings[0].FromStatement = "credential"
		}, declaration.ErrReference},
	} {
		t.Run(test.name, func(t *testing.T) {
			member := boundPlanMember()
			plan := member.Plans[0]
			plan.Statements[1].Query = foreign
			queries := make(map[declaration.Ref]declaration.Query)
			for _, query := range member.Queries {
				ref := declaration.Ref{Symbol: query.ID}
				if query.ID == foreign.Symbol {
					ref = foreign
				}
				queries[ref] = query
			}
			test.edit(&plan, queries)
			if err := plan.ValidateQueries(queries); !errors.Is(err, test.want) {
				t.Fatalf("resolved validation = %v, want %v", err, test.want)
			}
		})
	}
}
