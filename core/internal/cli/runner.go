package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/Gerc0g/dotfiles/core/agentconfig"
	"github.com/Gerc0g/dotfiles/core/runner"
	"github.com/spf13/cobra"
)

func newRunnerCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "runner", Short: "Изолированные серверные задачи Codex"}
	var directory, preset, sessionOptions string
	start := &cobra.Command{Use: "app-server", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		var options []agentconfig.SessionOptions
		if cmd.Flags().Changed("session-options") {
			parsed, err := agentconfig.ParseSessionOptions(sessionOptions)
			if err != nil {
				return err
			}
			options = append(options, parsed)
		}
		return runner.Run(ctx, directory, preset, cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr(), options...)
	}}
	start.Flags().StringVar(&directory, "directory", "", "Registered workspace directory")
	start.Flags().StringVar(&preset, "preset", "work", "work, research or ordinary")
	start.Flags().StringVar(&sessionOptions, "session-options", "", "Typed non-secret per-session preferences (JSON)")
	var inspectDirectory, inspectPreset, inspectSessionOptions string
	inspect := &cobra.Command{Use: "resolve", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		b, e := runner.Resolve(inspectDirectory, inspectPreset)
		if e != nil {
			return e
		}
		if cmd.Flags().Changed("session-options") {
			parsed, err := agentconfig.ParseSessionOptions(inspectSessionOptions)
			if err != nil {
				return err
			}
			if _, err = agentconfig.SessionEffectiveFor(b.Preset, parsed); err != nil {
				return err
			}
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(b)
	}}
	inspect.Flags().StringVar(&inspectDirectory, "directory", "", "Registered workspace directory")
	inspect.Flags().StringVar(&inspectPreset, "preset", "work", "work, research or ordinary")
	inspect.Flags().StringVar(&inspectSessionOptions, "session-options", "", "Typed non-secret per-session preferences (JSON)")
	inside := &cobra.Command{Use: "inside", Hidden: true, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		return runner.Inside(ctx, cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr())
	}}
	broker := &cobra.Command{Use: "broker OPERATION [JSON]", Args: cobra.RangeArgs(1, 2), RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := readBrokerJSON(cmd, args)
		if err != nil {
			return err
		}
		result, e := runner.Broker(cmd.Context(), args[0], raw)
		if e != nil {
			return e
		}
		_, e = fmt.Fprintln(cmd.OutOrStdout(), string(result))
		return e
	}}
	broker.Flags().String("json-file", "", "Read JSON arguments from a file, or - for stdin (instead of positional JSON)")
	status := &cobra.Command{Use: "status", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		s, e := runner.List()
		if e != nil {
			return e
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(s)
	}}
	cmd.AddCommand(start, inspect, inside, broker, status)
	return cmd
}

// Leave room for the RPC envelope under the broker's 96 MiB request limit.
// This accommodates a base64-encoded 64 MiB Git bundle without using argv.
const maxBrokerJSONBytes = 90 << 20

func readBrokerJSON(cmd *cobra.Command, args []string) (json.RawMessage, error) {
	var input io.Reader = strings.NewReader(`{}`)
	if cmd.Flags().Changed("json-file") {
		if len(args) == 2 {
			return nil, fmt.Errorf("use either positional JSON or --json-file, not both")
		}
		path, err := cmd.Flags().GetString("json-file")
		if err != nil {
			return nil, err
		}
		if path == "" {
			return nil, fmt.Errorf("--json-file requires a path or - for stdin")
		}
		if path == "-" {
			input = cmd.InOrStdin()
		} else {
			file, err := os.Open(path)
			if err != nil {
				return nil, fmt.Errorf("read broker JSON: %w", err)
			}
			defer file.Close()
			input = file
		}
	} else if len(args) == 2 {
		input = strings.NewReader(args[1])
	}
	raw, err := io.ReadAll(io.LimitReader(input, maxBrokerJSONBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read broker JSON: %w", err)
	}
	if len(raw) > maxBrokerJSONBytes {
		return nil, fmt.Errorf("broker JSON exceeds 90 MiB limit")
	}
	if !json.Valid(raw) {
		return nil, fmt.Errorf("invalid JSON")
	}
	return json.RawMessage(raw), nil
}
