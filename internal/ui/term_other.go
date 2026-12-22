//go:build !(darwin || linux || freebsd || netbsd || openbsd)

package ui

import "os"

// TermWidth is 0 here (Windows and others): Pretty falls back to 80 columns.
func TermWidth(f *os.File) int { return 0 }

// ansiTerminal tells whether a Windows console shows colour codes rather than printing them: Windows Terminal, the
// VS Code terminal, ConEmu and terminals that set TERM (Git Bash, MSYS) do; the old console host may not, so it gets
// plain text.
func ansiTerminal(env map[string]string) bool {
	return env["WT_SESSION"] != "" || env["TERM_PROGRAM"] == "vscode" || env["ConEmuANSI"] == "ON" || env["TERM"] != ""
}
