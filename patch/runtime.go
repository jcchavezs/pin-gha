package patch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"strings"
	"sync"

	iteratorexec "github.com/jcchavezs/gh-iterator/exec"
	"github.com/jcchavezs/gh-iterator/github"
	"gopkg.in/yaml.v3"
)

// eolRuntimes are the action runtimes that reached end of life. GitHub keeps running them
// for a while, but they no longer get security fixes.
var eolRuntimes = map[string]struct{}{
	"node12": {},
	"node16": {},
}

// IsEOLRuntime reports whether the runtime (the `runs.using` of an action definition, e.g.
// "node16") reached end of life. Composite and docker actions never do.
func IsEOLRuntime(runtime string) bool {
	_, ok := eolRuntimes[strings.ToLower(strings.TrimSpace(runtime))]
	return ok
}

// EOLRuntimeError reports a pinned action declaring an end of life runtime.
type EOLRuntimeError struct {
	Action  string
	Version string
	Runtime string
}

func (e *EOLRuntimeError) Error() string {
	return fmt.Sprintf("action %s@%s uses the end of life runtime %s", e.Action, e.Version, e.Runtime)
}

// parseRuntime returns the `runs.using` of an action definition.
func parseRuntime(definition []byte) (string, error) {
	var d struct {
		Runs struct {
			Using string `yaml:"using"`
		} `yaml:"runs"`
	}
	if err := yaml.Unmarshal(definition, &d); err != nil {
		return "", fmt.Errorf("parsing action definition: %w", err)
	}

	return strings.TrimSpace(d.Runs.Using), nil
}

// actionDefinitionDir returns the directory of the action definition within its
// repository, which is not the root when the action is referenced as owner/repo/path.
func actionDefinitionDir(action string) string {
	if strings.Count(action, "/") > 1 {
		return strings.SplitN(action, "/", 3)[2]
	}

	return ""
}

// readRuntime reads the runtime declared by the action definition at the given commit through
// the GitHub API. It returns an empty string when the action has no definition.
func readRuntime(ctx context.Context, xr iteratorexec.Execer, action, hash string) (string, error) {
	dir := actionDefinitionDir(action)
	for _, name := range []string{"action.yml", "action.yaml"} {
		definition, err := github.ReadFileForRef(ctx, xr, actionRepository(action), path.Join(dir, name), hash)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}

		return parseRuntime(definition)
	}

	return "", nil
}

// runtimes caches the runtime of an action at a commit ("owner/repo/path@hash").
var runtimes sync.Map

func runtimeKey(action, hash string) string { return action + "@" + hash }

// ResolveRuntimeForAction returns the runtime (e.g. "node20", "composite") declared by an
// action at the given commit, or an empty string if it could not be determined.
func ResolveRuntimeForAction(ctx context.Context, action, hash string) (string, error) {
	key := runtimeKey(action, hash)
	if v, ok := runtimes.Load(key); ok {
		return v.(string), nil
	}

	var runtime string
	err := retryOnRateLimit(ctx, func() error {
		var err error
		runtime, err = readRuntime(ctx, iteratorexec.NewExecerWithLogger("", slog.Default()), action, hash)
		return err
	})
	if err != nil {
		return "", err
	}

	runtimes.Store(key, runtime)
	return runtime, nil
}

// resolveRuntime is a package-level variable so tests can inject a mock without cloning.
var resolveRuntime = ResolveRuntimeForAction

// eolRuntimeOf returns the runtime of the action at the commit if it is end of life. Not being
// able to read the runtime is not an error, it only means it is not flagged.
func eolRuntimeOf(ctx context.Context, logger *slog.Logger, action, hash string) string {
	runtime, err := resolveRuntime(ctx, action, hash)
	if err != nil {
		logger.Warn("Could not determine the runtime of the action", "action", action, "error", err)
		return ""
	}

	if IsEOLRuntime(runtime) {
		return runtime
	}

	return ""
}
