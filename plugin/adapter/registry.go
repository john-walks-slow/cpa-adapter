package adapter

import (
	"sync"

	"github.com/john-walks-slow/cpa-adapter/plugin/config"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
)

// adapter rewrites a translated provider request payload.
// Returning changed=false means the payload is untouched (no match, no-op, or idempotent).
type adapter interface {
	Name() string
	Applies(req pluginapi.RequestTransformRequest, cfg config.Config) bool
	Apply(req pluginapi.RequestTransformRequest, cfg config.Config) (body []byte, changed bool, err error)
}

// Counter tracks per-adapter hit/skip/idempotent counts for observability.
type Counter struct {
	mu       sync.Mutex
	hits     map[string]int
	skips    map[string]int
	idle     map[string]int
}

func newCounter() *Counter {
	return &Counter{
		hits:  map[string]int{},
		skips: map[string]int{},
		idle:  map[string]int{},
	}
}

func (c *Counter) recordHit(name string)   { c.mu.Lock(); c.hits[name]++; c.mu.Unlock() }
func (c *Counter) recordSkip(name string)  { c.mu.Lock(); c.skips[name]++; c.mu.Unlock() }
func (c *Counter) recordIdle(name string)   { c.mu.Lock(); c.idle[name]++; c.mu.Unlock() }

// Snapshot returns a copy of the counters for the management API.
func (c *Counter) Snapshot() (hits, skips, idle map[string]int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := func(m map[string]int) map[string]int {
		o := make(map[string]int, len(m))
		for k, v := range m {
			o[k] = v
		}
		return o
	}
	return out(c.hits), out(c.skips), out(c.idle)
}

// Registry runs adapters in order over the payload.
type Registry struct {
	adapters []adapter
	counter  *Counter
}

func NewRegistry() *Registry {
	return &Registry{
		adapters: []adapter{
			reasoningContentAdapter{},
			agentMessageAdapter{},
			imageMessageAdapter{},
		},
		counter: newCounter(),
	}
}

// Normalize runs every applicable adapter in order. The body returned by one
// adapter feeds the next. The final body is returned. An empty/nil result
// falls back to the input body (host treats empty as no-op).
func (r *Registry) Normalize(req pluginapi.RequestTransformRequest, cfg config.Config) ([]byte, error) {
	if !cfg.Enabled {
		return req.Body, nil
	}
	body := req.Body
	anyChange := false
	for _, a := range r.adapters {
		if !a.Applies(req, cfg) {
			r.counter.recordIdle(a.Name())
			continue
		}
		out, changed, err := a.Apply(req, cfg)
		if err != nil {
			return body, err
		}
		if changed {
			anyChange = true
			if len(out) > 0 {
				req.Body = out
				body = out
			}
			r.counter.recordHit(a.Name())
		} else {
			r.counter.recordSkip(a.Name())
		}
	}
	if !anyChange {
		return nil, nil
	}
	return body, nil
}

// Counts exposes adapter counters for the management API.
func (r *Registry) Counts() (hits, skips, idle map[string]int) {
	return r.counter.Snapshot()
}
