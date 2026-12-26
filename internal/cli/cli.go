// Package cli contains KubeMask's command line and I/O boundaries.
package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/spf13/cobra"
	"github.com/wonderg/kubemask/internal/provider"
	"github.com/wonderg/kubemask/pkg/kubemask"
)

type environment struct {
	getenv    func(string) string
	transport http.RoundTripper
	buildInfo *debug.BuildInfo
}

// New returns the command tree. All subcommands default to offline operation.
func New() *cobra.Command {
	buildInfo, _ := debug.ReadBuildInfo()
	return newCommand(environment{getenv: os.Getenv, buildInfo: buildInfo})
}

func newCommand(env environment) *cobra.Command {
	const summary = "KubeMask is your privacy layer between AI assistants and Kubernetes."
	root := &cobra.Command{
		Use:   "kubemask",
		Short: summary,
		Long: summary + `

KubeMask works offline by default. Inspect Services and workload health
locally. Only inspect --live reads from a Kubernetes cluster.

For AI help with a Service selector mismatch, KubeMask builds a fictional
example. Your production YAML stays local. Use chat to export a prompt.
Only ask --send contacts an AI provider.`,
		SilenceUsage: true, SilenceErrors: true, Version: "0.8.0",
	}
	var opts kubemask.Options
	var file string
	root.PersistentFlags().StringVar(&opts.Service, "service", "", "Service as namespace/name (infer when unique)")
	root.PersistentFlags().StringVar(&opts.Pod, "pod", "", "Pod as namespace/name (first by name for one eligible label pattern)")
	root.PersistentFlags().StringVarP(&opts.Namespace, "namespace", "n", "", "default namespace for manifests without metadata.namespace")
	root.PersistentFlags().StringVarP(&file, "file", "f", "", "rendered YAML or JSON file or - for stdin")
	var changes kubemask.Changes
	var outDir string
	var name, model string
	var send, yes, masked bool
	reproduce := &cobra.Command{
		Use: "reproduce [FILE]", Short: "Preview or save two fictional YAML examples of a Service and Pod",
		Example: "  kubemask reproduce examples/input.yaml",
		Args:    cobra.MaximumNArgs(1),
	}
	reproduce.Flags().StringVarP(&outDir, "out", "o", "", "write mismatch.yaml and control.yaml into this new directory")
	ask := &cobra.Command{
		Use: "ask [FILE]", Short: "Explain a Service selector mismatch locally or with AI",
		Long: `By default, ask explains a Service selector mismatch locally in demo mode.
Use --masked to keep the original names and label values out of the answer.

Choose a non-demo --provider to use --compact, --usage, --model, --send
or a nonzero --max-input-tokens. A limit of 0 disables the token budget.

KubeMask previews provider requests by default. Use --send to send the
request after confirmation. Add --yes to skip confirmation.`,
		Example: "  kubemask ask examples/input.yaml",
		Args:    cobra.MaximumNArgs(1),
	}
	choiceFlag(ask, &name, "provider", "", "demo", "codex", "claude", "openai", "anthropic", "gemini", "deepseek", "ollama")
	ask.Flags().StringVar(&model, "model", "", "provider model ID (optional for codex and claude)")
	ask.Flags().BoolVar(&send, "send", false, "preview and confirm sending the fictional examples")
	ask.Flags().BoolVar(&yes, "yes", false, "with --send, skip interactive confirmation")
	ask.Flags().BoolVar(&masked, "masked", false, "leave fictional names in the answer")
	var format promptOptions
	format.flags(ask)
	changeFlags(ask, &changes)
	changeFlags(reproduce, &changes)
	chatCommands(root, &file, &opts, &changes)
	run := func(cmd *cobra.Command, args []string) error {
		file, err := inputFile(file, args)
		if err != nil {
			return err
		}
		if changes.MaxChanges < 1 {
			return errors.New("use at least one change")
		}
		if yes && !send {
			return errors.New("--yes requires --send")
		}
		if name == "demo" && format != (promptOptions{}) {
			return errors.New("choose a provider for prompt options, or use chat for manual export")
		}
		if name == "demo" && (send || model != "") {
			return errors.New("demo mode uses no provider: omit --send and --model")
		}
		if file == "-" && send && !yes {
			return errors.New("interactive confirmation needs a manifest file, or use --send --yes with stdin")
		}
		input, closeInput, err := openInput(file, cmd.InOrStdin())
		if err != nil {
			return err
		}
		defer closeInput()
		x, err := kubemask.ReproduceWith(input, opts, changes)
		if err != nil {
			return err
		}
		reportSharedPattern(cmd, x)
		out := cmd.OutOrStdout()
		if cmd == reproduce {
			if outDir != "" {
				if err := save(outDir, x); err != nil {
					return err
				}
				_, err = fmt.Fprintln(out, "Saved mismatch.yaml and control.yaml. Review both before sharing.")
				return err
			}
			_, err = fmt.Fprintf(out, "# mismatch.yaml (0 matches)\n%s\n# --- separate file ---\n# control.yaml (1 match)\n%s", x.Mismatch, x.Control)
			return err
		}
		answer := x.Explanation()
		if name != "demo" {
			p, err := format.build(cmd, x)
			if err != nil {
				return err
			}
			request, err := p.Prepare(name, model)
			if err != nil {
				return err
			}
			if !send {
				_, err = fmt.Fprintln(out, "Preview only. Nothing sent.\n"+request.Preview())
				return err
			}
			if !yes {
				if _, err = fmt.Fprintf(cmd.ErrOrStderr(), "%s\nSend this request? Type yes to proceed: ", request.Preview()); err != nil {
					return err
				}
				line, err := bufio.NewReader(io.LimitReader(cmd.InOrStdin(), 32)).ReadString('\n')
				if err != nil || strings.TrimSpace(line) != "yes" {
					return errors.New("cancelled: nothing sent")
				}
			}
			var usage *provider.Usage
			if format.usage {
				usage = &provider.Usage{}
			}
			commentary, err := request.SendWithUsage(cmd.Context(), env.getenv, env.transport, usage)
			if err != nil {
				return err
			}
			if usage != nil {
				if _, err := fmt.Fprintln(cmd.ErrOrStderr(), "Reported tokens ", usage.String()); err != nil {
					return err
				}
			}
			answer = "Verified locally\n" + answer + "\n\nModel commentary (unverified)\n" + commentary
		}
		if !masked {
			answer = x.Decode(answer)
		}
		_, err = fmt.Fprintln(out, answer)
		return err
	}
	ask.RunE = run
	reproduce.RunE = run
	root.AddCommand(ask, reproduce, inspectCommand(&file, &opts), versionCommand(env.buildInfo))
	return root
}

