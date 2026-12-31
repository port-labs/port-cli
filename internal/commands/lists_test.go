package commands

import (
	"reflect"
	"testing"
)

func TestSplitCommaList(t *testing.T) {
	tests := map[string][]string{
		"":          nil,
		"a":         {"a"},
		" a , b ":   {"a", "b"},
		"service,":  {"service"},
		",,a,, b ,": {"a", "b"},
	}
	for in, want := range tests {
		if got := splitCommaList(in); !reflect.DeepEqual(got, want) {
			t.Errorf("splitCommaList(%q) = %v; want %v", in, got, want)
		}
	}
}
