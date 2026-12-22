package redact

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// CursorSessionFiles returns Cursor agent transcripts (`agent-transcripts/<id>/<id>.jsonl`) for chats run in missionDir
// and last written at or after since. Cursor keeps them in ~/.cursor/projects/<missionDir without its leading
// "/", every "/" (and, to be safe, every other non-alphanumeric character) as "-">/. Their lines are `role` +
// `message.content` blocks like Claude Code's, so the upload is cleaned with KeepConversation.
func CursorSessionFiles(missionDir string, since time.Time) []string {
	userHome, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	dirs := []string{filepath.Clean(missionDir)}
	if real, err := filepath.EvalSymlinks(missionDir); err == nil && real != dirs[0] {
		dirs = append(dirs, real)
	}
	seen := make(map[string]bool)
	var out []string
	for _, d := range dirs {
		names := []string{
			strings.Trim(strings.ReplaceAll(d, string(filepath.Separator), "-"), "-"),
			strings.Trim(nonAlnum.ReplaceAllString(d, "-"), "-"),
		}
		for _, name := range names {
			matches, _ := filepath.Glob(filepath.Join(userHome, ".cursor", "projects", name, "agent-transcripts", "*", "*.jsonl"))
			for _, p := range matches {
				info, err := os.Stat(p)
				if err != nil || info.ModTime().Before(since) || seen[p] {
					continue
				}
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	sort.Strings(out)
	return out
}
