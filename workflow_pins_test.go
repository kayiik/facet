package facet

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// External GitHub Actions must be pinned to a full commit SHA (#150).
var usesPattern = regexp.MustCompile(`uses:\s*([A-Za-z0-9_.-]+/[A-Za-z0-9_./-]+)@([^\s#]+)`)
var shaPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

func TestWorkflowActionsSHAPinned(t *testing.T) {
	var files []string
	for _, pattern := range []string{".github/workflows/*.yml", ".github/workflows/*.yaml"} {
		matched, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatalf("glob %s: %v", pattern, err)
		}
		files = append(files, matched...)
	}
	if len(files) == 0 {
		t.Fatal("no workflow files found")
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range usesPattern.FindAllStringSubmatch(string(data), -1) {
			if strings.HasPrefix(m[1], "./") {
				continue
			}
			if !shaPattern.MatchString(m[2]) {
				t.Errorf("%s: %s@%s is not pinned to a 40-char commit SHA", f, m[1], m[2])
			}
		}
	}
	if _, err := os.Stat(".github/dependabot.yml"); err != nil {
		t.Errorf("missing .github/dependabot.yml: %v", err)
	}
}
