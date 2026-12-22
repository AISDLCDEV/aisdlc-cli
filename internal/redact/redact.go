// Package redact implements coding-agent transcript discovery, secret redaction, and the redaction preview.
package redact

import (
	"encoding/json"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type secretRule struct {
	Name    string
	Pattern *regexp.Regexp
	Replace string
}

var rules = []secretRule{
	{
		Name:    "openai-or-anthropic-key",
		Pattern: regexp.MustCompile(`\bsk-(?:ant-|proj-)?[A-Za-z0-9_\-]{12,}\b`),
		Replace: "[REDACTED_API_KEY]",
	},
	{
		Name:    "github-token",
		Pattern: regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}\b|\bgithub_pat_[A-Za-z0-9_]{20,}\b`),
		Replace: "[REDACTED_GITHUB_TOKEN]",
	},
	{
		Name:    "google-api-key",
		Pattern: regexp.MustCompile(`\bAIza[0-9A-Za-z_\-]{30,}\b`),
		Replace: "[REDACTED_GOOGLE_KEY]",
	},
	{
		Name:    "aws-access-key",
		Pattern: regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
		Replace: "[REDACTED_AWS_KEY]",
	},
	{
		Name:    "slack-token",
		Pattern: regexp.MustCompile(`\bxox[baprs]-[0-9A-Za-z\-]{10,}\b`),
		Replace: "[REDACTED_SLACK_TOKEN]",
	},
	{
		Name:    "bearer-token",
		Pattern: regexp.MustCompile(`(?i)(Bearer\s+)[A-Za-z0-9._\-]{16,}`),
		Replace: "${1}[REDACTED_BEARER]",
	},
	{
		Name:    "kv-secret",
		Pattern: regexp.MustCompile(`(?i)\b(api[_-]?key|secret|password|passwd|access[_-]?token)\s*([:=])\s*["']?([^\s"',;]{8,})["']?`),
		Replace: "${1}${2}[REDACTED_SECRET]",
	},
}

// Finding is one redaction the preview lists: the line in the redacted transcript, the rule, and a masked hint.
type Finding struct {
	Line   int    `json:"line"`
	Rule   string `json:"rule"`
	Masked string `json:"masked"`
}

// RedactionSummary summarizes what was redacted from a transcript before upload.
type RedactionSummary struct {
	OriginalBytes  int            `json:"original_bytes"`
	OriginalLines  int            `json:"original_lines"`
	RedactedBytes  int            `json:"redacted_bytes"`
	LineCount      int            `json:"line_count"`
	TotalReplaced  int            `json:"total_replaced"` // secrets
	PIIReplaced    int            `json:"pii_replaced"`   // email addresses, account IDs, home folder paths
	CountsByRule   map[string]int `json:"counts_by_rule"`
	DroppedEntries map[string]int `json:"dropped_entries,omitempty"` // Claude Code entries left out, by type
	Findings       []Finding      `json:"findings"`                  // secrets and email addresses, in line order
}

// TranscriptCandidate represents a local coding-agent transcript ready for preview and consent.
type TranscriptCandidate struct {
	Agent    string           `json:"agent"`
	Format   string           `json:"format"`
	Path     string           `json:"path"`
	Redacted string           `json:"redacted"`
	Summary  RedactionSummary `json:"summary"`
}

var (
	emailPattern = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9\-]+(?:\.[A-Za-z0-9\-]+)*\.[A-Za-z]{2,}`)
	// Claude Code stamps every entry with the account and organisation the session ran under
	accountIDPattern = regexp.MustCompile(`"(accountUuid|organizationUuid|account_uuid|organization_uuid|userID)"\s*:\s*"[^"]+"`)
)

// keptEmail reports whether an address is not personal: reserved example and test domains (mission fiction), commit
// attribution and git remotes.
func keptEmail(addr string) bool {
	a := strings.ToLower(addr)
	domain := a[strings.LastIndex(a, "@")+1:]
	for _, suffix := range []string{".example", ".test", ".invalid", ".localhost"} {
		if strings.HasSuffix(domain, suffix) {
			return true
		}
	}
	switch domain {
	case "example.com", "example.org", "example.net", "users.noreply.github.com":
		return true
	}
	return a == "noreply@anthropic.com" || a == "git@github.com"
}