// choiceFlag uses the first choice as the default and the same list for help and completion.
func choiceFlag(cmd *cobra.Command, target *string, name, shorthand string, choices ...string) {
	last := len(choices) - 1
	usage := strings.Join(choices[:last], ", ") + " or " + choices[last]
	cmd.Flags().StringVarP(target, name, shorthand, choices[0], usage)
	err := cmd.RegisterFlagCompletionFunc(name, func(_ *cobra.Command, _ []string, prefix string) ([]string, cobra.ShellCompDirective) {
		var matches []string
		for _, choice := range choices {
			if strings.HasPrefix(choice, prefix) {
				matches = append(matches, choice)
			}
		}
		return matches, cobra.ShellCompDirectiveNoFileComp
	})
	if err != nil {
		panic(err) // A missing or duplicate flag is a command setup error.
	}
}

func versionCommand(buildInfo *debug.BuildInfo) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Show the version and available source revision",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root := cmd.Root()
			output := fmt.Sprintf("%s version %s\n", root.Name(), root.Version)
			if buildInfo != nil {
				for _, setting := range buildInfo.Settings {
					switch setting.Key {
					case "vcs.revision":
						output += "VCS revision: " + setting.Value + "\n"
					case "vcs.modified":
						output += "VCS modified: " + setting.Value + "\n"
					}
				}
			}
			_, err := io.WriteString(cmd.OutOrStdout(), output)
			return err
		},
	}
}

// A new private directory avoids mixing examples with source manifests.
func save(dir string, x kubemask.Example) error {
	if err := os.Mkdir(dir, 0700); err != nil {
		return errors.New("cannot create output: choose a new directory under an existing parent")
	}
	files := []struct{ name, content string }{{"mismatch.yaml", x.Mismatch}, {"control.yaml", x.Control}}
	for _, item := range files {
		f, err := os.OpenFile(filepath.Join(dir, item.name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return errors.New("cannot create output file")
		}
		_, writeErr := io.WriteString(f, item.content)
		closeErr := f.Close()
		if writeErr != nil || closeErr != nil {
			return errors.New("cannot write output file")
		}
	}
	return nil
}

// Keep the count out of prompts, fictional YAML and decoded reply text.
func reportSharedPattern(cmd *cobra.Command, x kubemask.Example) {
	if n := x.RepresentedPods(); n > 1 {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "%d Pods share this label pattern. The example uses one of them.\n", n)
	}
}

func changeFlags(cmd *cobra.Command, changes *kubemask.Changes) {
	cmd.Flags().BoolVar(&changes.IncludeMissing, "include-missing", false, "allow absent selector keys in the mismatch")
	cmd.Flags().IntVar(&changes.MaxChanges, "max-changes", 1, "allow up to 8 labels with an explicit --pod")
}
