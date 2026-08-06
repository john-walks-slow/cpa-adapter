package main

import (
	"encoding/json"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
)

// handleNormalizeRequest dispatches MethodRequestNormalize to the adapter registry.
// Empty/nil result tells the host to keep the original body.
func (p *pluginState) handleNormalizeRequest(raw []byte) ([]byte, error) {
	var req pluginapi.RequestTransformRequest
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
	}
	if req.Body == nil {
		// Allow zero-length but non-nil bodies through as-is.
		req.Body = []byte{}
	}

	p.mu.Lock()
	cfg := p.cfg
	ready := p.ready
	regs := p.regs
	p.mu.Unlock()

	if !ready || !cfg.Enabled {
		return okEnvelope(struct{}{})
	}

	normalized, err := regs.Normalize(req, cfg)
	if err != nil {
		return nil, err
	}
	if len(normalized) == 0 {
		return okEnvelope(struct{}{})
	}
	return okEnvelope(pluginapi.PayloadResponse{Body: normalized})
}