// homeDirs returns the user's home folder (and its real path, if a link) to show as "~", longest first.
func homeDirs() []string {
	home, err := os.UserHomeDir()
	if err != nil || len(home) < 2 {
		return nil
	}
	out := []string{home}
	if real, err := filepath.EvalSymlinks(home); err == nil && real != home {
		out = append(out, real)
	}
	sort.Slice(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

// machineIdentities returns patterns for the computer's user name (e.g. the owner column of `ls -l`) and host name, as
// whole words; a user name shorter than four characters is too likely to be a word in the code and is left alone.
func machineIdentities() []secretRule {
	var out []secretRule
	if host, err := os.Hostname(); err == nil && len(host) >= 4 {
		out = append(out, secretRule{Name: "host-name", Pattern: regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(host) + `\b`), Replace: "[host]"})
		if short, _, found := strings.Cut(host, "."); found && len(short) >= 4 {
			out = append(out, secretRule{Name: "host-name", Pattern: regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(short) + `\b`), Replace: "[host]"})
		}
	}
	name := os.Getenv("USER")
	if u, err := user.Current(); err == nil && u.Username != "" {
		name = u.Username
	}
	if len(name) >= 4 {
		out = append(out, secretRule{Name: "user-name", Pattern: regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`), Replace: "[user]"})
	}
	return out
}

// replaceEmails replaces each email address in line with repl(address). In JSON-escaped text an escape letter before
// "@" is not an address: `\n@router.post` is a newline and a Python decorator.
func replaceEmails(line string, repl func(string) string) string {
	var b strings.Builder
	last := 0
	for _, m := range emailPattern.FindAllStringIndex(line, -1) {
		start := m[0]
		if start > 0 && line[start-1] == '\\' {
			switch {
			case strings.HasPrefix(line[start:], "u") && start+5 <= m[1] && isHex(line[start+1:start+5]):
				start += 5 // `\u003cana@…` is "<" then the address
			case strings.ContainsRune("ntrbf", rune(line[start])):
				start++
			}
		}
		if start >= m[1] || !strings.Contains(line[start:m[1]], "@") || line[start] == '@' {
			continue
		}
		if !isWordChar(line[start]) || m[1] < len(line) && (isWordChar(line[m[1]]) || line[m[1]] == '_') {
			continue // `icu4c@79--79.1.arm64_tahoe` is a package, not an address
		}
		b.WriteString(line[last:start])
		b.WriteString(repl(line[start:m[1]]))
		last = m[1]
	}
	b.WriteString(line[last:])
	return b.String()
}

func isHex(s string) bool {
	for i := 0; i < len(s); i++ {
		if !strings.ContainsRune("0123456789abcdefABCDEF", rune(s[i])) {
			return false
		}
	}
	return true
}

// marshalLine encodes one transcript entry as a JSON line, leaving <, > and & as they are (readable in the preview).
func marshalLine(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimRight(b.String(), "\n")
}

func isWordChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func maskSecret(rule, match string) string {
	switch rule {
	case "bearer-token":
		return fmt.Sprintf("Bearer … (%d chars)", len(match))
	case "kv-secret":
		if i := strings.IndexAny(match, ":="); i >= 0 {
			return fmt.Sprintf("%s… (%d chars)", strings.TrimSpace(match[:i+1]), len(match))
		}
	}
	n := 4
	if len(match) < 8 {
		n = len(match) / 2
	}
	return fmt.Sprintf("%s… (%d chars)", match[:n], len(match))
}

func maskEmail(addr string) string {
	at := strings.LastIndex(addr, "@")
	n := 2
	if at < n {
		n = at
	}
	return addr[:n] + "***" + addr[at:]
}

// RedactText applies the secret and personal-data rules line by line and returns the redacted content and a summary
// whose findings point at lines of the redacted content.
func RedactText(raw string) (string, RedactionSummary) {
	summary := RedactionSummary{OriginalBytes: len(raw), CountsByRule: make(map[string]int)}
	text := strings.TrimRight(raw, "\n")
	if text == "" {
		return "", summary
	}
	homes := homeDirs()
	ids := machineIdentities()
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		for _, r := range rules {
			for _, m := range r.Pattern.FindAllString(line, -1) {
				summary.Findings = append(summary.Findings, Finding{Line: i + 1, Rule: r.Name, Masked: maskSecret(r.Name, m)})
				summary.CountsByRule[r.Name]++
				summary.TotalReplaced++
			}
			line = r.Pattern.ReplaceAllString(line, r.Replace)
		}
		line = replaceEmails(line, func(addr string) string {
			if keptEmail(addr) {
				return addr
			}
			summary.Findings = append(summary.Findings, Finding{Line: i + 1, Rule: "email", Masked: maskEmail(addr)})
			summary.CountsByRule["email"]++
			summary.PIIReplaced++
			return "[REDACTED_EMAIL]"
		})
		if n := len(accountIDPattern.FindAllStringIndex(line, -1)); n > 0 {
			summary.CountsByRule["account-id"] += n
			summary.PIIReplaced += n
			line = accountIDPattern.ReplaceAllString(line, `"${1}":"[REDACTED_ID]"`)
		}
		for _, h := range homes {
			if n := strings.Count(line, h); n > 0 {
				summary.CountsByRule["home-folder"] += n
				summary.PIIReplaced += n
				line = strings.ReplaceAll(line, h, "~")
			}
		}
		for _, id := range ids {
			if n := len(id.Pattern.FindAllStringIndex(line, -1)); n > 0 {
				summary.CountsByRule[id.Name] += n
				summary.PIIReplaced += n
				line = id.Pattern.ReplaceAllString(line, id.Replace)
			}
		}
		lines[i] = line
	}
	redacted := strings.Join(lines, "\n") + "\n"
	summary.RedactedBytes = len(redacted)
	summary.LineCount = len(lines)
	summary.OriginalLines = len(lines)
	return redacted, summary
}

// conversationTypes are the Claude Code entries the evaluator reads (user prompts and tool results, the agent's
// messages and tool calls, session starts); everything else Claude Code keeps for itself is left out of the upload.
var conversationTypes = map[string]bool{
	"user": true, "human": true, "assistant": true, "agent": true, "model": true, "system": true, "session_start": true,
}

// KeepConversation keeps only the conversation entries of a Claude Code JSONL transcript and counts what it drops by
// entry type ("unreadable" for a line that is not a JSON object).
func KeepConversation(raw string) (string, map[string]int) {
	dropped := make(map[string]int)
	var kept []string
	for _, line := range strings.Split(strings.TrimRight(raw, "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			dropped["unreadable"]++
			continue
		}
		_, hasKind := entry["kind"]
		_, hasActor := entry["actor"]
		kind, _ := entry["type"].(string)
		if kind == "" {
			kind, _ = entry["role"].(string)
		}
		if (hasKind && hasActor) || conversationTypes[kind] {
			kept = append(kept, line)
			continue
		}
		if kind == "" {
			kind = "untyped"
		}
		dropped[kind]++
	}
	if len(kept) == 0 {
		return "", dropped
	}
	return strings.Join(kept, "\n") + "\n", dropped
}

// InferAgentAndFormat infers schema-valid `coding_agent` and `format` slugs from a filename or `agent:format:path` spec.
func InferAgentAndFormat(spec string) (agent, format, filePath string) {
	parts := strings.SplitN(spec, ":", 3)
	if len(parts) == 3 {
		if a, ok := schemaCodingAgent(parts[0]); ok {
			return a, parts[1], parts[2]
		}
	}

	// A file added by hand (`.aisdlc/transcripts/` or `--transcript <path>`): the agent from its name, else "other";
	// the format from its extension, so a Markdown chat is read as Markdown whichever agent wrote it.
	filePath = spec
	base := strings.ToLower(filepath.Base(filePath))
	ext := strings.ToLower(filepath.Ext(filePath))
	agent = "other"
	for _, a := range []struct{ name, agent, jsonl string }{
		{"claude", "claude-code", "claude-code-jsonl"},
		{"codex", "codex-cli", "codex-jsonl"},
		{"copilot", "copilot-cli", "copilot-events-jsonl"},
		{"cursor", "cursor", "cursor-jsonl"},
		{"gemini", "gemini-cli", "jsonl"},
	} {
		if strings.Contains(base, a.name) {
			agent, format = a.agent, a.jsonl
			break
		}
	}
	switch {
	case ext == ".md" || ext == ".markdown" || ext == ".txt":
		format = "markdown"
	case format == "":
		format = "jsonl"
	}
	return agent, format, filePath
}

// schemaCodingAgent returns the `coding_agent` name the submission schema uses (aisdlc-schemas common/defs) for a name
// a learner may type, so a manifest the API checks never carries an unknown agent.
func schemaCodingAgent(a string) (string, bool) {
	switch a {
	case "claude-code", "codex-cli", "gemini-cli", "copilot-cli", "cursor", "opencode", "openhands", "antigravity", "pi", "other":
		return a, true
	case "codex":
		return "codex-cli", true
	case "copilot":
		return "copilot-cli", true
	case "gemini":
		return "gemini-cli", true
	case "aider":
		return "other", true
	case "agy":
		return "antigravity", true
	}
	return "", false
}

// DiscoverTranscripts finds transcripts in <missionDir>/.aisdlc/transcripts/ plus any explicit specs passed via --transcript.
func DiscoverTranscripts(missionDir string, explicitSpecs []string, since time.Time) ([]TranscriptCandidate, error) {
	seen := make(map[string]bool)
	var specs []string

	transcriptsDir := filepath.Join(missionDir, ".aisdlc", "transcripts")
	if entries, err := os.ReadDir(transcriptsDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			full := filepath.Join(transcriptsDir, e.Name())
			specs = append(specs, full)
		}
	}
	specs = append(specs, explicitSpecs...)

	var out []TranscriptCandidate
	for _, spec := range specs {
		agent, format, path := InferAgentAndFormat(spec)
		if !filepath.IsAbs(path) {
			path = filepath.Join(missionDir, path)
		}
		absPath, err := filepath.Abs(path)
		if err != nil {
			return nil, fmt.Errorf("resolve transcript path %s: %w", path, err)
		}
		if seen[absPath] {
			continue
		}
		seen[absPath] = true

		rawBytes, err := os.ReadFile(absPath)
		if err != nil {
			return nil, fmt.Errorf("read transcript %s: %w", absPath, err)
		}
		raw := string(rawBytes)
		var dropped map[string]int
		switch format {
		case "claude-code-jsonl", "cursor-jsonl":
			raw, dropped = KeepConversation(raw)
		case "codex-jsonl":
			raw, dropped = KeepCodexConversation(raw)
		case "copilot-events-jsonl":
			raw, dropped = KeepCopilotConversation(raw)
		}
		if n := 0; !since.IsZero() {
			raw, n = DropBefore(raw, since)
			if n > 0 {
				if dropped == nil {
					dropped = make(map[string]int)
				}
				dropped["before this session"] += n
			}
		}
		redacted, summary := RedactText(raw)
		summary.OriginalBytes = len(rawBytes)
		summary.OriginalLines = strings.Count(strings.TrimRight(string(rawBytes), "\n"), "\n") + 1
		if len(dropped) > 0 {
			summary.DroppedEntries = dropped
		}
		out = append(out, TranscriptCandidate{
			Agent:    agent,
			Format:   format,
			Path:     absPath,
			Redacted: redacted,
			Summary:  summary,
		})
	}
	return out, nil
}

// DropBefore leaves out JSONL entries timed before since (the session's start): an agent's session file can also hold
// an earlier conversation in the same folder, which is not part of this submission and is not uploaded. Entries
// without a readable top-level `timestamp` (Cursor's, Markdown) are kept.
func DropBefore(raw string, since time.Time) (string, int) {
	var kept []string
	n := 0
	for _, line := range strings.Split(strings.TrimRight(raw, "\n"), "\n") {
		var entry struct {
			Timestamp string `json:"timestamp"`
		}
		if json.Unmarshal([]byte(line), &entry) == nil && entry.Timestamp != "" {
			if t, err := time.Parse(time.RFC3339Nano, entry.Timestamp); err == nil && t.Before(since) {
				n++
				continue
			}
		}
		kept = append(kept, line)
	}
	if len(kept) == 0 || (len(kept) == 1 && strings.TrimSpace(kept[0]) == "") {
		return "", n
	}
	return strings.Join(kept, "\n") + "\n", n
}

var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// ClaudeCodeSessionFiles returns Claude Code's session transcripts (`*.jsonl`) for sessions run in missionDir and last
// written at or after since. Claude Code keeps them in <config>/projects/<missionDir, every non-alphanumeric
// character as "-">/, where <config> is $CLAUDE_CONFIG_DIR or ~/.claude. Sessions from other folders are never read.
func ClaudeCodeSessionFiles(missionDir string, since time.Time) []string {
	configDir := os.Getenv("CLAUDE_CONFIG_DIR")
	if configDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		configDir = filepath.Join(home, ".claude")
	}
	dirs := []string{missionDir}
	if real, err := filepath.EvalSymlinks(missionDir); err == nil && real != missionDir {
		dirs = append(dirs, real) // e.g. macOS /tmp -> /private/tmp: the agent may have seen either
	}
	seen := make(map[string]bool)
	var out []string
	for _, d := range dirs {
		projectDir := filepath.Join(configDir, "projects", nonAlnum.ReplaceAllString(d, "-"))
		entries, err := os.ReadDir(projectDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || filepath.Ext(e.Name()) != ".jsonl" {
				continue
			}
			info, err := e.Info()
			if err != nil || info.ModTime().Before(since) {
				continue
			}
			full := filepath.Join(projectDir, e.Name())
			if !seen[full] {
				seen[full] = true
				out = append(out, full)
			}
		}
	}
	sort.Strings(out)
	return out
}
