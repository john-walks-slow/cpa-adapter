package main

import (
	"sync"

	"github.com/john-walks-slow/cpa-adapter/plugin/adapter"
	"github.com/john-walks-slow/cpa-adapter/plugin/config"
)

// pluginState holds runtime configuration and the adapter registry.
type pluginState struct {
	mu    sync.Mutex
	cfg   config.Config
	ready bool
	regs  *adapter.Registry
}

var global = &pluginState{regs: adapter.NewRegistry()}

func (p *pluginState) configure(raw []byte) error {
	cfg, err := config.Load(raw)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg = cfg
	p.ready = true
	return nil
}

func (p *pluginState) shutdown() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ready = false
}
