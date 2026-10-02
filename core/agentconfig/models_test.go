package agentconfig

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// This child implements only the model catalog slice of the app-server
// protocol. The catalog and paging mode arrive as marker arguments because the
// scrubbed environment cannot carry test state.
func TestModelsProcess(t *testing.T) {
	marker := -1
	for i, a := range os.Args {
		if a == "hq-models-test-helper" {
			marker = i
			break
		}
	}
	if marker < 0 {
		return
	}
	catalogPath, mode := os.Args[marker+1], os.Args[marker+2]
	raw, err := os.ReadFile(catalogPath)
	if err != nil {
		os.Exit(2)
	}
	var catalog []ModelInfo
	if json.Unmarshal(raw, &catalog) != nil {
		os.Exit(2)
	}
	scanner := bufio.NewScanner(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	for scanner.Scan() {
		var req struct {
			ID     *int           `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.Unmarshal(scanner.Bytes(), &req) != nil || req.ID == nil {
			continue
		}
		switch req.Method {
		case "initialize":
			if mode == "handshake-error" {
				_ = out.Encode(map[string]any{"id": *req.ID, "error": map[string]any{"message": "rejected"}})
			} else {
				_ = out.Encode(map[string]any{"id": *req.ID, "result": map[string]any{"userAgent": "test"}})
			}
		case "model/list":
			_ = out.Encode(map[string]any{"id": *req.ID, "result": modelsPage(catalog, req.Params, mode)})
		default:
			os.Exit(3)
		}
	}
	os.Exit(0)
}

func wireModels(entries []ModelInfo) []any {
	result := []any{}
	for _, m := range entries {
		efforts := []any{}
		for _, e := range m.Efforts {
			efforts = append(efforts, map[string]any{"reasoningEffort": e})
		}
		result = append(result, map[string]any{"id": m.ID, "displayName": m.DisplayName, "supportedReasoningEfforts": efforts})
	}
	return result
}

func modelsPage(catalog []ModelInfo, params map[string]any, mode string) map[string]any {
	switch mode {
	case "endless":
		return map[string]any{"data": wireModels(catalog[:1]), "nextCursor": "more"}
	case "pages":
		cursor, _ := params["cursor"].(string)
		half := len(catalog) / 2
		if cursor == "" {
			return map[string]any{"data": wireModels(catalog[:half]), "nextCursor": "p2"}
		}
		return map[string]any{"data": wireModels(catalog[half:]), "nextCursor": ""}
	}
	return map[string]any{"data": wireModels(catalog), "nextCursor": ""}
}

// fakeCodex installs a fake Codex binary serving the given catalog so catalog
// validation stays hermetic and never touches the owner login.
func fakeCodex(t *testing.T, catalog []ModelInfo, mode string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	raw, err := json.Marshal(catalog)
	if err != nil {
		t.Fatal(err)
	}
	catalogPath := filepath.Join(dir, "catalog.json")
	if err = os.WriteFile(catalogPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "codex")
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	command := "#!/bin/sh\nexec " + quote(exe) + " -test.run=^TestModelsProcess$ -- hq-models-test-helper " + quote(catalogPath) + " " + quote(mode) + "\n"
	if err = os.WriteFile(script, []byte(command), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HQ_CODEX_BINARY", script)
}

// fixtureCatalog covers the model identifiers used by the package tests.
var fixtureCatalog = []ModelInfo{
	{ID: "gpt-5.6-sol", DisplayName: "Sol", Efforts: []string{"low", "high", "xhigh", "ultra"}},
	{ID: "gpt-6-astra", DisplayName: "Astra", Efforts: []string{"low", "high", "xhigh", "ultra"}},
	{ID: "gpt-test", Efforts: []string{"high"}},
	{ID: "gpt-work", Efforts: []string{"low", "high", "xhigh", "ultra"}},
	{ID: "gpt-ordinary", Efforts: []string{"low", "high", "xhigh", "ultra"}},
	{ID: "gpt-work-new", Efforts: []string{"low", "high", "xhigh", "ultra"}},
	{ID: "preset-model", Efforts: []string{"low", "high", "xhigh", "ultra"}},
	{ID: "session-model", Efforts: []string{"low", "high", "xhigh", "ultra"}},
}

func TestModelsPaginatesCursorAndDeduplicatesEfforts(t *testing.T) {
	fixture(t)
	fakeCodex(t, []ModelInfo{
		{ID: "alpha", DisplayName: "Alpha", Efforts: []string{"low", "high", "low"}},
		{ID: "beta", Efforts: []string{"minimal", "high"}},
	}, "pages")
	models, err := Models()
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[0].ID != "alpha" || models[1].ID != "beta" {
		t.Fatalf("wrong catalog across pages: %+v", models)
	}
	if models[0].DisplayName != "Alpha" || models[1].DisplayName != "" {
		t.Fatalf("display names lost: %+v", models)
	}
	if strings.Join(models[0].Efforts, ",") != "low,high" {
		t.Fatalf("efforts not deduplicated in order: %+v", models[0].Efforts)
	}
	if strings.Join(models[1].Efforts, ",") != "minimal,high" {
		t.Fatalf("efforts lost: %+v", models[1].Efforts)
	}
}

func TestModelsRejectsIncompletePagination(t *testing.T) {
	fixture(t)
	fakeCodex(t, []ModelInfo{{ID: "alpha", Efforts: []string{"high"}}}, "endless")
	if _, err := Models(); err == nil || !strings.Contains(err.Error(), "HQ_CODEX_CATALOG_INCOMPLETE") {
		t.Fatalf("incomplete pagination accepted: %v", err)
	}
}

func TestModelsPropagatesHandshakeError(t *testing.T) {
	fixture(t)
	fakeCodex(t, []ModelInfo{}, "handshake-error")
	if _, err := Models(); err == nil || !strings.Contains(err.Error(), "HQ_CODEX_CONFIG_REJECTED") {
		t.Fatalf("handshake rejection not propagated: %v", err)
	}
}
