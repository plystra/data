//go:build integration

package protocol_test

import (
	"os"
	"testing"
)

func TestEmitIntegrationMemberProviderPostgres(t *testing.T) {
	if os.Getenv("PLYSTRA_RUN_POSTGRES_INTEGRATION") != "1" {
		t.Skip("requires disposable PostgreSQL")
	}
	directory := writeIntegrationMemberFixture(t)
	for _, race := range []bool{false, true} {
		args := []string{"test", "-mod=mod", "-tags=integration"}
		if race {
			args = append(args, "-race")
		}
		args = append(args, "./checks", "-run", "^TestGeneratedIntegrationProviderPostgres$", "-count=1", "-timeout=60s")
		runIntegrationGo(t, directory, args...)
	}
}
