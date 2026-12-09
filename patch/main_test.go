package patch

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	// Tests must not clone actions to read their runtime.
	resolveRuntime = func(context.Context, string, string) (string, error) { return "node20", nil }
	// Tests must not download the node.js release schedule.
	loadedSchedule = testSchedule
	now = func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) }
	os.Exit(m.Run())
}

var testSchedule = schedule{
	"v12": {End: "2022-04-30"},
	"v16": {End: "2023-09-11"},
	"v20": {End: "2026-04-30"},
	"v24": {End: "2028-04-30"},
}
