package patch

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	// scheduleURL is the Node.js release schedule, the source of truth for when a Node.js
	// major version reaches end of life.
	scheduleURL = "https://raw.githubusercontent.com/nodejs/Release/main/schedule.json"

	scheduleFileName = "schedule.json"

	// scheduleMaxAge is how old the cached schedule can get before it is downloaded again.
	scheduleMaxAge = 15 * 24 * time.Hour
)

// schedule maps a Node.js version ("v16") to its release dates.
type schedule map[string]struct {
	End string `json:"end"`
}

var (
	scheduleMu     sync.Mutex
	loadedSchedule schedule

	// Variables so tests can replace them.
	scheduleSource = scheduleURL
	cacheDir       = defaultCacheDir
	now            = time.Now
	httpClient     = &http.Client{Timeout: 15 * time.Second}
)

// defaultCacheDir returns the directory where pin-gha keeps its cache, e.g.
// ~/Library/Caches/com.github.jcchavezs.pingha on macOS and ~/.cache/pin-gha on Linux
// (or $XDG_CACHE_HOME/pin-gha).
func defaultCacheDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}

	if runtime.GOOS == "darwin" {
		return filepath.Join(base, "com.github.jcchavezs.pingha"), nil
	}

	return filepath.Join(base, "pin-gha"), nil
}

func parseSchedule(data []byte) (schedule, error) {
	var s schedule
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("parsing node.js release schedule: %w", err)
	}

	return s, nil
}

func downloadSchedule(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, scheduleSource, nil)
	if err != nil {
		return nil, err
	}

	res, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()

	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("downloading node.js release schedule: unexpected status %s", res.Status)
	}

	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, err
	}

	// Do not cache something that is not a schedule.
	if _, err := parseSchedule(data); err != nil {
		return nil, err
	}

	return data, nil
}

// writeFileAtomic avoids leaving a partial file behind if the process dies mid-write.
func writeFileAtomic(file string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(file), scheduleFileName+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	return os.Rename(tmp.Name(), file)
}

// loadSchedule returns the Node.js release schedule from the cache directory, downloading it
// when it is missing or older than scheduleMaxAge. If the download fails, a stale cached
// file is still used.
func loadSchedule(ctx context.Context) (schedule, error) {
	scheduleMu.Lock()
	defer scheduleMu.Unlock()

	if loadedSchedule != nil {
		return loadedSchedule, nil
	}

	dir, err := cacheDir()
	if err != nil {
		return nil, fmt.Errorf("finding the cache directory: %w", err)
	}
	file := filepath.Join(dir, scheduleFileName)

	var cached []byte
	fresh := false
	if info, err := os.Stat(file); err == nil {
		if cached, err = os.ReadFile(file); err == nil {
			fresh = now().Sub(info.ModTime()) <= scheduleMaxAge
		}
	}

	if cached != nil && fresh {
		if s, err := parseSchedule(cached); err == nil {
			loadedSchedule = s
			return s, nil
		}
		// A corrupt cache is downloaded again.
		cached = nil
	}

	data, err := downloadSchedule(ctx)
	if err != nil {
		if cached != nil {
			if s, perr := parseSchedule(cached); perr == nil {
				slog.Warn("Could not refresh the node.js release schedule, using the stale one", "error", err)
				loadedSchedule = s
				return s, nil
			}
		}
		return nil, err
	}

	if err := writeFileAtomic(file, data); err != nil {
		slog.Warn("Could not cache the node.js release schedule", "error", err)
	}

	s, err := parseSchedule(data)
	if err != nil {
		return nil, err
	}
	loadedSchedule = s
	return s, nil
}

var nodeRuntimeRe = regexp.MustCompile(`^node(\d+)$`)

// EOLDate returns the date a runtime (e.g. "node24") reaches end of life according to the
// Node.js release schedule. It returns false for runtimes that are not Node.js (composite,
// docker), that are not in the schedule, or if the schedule is not available.
func EOLDate(ctx context.Context, runtime string) (time.Time, bool) {
	m := nodeRuntimeRe.FindStringSubmatch(strings.ToLower(strings.TrimSpace(runtime)))
	if m == nil {
		return time.Time{}, false
	}

	s, err := loadSchedule(ctx)
	if err != nil {
		slog.Warn("Could not load the node.js release schedule", "error", err)
		return time.Time{}, false
	}

	entry, ok := s["v"+m[1]]
	if !ok {
		return time.Time{}, false
	}

	end, err := time.Parse(time.DateOnly, entry.End)
	if err != nil {
		return time.Time{}, false
	}

	return end, true
}

// IsEOLRuntime reports whether the runtime (the `runs.using` of an action definition, e.g.
// "node16") reached end of life according to the Node.js release schedule. Composite and
// docker actions never do. If the schedule is not available the runtime is not flagged.
func IsEOLRuntime(ctx context.Context, runtime string) bool {
	end, ok := EOLDate(ctx, runtime)
	return ok && !now().Before(end)
}
