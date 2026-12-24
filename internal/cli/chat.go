package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
	"github.com/wonderg/kubemask/internal/provider"
	"github.com/wonderg/kubemask/pkg/kubemask"
)

type promptOptions struct {
	compact, usage bool
	budget         int
}

func (p *promptOptions) flags(c *cobra.Command) {
	f := c.Flags()
	f.BoolVar(&p.compact, "compact", false, "use a verified selector comparison instead of two YAML snapshots")
	f.BoolVar(&p.usage, "usage", false, "report prompt size, estimated tokens and available usage on stderr")
	f.IntVar(&p.budget, "max-input-tokens", 0, "refuse prompts above this local estimate (0 disables)")
}

func (p promptOptions) build(cmd *cobra.Command, x kubemask.Example) (provider.Prompt, error) {
	if p.budget < 0 {
		return provider.Prompt{}, errors.New("use a nonnegative input budget")
	}
	prompt, err := provider.BuildPrompt(x, p.compact)
	if err != nil {
		return provider.Prompt{}, err
	}
	if p.usage {
		if _, err := fmt.Fprintln(cmd.ErrOrStderr(), prompt.Stats()); err != nil {
			return provider.Prompt{}, err
		}
	}
	if p.budget > 0 && provider.Estimate(prompt.Text()) > p.budget {
		if p.compact {
			return provider.Prompt{}, errors.New("estimated compact prompt exceeds input budget, increase --max-input-tokens")
		}
		return provider.Prompt{}, errors.New("estimated prompt exceeds input budget, try --compact or increase --max-input-tokens")
	}
	return prompt, nil
}

func chatCommands(root *cobra.Command, file *string, opts *kubemask.Options, changes *kubemask.Changes) {
	var format promptOptions
	var output, session, reply string
	var replyUsage bool
	const chatExample = `  dir=$(mktemp -d)
  kubemask chat examples/input.yaml --session "$dir/case.key" --out "$dir/prompt.txt"`
	chat := &cobra.Command{
		Use:     "chat [FILE]",
		Short:   "Prepare a fictional Service and Pod comparison for an AI chat",
		Example: chatExample,
		Args:    cobra.MaximumNArgs(1),
	}
	decode := &cobra.Command{
		Use:   "decode [FILE]",
		Short: "Restore original names in a chat reply using a private local session",
		Example: chatExample + `
  # Use the fictional comparison as an offline reply.
  grep '^Service ' "$dir/prompt.txt" > "$dir/reply.txt"
  kubemask decode examples/input.yaml --session "$dir/case.key" --reply "$dir/reply.txt"`,
		Args: cobra.MaximumNArgs(1),
	}
	format.flags(chat)
	chat.Flags().StringVarP(&output, "out", "o", "", "write the prompt to a new file (default stdout)")
	chat.Flags().StringVar(&session, "session", "", "create a private local session file; saving it enables later decoding with decode --session. For stdin, keep the same manifest bytes in a private file")
	decode.Flags().StringVar(&session, "session", "", "required private local session file created by chat --session for the same input")
	decode.Flags().BoolVar(&replyUsage, "usage", false, "estimate the reply size before restoring names, on stderr")
	decode.Flags().StringVar(&reply, "reply", "-", "reply file or - for stdin")
	for _, c := range []*cobra.Command{chat, decode} {
		changeFlags(c, changes)
		c.RunE = func(cmd *cobra.Command, args []string) error {
			if changes.MaxChanges < 1 {
				return errors.New("use at least one change")
			}
			filename, err := inputFile(*file, args)
			if err != nil {
				return err
			}
			if session == "-" {
				return errors.New("use a private file for --session")
			}
			if cmd == decode && (session == "" || filename == "-" && reply == "-") {
				return errors.New("decode needs --session and separate sources for the manifest and reply")
			}
			in, closeInput, err := openInput(filename, cmd.InOrStdin())
			if err != nil {
				return err
			}
			defer closeInput()
			if cmd == decode {
				return decodeReply(cmd, in, *opts, *changes, session, reply, replyUsage)
			}
			x, key, err := kubemask.NewChat(in, *opts, *changes)
			if err != nil {
				return err
			}
			reportSharedPattern(cmd, x)
			prompt, err := format.build(cmd, x)
			if err != nil {
				return err
			}
			if output != "" && output != "-" {
				if err := checkPromptOutput(output, session); err != nil {
					return err
				}
			}
			if session != "" {
				if err := writePrivate(session, key); err != nil {
					return err
				}
				if filename == "-" {
					_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "Note: chat read the manifest from stdin. Keep the same manifest bytes in a private file for decode.")
				}
			}
			if output != "" && output != "-" {
				return writePrivate(output, []byte(prompt.Text()))
			}
			_, err = io.WriteString(cmd.OutOrStdout(), prompt.Text())
			return err
		}
		root.AddCommand(c)
	}
}

func checkPromptOutput(output, session string) error {
	if output == session {
		return errors.New("choose a new prompt file separate from the local session")
	}
	if info, err := os.Stat(filepath.Dir(output)); err != nil || !info.IsDir() {
		return errors.New("prompt output directory does not exist")
	}
	if _, err := os.Lstat(output); !os.IsNotExist(err) {
		return errors.New("choose a new prompt file separate from the local session")
	}
	return nil
}

func writePrivate(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("cannot create private output, choose a new file")
	}
	return writeAndClose(f, data)
}

func writeAndClose(f *os.File, data []byte) error {
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		return errors.New("cannot write private output")
	}
	return nil
}

var errSessionFile = errors.New("use the original private session file with owner-only permissions")

func readSession(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, errSessionFile
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errSessionFile
	}
	return readAndClose(f)
}

func readAndClose(f *os.File) ([]byte, error) {
	data, readErr := io.ReadAll(io.LimitReader(f, 128))
	closeErr := f.Close()
	if readErr != nil || closeErr != nil {
		return nil, errSessionFile
	}
	return data, nil
}

func decodeReply(cmd *cobra.Command, in io.Reader, opts kubemask.Options, changes kubemask.Changes, path, reply string, usage bool) error {
	data, err := readSession(path)
	if err != nil {
		return err
	}
	x, err := kubemask.ResumeChat(in, opts, changes, data)
	if err != nil {
		return err
	}
	if reply == path {
		return errors.New("choose a reply separate from the session")
	}
	source := cmd.InOrStdin()
	if reply != "-" {
		answer, err := os.Open(reply)
		if err != nil {
			return errors.New("cannot open reply file")
		}
		defer func() { _ = answer.Close() }()
		source = answer
	}
	text, err := provider.ReadReply(source)
	if err != nil {
		return err
	}
	restored := x.Decode(text)
	if restored == text {
		return errors.New("no complete aliases from this session found in the reply")
	}
	reportSharedPattern(cmd, x)
	if usage {
		if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "Reply  %d bytes, estimated output=%d tokens\n", len(text), provider.Estimate(text)); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), restored)
	return err
}
