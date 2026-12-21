# Contributing to KubeMask

Use invented resource names and values in examples, tests and bug reports. Please include the CLI command, expected result and observed result. Avoid uploading real manifests or decoded output.

## Describing KubeMask

For a short description, use “KubeMask is your privacy layer between AI assistants and Kubernetes.”

Keep specific problems, such as a Service selector mismatch, in examples and command descriptions. Explain what users can inspect locally and what they can share with an AI assistant. Check the [privacy limits](SECURITY.md#before-sharing) before describing what a prompt omits or reveals.

## Changelog

When a change affects users or contributors, add a short entry under **Unreleased** in [CHANGELOG.md](CHANGELOG.md) in the same PR. Explain what changed and any action needed to upgrade. Use the existing categories and link the relevant issue or PR when available. Skip internal changes that leave behavior and workflows unchanged.

Coding agents should follow [AGENTS.md](https://github.com/wonderg/kubemask/blob/main/AGENTS.md) for entry and release instructions.

## Local checks

See the [test policy](#test-policy) for when a change needs a regression test.

```sh
gofmt -w cmd internal pkg
go mod tidy -diff
go vet ./...
go test -race -cover ./...
go build -o kubemask ./cmd/kubemask
./kubemask ask examples/input.yaml
```

Tests use local fixtures and stub HTTP transports and temporary stand-ins for the Codex and Claude Code executables. No provider credentials or running cluster are needed.

### Test policy

- **Bug fixes:** add a regression test that fails without the fix and passes with it, so the bug cannot quietly return.
- **New behavior:** add tests for the new behavior, including its failure and boundary cases, in the same PR.
- **Documentation-only changes:** no new test is needed when behavior is unchanged; instead, verify the documented commands and links still work as written.

Keep every test independent of real clusters, cloud accounts and hosted models: use fictional fixtures, stub transports and temporary stand-ins, as the existing tests do.

When an automated test is genuinely impractical — for example, the change only affects an interactive terminal rendering that cannot be captured deterministically — say so in the PR description, explain why, and describe the manual check you ran instead (the exact command, the fictional input and the observed result). A maintainer can then judge whether the justification holds; silently omitting a test is not enough.

As a concrete offline example, the session help checks in `internal/cli/help_test.go` (`TestPromptFlagHelp`) assert that `decode --help` marks `--session` as required, without any cluster, account or model. Run just that test from the repository root with:

```sh
go test -count=1 -run '^TestPromptFlagHelp$' -v ./internal/cli
```

Run `go test -count=1 -run '^TestSyntheticRollout' ./internal/cli` to check a selector change, denied reads and prompt privacy. A temporary `kubectl` returns fictional objects from `internal/cli/testdata/rollout.json` and 250 generated Pods. Use invented data for new cases. Keep cluster exports out of fixtures, even after redaction.

For a new diagnostic, include a failing example, a control that changes the smallest relevant field and an inconclusive case. Verify that the output preserves the intended condition after parsing the generated YAML again. Add exclusion tests for unrelated data in output, diagnostics and provider payloads.

See [SECURITY.md](SECURITY.md) for private reporting.

## Performance

Use the [benchmarks and profiling guide](https://github.com/wonderg/kubemask/tree/main/docs/performance) to compare the collector with ordinary file input. Use fictional fixtures. Keep raw profiles and test binaries outside the checkout.

## Requesting a review

Open a pull request against `main`. Link the issue, explain the behavior change and list the checks you ran. Use fictional examples. For sensitive reports, follow [SECURITY.md](SECURITY.md#reporting-a-problem).

- **External contributors** can mark the PR ready and ask a maintainer for review in the PR thread. If a check needs approval on a first contribution, wait for a maintainer to review the diff before it runs.
- **Maintainers** should ask another human familiar with the affected code to review their own PRs. Use GitHub's review request when available. Otherwise, ask a willing contributor in the thread. Reviewing a public diff requires no write access.
- **Reviewers** should check the latest commit, test the affected behavior and consider privacy and compatibility. Use GitHub's *Review changes* action to approve or request changes. CI results, automated reviews and acknowledgements do not count as human approval.

After changing behavior, permissions, dependencies or tests, summarize the changes and request another review. Resolve blocking feedback before merging. If no independent reviewer is available, document that limitation in the PR and leave changes to permissions or release signing pending human review. Keep the distinction between self-review and independent approval explicit.

## Pull request checks

Use the checks for the PR merge commit: `pull_request / lint`, `pull_request / test` and `pull_request / dependency-review`. Checks with a `push /` prefix cover the branch commit separately. If a check is cancelled, rerun it. If a check is missing, check the Actions tab for a pending approval or merge conflict before requesting a rerun.

The `lint` job checks Go, shell scripts and GitHub Actions. CI verifies the SHA-256 digest of each linter archive before running it. See [the installer](https://github.com/wonderg/kubemask/blob/main/scripts/install-ci-linters.sh) for the exact versions. On your machine, install the tools for your platform and run these commands from the repository root.

```sh
golangci-lint run ./...
actionlint
shellcheck scripts/*.sh
zizmor --offline .github/workflows
```

The `test` job checks [provider previews](https://github.com/wonderg/kubemask/blob/main/internal/cli/cli_test.go) with fictional data. It also fuzzes the selector logic for 15 seconds. To reproduce that step, run `go test -run='^$' -fuzz='^FuzzReproduce$' -fuzztime=15s -parallel=2 ./pkg/kubemask`.

On pull requests, the job summary highlights Go blocks that overlap changed lines and received no test coverage. These are review hints. The report uses local Git history and the Go coverage profile. It sends no source or coverage data to an external review service.

To check your committed changes locally, run the following with an up-to-date `origin/main`.

```sh
go test -race -coverprofile=coverage.out ./...
go run ./internal/ci coverage coverage.out "$(git merge-base origin/main HEAD)"
```

## Reviewing Dependabot updates

Dependabot checks GitHub Actions and Go modules every Tuesday. The schedule in `.github/dependabot.yml` allows up to two open version update PRs per ecosystem. GitHub counts security updates separately. Review each change and merge it manually after the [required checks](#pull-request-checks) pass.

For **GitHub Actions**, check that each updated `uses:` entry keeps the full 40-character commit SHA and a version comment such as `# v7.0.1`. Confirm that the upstream release tag points to that commit. Review changes to the action and its permissions.

For **Go modules**, Dependabot can update `go.mod` and `go.sum`. It leaves `scripts/sources.json` unchanged. The source check blocks the PR until the pins match.

1. Review the direct and indirect requirements in `go.mod`. Resolve each new release tag to its commit in the upstream repository.
2. Check that GitHub verifies the commit signature. If the tag moved or you cannot verify the release, leave the update unmerged. Keep the current pin and the verification checks in place.
3. Update `scripts/sources.json` in the same PR. Keep one version and full commit SHA per requirement. Remove pins for modules that left `go.mod`.
4. Run `go mod tidy` and review the diff. Check `go.sum` for both the module and its `/go.mod` checksum at each pinned version.
5. Run the [supply chain checks](#supply-chain-checks) and [local checks](#local-checks). Recheck the pins if the dependency set changes.

## Supply chain checks

Use the exact Go toolchain from `go.mod` and an authenticated GitHub CLI. The checks in `internal/ci` use only the Go standard library. Run them from the repository root. The verifier downloads each pinned module into an isolated cache for comparison with the signed upstream source.

Check any module change against the upstream source before updating `scripts/sources.json`. Keep the release tag, exact commit and checksum changes together. A missing signature blocks the change.

```sh
GOPROXY=off go test ./internal/ci
GOPROXY=off go run ./internal/ci verify-sources
go mod download
go mod verify
```

After committing your changes, run `scripts/dist.sh` with a new directory outside the checkout. It checks all four builds and generates the shared inventory. Only the tagged CI workflow publishes signed releases. See the [verification guide](SECURITY.md#verify-a-release).
