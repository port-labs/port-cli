package commands

import "strings"

// Empty entries (a trailing comma) are dropped: an empty blueprint ID would match org-wide automations.
func splitCommaList(value string) []string {
	var items []string
	for _, item := range strings.Split(value, ",") {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			items = append(items, trimmed)
		}
	}
	return items
}
