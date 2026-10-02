package agentconfig

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"time"
)

// ModelInfo is one non-secret catalog entry advertised by the pinned Codex
// app-server. Only identifiers and reasoning effort levels cross this boundary.
type ModelInfo struct {
	ID          string   `json:"id"`
	DisplayName string   `json:"displayName,omitempty"`
	Efforts     []string `json:"efforts"`
}

// codexServer is a bounded JSONL client session with the pinned Codex
// app-server. It never mutates the active server login: auth is copied into a
// private home and the environment is scrubbed of host credentials.
type codexServer struct {
	input   io.WriteCloser
	encoder *json.Encoder
	scanner *bufio.Scanner
	process *os.Process
	cancel  context.CancelFunc
	wait    func() error
}

// launchCodexServer resolves the pinned binary, copies the server auth file
// into the private home and starts `codex app-server` over stdio. workdir hosts
// the process; home becomes CODEX_HOME.
func launchCodexServer(workdir, home string) (*codexServer, error) {
	userHome, _ := os.UserHomeDir()
	authHome := os.Getenv("HQ_CODEX_AUTH_HOME")
	if authHome == "" {
		authHome = filepath.Join(userHome, ".codex")
	}
	authFile := os.Getenv("HQ_CODEX_AUTH_FILE")
	if authFile == "" {
		authFile = filepath.Join(authHome, "auth.json")
	}
	if raw, e := os.ReadFile(authFile); e == nil {
		if e = os.WriteFile(filepath.Join(home, "auth.json"), raw, 0600); e != nil {
			return nil, e
		}
	} else if !os.IsNotExist(e) {
		return nil, errors.New("HQ_CODEX_AUTH_UNAVAILABLE")
	}
	binary := os.Getenv("HQ_CODEX_BINARY")
	if binary == "" {
		binary = filepath.Join(userHome, ".happier/tools/providers/codex/current/bin/codex")
	}
	if !filepath.IsAbs(binary) {
		return nil, errors.New("HQ_CODEX_EXECUTABLE_INVALID")
	}
	// This is a bounded read-only diagnostic, not a session lease. No model
	// turn runs here.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	cmd := exec.CommandContext(ctx, binary, "app-server", "--listen", "stdio://")
	cmd.Dir = workdir
	cmd.Env = []string{"HOME=" + workdir, "CODEX_HOME=" + home, "PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8"}
	input, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	cmd.Stderr = io.Discard
	if err = cmd.Start(); err != nil {
		cancel()
		return nil, errors.New("HQ_CODEX_UNAVAILABLE")
	}
	server := &codexServer{input: input, encoder: json.NewEncoder(input), scanner: bufio.NewScanner(output), process: cmd.Process, cancel: cancel, wait: cmd.Wait}
	server.scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	return server, nil
}

func (s *codexServer) Close() {
	s.input.Close()
	_ = s.process.Kill()
	_ = s.wait()
	s.cancel()
}

