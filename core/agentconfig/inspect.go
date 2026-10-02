package agentconfig

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// Inspect asks the installed Codex app server to read a freshly materialized
// preset. It never starts a thread, sends a prompt, executes tools, or mutates
// the active server login. Only selected non-secret fields leave this adapter.
func Inspect(preset string) (any, error) {
	return inspect(preset, nil)
}

func inspect(preset string, draft *Settings) (any, error) {
	temp, err := os.MkdirTemp("", "hq-codex-check-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(temp)
	home := filepath.Join(temp, "home")
	var effective Effective
	if draft == nil {
		effective, err = Materialize(preset, home)
	} else {
		if err = validate(*draft); err != nil {
			return nil, err
		}
		p, ok := draft.Presets[preset]
		if !ok {
			return nil, errors.New("HQ_AGENT_PRESET_INVALID")
		}
		fingerprint := *draft
		fingerprint.Revision = ""
		raw, e := json.Marshal(fingerprint)
		if e != nil {
			return nil, e
		}
		effective, err = materialize(Effective{Preset: p, Revision: revision(raw), Source: "hq-draft"}, home)
	}
	if err != nil {
		return nil, err
	}
	// Inspection runs on the owner host, so preset MCP processes and HTTP
	// endpoints must stay disabled. Their real connectivity is checked only
	// inside a task governed by the runner's network and filesystem boundary.
	diagnostic := effective.Preset
	diagnostic.MCP = append([]MCP(nil), effective.MCP...)
	for i := range diagnostic.MCP {
		diagnostic.MCP[i].Enabled = false
	}
	rawConfig, err := render(diagnostic)
	if err != nil {
		return nil, err
	}
	if err = os.WriteFile(filepath.Join(home, "config.toml"), rawConfig, 0600); err != nil {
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
	request := server.request
	config, err := request(2, "config/read", map[string]any{"includeLayers": false})
	if err != nil {
		return nil, err
	}
	configValues, ok := config["config"].(map[string]any)
	if !ok {
		return nil, errors.New("HQ_CODEX_CHECK_FAILED")
	}
	account, err := request(3, "account/read", map[string]any{"refreshToken": false})
	if err != nil {
		return nil, err
	}
	models, modelErr := request(4, "model/list", map[string]any{"includeHidden": true, "limit": 100})
	modelList := []any{}
	var modelAvailable, effortAvailable any
	catalogAvailable := false
	catalogComplete := false
	if modelErr == nil {
		if values, ok := models["data"].([]any); ok {
			catalogAvailable = true
			cursor, _ := models["nextCursor"].(string)
			catalogComplete = cursor == ""
			if effective.Model != "" && catalogComplete {
				modelAvailable = false
			}
			for _, raw := range values {
				if m, ok := raw.(map[string]any); ok {
					id, idOK := m["id"].(string)
					if !idOK {
						continue
					}
					if id == effective.Model {
						modelAvailable = true
						effortAvailable = false
					}
					efforts := []any{}
					if values, ok := m["supportedReasoningEfforts"].([]any); ok {
						for _, value := range values {
							if v, ok := value.(map[string]any); ok {
								if effort, ok := v["reasoningEffort"].(string); ok {
									efforts = append(efforts, map[string]any{"reasoningEffort": effort})
									if id == effective.Model && effort == effective.Effort {
										effortAvailable = true
									}
								}
							}
						}
					}
					name, _ := m["displayName"].(string)
					modelList = append(modelList, map[string]any{"id": id, "displayName": name, "supportedReasoningEfforts": efforts})
				}
			}
		}
	}
	effectiveConfig := map[string]any{}
	for _, k := range []string{"model", "model_reasoning_effort", "service_tier", "approvals_reviewer", "web_search", "sandbox_mode", "approval_policy"} {
		if value, ok := configValues[k].(string); ok {
			effectiveConfig[k] = value
		} else {
			effectiveConfig[k] = nil
		}
	}
	return map[string]any{"preset": preset, "source": effective.Source, "revision": effective.Revision, "configAccepted": true, "authenticated": account["account"] != nil, "modelCatalogAvailable": catalogAvailable, "modelCatalogComplete": catalogComplete, "selectedModelAvailable": modelAvailable, "selectedEffortAvailable": effortAvailable, "models": modelList, "effective": effectiveConfig, "mcpExecutionChecked": false, "appliesTo": "new-sessions"}, nil
}
