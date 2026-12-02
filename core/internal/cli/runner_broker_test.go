package cli

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBrokerJSONInput(t *testing.T) {
	// A realistic payload larger than Linux's per-argument limit.
	large := `{"bundleBase64":"` + strings.Repeat("YQ==", 220000) + `"}`
	path := filepath.Join(t.TempDir(), "request.json")
	if err := os.WriteFile(path, []byte(large), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, stdin, want, wantErr string
		args                       []string
	}{
		{name: "default", args: []string{"git.read"}, want: `{}`},
		{name: "positional", args: []string{"git.read", `{"branch":"main"}`}, want: `{"branch":"main"}`},
		{name: "large stdin", args: []string{"git.push", "--json-file", "-"}, stdin: large, want: large},
		{name: "large file", args: []string{"git.push", "--json-file", path}, want: large},
		{name: "conflict", args: []string{"git.push", `{}`, "--json-file", path}, wantErr: "not both"},
		{name: "empty path", args: []string{"git.push", "--json-file="}, wantErr: "requires a path"},
		{name: "missing file", args: []string{"git.push", "--json-file", path + ".missing"}, wantErr: "read broker JSON"},
		{name: "malformed positional", args: []string{"git.push", `{"x":`}, wantErr: "invalid JSON"},
		{name: "malformed stdin", args: []string{"git.push", "--json-file", "-"}, stdin: `{"x":`, wantErr: "invalid JSON"},
		{name: "empty stdin", args: []string{"git.push", "--json-file", "-"}, wantErr: "invalid JSON"},
		{name: "multiple values", args: []string{"git.push", "--json-file", "-"}, stdin: `{} {}`, wantErr: "invalid JSON"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd, _, err := newRunnerCmd().Find([]string{"broker"})
			if err != nil {
				t.Fatal(err)
			}
			cmd.SetIn(strings.NewReader(tc.stdin))
			if err := cmd.ParseFlags(tc.args); err != nil {
				t.Fatal(err)
			}
			got, err := readBrokerJSON(cmd, cmd.Flags().Args())
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("want error %q, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil || string(got) != tc.want {
				t.Fatalf("unexpected result: length=%d, err=%v", len(got), err)
			}
		})
	}
}

type brokerInputReader struct {
	n   int
	err error
}

func (r *brokerInputReader) Read(p []byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	for i := range p {
		p[i] = ' '
	}
	r.n += len(p)
	return len(p), nil
}

func TestBrokerJSONBoundsAndReadErrors(t *testing.T) {
	for _, readErr := range []error{nil, errors.New("input interrupted")} {
		cmd, _, _ := newRunnerCmd().Find([]string{"broker"})
		if err := cmd.ParseFlags([]string{"git.push", "--json-file", "-"}); err != nil {
			t.Fatal(err)
		}
		input := &brokerInputReader{err: readErr}
		cmd.SetIn(input)
		_, err := readBrokerJSON(cmd, cmd.Flags().Args())
		if readErr != nil {
			if !errors.Is(err, readErr) {
				t.Fatalf("lost read error: %v", err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "exceeds 90 MiB") || input.n != maxBrokerJSONBytes+1 {
			t.Fatalf("input not bounded: read=%d, err=%v", input.n, err)
		}
	}
}

func TestBrokerCommandRejectsConflictingInputBeforeRPC(t *testing.T) {
	cmd := newRunnerCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"broker", "git.push", `{}`, "--json-file", "-"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "not both") {
		t.Fatalf("expected input conflict before RPC, got %v", err)
	}
}
