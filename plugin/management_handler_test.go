package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/john-walks-slow/cpa-adapter/plugin/adapter"
	"github.com/john-walks-slow/cpa-adapter/plugin/config"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
)

func unmarshalResult(t *testing.T, raw []byte) pluginapi.ManagementResponse {
	t.Helper()
	var env struct {
		OK     bool                          `json:"ok"`
		Result pluginapi.ManagementResponse  `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal envelope: %v\nraw=%s", err, raw)
	}
	if !env.OK {
		t.Fatalf("envelope not ok: %s", raw)
	}
	return env.Result
}

func TestManagementHandle_ApplyCount_FullPath(t *testing.T) {
	p := &pluginState{regs: adapter.NewRegistry(), cfg: config.Default()}
	p.ready = true

	reqBody := mustJSON(t, managementHandleRequest{
		Method: "GET",
		Path:   "/v0/management/adapter/apply-count",
	})
	raw, err := p.handleManagementHandle(reqBody)
	if err != nil {
		t.Fatal(err)
	}
	resp := unmarshalResult(t, raw)
	if resp.StatusCode != 0 && resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d", resp.StatusCode)
	}
	if len(resp.Body) == 0 {
		t.Fatal("body empty; B2 not fixed")
	}
	var counts map[string]map[string]int
	if err := json.Unmarshal(resp.Body, &counts); err != nil {
		t.Fatalf("body not json: %v\nbody=%s", err, resp.Body)
	}
	if _, ok := counts["hits"]; !ok {
		t.Errorf("missing hits: %s", resp.Body)
	}
}

func TestManagementHandle_Config_FullPath(t *testing.T) {
	p := &pluginState{regs: adapter.NewRegistry(), cfg: config.Default()}
	p.ready = true

	reqBody := mustJSON(t, managementHandleRequest{
		Method: "GET",
		Path:   "/v0/management/adapter/config",
	})
	raw, err := p.handleManagementHandle(reqBody)
	if err != nil {
		t.Fatal(err)
	}
	resp := unmarshalResult(t, raw)
	if len(resp.Body) == 0 {
		t.Fatal("config body empty")
	}
	var got config.Config
	if err := json.Unmarshal(resp.Body, &got); err != nil {
		t.Fatalf("config unmarshal: %v", err)
	}
	if !got.Enabled {
		t.Error("config not enabled")
	}
}

func TestManagementHandle_UnknownPath(t *testing.T) {
	p := &pluginState{regs: adapter.NewRegistry(), cfg: config.Default()}
	p.ready = true

	reqBody := mustJSON(t, managementHandleRequest{
		Method: "GET",
		Path:   "/v0/management/adapter/unknown",
	})
	raw, err := p.handleManagementHandle(reqBody)
	if err != nil {
		t.Fatal(err)
	}
	resp := unmarshalResult(t, raw)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want 404", resp.StatusCode)
	}
}

func TestManagementRegister_Routes(t *testing.T) {
	p := &pluginState{regs: adapter.NewRegistry(), cfg: config.Default()}
	raw, err := p.handleManagementRegister(nil)
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		OK     bool                                  `json:"ok"`
		Result pluginapi.ManagementRegistrationResponse `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	if len(env.Result.Routes) != 2 {
		t.Errorf("routes = %d, want 2", len(env.Result.Routes))
	}
}

func TestHandleMethod_ManagementDispatch(t *testing.T) {
	global.regs = adapter.NewRegistry()
	global.cfg = config.Default()
	global.ready = true
	defer func() { global.ready = false }()

	req := mustJSON(t, managementHandleRequest{
		Method: "GET",
		Path:   "/v0/management/adapter/apply-count",
	})
	raw, err := handleMethod(pluginabi.MethodManagementHandle, req)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 {
		t.Fatal("no response")
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
