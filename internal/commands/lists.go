package commands

import "strings"

// splitCommaList splits a comma-separated flag value, trimming whitespace and dropping
// empty entries (for example from a trailing comma).
func splitCommaList(value string) []string {
	var items []string
	for _, item := range strings.Split(value, ",") {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			items = append(items, trimmed)
		}
	}
	return items
}
