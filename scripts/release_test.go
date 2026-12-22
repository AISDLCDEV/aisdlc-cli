package scripts_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func releaseNotes(t *testing.T, version, changelog string) (string, error) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "CHANGELOG.md")
	if err := os.WriteFile(f, []byte(changelog), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("sh", "release-notes.sh", version, f).CombinedOutput()
	return string(out), err
}

func TestReleaseNotesAreTheVersionsChangelogSection(t *testing.T) {
	changelog := "# Changelog\n\n## Unreleased\n\n- next\n\n## 1.2.0\n\n- Added a thing.\n- Fixed another.\n\n## 1.1.0\n\n- Old.\n"
	out, err := releaseNotes(t, "1.2.0", changelog)
	if err != nil || out != "- Added a thing.\n- Fixed another.\n\n" && out != "- Added a thing.\n- Fixed another.\n" {
		t.Fatalf("notes: %q %v", out, err)
	}
	if out, err := releaseNotes(t, "1.3.0", changelog); err == nil || !strings.Contains(out, `no "## 1.3.0" section`) {
		t.Fatalf("a version without a section must fail: %q %v", out, err)
	}
	if _, err := releaseNotes(t, "1.4.0", "## 1.4.0\n\n## 1.3.0\n- x\n"); err == nil {
		t.Fatal("an empty section must fail")
	}
}

// The current version has release notes, and the release workflow refuses a tag that isn't config.Version.
func TestTheCurrentVersionCanBeReleased(t *testing.T) {
	cfg, err := os.ReadFile("../internal/config/config.go")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^var Version = "(.*)"$`).FindSubmatch(cfg)
	if m == nil {
		t.Fatal("no config.Version")
	}
	if out, err := exec.Command("sh", "release-notes.sh", string(m[1])).CombinedOutput(); err != nil {
		t.Fatalf("CHANGELOG.md needs a \"## %s\" section: %s", m[1], out)
	}
	wf, err := os.ReadFile("../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"$REF_NAME" != "v$v"`, "scripts/release.sh", "scripts/release-notes.sh", "--verify-tag",
		"SHA256SUMS.txt", "install.sh", "attest-build-provenance"} {
		if !strings.Contains(string(wf), want) {
			t.Errorf("release.yml lacks %q", want)
		}
	}
}
