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

// ActionInfo is what an action definition declares and the check for end of life needs.
type ActionInfo struct {
	// Runtime is the `runs.using` of the action, e.g. node20 or composite.
	Runtime string
	// Uses are the actions used by the steps of a composite action.
	Uses []string
}

// ParseActionInfo parses an action definition.
func ParseActionInfo(definition []byte) (ActionInfo, error) {
	var d struct {
		Runs struct {
			Using string `yaml:"using"`
			Steps []struct {
				Uses string `yaml:"uses"`
			} `yaml:"steps"`
		} `yaml:"runs"`
	}
	if err := yaml.Unmarshal(definition, &d); err != nil {
		return ActionInfo{}, fmt.Errorf("parsing action definition: %w", err)
	}

	info := ActionInfo{Runtime: strings.TrimSpace(d.Runs.Using)}
	for _, s := range d.Runs.Steps {
		if u := strings.TrimSpace(s.Uses); u != "" {
			info.Uses = append(info.Uses, u)
		}
	}

	return info, nil
}

// parseRuntime returns the `runs.using` of an action definition.
func parseRuntime(definition []byte) (string, error) {
	info, err := ParseActionInfo(definition)
	return info.Runtime, err
}

// actionDefinitionDir returns the directory of the action definition within its
// repository, which is not the root when the action is referenced as owner/repo/path.
func actionDefinitionDir(action string) string {
	if strings.Count(action, "/") > 1 {
		return strings.SplitN(action, "/", 3)[2]
	}

	return ""
}

// readActionInfo reads the action definition at the given commit through the GitHub API.
// It returns an empty ActionInfo when the action has no definition.
func readActionInfo(ctx context.Context, xr iteratorexec.Execer, action, hash string) (ActionInfo, error) {
	dir := actionDefinitionDir(action)
	for _, name := range []string{"action.yml", "action.yaml"} {
		definition, err := github.ReadFileForRef(ctx, xr, actionRepository(action), path.Join(dir, name), hash)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return ActionInfo{}, err
		}

		return ParseActionInfo(definition)
	}

	return ActionInfo{}, nil
}

// actionInfos caches the definition of an action at a commit ("owner/repo/path@hash").
var actionInfos sync.Map

func actionInfoKey(action, hash string) string { return action + "@" + hash }

// ResolveActionInfo returns what the definition of an action at the given commit declares.
func ResolveActionInfo(ctx context.Context, action, hash string) (ActionInfo, error) {
	key := actionInfoKey(action, hash)
	if v, ok := actionInfos.Load(key); ok {
		return v.(ActionInfo), nil
	}

	var info ActionInfo
	err := retryOnRateLimit(ctx, func() error {
		var err error
		info, err = readActionInfo(ctx, iteratorexec.NewExecerWithLogger("", slog.Default()), action, hash)
		return err
	})
	if err != nil {
		return ActionInfo{}, err
	}

	actionInfos.Store(key, info)
	return info, nil
}

// ResolveRuntimeForAction returns the runtime (e.g. "node20", "composite") declared by an
// action at the given commit, or an empty string if it could not be determined.
func ResolveRuntimeForAction(ctx context.Context, action, hash string) (string, error) {
	info, err := ResolveActionInfo(ctx, action, hash)
	return info.Runtime, err
}
