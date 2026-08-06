package adapter

import "strings"

// formatMatches reports whether toFormat matches the configured list.
// An empty list falls back to def, so a misconfigured adapter stays opt-in
// only via its models allowlist (conservative).
func formatMatches(toFormat string, configured []string, def string) bool {
	toFormat = strings.TrimSpace(toFormat)
	if len(configured) == 0 {
		return toFormat == def
	}
	for _, f := range configured {
		if strings.TrimSpace(f) == toFormat {
			return true
		}
	}
	return false
}
