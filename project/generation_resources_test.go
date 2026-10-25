package project_test

import (
	"reflect"
	"testing"

	"github.com/plystra/data/project"
)

func TestGenerationResourceInputsKeepSelectionAndDatabaseAuthority(t *testing.T) {
	_, _, _, configured := emitInputs(t)
	configured.Instances[0].Provider = "example.com/app/dataaccess/database.primary/providers/accounts.user/v1.New"
	before, err := project.GenerationResourceInputs(configured)
	if err != nil {
		t.Fatal(err)
	}
	configured.Instances[0].ProviderVisible = true
	configured.Instances[0].ResourceID = "accounts.access/v1"
	after, err := project.GenerationResourceInputs(configured)
	if err != nil || !reflect.DeepEqual(before, after) || !configured.Instances[0].ProviderVisible {
		t.Fatalf("generated visibility changed generation inputs or mutated Core facts: %v", err)
	}
	if after.Instances[1] != configured.Instances[1] {
		t.Fatal("database authority was projected away")
	}
	configured.Instances[0].SourceLine++
	changed, _ := project.GenerationResourceInputs(configured)
	if reflect.DeepEqual(changed, after) {
		t.Fatal("selection provenance was omitted")
	}
	configured.Instances[1].ResourceID = ""
	if _, err := project.GenerationResourceInputs(configured); err == nil {
		t.Fatal("malformed database authority was normalized into valid input")
	}
}