func (s *codexServer) request(id int, method string, params any) (map[string]any, error) {
	if err := s.encoder.Encode(map[string]any{"id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	for s.scanner.Scan() {
		var message struct {
			ID     int             `json:"id"`
			Result map[string]any  `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if json.Unmarshal(s.scanner.Bytes(), &message) != nil || message.ID != id {
			continue
		}
		if len(message.Error) > 0 && string(message.Error) != "null" {
			return nil, errors.New("HQ_CODEX_CONFIG_REJECTED")
		}
		return message.Result, nil
	}
	return nil, errors.New("HQ_CODEX_CHECK_FAILED")
}

func (s *codexServer) handshake() error {
	if _, err := s.request(1, "initialize", map[string]any{"clientInfo": map[string]any{"name": "hq", "version": "1"}, "capabilities": map[string]any{"experimentalApi": true}}); err != nil {
		return err
	}
	if err := s.encoder.Encode(map[string]any{"method": "initialized"}); err != nil {
		return err
	}
	return nil
}

type modelPage struct {
	Data []struct {
		ID          string `json:"id"`
		DisplayName string `json:"displayName"`
		Efforts     []struct {
			ReasoningEffort string `json:"reasoningEffort"`
		} `json:"supportedReasoningEfforts"`
	} `json:"data"`
	NextCursor string `json:"nextCursor"`
}

// Models returns the full model catalog advertised by the pinned Codex
// app-server. It is read-only: no session, prompt, tool or login mutation runs
// here. Pagination must exhaust within the page cap, otherwise the catalog is
// incomplete and must not be used for validation.
func Models() ([]ModelInfo, error) {
	temp, err := os.MkdirTemp("", "hq-codex-models-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(temp)
	home := filepath.Join(temp, "home")
	if err = os.Mkdir(home, 0700); err != nil {
		return nil, err
	}
	server, err := launchCodexServer(temp, home)
	if err != nil {
		return nil, err
	}
	defer server.Close()
	if err = server.handshake(); err != nil {
		return nil, err
	}
	result := []ModelInfo{}
	cursor := ""
	for id := 2; id < 12; id++ {
		params := map[string]any{"includeHidden": true, "limit": 100}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := server.request(id, "model/list", params)
		if err != nil {
			return nil, err
		}
		encoded, err := json.Marshal(raw)
		if err != nil {
			return nil, errors.New("HQ_CODEX_CHECK_FAILED")
		}
		var page modelPage
		if err = json.Unmarshal(encoded, &page); err != nil {
			return nil, errors.New("HQ_CODEX_CHECK_FAILED")
		}
		for _, m := range page.Data {
			if m.ID == "" {
				continue
			}
			info := ModelInfo{ID: m.ID, DisplayName: m.DisplayName, Efforts: []string{}}
			seen := map[string]bool{}
			for _, effort := range m.Efforts {
				if effort.ReasoningEffort == "" || seen[effort.ReasoningEffort] {
					continue
				}
				seen[effort.ReasoningEffort] = true
				info.Efforts = append(info.Efforts, effort.ReasoningEffort)
			}
			result = append(result, info)
		}
		cursor = page.NextCursor
		if cursor == "" {
			return result, nil
		}
	}
	return nil, errors.New("HQ_CODEX_CATALOG_INCOMPLETE")
}

// validateAgainstCatalog checks one model/effort pair against the live catalog.
// modelCode/effortCode let settings and session launches report distinct codes.
func validateAgainstCatalog(model, effort, modelCode, effortCode string) error {
	models, err := Models()
	if err != nil {
		return err
	}
	efforts := map[string]bool{}
	available := map[string][]string{}
	for _, m := range models {
		available[m.ID] = m.Efforts
		for _, e := range m.Efforts {
			efforts[e] = true
		}
	}
	if model != "" {
		list, ok := available[model]
		if !ok {
			return fmt.Errorf("%s: %s", modelCode, model)
		}
		if effort != "" {
			for _, e := range list {
				if e == effort {
					return nil
				}
			}
			return fmt.Errorf("%s: %s", effortCode, effort)
		}
		return nil
	}
	// An empty model defers to the Codex default, which may support any
	// advertised effort level.
	if effort != "" && !efforts[effort] {
		return fmt.Errorf("%s: %s", effortCode, effort)
	}
	return nil
}

// validateModelCatalog rejects settings that pin models or reasoning efforts
// missing from the installed Codex catalog. It fails closed: a catalog that
// cannot be read must not be treated as permissive.
func validateModelCatalog(s Settings) error {
	names := make([]string, 0, len(s.Presets))
	for name := range s.Presets {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		p := s.Presets[name]
		if err := validateAgainstCatalog(p.Model, p.Effort, "HQ_AGENT_MODEL_UNAVAILABLE", "HQ_AGENT_EFFORT_UNAVAILABLE"); err != nil {
			return fmt.Errorf("preset %s: %w", name, err)
		}
	}
	return nil
}
