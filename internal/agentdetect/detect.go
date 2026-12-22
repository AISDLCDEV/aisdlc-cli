// Package agentdetect detects whether `aisdlc ask` was invoked by a coding agent or a human.
package agentdetect

import (
	"os"
	"strings"
)

// KnownAgentEnvVars lists environment variables set by popular coding agents when spawning shell commands.
var KnownAgentEnvVars = []string{
	"CLAUDE_CODE_CHILD_SESSION",
	"CLAUDECODE",
	"CLAUDE_CODE_ENTRYPOINT",
	"CODEX_CLI",
	"CODEX_THREAD_ID", // in the Codex 0.166 binary beside CODEX_TOOL_CALL_ID, the env it gives its tool commands
	"OPENAI_CODEX",
	"GEMINI_CLI",
	"CURSOR_TRACE_ID",
	"CURSOR_AGENT",
	"GITHUB_COPILOT_CLI",
	"OPENCODE", // OpenCode sets OPENCODE=1, AGENT=1 and AI_AGENT=opencode for its shell commands (2.4)
	"AI_AGENT",
	"COPILOT_AGENT",
	"AIDER",
}

// DetectResult holds the schema-valid `asked_by` ("human" | "agent" | "unknown") and `asked_by_signals`.
type DetectResult struct {
	AskedBy string   `json:"asked_by"`
	Signals []string `json:"asked_by_signals"`
}

// Detect inspects the provided environment map and TTY flags to classify `asked_by`.
// It never blocks execution — it only attaches provenance signals.
func Detect(env map[string]string, stdinIsTTY, stdoutIsTTY bool) DetectResult {
	signals := make([]string, 0, 2)
	hasAgentEnv := false

	for _, key := range KnownAgentEnvVars {
		val := strings.TrimSpace(env[key])
		if val != "" && val != "0" && !strings.EqualFold(val, "false") {
			hasAgentEnv = true
			break
		}
	}
	if hasAgentEnv {
		signals = append(signals, "agent-env-var")
	}

	if !stdinIsTTY || !stdoutIsTTY {
		signals = append(signals, "no-tty")
	}

	if len(signals) > 0 {
		return DetectResult{
			AskedBy: "agent",
			Signals: signals,
		}
	}
	return DetectResult{
		AskedBy: "human",
		Signals: []string{},
	}
}

// DetectFromProcess inspects the current OS process environment and stdio file descriptors.
func DetectFromProcess(stdin, stdout *os.File) DetectResult {
	envMap := make(map[string]string)
	for _, pair := range os.Environ() {
		if k, v, ok := strings.Cut(pair, "="); ok {
			envMap[k] = v
		}
	}
	return Detect(envMap, isCharacterDevice(stdin), isCharacterDevice(stdout))
}

func isCharacterDevice(f *os.File) bool {
	if f == nil {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}
