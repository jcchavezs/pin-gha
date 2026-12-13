# pin-gha 🇧🇷

A CLI tool and a library that pins GitHub Actions workflow steps to specific commit hashes, improving supply chain security by preventing tag mutation attacks.

![pinga](pinga.png)

Before:

```yaml
- uses: actions/checkout@v4
```

After:

```yaml
- uses: actions/checkout@11bd71901bbe5b1630ceea73d27597364c9af683 # v4.2.2
```

## Prerequisites

- [`git`](https://git-scm.com/)
- [`gh`](https://cli.github.com/) (authenticated)

## Installation

```sh
go install github.com/jcchavezs/pin-gha/cmd/pin-gha@latest
```

## Usage

> The `repository`, `owner` and `local-repository` commands moved under `pin` (e.g. `pin-gha pin local-repository .`). The previous top-level forms still work but are deprecated and print a warning.

### Pin a single remote repository

Clones the repository, pins all unpinned actions, and opens a PR with the changes.
The repository can be specified as `<owner>/<repo>` or as a full GitHub URL.

```sh
pin-gha pin repository <owner/repo>
```

### Pin repositories of an owner (user or organization)

For user accounts, only public repositories are processed, even when authenticated. Use `pin-gha pin repository <owner/repo>` for private user repositories.

```sh
pin-gha pin owner <owner>
```

### Pin a local repository

Modifies workflow files in place without creating a PR.

```sh
pin-gha pin local-repository <path>
```

Pass `--exit-code` to make the command exit with code `2` when it changed any workflow file (the files are still updated in place). It exits with `0` when everything is already pinned and with `1` on errors, which makes it usable in CI:

```sh
pin-gha pin local-repository --exit-code . || { echo "Workflow actions are not pinned"; exit 1; }
```

### Pin action definitions (opt-in)

By default only `.github/workflows` is processed. Pass `--include-actions` (available in `local-repository`, `repository` and `owner`) to also pin the `uses` of composite action steps in `action.yml`/`action.yaml` files, both in the repository root and in `.github/actions/*/`.

```sh
pin-gha pin local-repository --include-actions .
```

### Resolve a single action

Prints the commit hash for a specific action and version without modifying any files.

```sh
pin-gha action <owner/repo> <version>
pin-gha action <owner/repo>@<version>
```

Example:

```sh
$ pin-gha action actions/checkout v4
Requested version: v4
Resolved version: v4.2.2
Resolved SHA: 11bd71901bbe5b1630ceea73d27597364c9af683
Runtime: node20
```

The runtime is the `runs.using` of the action definition at the resolved commit. Node.js runtimes show their end of life date from the Node.js release schedule, e.g. `Runtime: node24 (end of life on 2028-04-30)` or `Runtime: node16 (end of life since 2023-09-11)`.

### Use it as an MCP server

`pin-gha mcp` runs a [Model Context Protocol](https://modelcontextprotocol.io) server over stdio, so AI assistants can resolve actions themselves. It exposes one read-only tool, `resolve_action_commit_sha`, that takes an `action` and a `version` and returns JSON:

```json
{
  "action": "actions/checkout",
  "requested_version": "v4",
  "resolved_version": "v4.2.2",
  "resolved_sha": "11bd71901bbe5b1630ceea73d27597364c9af683",
  "runtime": { "using": "node24", "end_of_life": false, "end_of_life_date": "2028-04-30" }
}
```

`runtime.end_of_life_date` lets agents tell when a runtime is about to reach end of life; it is omitted when unknown (e.g. composite and docker actions). If the runtime cannot be determined, `runtime.using` is empty. The server uses the same `gh` authentication as the other commands, and `pin-gha` must be in your `PATH` (see [Installation](#installation)).

#### Claude Code

```sh
claude mcp add pin-gha -- pin-gha mcp
```

By default the server is only available to you in the current project. Add `--scope user` to make it available in all your projects, or `--scope project` to share it with your team through `.mcp.json`. Run `claude mcp list` to check it is connected, or `/mcp` inside Claude Code.

#### Claude Desktop

Add the server to `claude_desktop_config.json` (Settings > Developer > Edit Config) and restart Claude Desktop:

```json
{
  "mcpServers": {
    "pin-gha": {
      "command": "pin-gha",
      "args": ["mcp"]
    }
  }
}
```

If Claude Desktop cannot find `pin-gha`, use the absolute path of the binary as `command` (e.g. the output of `which pin-gha`).

#### Inspecting the server

`make mcp-ui` opens the [MCP Inspector](https://github.com/modelcontextprotocol/inspector) against the server to try the tool in a browser.

## Options

The `repository` and `owner` subcommands share the following flags:

| Flag             | Default                                            | Description                                                                        |
| ---------------- | -------------------------------------------------- | ---------------------------------------------------------------------------------- |
| `--pr-branch`    | `pin-gh-actions`                                   | Branch name used when creating or updating PRs                                     |
| `--pr-body-path` | _(built-in template)_                              | Path to a file whose content is used as the PR body                                |
| `--trusted-org`  |                                                    | Comma-separated list of GitHub organisations whose actions are left untouched, whatever their ref |
| `--no-own-org-trust` | `false`                                        | Also pin the actions of the repository's own organisation that use a branch    |
| `--dry-run`      | `false`                                            | Print the changes that would be made without pushing, forking or creating PRs      |
| `--signed-off-commit`  | `false`                                            | Add a `Signed-off-by` trailer (`git commit -s`), for repositories requiring DCO |
| `--fork`         | `false`                                            | Fork the repository and open the PR from the fork                                  |
| `--include-actions` | `false`                                         | Also pin `uses` in `action.yml`/`action.yaml` action definitions                   |
| `--include-ghsa-forks` (`owner` only) | `false` | Also process the temporary `<repo>-ghsa-xxxx-xxxx-xxxx` repositories GitHub creates for security advisories |
| `--fail-on-eol-runtime` | `false`                                     | Fail when a pinned action declares an end of life runtime (e.g. `node16`) instead of adding a TODO comment (also in `local-repository`) |
| `--pr-commit-msg`| `chore(security): uses pinned versions of actions` | Commit message used when committing pinned actions                                 |

Global flags:

| Flag          | Default  | Description                                          |
| ------------- | -------- | ---------------------------------------------------- |
| `--log-level` | _(info)_ | Sets the log level (`debug`, `info`, `warn`, `error`)|

## Behaviour

- Actions already pinned to a full commit hash (40 hex characters) are left untouched.
- Actions from organisations set with `--trusted-org` are skipped, whether they use a tag or a branch.
- Actions from the organisation owning the repository being patched are trusted by default, but only when they use a branch (e.g. `main`, `release/v1`), which is left untouched. If they use a tag they are pinned like any other action. Use `--no-own-org-trust` to pin them too. A name that is both a tag and a branch is considered a tag.
- Reusable workflows called with a job-level `uses:` (e.g. `org/repo/.github/workflows/build.yml@v1`) are pinned like any other action.
- Local actions (prefixed with `./`) are skipped.
- Docker image actions (prefixed with `docker://`) are skipped, see [#29](https://github.com/jcchavezs/pin-gha/issues/29).
- A branch used as a version (e.g. `pypa/gh-action-pypi-publish@release/v1`) is pinned to the branch's latest commit, even if it is not the default branch.
- A floating tag (`v1`, `v1.2`) is pinned to the commit it points to today and commented with the release tag at that commit (e.g. `# v1.100.0`). If the tag does not exist, the highest release tag starting with `v1.` is used.
- Actions pinned to a branch (`main`, `master`) or to a floating tag without a release tag at its commit get a `# TODO: use a release instead` comment in addition to the hash.
- When a version cannot be resolved, the original reference is preserved with a TODO comment.
- Actions declaring an end of life runtime (a `nodeNN` runtime whose end date in the [Node.js release schedule](https://github.com/nodejs/Release/blob/main/schedule.json) has passed) get a `# TODO: runtime node16 is end of life, use a newer version` comment in addition to the hash. Actions that are already pinned are checked too: the TODO is appended to their existing comment. With `--fail-on-eol-runtime` the command fails instead. The schedule is cached in the user cache directory (`~/Library/Caches/com.github.jcchavezs.pingha` on macOS, `$XDG_CACHE_HOME/pin-gha` or `~/.cache/pin-gha` on Linux) and downloaded again when older than 15 days. If the runtime or the schedule cannot be read it is not flagged.
