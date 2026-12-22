package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/aisdlcdev/aisdlc-cli/internal/redact"
	"github.com/aisdlcdev/aisdlc-cli/internal/ui"
)

// maxPreviewFindings caps the redactions listed one by one per transcript; the counts above them cover every one.
const maxPreviewFindings = 50

// saveRedactedTranscripts saves each transcript exactly as it would be uploaded under .aisdlc/transcripts-redacted/ and
// returns where each went.
func saveRedactedTranscripts(missionDir string, candidates []redact.TranscriptCandidate) ([]string, error) {
	outDir := filepath.Join(missionDir, ".aisdlc", "transcripts-redacted")
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return nil, fmt.Errorf("create %s: %w", outDir, err)
	}
	saved := make([]string, len(candidates))
	used := make(map[string]bool)
	for i, c := range candidates {
		name := filepath.Base(c.Path)
		if used[name] {
			name = fmt.Sprintf("%d-%s", i+1, name)
		}
		used[name] = true
		saved[i] = filepath.Join(outDir, name)
		if err := os.WriteFile(saved[i], []byte(c.Redacted), 0o600); err != nil {
			return nil, fmt.Errorf("write redacted transcript: %w", err)
		}
	}
	return saved, nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// redactionKinds name the personal-detail rules counted in the preview, in order; every other rule is a secret.
var redactionKinds = []struct{ rule, label string }{
	{"email", "email address(es)"},
	{"account-id", "account ID(s)"},
	{"home-folder", "home folder path(s) (shown as ~)"},
	{"user-name", "of your user name"},
	{"host-name", "of this computer's name"},
}

// printRedactionPreview is the redaction preview: per transcript, what was read and what is uploaded, what was left out
// and what was redacted (line by line for secrets and email addresses, in the saved copy's lines).
func printRedactionPreview(p *ui.Printer, candidates []redact.TranscriptCandidate, saved []string) {
	p.Title("Transcript redaction preview", "Nothing is uploaded until you agree.")
	for i, c := range candidates {
		s := c.Summary
		if i > 0 {
			p.Blank()
		}
		p.Line(p.Bold(fmt.Sprintf("[%d] %s", i+1, c.Agent)) + p.Dim(" · "+c.Format))
		fields := []ui.Field{{Label: "Read from", Value: fmt.Sprintf("%s (%d lines, %s)", c.Path, s.OriginalLines, humanBytes(s.OriginalBytes))}}
		if c.Redacted == "" {
			fields = append(fields, ui.Field{Label: "Uploaded", Value: "nothing (no conversation entries in it)"})
		} else {
			fields = append(fields, ui.Field{Label: "Uploaded", Value: fmt.Sprintf("%s (%d lines, %s): open it to see exactly what is sent",
				saved[i], s.LineCount, humanBytes(s.RedactedBytes))})
		}
		if len(s.DroppedEntries) > 0 {
			total := 0
			for _, n := range s.DroppedEntries {
				total += n
			}
			fields = append(fields, ui.Field{Label: "Left out", Value: fmt.Sprintf("%d entries the agent keeps for itself, not the conversation (%s)",
				total, countList(s.DroppedEntries))})
		}
		secrets := s.TotalReplaced
		for _, k := range redactionKinds {
			secrets -= s.CountsByRule[k.rule]
		}
		var parts []string
		if secrets > 0 {
			parts = append(parts, plural(secrets, "secret", "secrets"))
		}
		for _, k := range redactionKinds {
			if n := s.CountsByRule[k.rule]; n > 0 {
				parts = append(parts, fmt.Sprintf("%d %s", n, k.label))
			}
		}
		redacted := "nothing found to redact"
		if len(parts) > 0 {
			redacted = strings.Join(parts, ", ")
		}
		fields = append(fields, ui.Field{Label: "Redacted", Value: redacted})
		p.Fields(fields...)
		for j, f := range s.Findings {
			if j == maxPreviewFindings {
				p.Note(fmt.Sprintf("  ... and %d more, each marked [REDACTED_...] in the uploaded file", len(s.Findings)-j))
				break
			}
			p.Note(fmt.Sprintf("  line %-6d %-24s %s", f.Line, f.Rule, f.Masked))
		}
	}
	p.Blank()
	p.Note("Code, commands and file contents the agent saw stay in. Check the uploaded file for anything else you would not share.")
}

var (
	mdList     = regexp.MustCompile(`^(\s*)([-*]|\d+\.)\s+(.*)$`)
	mdEmphasis = regexp.MustCompile(`\*\*([^*]+)\*\*|__([^_]+)__`)
	mdItalic   = regexp.MustCompile(`(^|\s)_([^_]+)_($|[\s.,])`)
)

// printMarkdown shows the briefing's Markdown in a terminal: headings as a title and sections, paragraphs wrapped,
// lists as lists, code blocks as they are, the closing note dim.
func printMarkdown(p *ui.Printer, md string) {
	style := func(s string) string {
		s = mdEmphasis.ReplaceAllStringFunc(s, func(m string) string { return p.Bold(strings.Trim(m, "*_")) })
		return mdItalic.ReplaceAllString(s, "$1$2$3")
	}
	var para []string
	flush := func() {
		if len(para) > 0 {
			p.Para(style(strings.Join(para, " ")))
			para = nil
		}
	}
	inCode := false
	first := true
	heading := false // a heading was the last thing written: the empty line under it is dropped
	for _, line := range strings.Split(md, "\n") {
		trimmed := strings.TrimSpace(line)
		wasHeading := heading
		heading = false
		switch {
		case strings.HasPrefix(trimmed, "```"):
			flush()
			inCode = !inCode
		case inCode:
			p.Line("    " + p.Accent(line))
		case strings.HasPrefix(line, "# "):
			flush()
			if !first {
				p.Blank()
			}
			p.Title(strings.TrimPrefix(line, "# "), "")
			heading = true
		case strings.HasPrefix(line, "## "), strings.HasPrefix(line, "### "):
			flush()
			p.Section(strings.TrimLeft(line, "# "))
			heading = true
		case trimmed == "---":
			flush()
			p.Blank()
			p.Rule()
		case trimmed == "":
			flush()
			if !wasHeading {
				p.Blank()
			}
		case mdList.MatchString(line):
			flush()
			m := mdList.FindStringSubmatch(line)
			if strings.HasSuffix(m[2], ".") {
				p.Line(strings.Repeat(" ", 2+len(m[1])) + p.Bold(m[2]) + " " + style(m[3]))
			} else {
				p.Bullets(style(m[3]))
			}
		case strings.HasPrefix(trimmed, "_") && strings.HasSuffix(trimmed, "_"):
			flush()
			p.Note(strings.Trim(trimmed, "_"))
		default:
			para = append(para, trimmed)
		}
		first = false
	}
	flush()
}
