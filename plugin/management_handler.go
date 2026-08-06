package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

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

	path := stripManagementPrefix(req.Path)
	switch path {
	case "/adapter/apply-count":
		hits, skips, idle := regs.Counts()
		return okEnvelope(managementJSONResponse(map[string]any{
			"hits":  hits,
			"skips": skips,
			"idle":  idle,
		}))
	case "/adapter/config":
		return okEnvelope(managementJSONResponse(cfg))
	}
	return okEnvelope(pluginapi.ManagementResponse{
		StatusCode: http.StatusNotFound,
		Headers:    jsonHeaders(),
		Body:       managementErrorBody("not_found", "unknown path: "+req.Path),
	})
}

// stripManagementPrefix normalizes the full request path the host forwards
// (e.g. /v0/management/adapter/apply-count) to the relative form the route
// table registers (/adapter/apply-count).
func stripManagementPrefix(path string) string {
	path = strings.TrimSpace(path)
	const prefix = "/v0/management"
	if strings.HasPrefix(path, prefix) {
		return strings.TrimPrefix(path, prefix)
	}
	return path
}

func managementJSONResponse(v any) pluginapi.ManagementResponse {
	body, err := json.Marshal(v)
	if err != nil {
		return pluginapi.ManagementResponse{
			StatusCode: http.StatusInternalServerError,
			Headers:    jsonHeaders(),
			Body:       managementErrorBody("marshal_error", err.Error()),
		}
	}
	return pluginapi.ManagementResponse{
		StatusCode: http.StatusOK,
		Headers:    jsonHeaders(),
		Body:       body,
	}
}

func managementErrorBody(code, message string) []byte {
	raw, _ := json.Marshal(map[string]string{"code": code, "message": message})
	return raw
}

func jsonHeaders() http.Header {
	return http.Header{"Content-Type": []string{"application/json"}}
}
