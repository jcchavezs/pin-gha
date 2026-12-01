package patch

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRetryOnRateLimit(t *testing.T) {
	errLimit := errors.New("gh: API rate limit exceeded for user ID 1 (HTTP 403)")

	mockWait := func(t *testing.T, wait time.Duration, ok bool) *atomic.Int32 {
		var slept atomic.Int32
		origWait, origSleep := rateLimitWait, sleep
		t.Cleanup(func() { rateLimitWait, sleep = origWait, origSleep })
		rateLimitWait = func(context.Context) (time.Duration, bool) { return wait, ok }
		sleep = func(context.Context, time.Duration) error { slept.Add(1); return nil }
		return &slept
	}

	t.Run("waits and retries until it succeeds", func(t *testing.T) {
		slept := mockWait(t, time.Second, true)
		calls := 0
		err := retryOnRateLimit(context.Background(), func() error {
			calls++
			if calls < 3 {
				return errLimit
			}
			return nil
		})
		require.NoError(t, err)
		require.Equal(t, 3, calls)
		require.EqualValues(t, 2, slept.Load())
	})

	t.Run("gives up after the attempts", func(t *testing.T) {
		mockWait(t, time.Second, true)
		calls := 0
		err := retryOnRateLimit(context.Background(), func() error { calls++; return errLimit })
		require.ErrorIs(t, err, errLimit)
		require.Equal(t, maxRateLimitAttempts, calls)
	})

	t.Run("does not wait for a limit that resets too late", func(t *testing.T) {
		slept := mockWait(t, 40*time.Minute, false)
		calls := 0
		err := retryOnRateLimit(context.Background(), func() error { calls++; return errLimit })
		require.ErrorIs(t, err, errLimit)
		require.ErrorContains(t, err, "not waiting")
		require.Equal(t, 1, calls)
		require.Zero(t, slept.Load())
	})

	t.Run("ignores other errors", func(t *testing.T) {
		slept := mockWait(t, time.Second, true)
		calls := 0
		other := errors.New("not found (HTTP 404)")
		err := retryOnRateLimit(context.Background(), func() error { calls++; return other })
		require.ErrorIs(t, err, other)
		require.Equal(t, 1, calls)
		require.Zero(t, slept.Load())
	})
}

func TestCachedResolveCommitHash(t *testing.T) {
	// the default resolver clones, so we only check the cache with a pre-filled entry.
	c := &resolvedCommit{hash: "abc", version: "v4.1.0"}
	c.once.Do(func() {})
	resolvedCommits.Store("actions/checkout@v4", c)
	t.Cleanup(func() { resolvedCommits.Delete("actions/checkout@v4") })

	hash, version, err := cachedResolveCommitHash(context.Background(), "actions/checkout/sub", "v4")
	require.NoError(t, err)
	require.Equal(t, "abc", hash)
	require.Equal(t, "v4.1.0", version)
}
