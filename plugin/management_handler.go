package main

import (
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
)

type managementRegisterRequest struct {
	Plugin pluginapi.Metadata `json:"plugin"`
}

type managementHandleRequest struct {
	Method  string      `json:"method"`
	Path    string      `json:"path"`
	Headers http.Header `json:"headers"`
	Query   url.Values  `json:"query"`
	Body    []byte      `json:"body"`
}

func (p *pluginState) handleManagementRegister(raw []byte) ([]byte, error) {
	routes := []pluginapi.ManagementRoute{
		{Method: "GET", Path: "/adapter/apply-count", Description: "Per-adapter hit/skip/idle counters."},
		{Method: "GET", Path: "/adapter/config", Description: "Current effective adapter configuration."},
	}
	resp := pluginapi.ManagementRegistrationResponse{Routes: routes}
	return okEnvelope(resp)
}

func (p *pluginState) handleManagementHandle(raw []byte) ([]byte, error) {
	var req managementHandleRequest
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
	}
	p.mu.Lock()
	cfg := p.cfg
	regs := p.regs
	p.mu.Unlock()

	switch req.Path {
	case "/adapter/apply-count":
		hits, skips, idle := regs.Counts()
		return okEnvelope(map[string]any{
			"hits":  hits,
			"skips": skips,
			"idle":  idle,
		})
	case "/adapter/config":
		return okEnvelope(cfg)
	}
	return errorEnvelope("not_found", "unknown path: "+req.Path), nil
}
