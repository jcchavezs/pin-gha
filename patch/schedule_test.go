package patch

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestIsEOLRuntime(t *testing.T) {
	ctx := context.Background()
	require.True(t, IsEOLRuntime(ctx, "node12"))
	require.True(t, IsEOLRuntime(ctx, "node16"))
	require.True(t, IsEOLRuntime(ctx, " Node16 "))
	require.False(t, IsEOLRuntime(ctx, "node20")) // ends 2026-04-30, after the fake now
	require.False(t, IsEOLRuntime(ctx, "node24"))
	require.False(t, IsEOLRuntime(ctx, "node99"))
	require.False(t, IsEOLRuntime(ctx, "composite"))
	require.False(t, IsEOLRuntime(ctx, "docker"))
	require.False(t, IsEOLRuntime(ctx, ""))
}

// setupSchedule points the schedule loading to a temporary cache and a fake server.
func setupSchedule(t *testing.T, status int) (dir string, hits *atomic.Int32) {
	t.Helper()

	hits = &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"v16":{"end":"2023-09-11"}}`))
	}))
	t.Cleanup(srv.Close)

	dir = t.TempDir()
	prevSource, prevDir, prevLoaded := scheduleSource, cacheDir, loadedSchedule
	scheduleSource = srv.URL
	cacheDir = func() (string, error) { return dir, nil }
	loadedSchedule = nil
	t.Cleanup(func() { scheduleSource, cacheDir, loadedSchedule = prevSource, prevDir, prevLoaded })

	return dir, hits
}

func TestLoadScheduleDownloadsWhenMissing(t *testing.T) {
	dir, hits := setupSchedule(t, http.StatusOK)

	require.True(t, IsEOLRuntime(context.Background(), "node16"))
	require.EqualValues(t, 1, hits.Load())
	require.FileExists(t, filepath.Join(dir, scheduleFileName))
}

func TestLoadScheduleUsesFreshCache(t *testing.T) {
	dir, hits := setupSchedule(t, http.StatusOK)
	require.NoError(t, os.WriteFile(filepath.Join(dir, scheduleFileName), []byte(`{"v18":{"end":"2025-04-30"}}`), 0o644))

	require.True(t, IsEOLRuntime(context.Background(), "node18"))
	require.Zero(t, hits.Load())
}

func TestLoadScheduleRefreshesOldCache(t *testing.T) {
	dir, hits := setupSchedule(t, http.StatusOK)
	file := filepath.Join(dir, scheduleFileName)
	require.NoError(t, os.WriteFile(file, []byte(`{"v18":{"end":"2025-04-30"}}`), 0o644))
	old := now().Add(-scheduleMaxAge - time.Hour)
	require.NoError(t, os.Chtimes(file, old, old))

	require.True(t, IsEOLRuntime(context.Background(), "node16"))
	require.EqualValues(t, 1, hits.Load())
}

func TestLoadScheduleUsesStaleCacheWhenDownloadFails(t *testing.T) {
	dir, hits := setupSchedule(t, http.StatusInternalServerError)
	file := filepath.Join(dir, scheduleFileName)
	require.NoError(t, os.WriteFile(file, []byte(`{"v18":{"end":"2025-04-30"}}`), 0o644))
	old := now().Add(-scheduleMaxAge - time.Hour)
	require.NoError(t, os.Chtimes(file, old, old))

	require.True(t, IsEOLRuntime(context.Background(), "node18"))
	require.EqualValues(t, 1, hits.Load())
}

func TestLoadScheduleFailureIsNotFlagged(t *testing.T) {
	setupSchedule(t, http.StatusInternalServerError)

	require.False(t, IsEOLRuntime(context.Background(), "node16"))
}

func TestEOLDate(t *testing.T) {
	ctx := context.Background()

	end, ok := EOLDate(ctx, "node24")
	require.True(t, ok)
	require.Equal(t, "2028-04-30", end.Format(time.DateOnly))

	for _, runtime := range []string{"node99", "composite", "docker", ""} {
		_, ok := EOLDate(ctx, runtime)
		require.False(t, ok, runtime)
	}
}
