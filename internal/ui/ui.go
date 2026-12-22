// Package ui formats the CLI's output: a title per command, sections, aligned fields, wrapped paragraphs, lists,
// quoted answers and status lines. In a terminal it adds colour and wraps text to the window (at most MaxWidth);
// otherwise (piped, a coding agent, tests, NO_COLOR) the same layout comes out as plain text, lines unwrapped.
package ui

import (
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

// MaxWidth is the widest a wrapped line gets, however wide the terminal.
const MaxWidth = 88

const (
	reset  = "\x1b[0m"
	bold   = "\x1b[1m"
	dim    = "\x1b[2m"
	red    = "\x1b[31m"
	green  = "\x1b[32m"
	yellow = "\x1b[33m"
	blue   = "\x1b[34m"
	cyan   = "\x1b[36m"
)

// Printer writes formatted output to one writer.
type Printer struct {
	w     *tracker
	color bool
	width int // 0: do not wrap
}

// New returns a Printer. color adds ANSI styles; width > 0 wraps paragraphs to that many columns (capped at MaxWidth).
func New(w io.Writer, color bool, width int) *Printer {
	if width > MaxWidth {
		width = MaxWidth
	}
	if width > 0 && width < 40 {
		width = 40
	}
	return &Printer{w: &tracker{w: w, blank: true}, color: color, width: width}
}

// tracker remembers whether the output so far ends in an empty line (or nothing yet), so Blank never doubles one.
type tracker struct {
	w     io.Writer
	last  [2]byte
	n     int
	blank bool
}

func (t *tracker) Write(b []byte) (int, error) {
	for _, c := range b {
		t.last[0], t.last[1] = t.last[1], c
		t.n++
	}
	t.blank = t.n == 0 || (t.n >= 2 && t.last == [2]byte{'\n', '\n'})
	return t.w.Write(b)
}

// Plain is a Printer without colour or wrapping, for building text that goes into a file or an error.
func Plain(w io.Writer) *Printer { return New(w, false, 0) }

func (p *Printer) style(s string, codes ...string) string {
	if !p.color || s == "" {
		return s
	}
	return strings.Join(codes, "") + s + reset
}

// Bold, Dim, Accent, Good, Warn and Bad style a piece of text for use inside other lines.
func (p *Printer) Bold(s string) string   { return p.style(s, bold) }
func (p *Printer) Dim(s string) string    { return p.style(s, dim) }
func (p *Printer) Accent(s string) string { return p.style(s, cyan) }
func (p *Printer) Good(s string) string   { return p.style(s, green) }
func (p *Printer) Warn(s string) string   { return p.style(s, yellow) }
func (p *Printer) Bad(s string) string    { return p.style(s, red) }

var codeSpan = regexp.MustCompile("`([^`\n]+)`")

var ansiCode = regexp.MustCompile("\x1b\\[[0-9;]*m")

// visible is how many columns s takes on screen: its runes without colour codes.
func visible(s string) int { return utf8.RuneCountInString(ansiCode.ReplaceAllString(s, "")) }

// inline styles `code` spans: in colour the backticks go and the command is cyan; plain text keeps the backticks.
func (p *Printer) inline(s string) string {
	if !p.color {
		return s
	}
	return codeSpan.ReplaceAllString(s, cyan+"$1"+reset)
}

// Blank writes an empty line, unless the output already ends in one or nothing was written yet.
func (p *Printer) Blank() {
	if !p.w.blank {
		fmt.Fprintln(p.w)
	}
}

// Line writes s as it is, then a newline.
func (p *Printer) Line(s string) { fmt.Fprintln(p.w, s) }

// Title starts a command's output: "◆ title" in bold, then an optional dim subtitle under it, then a blank line.
func (p *Printer) Title(title, subtitle string) {
	fmt.Fprintf(p.w, "%s %s\n", p.style("◆", bold, blue), p.Bold(title))
	if subtitle != "" {
		p.Note(subtitle)
	}
	p.Blank()
}

// Section writes a heading with a blank line before it.
func (p *Printer) Section(name string) {
	p.Blank()
	fmt.Fprintln(p.w, p.style(name, bold, cyan))
}

// Para writes a wrapped paragraph indented by two spaces. Blank lines in text separate paragraphs.
func (p *Printer) Para(text string) { p.indented(text, "  ", "  ") }

// Text writes a wrapped paragraph without indent.
func (p *Printer) Text(text string) { p.indented(text, "", "") }

// Note writes a dim wrapped paragraph indented by two spaces.
func (p *Printer) Note(text string) {
	for _, l := range p.wrapLines(text, 2) {
		fmt.Fprintln(p.w, "  "+p.Dim(l))
	}
}

func (p *Printer) indented(text, first, rest string) {
	for i, l := range p.wrapLines(text, utf8.RuneCountInString(first)) {
		prefix := rest
		if i == 0 {
			prefix = first
		}
		if l == "" {
			fmt.Fprintln(p.w)
			continue
		}
		fmt.Fprintln(p.w, prefix+p.inline(l))
	}
}

// Field is one label and value in an aligned list.
type Field struct{ Label, Value string }

// Fields writes labels in a dim column and values beside them, wrapped under the value column.
func (p *Printer) Fields(fields ...Field) {
	n := 0
	for _, f := range fields {
		n = max(n, utf8.RuneCountInString(f.Label))
	}
	for _, f := range fields {
		pad := strings.Repeat(" ", n-utf8.RuneCountInString(f.Label))
		lines := p.wrapLines(f.Value, n+4)
		fmt.Fprintf(p.w, "  %s%s  %s\n", p.Dim(f.Label), pad, p.inline(lines[0]))
		for _, l := range lines[1:] {
			fmt.Fprintf(p.w, "%s%s\n", strings.Repeat(" ", n+4), p.inline(l))
		}
	}
}

// Bullets writes a "•" list, each item wrapped under its text.
func (p *Printer) Bullets(items ...string) {
	for _, it := range items {
		p.item(p.Dim("•"), 1, it)
	}
}

// Numbered writes a "1." list, each item wrapped under its text.
func (p *Printer) Numbered(items ...string) {
	for i, it := range items {
		label := fmt.Sprintf("%d.", i+1)
		p.item(p.Bold(label), utf8.RuneCountInString(label), it)
	}
}

func (p *Printer) item(marker string, markerWidth int, text string) {
	indent := 2 + markerWidth + 1
	for i, l := range p.wrapLines(text, indent) {
		if i == 0 {
			fmt.Fprintf(p.w, "  %s %s\n", marker, p.inline(l))
		} else {
			fmt.Fprintf(p.w, "%s%s\n", strings.Repeat(" ", indent), p.inline(l))
		}
	}
}

// Command writes a command to run, on its own line: "  $ aisdlc consent".
func (p *Printer) Command(cmd string) {
	fmt.Fprintf(p.w, "  %s %s\n", p.Dim("$"), p.Accent(cmd))
}

// Quote writes who said something and then their words behind a bar, wrapped.
func (p *Printer) Quote(who, text string) {
	if who != "" {
		fmt.Fprintf(p.w, "  %s\n", p.Bold(who))
	}
	bar := p.style("│", blue)
	for _, l := range p.wrapLines(text, 4) {
		if l == "" {
			fmt.Fprintf(p.w, "  %s\n", bar)
			continue
		}
		fmt.Fprintf(p.w, "  %s %s\n", bar, p.inline(l))
	}
}

// Success, Warning and Failure write a status line with a mark: ✓, ! or ✗.
func (p *Printer) Success(text string) { p.status(p.style("✓", bold, green), text) }
func (p *Printer) Warning(text string) { p.status(p.style("!", bold, yellow), text) }
func (p *Printer) Failure(text string) { p.status(p.style("✗", bold, red), text) }

func (p *Printer) status(mark, text string) {
	for i, l := range p.wrapLines(text, 4) {
		if i == 0 {
			fmt.Fprintf(p.w, "  %s %s\n", mark, p.inline(l))
		} else {
			fmt.Fprintf(p.w, "    %s\n", p.inline(l))
		}
	}
}

// Ask writes a question for a y/N answer, without a newline: "? question [y/N] ".
func (p *Printer) Ask(question string) {
	fmt.Fprintf(p.w, "  %s %s %s ", p.style("?", bold, yellow), p.Bold(question), p.Dim("[y/N]"))
}

// Rule writes a thin line across the text width.
func (p *Printer) Rule() {
	n := p.width
	if n == 0 {
		n = 60
	}
	fmt.Fprintln(p.w, p.Dim(strings.Repeat("─", n)))
}

// wrapLines splits text into lines of at most width-indent columns (no wrapping when width is 0), breaking only at
// spaces so paths and URLs stay whole. Newlines in text are kept.
func (p *Printer) wrapLines(text string, indent int) []string {
	var out []string
	limit := p.width - indent
	// a `code` span never breaks: its spaces become \x00 while wrapping
	text = codeSpan.ReplaceAllStringFunc(text, func(s string) string { return strings.ReplaceAll(s, " ", "\x00") })
	defer func() {
		for i := range out {
			out[i] = strings.ReplaceAll(out[i], "\x00", " ")
		}
	}()
	for _, line := range strings.Split(text, "\n") {
		if p.width == 0 || visible(line) <= limit {
			out = append(out, line)
			continue
		}
		cur := ""
		for _, word := range strings.Fields(line) {
			switch {
			case cur == "":
				cur = word
			case visible(cur)+1+visible(word) <= limit:
				cur += " " + word
			default:
				out = append(out, cur)
				cur = word
			}
		}
		out = append(out, cur)
	}
	return out
}

// Pretty tells whether output to a terminal gets colour and wrapping, and how wide: not when NO_COLOR is set or TERM
// is dumb (then plain text, unwrapped), FORCE_COLOR turns colour on anyway. width 0 means 80.
func Pretty(isTTY bool, env map[string]string, width int) (color bool, wrap int) {
	if env["FORCE_COLOR"] != "" && env["FORCE_COLOR"] != "0" {
		isTTY = true
	}
	if !isTTY || env["NO_COLOR"] != "" || env["TERM"] == "dumb" || !ansiTerminal(env) {
		return false, 0
	}
	if width <= 0 {
		width = 80
	}
	return true, width - 2
}
