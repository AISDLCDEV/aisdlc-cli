package cli

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The README and AGENTS.md list every agent whose sessions `submit` finds by itself, and only point at public places.
func TestDocsListEveryAutoTranscriptAgent(t *testing.T) {
	names := regexp.MustCompile(`\s*\([^)]*\)`).ReplaceAllString(autoTranscriptAgents, "")
	names = strings.ReplaceAll(names, " and ", ", ")
	for _, doc := range []string{"../../README.md", "../../AGENTS.md"} {
		b, err := os.ReadFile(doc)
		if err != nil {
			t.Fatal(err)
		}
		text := string(b)
		for _, name := range strings.Split(names, ", ") {
			if !strings.Contains(text, "| "+name) {
				t.Errorf("%s: no table row for %q", doc, name)
			}
		}
		if regexp.MustCompile(`\bD\d{2,3}\b|staging|\.\./CLAUDE\.md`).MatchString(text) {
			t.Errorf("%s mentions internal decisions or environments", doc)
		}
	}
	for _, f := range []string{"../../LICENSE", "../../NOTICE", "../../SECURITY.md", "../../CONTRIBUTING.md", "../../TRADEMARKS.md"} {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("missing %s", f)
		}
	}
}
