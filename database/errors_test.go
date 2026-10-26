package database_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/plystra/data/database"
)

func TestStatementErrorPreservesCategoryWithoutRenderingIdentity(t *testing.T) {
	failure := &database.StatementError{StatementID: "caller-owned-identity", Err: database.ErrNotFound}
	err := fmt.Errorf("domain: %w", failure)
	var found *database.StatementError
	if !errors.Is(err, database.ErrNotFound) || !errors.As(err, &found) || found != failure || found.StatementID != "caller-owned-identity" {
		t.Fatal("statement identity or category lost through wrapping")
	}
	if failure.Error() != database.ErrNotFound.Error() {
		t.Fatal("statement provenance changed normalized error text")
	}
}
