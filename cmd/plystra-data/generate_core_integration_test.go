//go:build integration

package main

import (
	"os"
	"testing"
)

func TestPublicGenerateWithCoreCLI(t *testing.T) {
	coreCLI := os.Getenv("PLYSTRA_TEST_CORE_CLI")
	if coreCLI == "" {
		t.Skip("set PLYSTRA_TEST_CORE_CLI to the absolute compatible plystra executable")
	}
	for _, test := range []struct {
		name string
		race bool
	}{{name: "normal"}, {name: "race", race: true}} {
		t.Run(test.name, func(t *testing.T) {
			testPublicGenerate(t, coreCLI, test.race)
		})
	}
}
