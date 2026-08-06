package main

import (
	"encoding/json"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
)

type registration struct {
	SchemaVersion uint32                 `json:"schema_version"`
	Metadata      pluginapi.Metadata     `json:"metadata"`
	Capabilities  registrationCapability `json:"capabilities"`
}

type registrationCapability struct {
	RequestNormalizer bool `json:"request_normalizer"`
	ManagementAPI     bool `json:"management_api"`
}

func pluginRegistration() registration {
	return registration{
		SchemaVersion: pluginabi.SchemaVersion,
		Metadata: pluginapi.Metadata{
			Name:             "cpa-adapter",
			Version:          "0.1.0",
			Author:           "john-walks-slow",
			GitHubRepository: "https://github.com/john-walks-slow/cpa-adapter",
			ConfigFields: []pluginapi.ConfigField{
				{Name: "enabled", Type: pluginapi.ConfigFieldTypeBoolean, Description: "Master switch for all adapters."},
				{Name: "reasoning_content", Type: pluginapi.ConfigFieldTypeObject, Description: "Adapter-1: DeepSeek reasoning_content fallback for tool-call turns."},
				{Name: "agent_message", Type: pluginapi.ConfigFieldTypeObject, Description: "Adapter-2: Codex agent_message -> standard user message for third-party Responses providers."},
				{Name: "image_message", Type: pluginapi.ConfigFieldTypeObject, Description: "Adapter-3: strip image parts for text-only upstream models."},
			},
		},
		Capabilities: registrationCapability{
			RequestNormalizer: true,
			ManagementAPI:     true,
		},
	}
}

type lifecycleRequest struct {
	ConfigYAML []byte `json:"config_yaml"`
}

func (p *pluginState) handleRegister(raw []byte) ([]byte, error) {
	var req lifecycleRequest
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
	}
	if err := p.configure(req.ConfigYAML); err != nil {
		return nil, err
	}
	return okEnvelope(pluginRegistration())
}
