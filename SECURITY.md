# Privacy and security

KubeMask inspects Kubernetes resources locally. For AI help, you can review a fictional example before sharing it. Read [what a prompt reveals](#before-sharing) and [what live inspection reads](#live-inspection) before using production data.

## Verify a release

Starting with v0.2.0, GitHub Actions signs [build provenance](https://docs.github.com/en/actions/concepts/security/artifact-attestations) for the release archives, the executables inside them, the checksum list and the CycloneDX inventory. This uses the GitHub-hosted CI identity through Sigstore. The signed statement ties each file digest to a source commit and workflow.

After installing from Homebrew, use a current [GitHub CLI](https://cli.github.com/manual/gh_attestation_verify) to check the installed executable. Set the tag to the version you installed.

```sh
tag=v0.8.0
gh attestation verify "$(command -v kubemask)" \
  --repo wonderg/kubemask \
  --signer-workflow wonderg/kubemask/.github/workflows/ci.yml \
  --source-ref "refs/tags/$tag" --deny-self-hosted-runners
```

To verify the published files before extracting anything, run these commands from a new directory. You can also pin the reviewed Git commit with `--source-digest <full-commit-sha>`.

```sh
set -e
tag=v0.8.0
gh release download "$tag" --repo wonderg/kubemask
for file in *.tar.gz checksums.txt sbom.cdx.json; do
  gh attestation verify "$file" --bundle provenance.jsonl \
    --repo wonderg/kubemask \
    --signer-workflow wonderg/kubemask/.github/workflows/ci.yml \
    --source-ref "refs/tags/$tag" --deny-self-hosted-runners
done
shasum -a 256 -c checksums.txt
```

Stop if verification fails. Homebrew checks the archive's SHA-256 digest. The commands above additionally verify the build identity. The attestations do not provide Apple Developer ID signing or notarization.

### Sigstore bundle filenames

If a release includes `provenance.sigstore.json`, it is a byte-for-byte copy of `provenance.jsonl`. Both files contain one [Sigstore bundle](https://docs.sigstore.dev/about/bundle/) with a signed SLSA provenance statement. Use either filename with `gh attestation verify --bundle`. The commands above also work for older releases that ship only `provenance.jsonl`.

[Scorecard's signature check](https://github.com/ossf/scorecard/blob/d7552fb3cdc05e9f6426177d3328887304fce554/probes/releasesAreSigned/impl.go#L40-L70) recognizes `.sigstore.json`. Its [provenance check](https://github.com/ossf/scorecard/blob/d7552fb3cdc05e9f6426177d3328887304fce554/probes/releasesHaveProvenance/impl.go#L40-L71) looks for `.intoto.jsonl`. Neither matches the original filename. Verify the signature and source revision even when Scorecard recognizes a file.

## What the library checks establish

The source policy link opens the current `main` branch. For a specific release, select its tag on GitHub.

1. **Upstream identity.** [The source policy](https://github.com/wonderg/kubemask/blob/main/scripts/sources.json) pins every direct and indirect requirement to its exact version and Git commit. CI checks the release tag still points to that commit, requires a [GitHub-verified commit signature](https://docs.github.com/en/rest/git/commits#get-a-commit), and checks every file shipped in the module archive against the Git tree. It rejects missing evidence, moved tags and module replacements.
2. **Module integrity.** A separate download with an empty module cache and no project checksum file forces Go to consult [its signed checksum database](https://go.dev/ref/mod#checksum-database). Both the module source and `go.mod` sums must match the committed `go.sum`. The build also runs `go mod verify`.
3. **Binary contents.** For each target, CI checks the actual Go build information, including every linked module's name, version and checksum, the expected Go toolchain, platform, Git revision, clean working tree and disabled cgo. It compares the bytes in the archive with the checked executable. `sbom.cdx.json` records the common linked Go module set and source references.
4. **Known vulnerabilities.** CI runs `govulncheck` on the source and all four binaries, including a weekly rescan. Pull requests also run dependency review. The repository uses CodeQL, Dependabot alerts, secret scanning and push protection.

The upstream check trusts GitHub's signature verification and the reviewed repository and commit pins. A release commit can bear a GitHub signature. This does not require each maintainer to sign a Go module ZIP personally. The policy covers Go application modules. The Go standard library is identified by its toolchain version. CI tools, operating system components and optional locally installed provider CLIs are outside that dependency list. A verified origin does not guarantee safe code.

## Live inspection

File inspection is offline. The separate `inspect --live` command runs a trusted kubectl from PATH with your environment and explicit context. Use trusted kubeconfigs and authentication plugins. Kubectl receives full API responses, potentially including sensitive Pod fields. KubeMask decodes a limited set of fields in memory and prints aggregate counts. It maps kubectl stderr in a bounded 32 KiB buffer to fixed failure reasons without printing or storing raw stderr, server URLs, user names or object names. Credentials, object names and context names may still be visible to local tools through process arguments, shell history or the Kubernetes client's own configuration and logs.

With `--events`, kubectl lists Warning Events in the selected namespace. The response may contain sensitive messages for unrelated objects. KubeMask filters references locally by namespace, kind, name and UID. It omits free-form messages and notes, groups unrecognized reasons as `Other` and reports counts only. Omit the flag if namespace-wide Event access is inappropriate.

`--diagnose` uses existing Pod and workload status, including restart history. `--eks` also reads the local context endpoint and calls the AWS CLI for the specified cluster. `--eks-nodegroups` additionally reads individual cluster-scoped Nodes assigned to matching Pods. Only named managed groups linked by existing Node labels are queried. KubeMask compares the context endpoint with EKS before joining evidence. This comparison assumes trusted local configuration, DNS, authentication plugins and executables.

These reads can return sensitive configuration, tags and provider messages to the local processes. KubeMask uses fixed categories for reasons, status and health issue codes. It omits free-form messages, image references, AWS identifiers, endpoints and names from reports. Treat command arguments, kubeconfig, AWS configuration and local CLI logs as sensitive. See [EKS read permissions and limits](README.md#optional-amazon-eks-health).

Inspection has no provider or send flags. A report can reveal workload scale, selector structure and health observations, even without identifiers. Review before sharing. Missing-key and multi-change examples also reveal which fictional keys were absent or different.

## Before sharing

Inspection reports stay local. KubeMask builds AI prompts separately from the input you supply. Only `ask --send` contacts an AI provider. If you use `chat`, you decide where to paste the prompt.

Prompts and YAML examples currently cover Service selector mismatches. Review them before sharing. They reveal that a Service and Pod exist, how many conditions the selector has, which values repeat and which labels differ.

- The original Service, Pod, namespace and selected labels are associated with fictional aliases for the current process. The reverse mapping is never written to the output directory or included in provider requests. Process memory is not guaranteed to be erased on exit.
- The CLI generates new objects from a small set of fields. Its examples omit unrelated objects and fields, including Secret contents, annotations and environment variables. This is a narrow transformation. Do not rely on it to sanitize arbitrary YAML, logs or files.
- Decoded text can contain original names and label values. Treat it as sensitive. Use `ask --masked` in shared terminals. Keep `decode` output private and avoid putting sensitive identifiers in command arguments.
- Preview a provider request before sending. The body includes the fixed request text and fictional data. For direct API calls, credentials are added separately to the relevant provider's request headers. HTTP redirects are refused. Provider error bodies are suppressed. Model outputs are untrusted and may contradict the local check.
- No provider is contacted by default. `--send --yes` bypasses the interactive review. Anyone who controls your configured model service may have access to the transmitted data. Consider the provider's logging and retention policies.

### Manual chats and usage

- Only copy the reviewed fictional prompt. Full and compact prompts reveal the selector relationships described above. Clipboard managers, browser extensions and chat history may retain anything you paste.
- The optional `chat --session` file contains a random key and a keyed digest of the input and selection options. Anyone with this file can test candidate inputs. Keep it private and delete it when finished. The reverse mapping is rebuilt in memory from the unchanged source during `decode`.
- Use a private directory. KubeMask creates new prompt and session files with mode `0600`. Your shell controls permissions on redirected output. Treat the decoded reply as sensitive, untrusted text. KubeMask accepts replies up to 1 MiB, strips terminal controls and never runs suggested commands.
- Usage reports go to stderr. Local estimates exclude provider overhead. Reported counts come from provider responses and may be incomplete. KubeMask sends no separate telemetry request.

## Local client integrations

Only use `--provider codex` or `--provider claude` with trusted CLI installations on your `PATH`. KubeMask launches a fresh process in an empty temporary directory and sends the previewed prompt over stdin. It supplies a limited environment with paths to the user's home and CLI configuration, excluding API key environment variables. KubeMask never reads token files. The client handles its own authentication.

- Codex runs in ephemeral, read-only mode with user configuration, shell tools, web search, hooks, plugins and apps disabled.
- Claude Code runs in print mode with safe mode, no session persistence, an empty tool list and strict MCP configuration.
- These flags limit context. They cannot guarantee isolation from an installed application, machine policy, provider-side processing or logging. Use the offline default for sensitive work. Check [Codex](https://learn.chatgpt.com/docs/non-interactive-mode) or [Claude Code](https://code.claude.com/docs/en/cli-reference) documentation for client behavior.
- Keep the client up to date. Tested with Codex CLI 0.177.4 and Claude Code 2.1.332. A failed command stops the request without falling back to an API key or retrying with fewer restrictions.

## Reporting a problem

Use [GitHub private vulnerability reporting](https://github.com/wonderg/kubemask/security/advisories/new) for sensitive reports. Use invented manifests, include the version or commit and describe the minimum steps needed to observe the issue. Never attach credentials, actual production data or a private mapping.
