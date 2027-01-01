# KubeMask

[![Latest release](https://img.shields.io/github/v/release/wonderg/kubemask)](https://github.com/wonderg/kubemask/releases/latest)
[![Go Reference](https://pkg.go.dev/badge/github.com/wonderg/kubemask/pkg/kubemask.svg)](https://pkg.go.dev/github.com/wonderg/kubemask/pkg/kubemask)
[![Go version](https://img.shields.io/github/go-mod/go-version/wonderg/kubemask)](https://github.com/wonderg/kubemask/blob/main/go.mod)
[![License](https://img.shields.io/github/license/wonderg/kubemask)](LICENSE)

[![CI](https://github.com/wonderg/kubemask/actions/workflows/ci.yml/badge.svg)](https://github.com/wonderg/kubemask/actions/workflows/ci.yml)
[![CodeQL](https://github.com/wonderg/kubemask/actions/workflows/github-code-scanning/codeql/badge.svg)](https://github.com/wonderg/kubemask/actions/workflows/github-code-scanning/codeql)
[![OpenSSF Scorecard](https://img.shields.io/ossf-scorecard/github.com/wonderg/kubemask?label=OpenSSF%20Scorecard)](https://scorecard.dev/viewer/?uri=github.com/wonderg/kubemask)
[![OpenSSF Best Practices](https://www.bestpractices.dev/projects/18270/badge)](https://www.bestpractices.dev/projects/18270)

[![Help wanted](https://img.shields.io/github/issues/wonderg/kubemask/help%20wanted?label=help%20wanted&color=008672)](https://github.com/wonderg/kubemask/issues?q=is%3Aissue+is%3Aopen+label%3A%22help+wanted%22)
[![Good first issues](https://img.shields.io/github/issues/wonderg/kubemask/good%20first%20issue?label=good%20first%20issues&color=7057ff)](https://github.com/wonderg/kubemask/issues?q=is%3Aissue+is%3Aopen+label%3A%22good+first+issue%22)

<a href="assets/kubemask.svg"><img align="left" src="assets/kubemask.png" width="108" height="108" alt="KubeMask, a cube wearing a diving mask and snorkel"></a>
**KubeMask is your privacy layer between AI assistants and Kubernetes.**

Pasting a manifest into an AI chat can expose internal names, private registry URLs and environment values. KubeMask helps you troubleshoot Kubernetes without sharing your production YAML.

Inspect your resources locally. If you want AI help, review a fictional example before you share it. KubeMask restores names in the reply on your machine.

KubeMask works offline by default. Try the bundled examples without a cluster, kubeconfig or AI account.

[Install with Homebrew](#install-with-homebrew) · [Local inspection](#inspect-a-service) · [Use your own manifests](#use-your-own-manifests) · [Browser chat](#copy-a-prompt-into-a-browser-chat) · [Live inspection](#optional-read-only-collection)

## Why KubeMask?

**Local diagnostics.** Use [`inspect`](#inspect-a-service) to check Pod readiness, workload replicas, endpoints and named ports for a Service. Add [`--diagnose`](#diagnose-backend-health) to investigate container restarts and stalled rollouts. Inspection never sends a report to an AI provider.

**Optional AI help.** KubeMask currently builds prompts for [Service and Pod label mismatches](#default-reproduction-case). [`chat`](#copy-a-prompt-into-a-browser-chat) prepares a prompt you can copy. With a provider selected, [`ask`](#use-your-codex-or-claude-code-login) previews the request. Only `ask --send` contacts the provider. [Check what the prompt reveals](SECURITY.md#before-sharing) before sharing it.

**Kubernetes access is read-only.** Only [`inspect --live`](#optional-read-only-collection) contacts the Kubernetes API. You can include [Warning Events](#inspect-warning-events) and [Amazon EKS health](#optional-amazon-eks-health). KubeMask never applies YAML, edits labels, scales workloads or runs commands inside Pods.

### How manual redaction can hide a bug

In the [payments example](examples/input.yaml), the `payments-api` Service still selects `release=payments-v1`. The new Pod has `release=payments-v2`. If you replace both values with `REDACTED`, the selector appears to match.

KubeMask gives each distinct value its own alias. It checks two examples locally. The first reproduces the mismatch. In the second, one Pod label changes and the selector matches.

![Offline demo showing the payments example, a compact prompt and a simulated reply decoded locally.](assets/chat.gif)

### What the AI provider sees

If you send the prompt, the provider sees how the Service and Pod relate. Your YAML and alias map stay local. Each run uses fresh aliases, shown here in shortened form.

<p align="center">
  <a href="assets/flow.png"><img src="assets/flow.png" width="800" alt="KubeMask recreates the payments example with aliases. If you send the example to an AI provider, KubeMask uses the local alias map to restore names in the reply."></a>
</p>

## Install with Homebrew

The [wonderg/tap](https://github.com/wonderg/homebrew-tap) formula supports macOS and Linux on ARM64 and x86-64. It includes two examples you can try offline.

To upgrade an existing Homebrew installation, run `brew upgrade wonderg/tap/kubemask`. For a new installation, use the following command.

```sh
brew install wonderg/tap/kubemask
```

Check the version and try both examples offline.

```sh
kubemask --version
examples="$(brew --prefix kubemask)/share/kubemask/examples"
sample="$examples/input.yaml"
kubemask inspect "$examples/list.yaml" --diagnose
kubemask ask "$sample"
```

`inspect` reports a [Deployment with zero desired replicas](examples/list.yaml). By default, `ask` explains the [payments example](examples/input.yaml) locally using the names in the file.

```text
Service payments-api in checkout-prod selects no supplied Pods. Pod payments-v2-7d9c6f84b5-k8m2p has release=payments-v2, but the selector requires release=payments-v1. The control changes only this Pod label.
```

The other Pod runs the old release, but the Service cannot select Pods in a different namespace.

For a manual installation, download the [release archives and checksums](https://github.com/wonderg/kubemask/releases/latest).

### Shell completions

KubeMask v0.7.0 and later include shell completions. Run the command for your shell to load them for the current session.

```sh
# Bash
source <(kubemask completion bash)
# Zsh (run autoload -Uz compinit && compinit first if needed)
source <(kubemask completion zsh)
# Fish
kubemask completion fish | source
```

```powershell
# PowerShell
kubemask completion powershell | Out-String | Invoke-Expression
```

Starting with v0.8.1, the shell suggests values for `ask --provider` and `inspect --output` (`-o`) offline. Try typing `kubemask inspect -o j` and pressing Tab to complete `json`.

## Use your own manifests

Pass a rendered YAML or JSON file, or use `-` for stdin. Start with [`inspect`](#inspect-a-service) for a local report. If you use `ask` in a shared terminal, add `--masked` to keep aliases in the answer.

KubeMask builds new examples from selected fields. It cannot sanitize arbitrary YAML, logs or secrets. [Read the privacy limits](SECURITY.md#before-sharing).

### A Service and Pod with different release labels

Save this reduced version of the [payments example](examples/input.yaml) as `payments.yaml`. **Do not deploy this file or the generated examples.**

```yaml
apiVersion: v1
kind: Service
metadata:
  name: payments-api
  namespace: checkout-prod
spec:
  selector:
    app: payments
    release: payments-v1
---
apiVersion: v1
kind: Pod
metadata:
  name: payments-v2-7d9c6f84b5-k8m2p
  namespace: checkout-prod
  labels:
    app: payments
    release: payments-v2
```

Run `ask` to see the mismatch. Use `reproduce` to preview both snapshots, or add `--out` to save them in a new directory.

```sh
kubemask ask payments.yaml
kubemask reproduce payments.yaml --out review
diff -u review/mismatch.yaml review/control.yaml
```

Only one label value changes. Your aliases will differ. Expect `diff` to exit with status 1 when the files differ.

```diff
-    key-a64f3c7b0091-2: value-a64f3c7b0091-3
+    key-a64f3c7b0091-2: value-a64f3c7b0091-2
```

Each snapshot uses a placeholder image for static analysis. The second snapshot is the control. It shows which label change makes the selector match. Before you change a real Service or workload, confirm which Pods the Service should serve.

### Choose a Service and Pod

Starting with v0.8.0, use `kubemask inspect payments.yaml -n checkout-prod` when a manifest omits `metadata.namespace`. The `--namespace` flag also works with stdin. KubeMask rejects the flag if a resource specifies a different namespace or if you use `inspect --live`.

To try this with Homebrew, remove the namespace from the bundled example as you pipe it into KubeMask. The file stays unchanged. Expect zero matches among two Pods.

```sh
list="$(brew --prefix kubemask)/share/kubemask/examples/list.yaml"
sed 's/namespace: lab, //g' "$list" | kubemask inspect -n lab -
```

If the file contains several Services, choose one with `--service namespace/name`.

Starting with v0.8.1, you can omit `--pod` in `ask`, `chat` and `reproduce` when all eligible Pods share one label pattern. KubeMask compares only the keys in the Service selector and selects the first eligible Pod by name. If you set `--max-changes` above 1, you must specify `--pod` even when all eligible Pods share one pattern.

For example, suppose the Service selects `release=payments-v1` and three Pods have `release=payments-v2`. The CLI reports the count on stderr. The fictional example contains one Pod. If you omit `--pod`, `decode` restores the first eligible Pod's real name. If another eligible Pod has `release=payments-v3`, choose a Pod with `--pod namespace/name`. Resource names can appear in shell history.

The `./kubemask` examples use a [local build](#build-from-source). If you installed with Homebrew, use `kubemask` and your own file path.

```sh
./kubemask reproduce examples/input.yaml \
  --service checkout-prod/payments-api \
  --pod checkout-prod/payments-v2-7d9c6f84b5-k8m2p
```

### Missing labels and multiple changes

By default, `ask`, `chat` and `reproduce` allow one differing value.

- To allow a missing key, add `--include-missing`. The first snapshot omits the key. The control adds it.
- To allow up to two changes on a specific Pod, use `--max-changes 2 --pod namespace/name`. The maximum is eight.
- For a mix of missing keys and differing values, combine both options.

KubeMask checks that the saved examples preserve every difference and that the control matches. If any supplied Pod in the Service namespace already matches, KubeMask stops.

## Copy a prompt into a browser chat

`chat` prepares a fictional comparison of a Service selector and Pod labels. `decode` restores recognized aliases in the reply. Both commands work offline. Neither starts an AI client, opens a browser or contacts Kubernetes.

The first `chat` command prints a prompt to stdout. The second creates a compact prompt and a private session with new aliases. Both files need new names. Only the file owner can read them.

```sh
sample="$(brew --prefix kubemask)/share/kubemask/examples/input.yaml"
kubemask chat "$sample"
kubemask chat "$sample" --compact --usage --out prompt.txt --session case.key
```

1. Review `prompt.txt`. **Copy only its contents into the chat.** Keep the original file and `case.key` private.
2. Save the reply as plain text in `answer.txt`.
3. Run `decode` locally. **Keep the decoded text out of chats and shared logs.** It can contain real names and values.

```sh
kubemask decode "$sample" --session case.key --reply answer.txt --usage
```

To paste the reply directly, omit `--reply`. Press Ctrl-D on a new line when you finish. KubeMask restores only complete aliases from this export. It rejects replies with no recognized aliases.

To print the prompt to stdout and keep a session, use `--session` without `--out`.

When `chat --session` reads the manifest from stdin (`-` or `--file -`), it prints a note on stderr. Save the exact bytes you pass to `chat` in a private file, then use that file with `decode`. A fresh export can differ even when it describes the same resources.

Keep the original input byte for byte. When you decode, repeat any `--namespace`, `--service`, `--pod`, `--include-missing` and `--max-changes` options you used. Delete the session when you finish. [Read what the prompt reveals](SECURITY.md#before-sharing).

## Compare prompt sizes and token usage

On the payments sample, `--compact` reduces the prompt from 1,627 to 531 bytes (67%). Use `--usage` to measure your own prompt. Both commands work offline.

```sh
kubemask chat "$sample" --compact --usage
kubemask ask "$sample" --provider codex --compact --usage --max-input-tokens 500
```

| Option | What it does |
| --- | --- |
| `--compact` | Replaces the two YAML snapshots with one row per selector key. Each row shows the fictional key, the required value and the Pod value. A missing value appears as `null`. |
| `--usage` | Prints the exact prompt size in bytes and an estimated input token count to stderr. In compact mode, it compares both formats with the same aliases. On `decode`, it estimates tokens in the cleaned reply before restoring names. |
| `--max-input-tokens` | Rejects a prompt if the estimate exceeds the limit. KubeMask checks before it exports the prompt, looks up credentials or starts a client. It never truncates the comparison. Zero disables the limit. |

Before export, KubeMask reconstructs the mismatch and the matching control from the compact rows. It checks both against the full examples and verifies that repeated values still match. A model may still interpret the formats differently.

Local estimates depend on letters, digits, spaces and punctuation. Actual usage varies with the model's tokenizer, client instructions, chat history and request metadata. **The token limit cannot cap your bill.** For browser chats, KubeMask can only estimate token counts.

With `ask --send --usage`, KubeMask also prints token counts from OpenAI, Anthropic, Gemini, DeepSeek, Ollama, Codex or Claude Code when available. It requests structured output from the CLI clients. If the provider omits usage, KubeMask prints `unavailable`. Cache and reasoning counts can overlap other totals. KubeMask keeps no spending history and does not calculate prices.

## Use your Codex or Claude Code login

KubeMask uses your existing CLI login without an API key. Check it with `codex login status` or `claude auth status`. If necessary, run `codex login` or `claude auth login`.

Use the Homebrew sample or replace `"$sample"` with your YAML path. To preview the prompt without starting the client, omit `--send`.

With `--send`, review the exact fictional prompt before you type `yes`. Add `--masked` if you need to keep real names out of the answer.

```sh
kubemask ask "$sample" --provider codex --send
kubemask ask "$sample" --provider claude --send
```

Omit `--model` to use the client's default model.

KubeMask restores names and label values locally when it recognizes aliases in the reply. **The decoded answer can contain sensitive data.**

[Codex CLI](https://learn.chatgpt.com/docs/non-interactive-mode) and [Claude Code](https://code.claude.com/docs/en/headless) handle sign-in and may send data to their services. Account limits and charges can apply. KubeMask previews only the text it supplies. The client can add instructions, policies and metadata. See [privacy and security](SECURITY.md).

## Direct API and Ollama providers

Preview the destination and request body first. KubeMask makes no network request and reads no API key during the preview.

```sh
./kubemask ask examples/input.yaml --provider ollama --model gemma3:1b
```

If Ollama runs locally with that model installed, add `--send`. Review the new request and type `yes` to send it.

```sh
./kubemask ask examples/input.yaml --provider ollama --model gemma3:1b --send
```

| Provider | API | Credential |
|---|---|---|
| `demo` (default) | Offline selector comparison | None |
| `codex` | Local `codex exec` | Codex CLI sign-in |
| `claude` | Local `claude --print` | Claude Code sign-in |
| `ollama` | [Chat](https://docs.ollama.com/api/chat) at `127.0.0.1:11434` | None |
| `openai` | [Responses](https://developers.openai.com/api/reference/resources/responses/methods/create) with `store: false` | `OPENAI_API_KEY` |
| `anthropic` | [Messages](https://platform.claude.com/docs/en/api/messages/create) | `ANTHROPIC_API_KEY` |
| `gemini` | [Generate content](https://ai.google.dev/gemini-api/docs/generate-content/text-generation) | `GEMINI_API_KEY` |
| `deepseek` | [Chat completion](https://api-docs.deepseek.com/api/create-chat-completion/) with thinking disabled | `DEEPSEEK_API_KEY` |

For a direct OpenAI, Anthropic, Gemini or DeepSeek request, set the corresponding environment variable. The first command previews a DeepSeek request. Run the second only if you want to send it.

```sh
./kubemask ask examples/input.yaml --provider deepseek --model deepseek-flash
./kubemask ask examples/input.yaml --provider deepseek --model deepseek-flash --send
```

`deepseek-v4-pro` is another model ID you can supply with `--model`. Supply a model ID available to your account. KubeMask sends the model ID as supplied. Normal API charges and provider data policies may apply.

The `openai` and `anthropic` APIs use separate credentials from the `codex` and `claude` CLI clients. If you use Ollama, check where your server processes the selected model.

The request contains a fixed question and a fictional comparison. By default, it includes two YAML snapshots and a diagnosis. Compact mode sends rows instead. KubeMask keeps the alias map in memory for one invocation and replaces recognized aliases locally in a single pass.

KubeMask separates the verified result from the model's unverified comments. A model may change a name, omit it or draw the wrong conclusion. Use `--masked` to keep aliases in the answer.

For unattended requests, `--send --yes` skips confirmation. If you use stdin for the manifest, you must supply both flags to send a request. Keep decoded output out of shared logs. KubeMask accepts no custom prompt and saves no provider session. Live inspection cannot send a provider request.

## Inspect a Service

To try `kubectl kubemask inspect` with local files, see the [temporary kubectl plugin guide](https://github.com/wonderg/kubemask/blob/main/docs/kubectl-plugin.md).

Inspection requires v0.3.0 or later. The payments example has zero matches and one Pod with a different label value. The [fictional List](examples/list.yaml) shows a scaled-down Deployment and two equally close candidates.

Run these checks offline from a [source checkout](#build-from-source). KubeMask can check only the objects you supply.

```sh
./kubemask inspect examples/input.yaml
./kubemask inspect examples/list.yaml --output json
```

If you collect your own input, include **all Pods in the namespace**. Filtering by the Service selector excludes the Pods you need to compare.

The next command uses `kubectl` to read from a cluster. It passes the response to KubeMask locally.

```sh
kubectl --context lab -n checkout-prod get services,pods -o json \
  | ./kubemask inspect - --service checkout-prod/payments-api
```

The `v1alpha1` JSON report shows counts and states. It omits resource names, label text, endpoint addresses and owner IDs.

A completed inspection succeeds even for `zero_matches`. In CI, use `--fail-on-zero` to print the report and then return an error for that state.

| Section | How to read it |
| --- | --- |
| `selection` | Possible states are `matched`, `zero_matches`, `selectorless` and `external_name`. A terminal Pod or a Pod pending deletion can match labels without counting as active and ready. Missing readiness means unknown. |
| `candidates` | When no Pod matches, distance counts missing keys and differing values. Extra labels do not affect distance. KubeMask groups Pods with the same differences and observed values. It flags ties. Even one group cannot establish which workload the Service should select. |
| `reproduction` | The default rule allows one differing value. One eligible label pattern gives `available`, even when several Pods share it. Different eligible patterns give `ambiguous`. Missing keys require `--include-missing` when you build an example. |
| `templates` | KubeMask reports Deployment, StatefulSet and DaemonSet template matches separately from live Pods. Check the desired replica count before changing labels. Unknown replica counts and DaemonSets never imply a scale of zero. |
| `endpointSlices` | Shows slice counts and endpoint conditions across address families. KubeMask counts each selected Pod UID once. It distinguishes empty slices, unready entries and missing readiness. |
| `namedPorts` | For each named target, find the Service port by its zero-based index. Check the protocol and how selected Pods resolve the name, including restartable init containers. Slice port counts use the Service port name, protocol and any resolved port number. KubeMask skips numeric targets. |

To count controllers, KubeMask uses owner UIDs and follows the ReplicaSets you supply to their controllers. It counts Pods without a supplied controller separately.

Check the status before you interpret a zero count. In a file, missing optional data appears as `not_supplied`. Live reads distinguish `not_requested`, `unavailable` and a successful query with `no_slices`. These checks do not test network traffic.

### Optional read-only collection

Live inspection requires both `--context` and `--service namespace/name`. Use a trusted kubeconfig and authentication plugins. The local kubectl process can see sensitive Pod fields.

```sh
./kubemask inspect --live --context lab --service checkout-prod/payments-api \
  --workloads --endpoints --events --output json
```

KubeMask uses only `kubectl get` for Kubernetes API requests. Kubernetes uses HTTP `GET` to [read a single object or list a collection](https://kubernetes.io/docs/reference/access-authn-authz/authorization/#request-verb-resource). Kubectl may also read API discovery information.

The [collector](https://github.com/wonderg/kubemask/blob/main/internal/kube/collect.go) needs these permissions in the Service namespace.

| When | Resources | Kubernetes RBAC verb |
| --- | --- | --- |
| Every live inspection | The named Service | `get` |
| Every live inspection | All Pods in that namespace, including near misses | `list` |
| With `--workloads` | Deployments, StatefulSets, DaemonSets and ReplicaSets in `apps` | `list` |
| With `--endpoints` | EndpointSlices in `discovery.k8s.io`, filtered by the Service name label | `list` |
| With `--events` (v0.4.0+) | Warning Events in the namespace, filtered by `type=Warning` | `list` |

KubeMask never requests Secrets, runs commands in Pods or writes to the Kubernetes API. Live inspection prints an aggregate report and cannot send a request to an AI provider. The optional [EKS checks](#optional-amazon-eks-health) also read the local context. Only `--eks-nodegroups` reads individual cluster-scoped Nodes.

If a required read fails, inspection stops. If an optional read fails, KubeMask discards that group of results and reports it as unavailable.

Separate reads can span a rollout. Add `--repeat-after 5s` to repeat the same reads once. Choose a delay from one second to one minute.

The report shows both UTC collection times, the latest counts and any change in the aggregate results. Two Pods can swap places without a change in counts. The latest result determines the exit status.

Each kubectl response can contain up to 32 MiB. Each collection can take up to two minutes. The fields that KubeMask keeps must fit the [input limits](#default-reproduction-case). See [collector privacy](SECURITY.md#live-inspection).

### Inspect Warning Events

To investigate unavailable Pods, run `kubemask inspect --live --context lab --service checkout-prod/payments-api --events`. Without `--events`, KubeMask skips the Event request and omits the section.

Each collection adds one paginated list with `kubectl get events --field-selector=type=Warning`. The local process can see warnings for the entire namespace. KubeMask checks the namespace, kind, name and UID of each Event reference.

- With `--events`, KubeMask counts warnings for the Service and the Pods it currently selects.
- With `--workloads`, it also counts warnings for Deployments, StatefulSets, DaemonSets and ReplicaSets whose Pod templates match the selector. If the `--workloads` read fails, only Service and Pod warnings count. Check the template status separately.
- For a selectorless or ExternalName Service, KubeMask counts only the Service's own warnings.

```json
{"events":{"status":"observed","warnings":3,"reasons":{"FailedScheduling":1,"Unhealthy":2}}}
```

This example shows three related Warning records. Each Event counts once, even if Kubernetes groups repeated occurrences. KubeMask recognizes reasons such as `FailedMount`, `FailedCreate`, `FailedAttachVolume` and `BackOff`. It groups unrecognized reasons under `Other` and omits Event messages, notes and object references. A generic `Failed` or `BackOff` alone cannot identify an image pull failure.

| Status | Meaning |
| --- | --- |
| `observed` | KubeMask found at least one related Warning record. |
| `no_warnings` | The list succeeded and contained no related warnings. Events can expire. The current selection excludes deleted Pods. |
| `unavailable` | The read failed or returned an incomplete or invalid list. Check permission to list Events in the namespace. Other results remain usable. |

`--repeat-after` compares aggregate counts and reasons. Changes to a single Event's message or occurrence count do not affect that summary.

### Diagnose backend health

In v0.5.0+, `--diagnose` checks regular and init containers in active Pods that match the Service. It uses the same Pod data as inspection.

From a source checkout, run `./kubemask inspect examples/list.yaml --diagnose`. With Homebrew, try the same example offline from any directory.

```sh
kubemask inspect "$(brew --prefix kubemask)/share/kubemask/examples/list.yaml" --diagnose
```

To read from a cluster, choose a context and Service.

```sh
kubemask inspect --live --context lab --service checkout-prod/payments-api \
  --diagnose --workloads --endpoints --events -o json
```

For Deployment progress, add `--workloads`. Use `--endpoints` for endpoint readiness and `--events` for related warnings.

Check `diagnosis.regular` and `diagnosis.init` for container counts, readiness, restarts and reasons for waiting or termination. KubeMask reports missing status separately from unknown readiness.

A Pod with two waiting containers adds two container observations but only one to `affectedPods`. That count includes Pods with waiting containers during startup or current failed terminations. Successful init completion, past terminations and restart history alone do not count. A previous `OOMKilled` describes a past failure. Check the current status before you infer memory pressure.

`findings` lists direct symptoms first, then supporting observations. Each finding suggests a read-only check. KubeMask flags a stalled Deployment only when the controller observes the current generation and reports `Progressing=False` with `ProgressDeadlineExceeded`.

The report includes a local privacy summary. Omit the diagnostic flags to keep the original output. These flags do not change exit policies.

### Optional Amazon EKS health

Use a trusted AWS CLI with existing credentials. Only `--eks` enables EKS diagnostics. It also enables Pod diagnosis and requires an explicit profile, Region and cluster. A kubeconfig plugin may still use AWS to authenticate ordinary Kubernetes reads.

```sh
kubemask inspect --live --context lab --service checkout-prod/payments-api \
  --eks --aws-profile example --aws-region us-east-1 --eks-cluster lab
```

KubeMask runs `kubectl config view --minify` locally to compare the context's HTTPS server with the EKS endpoint. If the URLs differ, KubeMask omits AWS findings. This includes alternate proxy URLs. KubeMask leaves kubeconfig unchanged and never scans accounts or Regions. You don't need to install or create anything in the cluster.

| Check | Additional read access | If the data is missing |
| --- | --- | --- |
| Cluster | `eks:DescribeCluster` | KubeMask keeps the Kubernetes results and skips the remaining EKS reads. |
| Managed VPC CNI, CoreDNS, kube-proxy and EBS CSI | `eks:ListAddons`, `eks:DescribeAddon` | Check the read status. `not_managed` means only that the complete list of managed add-ons omitted this add-on. |
| Optional `--eks-nodegroups` | Kubernetes `get` on individual Nodes, then `eks:DescribeNodegroup` for linked managed groups | KubeMask reports missing mappings or access. It never infers a group for an unassigned Pod. |

Each inspection can read up to two pages of add-ons, four add-on descriptions, six distinct assigned Nodes and four managed groups. The `eks.amazonaws.com/nodegroup` label links Nodes to groups. EKS checks have a separate 60-second limit. Each command has a 12-second limit and a 2 MiB response limit. A repeat inspection repeats these reads.

Before you interpret the counts, check for `limited`, `unmapped`, `denied`, `expired`, `invalid_token`, `authentication_failed`, `timeout` or `unavailable`. For an invalid token, check the selected profile and its validity in that Region.

The infrastructure section shows only fixed health categories and issue counts. Unknown issue codes appear as `Other`. If you see a degraded VPC CNI add-on alongside a Pod sandbox warning, investigate networking. Those observations alone do not prove subnet exhaustion.

## Default reproduction case

A core `v1` Service must have a nonempty selector and match zero supplied Pods in its namespace. One candidate Pod must have all the required keys and exactly one differing value.

- Give each Service and Pod an explicit name and namespace. If a file or stdin omits `metadata.namespace`, supply it with `--namespace` (`-n`). KubeMask rejects a namespace that conflicts with the manifest. Omit this flag with `inspect --live`.
- KubeMask compares only the Pods you supply, even if the input includes Deployments. For other workload data, use `inspect`.
- Separate rendered documents with `---`. You can also use a v1 List or a typed list of a supported resource.
- KubeMask rejects nested lists, continuation tokens and conflicting item types. It also rejects anchors, aliases, duplicate keys and explicit YAML tags. Quote numeric and boolean-like label values.
- Each input can contain up to 4 MiB, 1,024 documents and 1,024 objects after list expansion. Each label or selector map that KubeMask checks can contain up to 128 entries.

KubeMask builds new objects without the original comments, extra resources, images, annotations, ports or environment variables. It reads both snapshots back and checks the [selector semantics](https://kubernetes.io/docs/concepts/overview/working-with-objects/labels/#label-selectors). It stops if the input is ambiguous or a check fails. The [privacy guide](SECURITY.md) explains what remains visible.

## Verify your installation

Since v0.2.0, each [release](https://github.com/wonderg/kubemask/releases/latest) includes signed build provenance, checksums and a CycloneDX inventory of linked Go modules. Before publication, CI verifies the signatures on pinned upstream commits and checks the module contents.

Use the tag for the version you installed.

```sh
gh attestation verify "$(command -v kubemask)" --repo wonderg/kubemask \
  --signer-workflow wonderg/kubemask/.github/workflows/ci.yml \
  --source-ref refs/tags/v0.8.1 --deny-self-hosted-runners
```

The [verification guide](SECURITY.md#verify-a-release) explains how to check the archives and what each check covers.

## Build from source

Use [Go](https://go.dev/dl/) 1.27.5 or newer. To install just the CLI, run `go install github.com/wonderg/kubemask/cmd/kubemask@latest`.

```sh
git clone https://github.com/wonderg/kubemask.git
cd kubemask
go build -o kubemask ./cmd/kubemask
./kubemask ask examples/input.yaml
```

Run `./kubemask version` to include the Git revision and whether the checkout had local changes at build time in a bug report. If the build has no Git metadata, it prints just the release version. Use `--version` for the one-line release version.

To compare the two snapshots from the source checkout, use a new output directory.

```sh
./kubemask reproduce examples/input.yaml --out review
diff -u review/mismatch.yaml review/control.yaml
```

## Use the Go library

Use [`kubemask.Inspect`](https://pkg.go.dev/github.com/wonderg/kubemask/pkg/kubemask#Inspect) for a local Service report. Call `kubemask.Diagnose` to include container and rollout health. Both accept a reader and a Service name such as `namespace/service`. If the input contains one Service, you can pass an empty string.

If the manifest omits `metadata.namespace`, use `kubemask.InspectWith` or `kubemask.DiagnoseWith`. Pass the reader and `kubemask.Options{Namespace: "lab"}` to use the `lab` namespace.

For a Service selector mismatch, `kubemask.Reproduce` creates a fictional example and a matching control. Keep the decoded explanation private.

```go
import "github.com/wonderg/kubemask/pkg/kubemask"

// input is an io.Reader containing rendered YAML.
pair, err := kubemask.Reproduce(input, kubemask.Options{})
if err != nil {
    return err
}
// pair.Mismatch and pair.Control contain the fictional YAML.
// Decode locally, using the same Example that created the aliases.
fmt.Println(pair.Decode(pair.Explanation()))
```

To allow missing labels and up to two changes, specify the Pod in `options`. Call `kubemask.ReproduceWith(reader, options, kubemask.Changes{IncludeMissing: true, MaxChanges: 2})`.

## Report a bug or request a feature

[Search existing issues](https://github.com/wonderg/kubemask/issues) or [open an issue](https://github.com/wonderg/kubemask/issues/new). For a bug, include the KubeMask version, the command you ran with fictional data, what you expected and what happened. For a feature request, describe the task you want to complete.

Keep real manifests, session files and decoded answers private. [Report security concerns privately](SECURITY.md#reporting-a-problem). To contribute a fix, see the [contributor guide](CONTRIBUTING.md).

[Changelog](CHANGELOG.md) · [Contributing](CONTRIBUTING.md) · [Privacy and security](SECURITY.md) · [Apache 2.0](LICENSE)

⭐ If KubeMask helps you keep production data private, consider giving it a star. It helps other developers discover the project.
