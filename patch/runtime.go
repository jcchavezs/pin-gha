package patch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"slices"
	"strings"
	"sync"

	iteratorexec "github.com/jcchavezs/gh-iterator/exec"
	"github.com/jcchavezs/gh-iterator/github"
	"gopkg.in/yaml.v3"
)

// EOLRuntimeError reports a pinned action declaring an end of life runtime.
type EOLRuntimeError struct {
	Action  string
	Version string
	Runtime string
	// Via is the chain of composite actions ("owner/repo@ref") between the action and the one
	// declaring the runtime. It is empty when the action declares the runtime itself.
	Via []string
}

func (e *EOLRuntimeError) Error() string {
	if len(e.Via) > 0 {
		return fmt.Sprintf("action %s@%s uses the end of life runtime %s via composite action %s", e.Action, e.Version, e.Runtime, strings.Join(e.Via, " -> "))
	}

	return fmt.Sprintf("action %s@%s uses the end of life runtime %s", e.Action, e.Version, e.Runtime)
}

// actionDefinition is the part of an action definition (action.yml) needed to check runtimes.
type actionDefinition struct {
	// Runtime is the `runs.using`.
	Runtime string
	// Uses are the `runs.steps[].uses`, only present in composite actions.
	Uses []string
}

// parseDefinition returns the runtime and the actions used by the steps of an action definition.
func parseDefinition(definition []byte) (actionDefinition, error) {
	var d struct {
		Runs struct {
			Using string `yaml:"using"`
			Steps []struct {
				Uses string `yaml:"uses"`
			} `yaml:"steps"`
		} `yaml:"runs"`
	}
	if err := yaml.Unmarshal(definition, &d); err != nil {
		return actionDefinition{}, fmt.Errorf("parsing action definition: %w", err)
	}

	ad := actionDefinition{Runtime: strings.TrimSpace(d.Runs.Using)}
	for _, step := range d.Runs.Steps {
		if uses := strings.TrimSpace(step.Uses); uses != "" {
			ad.Uses = append(ad.Uses, uses)
		}
	}

	return ad, nil
}

// parseRuntime returns the `runs.using` of an action definition.
func parseRuntime(definition []byte) (string, error) {
	ad, err := parseDefinition(definition)
	return ad.Runtime, err
}

// actionDefinitionDir returns the directory of the action definition within its
// repository, which is not the root when the action is referenced as owner/repo/path.
func actionDefinitionDir(action string) string {
	if strings.Count(action, "/") > 1 {
		return strings.SplitN(action, "/", 3)[2]
	}

	return ""
}

// readDefinition reads the action definition at the given commit through the GitHub API.
// It returns an empty definition when the action has none.
func readDefinition(ctx context.Context, xr iteratorexec.Execer, action, hash string) (actionDefinition, error) {
	dir := actionDefinitionDir(action)
	for _, name := range []string{"action.yml", "action.yaml"} {
		definition, err := github.ReadFileForRef(ctx, xr, actionRepository(action), path.Join(dir, name), hash)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return actionDefinition{}, err
		}

		return parseDefinition(definition)
	}

	return actionDefinition{}, nil
}

// definitions caches the definition of an action at a commit ("owner/repo/path@hash").
var definitions sync.Map

func runtimeKey(action, hash string) string { return action + "@" + hash }

func cachedDefinition(ctx context.Context, action, hash string) (actionDefinition, error) {
	key := runtimeKey(action, hash)
	if v, ok := definitions.Load(key); ok {
		return v.(actionDefinition), nil
	}

	var definition actionDefinition
	err := retryOnRateLimit(ctx, func() error {
		var err error
		definition, err = readDefinition(ctx, iteratorexec.NewExecerWithLogger("", slog.Default()), action, hash)
		return err
	})
	if err != nil {
		return actionDefinition{}, err
	}

	definitions.Store(key, definition)
	return definition, nil
}

// ResolveRuntimeForAction returns the runtime (e.g. "node20", "composite") declared by an
// action at the given commit, or an empty string if it could not be determined.
func ResolveRuntimeForAction(ctx context.Context, action, hash string) (string, error) {
	d, err := cachedDefinition(ctx, action, hash)
	return d.Runtime, err
}

// resolveRuntime is a package-level variable so tests can inject a mock without cloning.
var resolveRuntime = ResolveRuntimeForAction

// resolveStepsUses returns the `uses` of the steps of a composite action at the given commit.
// It is a package-level variable so tests can inject a mock without cloning.
var resolveStepsUses = func(ctx context.Context, action, hash string) ([]string, error) {
	d, err := cachedDefinition(ctx, action, hash)
	return d.Uses, err
}

// maxCompositeDepth is how deep composite actions are followed, it also protects
// from the API cost of very nested actions.
const maxCompositeDepth = 5

// eolRuntimeOf returns the runtime of the action at the commit if it is end of life. Not being
// able to read the runtime is not an error, it only means it is not flagged. If includeComposite
// is set and the action is composite, the actions it uses are checked too and the chain of
// composite actions leading to the end of life runtime is returned as the second value.
func eolRuntimeOf(ctx context.Context, logger *slog.Logger, action, hash string, includeComposite bool) (string, []string) {
	runtime, err := resolveRuntime(ctx, action, hash)
	if err != nil {
		logger.Warn("Could not determine the runtime of the action", "action", action, "error", err)
		return "", nil
	}

	if IsEOLRuntime(ctx, runtime) {
		return runtime, nil
	}

	if includeComposite && runtime == "composite" {
		return eolRuntimeInComposite(ctx, logger, action, hash, 0, map[string]bool{runtimeKey(action, hash): true})
	}

	return "", nil
}

// skippedInnerUses are the steps' `uses` that are not remote actions.
var skippedInnerUses = []string{"./", "$/", "docker://"}

// eolRuntimeInComposite looks for an end of life runtime in the actions used by a composite
// action. Inner actions that cannot be resolved or read are ignored.
func eolRuntimeInComposite(ctx context.Context, logger *slog.Logger, action, hash string, depth int, visited map[string]bool) (string, []string) {
	if depth >= maxCompositeDepth {
		logger.Debug("Maximum composite depth reached, not following the action", "action", action)
		return "", nil
	}

	uses, err := resolveStepsUses(ctx, action, hash)
	if err != nil {
		logger.Debug("Could not read the steps of the composite action", "action", action, "error", err)
		return "", nil
	}

	for _, u := range uses {
		if slices.ContainsFunc(skippedInnerUses, func(p string) bool { return strings.HasPrefix(u, p) }) {
			continue
		}

		pkg, ref, ok := strings.Cut(u, "@")
		if !ok || ref == "" {
			continue
		}

		innerHash := ref
		if len(ref) != 40 { // commit hash length
			innerHash, _, err = resolveCommitHash(ctx, pkg, ref)
			if err != nil {
				logger.Debug("Could not resolve the version of an inner action", "action", pkg, "version", ref, "error", err)
				continue
			}
		}

		key := runtimeKey(pkg, innerHash)
		if visited[key] {
			continue
		}
		visited[key] = true

		runtime, err := resolveRuntime(ctx, pkg, innerHash)
		if err != nil {
			logger.Debug("Could not determine the runtime of an inner action", "action", pkg, "error", err)
			continue
		}

		if IsEOLRuntime(ctx, runtime) {
			return runtime, []string{u}
		}

		if runtime == "composite" {
			if r, via := eolRuntimeInComposite(ctx, logger, pkg, innerHash, depth+1, visited); r != "" {
				return r, append([]string{u}, via...)
			}
		}
	}

	return "", nil
}
