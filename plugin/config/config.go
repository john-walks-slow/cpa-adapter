package config

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config is the plugin configuration parsed from config_yaml.
type Config struct {
	Enabled          bool               `yaml:"enabled"`
	ReasoningContent ReasoningConfig    `yaml:"reasoning_content"`
	AgentMessage     AgentConfig        `yaml:"agent_message"`
	ImageMessage     ImageMessageConfig `yaml:"image_message"`
}

// ReasoningConfig controls adapter-1 (DeepSeek reasoning_content fallback).
type ReasoningConfig struct {
	Enabled              bool     `yaml:"enabled"`
	Models               []string `yaml:"models"`
	ToFormats            []string `yaml:"to_formats"`
	Fallback             string   `yaml:"fallback"`
	ReuseLatestReasoning bool     `yaml:"reuse_latest_reasoning"`
}

// AgentConfig controls adapter-2 (Codex agent_message -> user message).
type AgentConfig struct {
	Enabled       bool     `yaml:"enabled"`
	Models        []string `yaml:"models"`
	ToFormats     []string `yaml:"to_formats"`
	ExcludeModels []string `yaml:"exclude_models"`
}

// ImageMessageConfig controls adapter-3 (strip image parts for text-only models).
type ImageMessageConfig struct {
	Enabled       bool     `yaml:"enabled"`
	Models        []string `yaml:"models"`
	ExcludeModels []string `yaml:"exclude_models"`
	Placeholder   string   `yaml:"placeholder"`
}

// Default returns the built-in defaults applied when fields are unset.
func Default() Config {
	return Config{
		Enabled: true,
		ReasoningContent: ReasoningConfig{
			Enabled:              true,
			Models:               []string{"deepseek*"},
			ToFormats:            []string{"openai"},
			Fallback:             "[reasoning unavailable]",
			ReuseLatestReasoning: true,
		},
		AgentMessage: AgentConfig{
			Enabled:       true,
			Models:        []string{"deepseek*"},
			ToFormats:     []string{"openai-response"},
			ExcludeModels: []string{"gpt-*"},
		},
		ImageMessage: ImageMessageConfig{
			Enabled:       true,
			Models:        []string{"deepseek*"},
			ExcludeModels: []string{"gpt-*", "claude-*", "gemini-*"},
			Placeholder:   "[image omitted: model does not support vision]",
		},
	}
}

// Load parses raw YAML over defaults. Empty input returns Default().
func Load(raw []byte) (Config, error) {
	cfg := Default()
	if len(raw) == 0 {
		return cfg, nil
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	if strings.TrimSpace(cfg.ReasoningContent.Fallback) == "" {
		cfg.ReasoningContent.Fallback = Default().ReasoningContent.Fallback
	}
	if strings.TrimSpace(cfg.ImageMessage.Placeholder) == "" {
		cfg.ImageMessage.Placeholder = Default().ImageMessage.Placeholder
	}
	return cfg, nil
}

// MatchesGlobs reports whether name matches any glob in patterns.
// An empty patterns slice matches nothing (conservative default).
func MatchesGlobs(name string, patterns []string) bool {
	name = strings.TrimSpace(name)
	if name == "" || len(patterns) == 0 {
		return false
	}
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if globMatch(p, name) {
			return true
		}
	}
	return false
}

// globMatch is a case-insensitive '*' wildcard match.
func globMatch(pattern, s string) bool {
	pattern = strings.ToLower(pattern)
	s = strings.ToLower(s)
	return globMatchLower(pattern, s)
}

func globMatchLower(pattern, s string) bool {
	pi, si := 0, 0
	star := -1
	starS := 0
	for si < len(s) {
		if pi < len(pattern) && (pattern[pi] == s[si] || pattern[pi] == '?') {
			pi++
			si++
			continue
		}
		if pi < len(pattern) && pattern[pi] == '*' {
			star = pi
			starS = si
			pi++
			continue
		}
		if star != -1 {
			pi = star + 1
			starS++
			si = starS
			continue
		}
		return false
	}
	for pi < len(pattern) && pattern[pi] == '*' {
		pi++
	}
	return pi == len(pattern)
}
