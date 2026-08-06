package config

import (
	"testing"
)

func TestMatchesGlobs(t *testing.T) {
	cases := []struct {
		name     string
		patterns []string
		want     bool
	}{
		{"deepseek-reasoner", []string{"deepseek*"}, true},
		{"deepseek-v4-flash", []string{"deepseek*"}, true},
		{"DEEPSEEK-V4", []string{"deepseek*"}, true},
		{"gpt-5.6", []string{"deepseek*"}, false},
		{"gpt-5.6", []string{"gpt-*"}, true},
		{"", []string{"deepseek*"}, false},
		{"deepseek", nil, false},
		{"kimi-k2", []string{"deepseek*", "kimi*"}, true},
	}
	for _, c := range cases {
		if got := MatchesGlobs(c.name, c.patterns); got != c.want {
			t.Errorf("MatchesGlobs(%q, %v) = %v, want %v", c.name, c.patterns, got, c.want)
		}
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(nil)
	if err != nil {
		t.Fatalf("Load(nil): %v", err)
	}
	if !cfg.Enabled || !cfg.ReasoningContent.Enabled || !cfg.AgentMessage.Enabled || !cfg.ImageMessage.Enabled {
		t.Errorf("defaults not enabled: %+v", cfg)
	}
	if cfg.ReasoningContent.Fallback != "[reasoning unavailable]" {
		t.Errorf("unexpected fallback: %q", cfg.ReasoningContent.Fallback)
	}
	if !MatchesGlobs("deepseek-v4-flash", cfg.ImageMessage.Models) {
		t.Errorf("image_message default models: %v", cfg.ImageMessage.Models)
	}
	if !MatchesGlobs("gpt-5", cfg.ImageMessage.ExcludeModels) {
		t.Errorf("image_message default excludes: %v", cfg.ImageMessage.ExcludeModels)
	}
	if cfg.ImageMessage.Placeholder != "[image omitted: model does not support vision]" {
		t.Errorf("unexpected placeholder: %q", cfg.ImageMessage.Placeholder)
	}
}

func TestLoadOverride(t *testing.T) {
	raw := []byte(`
enabled: true
reasoning_content:
  enabled: true
  models: ["kimi*"]
  fallback: ""
agent_message:
  enabled: false
image_message:
  enabled: true
  models: ["kimi*"]
  placeholder: ""
`)
	cfg, err := Load(raw)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !MatchesGlobs("kimi-k2", cfg.ReasoningContent.Models) {
		t.Errorf("model override not applied: %v", cfg.ReasoningContent.Models)
	}
	if cfg.ReasoningContent.Fallback != "[reasoning unavailable]" {
		t.Errorf("empty fallback should default: %q", cfg.ReasoningContent.Fallback)
	}
	if cfg.AgentMessage.Enabled {
		t.Errorf("agent_message should be disabled")
	}
	if !MatchesGlobs("kimi-k2", cfg.ImageMessage.Models) {
		t.Errorf("image_message model override not applied: %v", cfg.ImageMessage.Models)
	}
	if cfg.ImageMessage.Placeholder != "[image omitted: model does not support vision]" {
		t.Errorf("empty image_message placeholder should default: %q", cfg.ImageMessage.Placeholder)
	}
}
