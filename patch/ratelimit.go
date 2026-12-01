package patch

import (
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxRateLimitAttempts = 4
	// maxRateLimitWait is the longest we wait for a rate limit to lift. A primary limit that
	// resets later than that is returned as an error instead.
	maxRateLimitWait = 15 * time.Minute
	minRateLimitWait = 5 * time.Second
	// unknownRateLimitWait is used when the reset time of the limit can't be retrieved, e.g. a
	// secondary rate limit.
	unknownRateLimitWait = 30 * time.Second
)

// isRateLimitError reports whether err comes from hitting the GitHub API rate limits.
func isRateLimitError(err error) bool {
	if err == nil {
		return false
	}

	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "rate limit") || strings.Contains(msg, "abuse detection") || strings.Contains(msg, "http 429")
}

// rateLimitWait is a package-level variable so tests can inject a mock without calling GitHub.
// It returns how long to wait before retrying and whether it is worth waiting at all.
var rateLimitWait = githubRateLimitWait

// githubRateLimitWait asks GitHub when the core rate limit resets, which does not count against it.
func githubRateLimitWait(ctx context.Context) (time.Duration, bool) {
	out, err := exec.CommandContext(ctx, "gh", "api", "rate_limit", "--jq", ".resources.core | select(.remaining == 0) | .reset").Output()
	if err != nil {
		return unknownRateLimitWait, true
	}

	reset, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		// the primary limit is not exhausted so it is a secondary one.
		return unknownRateLimitWait, true
	}

	wait := time.Until(time.Unix(reset, 0)) + time.Second
	if wait > maxRateLimitWait {
		return wait, false
	}

	return max(wait, minRateLimitWait), true
}

var sleep = func(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// rateLimitMu makes the concurrent workers wait for the limit together instead of each one
// polling the rate limit endpoint and retrying on its own.
var rateLimitMu sync.Mutex

// retryOnRateLimit calls fn again, after waiting for the limit to lift, while it fails with a
// GitHub API rate limit error.
func retryOnRateLimit(ctx context.Context, fn func() error) error {
	var err error
	for attempt := 1; ; attempt++ {
		if err = fn(); !isRateLimitError(err) || attempt >= maxRateLimitAttempts {
			return err
		}

		rateLimitMu.Lock()
		wait, ok := rateLimitWait(ctx)
		if !ok {
			rateLimitMu.Unlock()
			return fmt.Errorf("rate limit resets in %s, not waiting: %w", wait.Round(time.Second), err)
		}

		slog.Default().Warn("GitHub API rate limit hit, waiting", "wait", wait.String(), "attempt", attempt)
		sleepErr := sleep(ctx, wait)
		rateLimitMu.Unlock()
		if sleepErr != nil {
			return err
		}
	}
}
