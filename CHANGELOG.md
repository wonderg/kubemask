# KubeMask changelog

[Download a release](https://github.com/wonderg/kubemask/releases) · [Verify a download](SECURITY.md#verify-a-release)

## [Unreleased](https://github.com/wonderg/kubemask/compare/v0.8.0...main)

### Added

- [Shell completions](README.md#shell-completions) now suggest values for `ask --provider` and `inspect --output` (`-o`) offline. [#113](https://github.com/wonderg/kubemask/issues/113)

### Changed

- The [Homebrew guide](README.md#install-with-homebrew) now separates offline examples from live cluster commands and shows how to [supply a missing namespace](README.md#choose-a-service-and-pod) with the bundled sample.
- Omit `--pod` when all eligible Pods share one selector label pattern. KubeMask uses the first Pod by name and reports the count locally. Different patterns and `--max-changes` above 1 still require `--pod`. [#94](https://github.com/wonderg/kubemask/issues/94)
- Classify `inspect --live` kubectl failures into fixed reasons (such as `context not found`, `forbidden`, `unauthorized or expired`, `unreachable`, `timeout` and `response too large`) without printing or storing raw stderr. [#97](https://github.com/wonderg/kubemask/issues/97)

## [v0.8.0](https://github.com/wonderg/kubemask/releases/tag/v0.8.0) — 2026-12-22

### Added

- Use `--namespace` (`-n`) when a file or stdin omits `metadata.namespace`. KubeMask rejects conflicting namespaces and the combination with `inspect --live`. Repeat the same namespace when you decode a chat reply. Go callers can pass `Options.Namespace` to `InspectWith` or `DiagnoseWith`. [#95](https://github.com/wonderg/kubemask/issues/95)
- Release downloads now include `provenance.sigstore.json` for tools that recognize [Sigstore bundles](SECURITY.md#sigstore-bundle-filenames) by filename. Existing `provenance.jsonl` verification commands still work. [#86](https://github.com/wonderg/kubemask/issues/86)
- Dependabot checks GitHub Actions and Go modules weekly. [Review and merge update PRs manually](CONTRIBUTING.md#reviewing-dependabot-updates). [#83](https://github.com/wonderg/kubemask/issues/83)

### Changed

- `kubemask --help` now explains what runs offline, how to prepare a fictional prompt and when KubeMask contacts an AI provider.

## [v0.7.0](https://github.com/wonderg/kubemask/releases/tag/v0.7.0) — 2026-12-20

### Added

- Preview a fictional comparison for DeepSeek with `kubemask ask examples/input.yaml --provider deepseek --model deepseek-flash`. Only `--send` uses `DEEPSEEK_API_KEY`. KubeMask disables thinking, discards reasoning content and rejects replies that hit the output limit. [#60](https://github.com/wonderg/kubemask/issues/60)
- [Try the offline kubectl plugin](https://github.com/wonderg/kubemask/blob/v0.7.0/docs/kubectl-plugin.md) with the existing binary and compare file and stdin output. [#116](https://github.com/wonderg/kubemask/issues/116)
- Run `kubemask <command> --help` for `ask`, `chat`, `decode`, `inspect` or `reproduce` to try an offline example with `examples/input.yaml`. [#31](https://github.com/wonderg/kubemask/issues/31)
- Run `kubemask version` to see the Git revision and whether the build used a modified checkout, when available. [#103](https://github.com/wonderg/kubemask/issues/103)
- Load shell completions for Bash, Zsh, Fish or PowerShell with `kubemask completion <shell>`. [#27](https://github.com/wonderg/kubemask/issues/27)
- The [feedback guide](README.md#report-a-bug-or-request-a-feature) explains what to include in public issues and where to send sensitive reports. [#89](https://github.com/wonderg/kubemask/issues/89)
- [Review guidance](CONTRIBUTING.md#requesting-a-review) explains how to request independent review and identify the three pull request checks. [#84](https://github.com/wonderg/kubemask/issues/84) · [#85](https://github.com/wonderg/kubemask/issues/85)
- GitHub Actions publishes the [OpenSSF Scorecard](https://scorecard.dev/viewer/?uri=github.com/wonderg/kubemask) on pushes to `main` and weekly. Only the Scorecard job requests an identity token for publication.
- The [test policy](CONTRIBUTING.md#test-policy) explains when to add regression tests, how to document exceptions and how to run offline session help checks. [#87](https://github.com/wonderg/kubemask/issues/87)

### Changed

- `ask --send` adds fixed hints for provider HTTP errors (`400`, `401`, `403`, `404`, `408`, `413`, `429` and `5xx`) without echoing response data or credentials. [#98](https://github.com/wonderg/kubemask/issues/98)
- `inspect --diagnose` reports missing and unverified named target ports. [#114](https://github.com/wonderg/kubemask/issues/114)

### Fixed

- `inspect --live` skips empty ReplicaSets that no Pod references as its controller. Limit errors show counts by kind without names or labels. They suggest omitting `--workloads` only if the remaining objects fit both limits. [#96](https://github.com/wonderg/kubemask/issues/96)
- `ask` now reports an unknown `--provider` before asking for a model ID. [#108](https://github.com/wonderg/kubemask/issues/108)
- If a compact prompt exceeds the input budget, `chat` and `ask` suggest increasing `--max-input-tokens`. [#109](https://github.com/wonderg/kubemask/issues/109)
- `chat --session --out` now checks that the prompt output directory exists before creating the session file. [#110](https://github.com/wonderg/kubemask/issues/110)
- `ask --send` rejects incomplete OpenAI responses without printing partial text. The error identifies the output token limit when OpenAI reports `max_output_tokens`. [#112](https://github.com/wonderg/kubemask/issues/112)
- `--usage` shows cached and reasoning tokens from the OpenAI Responses API without counting them twice. [#111](https://github.com/wonderg/kubemask/issues/111)
- When `chat --session` reads a manifest from stdin, it reminds you on stderr to save the exact input privately for `decode`. [#99](https://github.com/wonderg/kubemask/issues/99)
- If the input has no Pods from the Service namespace, `inspect` tells you to include all Pods in that namespace. [#115](https://github.com/wonderg/kubemask/issues/115)

## [v0.6.1](https://github.com/wonderg/kubemask/releases/tag/v0.6.1) — 2026-12-17

### Added

- Try runnable Go examples for `Reproduce`, `Inspect` and `Diagnose` from @Surgoz in [#76](https://github.com/wonderg/kubemask/pull/76).
- Watch the [offline chat demo](assets/chat.gif) in the README or replay it from the included VHS tape with the fictional sample.

### Changed

- `inspect --live` reuses the Kubernetes objects it already read. This reduces local CPU and memory use without changing requests, permissions or input limits. [Benchmarks and flame graphs](https://github.com/wonderg/kubemask/tree/main/docs/performance) · [#19](https://github.com/wonderg/kubemask/issues/19)

### Fixed

- `inspect --help` no longer lists the unsupported `--pod` flag. `ask --help` explains which flags require a provider other than `demo` and when a request is sent. [#42](https://github.com/wonderg/kubemask/issues/42) · [#43](https://github.com/wonderg/kubemask/issues/43)
- `decode --help` now marks `--session` as required, and `chat --help` explains that saving a session enables later decoding. [#44](https://github.com/wonderg/kubemask/issues/44) · Thanks to @kanalia7355 in [#77](https://github.com/wonderg/kubemask/pull/77).

## [v0.6.0](https://github.com/wonderg/kubemask/releases/tag/v0.6.0) — 2026-12-16

### Added

- Use `kubemask chat` to print a fictional selector prompt or save it with `--out`. Keep `--session` private and use it with the original input to restore aliases locally with `kubemask decode`. [#13](https://github.com/wonderg/kubemask/issues/13)
- Add `--compact` to `chat` or a provider request to preserve the verified selector comparison in fewer bytes. Full YAML remains the default. [#12](https://github.com/wonderg/kubemask/issues/12)
- Use `--usage` for local token estimates and available provider counters. Set `--max-input-tokens` to reject a prompt above your estimated budget before export or sending. [#11](https://github.com/wonderg/kubemask/issues/11)
- Release archives now include this changelog alongside the README.

### Changed

- Contributors can now use Go’s standard library to verify dependency sources, check release archives, generate the CycloneDX inventory and report test coverage on changed lines. [#9](https://github.com/wonderg/kubemask/pull/9)

## [v0.5.0](https://github.com/wonderg/kubemask/releases/tag/v0.5.0) — 2026-12-16

### Added

- Use `kubemask inspect --diagnose` to investigate unhealthy Pods that a Service selects. The report separates current failures from previous restarts and shows readiness, waiting and termination reasons for regular and init containers.
- Add `--eks` to a live inspection to check an Amazon EKS cluster and its managed add-ons. Use `--eks-nodegroups` for related managed node groups. These read-only checks require an explicit AWS profile, Region and cluster. [#8](https://github.com/wonderg/kubemask/pull/8)

## [v0.4.0](https://github.com/wonderg/kubemask/releases/tag/v0.4.0) — 2026-12-16

### Added

- Use `kubemask inspect --live --events` to count related Kubernetes Warning Events by reason. The report distinguishes a successful read with no warnings from unavailable evidence. Event collection is opt-in. [#6](https://github.com/wonderg/kubemask/pull/6)
- The [read-only access guide](https://github.com/wonderg/kubemask/blob/v0.4.0/README.md#optional-read-only-collection) documents which resources each live inspection reads and which namespace permissions it needs. [#5](https://github.com/wonderg/kubemask/pull/5)

## [v0.3.0](https://github.com/wonderg/kubemask/releases/tag/v0.3.0) — 2026-12-16

### Added

- Inspect a Service against supplied objects or collect a read-only snapshot with `--live`. Reports can include workload templates and EndpointSlices. Use `--output json` for automation and `--fail-on-zero` to fail a job when no supplied Pod matches. [#2](https://github.com/wonderg/kubemask/pull/2)
- Reproduce missing label keys with `--include-missing` or allow several changes on a specific Pod with `--max-changes`. The default remains one differing value. [#4](https://github.com/wonderg/kubemask/pull/4)

## [v0.2.0](https://github.com/wonderg/kubemask/releases/tag/v0.2.0) — 2026-12-16

### Security

- Release builds verify pinned Go dependencies against signed upstream commits and Go checksums. Downloads include a CycloneDX dependency inventory and signed build provenance for the archives, binaries, checksum list and inventory.

## [v0.1.0](https://github.com/wonderg/kubemask/releases/tag/v0.1.0) — 2026-12-16

### Added

- Use `kubemask reproduce` to build two fictional Kubernetes examples locally. One preserves a Service selector mismatch. The other verifies that changing one Pod label produces a match.
- Use `kubemask ask` for an offline explanation or preview a provider request before sending. KubeMask can restore recognized aliases locally or keep them masked with `--masked`.
- Install the CLI with Homebrew or use the [Go library](https://pkg.go.dev/github.com/wonderg/kubemask/pkg/kubemask) directly.
