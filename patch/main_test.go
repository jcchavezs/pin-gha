package patch

import (
	"context"
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	// Tests must not clone actions to read their runtime.
	resolveRuntime = func(context.Context, string, string) (string, error) { return "node20", nil }
	os.Exit(m.Run())
}
