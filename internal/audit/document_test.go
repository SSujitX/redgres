package audit

import (
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

// docs/API.md says "every action there is".
func TestTheDocumentHasEveryActionAndNoOther(t *testing.T) {
	raw, err := os.ReadFile("../../docs/API.md")
	if err != nil {
		t.Fatal(err)
	}
	_, after, _ := strings.Cut(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n## Audit actions\n")
	_, after, _ = strings.Cut(after, "```text\n")
	block, _, found := strings.Cut(after, "\n```")
	if !found {
		t.Fatal("docs/API.md has no list of the audit actions")
	}
	documented := strings.Fields(strings.ReplaceAll(block, ",", " "))
	slices.Sort(documented)
	actions := slices.Sorted(maps.Keys(allowedMetadataKeys))
	for _, action := range actions {
		if !slices.Contains(documented, action) {
			t.Errorf("docs/API.md does not have %s", action)
		}
	}
	for i, action := range documented {
		if !slices.Contains(actions, action) || i > 0 && documented[i-1] == action {
			t.Errorf("docs/API.md has %s, which is no action, or twice", action)
		}
	}
}
