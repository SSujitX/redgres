package main

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

// `redgres help` is where somebody looks for a command when the console cannot be opened. So it names everything
// that these commands name themselves.
func TestHelpNamesEveryCommand(t *testing.T) {
	options := regexp.MustCompile(` \[[^\]]*\]`)
	list, _ := strings.CutPrefix(usage, "usage: redgres [")
	var known []string
	for name := range strings.SplitSeq(list, " | ") {
		known = append(known, options.ReplaceAllString(name, ""))
	}
	for _, own := range []string{copiesUsage, restoreUsage, twoStepUsage} {
		for name := range strings.SplitSeq(strings.TrimPrefix(own, "usage: "), " | ") {
			if name = strings.TrimPrefix(options.ReplaceAllString(name, ""), "redgres "); !slices.Contains(known, name) {
				t.Errorf("redgres help does not name %q", name)
			}
		}
	}
}
