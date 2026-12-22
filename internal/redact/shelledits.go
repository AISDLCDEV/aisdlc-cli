package redact

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var (
	heredocOpen   = regexp.MustCompile(`<<-?\s*(['"]?)([A-Za-z_][A-Za-z0-9_]*)(['"]?)`)
	quoted        = regexp.MustCompile(`'[^']*'|"(?:[^"\\]|\\.)*"`)
	redirectTo    = regexp.MustCompile(`(?:^|[^0-9&>=\-])>>?\s*([^\s;&|<>()]+)`)
	teeTo         = regexp.MustCompile(`\btee\s+(?:-a\s+)?([^\s;&|<>()-][^\s;&|<>()]*)`)
	sedInPlace    = regexp.MustCompile(`\b(?:sed\s+-i|perl\s+-p?i)\S*\s+([^;&|]*)`)
	patchFile     = regexp.MustCompile(`\*\*\* (?:Add|Update|Delete) File: ([^\n]+)|\*\*\* Move to: ([^\n]+)`)
	pyOpenLiteral = regexp.MustCompile(`open\(\s*(?:r|f)?(['"])([^'"]+)['"]\s*,\s*(?:mode\s*=\s*)?['"][wax]`)
	pyOpenVar     = regexp.MustCompile(`open\(\s*([A-Za-z_][A-Za-z0-9_]*)\s*,\s*(?:mode\s*=\s*)?['"][wax]`)
	pyWriteText   = regexp.MustCompile(`(?:Path\(\s*(['"])([^'"]+)['"]\s*\)|\b([A-Za-z_][A-Za-z0-9_]*))\.write_(?:text|bytes)\(`)
	nodeWrite     = regexp.MustCompile(`\b(?:writeFileSync|appendFileSync|writeFile)\(\s*(?:(['"])([^'"]+)['"]|([A-Za-z_][A-Za-z0-9_]*))`)
	removeFiles   = regexp.MustCompile(`(?:^|[;&|(]|\bxargs)\s*(?:git\s+)?rm\s+((?:-\S+\s+)*)([^;&|<>()]+)`)
	pyInline      = regexp.MustCompile(`\b(?:python3?|node)\s+-[ce]\s+('[^']*'|"(?:[^"\\]|\\.)*")`)
	pyWrites      = regexp.MustCompile(`\.(?:write_text|write_bytes|unlink|rename|replace_text)\(|\bopen\([^)]*['"][wax]|os\.remove\(|writeFileSync\(`)
	pyBaseVar     = regexp.MustCompile(`(?m)\b([A-Za-z_][A-Za-z0-9_]*)\s*=\s*Path\(\s*['"]([^'"\n]+)['"]\s*\)`)
	pyJoinLiteral = regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]*)\s*/\s*(['"])([^'"\n]+)['"]`)
	pyJoinVar     = regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]*)\s*/\s*[A-Za-z_][A-Za-z0-9_]*\b`)
	pyFileLiteral = regexp.MustCompile(`['"]([A-Za-z0-9_][A-Za-z0-9_./-]*\.(?:java|kt|py|ts|tsx|js|jsx|mjs|cs|go|rs|rb|md|ya?ml|json|sql|xml|properties|toml|ini|cfg|txt|sh|html|css|gradle|csproj|sln|env))['"]`)
	braceList     = regexp.MustCompile(`^(.*)\{([^{}]*,[^{}]*)\}(.*)$`)
)

// ShellEditedFiles returns the files a shell command writes, relative to missionDir when inside it: redirections
// (`cat > f <<'EOF'`, `echo … >> f`), `tee`, `sed -i` / `perl -pi`, an `apply_patch` heredoc, and a Python or Node
// heredoc or `-c` script that opens a file for writing (`p='f'; open(p,'w')`, `Path('f').write_text`, `root / 'f'`,
// `writeFileSync('f')`), and `rm` / `git rm` (a deleted file is an edit too). Files outside the mission folder are left out.
// Agents that have no edit tool, or prefer the shell, edit this way; without it their edits would count only as
// commands. workdir is where the command ran ("" for missionDir). It reads the command only and can miss an edit, but
// the submitted diff, not this, is what decides the outcome.
func ShellEditedFiles(command, workdir, missionDir string) []string {
	if workdir == "" {
		workdir = missionDir
	}
	var found []string
	add := func(p string) {
		p = strings.Trim(strings.TrimSpace(p), `'"`)
		if p == "" || strings.HasPrefix(p, "/dev/") || strings.HasPrefix(p, "&") || strings.ContainsAny(p, "$`*") {
			return
		}
		if strings.HasPrefix(p, "~/") || p == "~" {
			return // outside the mission folder, and the redaction shows the home folder as ~ anyway
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(workdir, p)
		}
		p = relativeTo(filepath.Clean(p), missionDir)
		if filepath.IsAbs(p) || p == "." || strings.HasPrefix(p, "../") {
			return // outside the mission folder (a log in /tmp, say): not part of the solution
		}
		for _, f := range found {
			if f == p {
				return
			}
		}
		found = append(found, p)
	}

	shellLines, bodies := splitHeredocs(command)
	for _, line := range shellLines {
		bare := quoted.ReplaceAllString(line, "''")
		for _, m := range redirectTo.FindAllStringSubmatch(bare, -1) {
			add(m[1])
		}
		for _, m := range teeTo.FindAllStringSubmatch(bare, -1) {
			add(m[1])
		}
		for _, m := range sedInPlace.FindAllStringSubmatch(bare, -1) {
			if args := strings.Fields(m[1]); len(args) > 0 {
				add(args[len(args)-1])
			}
		}
		for _, m := range removeFiles.FindAllStringSubmatch(bare, -1) {
			for _, arg := range strings.Fields(m[2]) {
				for _, f := range expandBraces(arg) {
					add(f)
				}
			}
		}
		for _, m := range pyInline.FindAllStringSubmatch(line, -1) {
			body := m[1][1 : len(m[1])-1]
			bodies = append(bodies, heredoc{opener: "python3", body: body})
		}
	}
	for _, h := range bodies {
		for _, m := range patchFile.FindAllStringSubmatch(h.body, -1) {
			add(m[1] + m[2])
		}
		if !isScriptOpener(h.opener) {
			continue
		}
		vars := stringVars(h.body)
		for _, m := range pyOpenLiteral.FindAllStringSubmatch(h.body, -1) {
			add(m[2])
		}
		for _, m := range pyOpenVar.FindAllStringSubmatch(h.body, -1) {
			add(vars[m[1]])
		}
		for _, m := range pyWriteText.FindAllStringSubmatch(h.body, -1) {
			if m[2] != "" {
				add(m[2])
			} else {
				add(vars[m[3]])
			}
		}
		for _, m := range nodeWrite.FindAllStringSubmatch(h.body, -1) {
			if m[2] != "" {
				add(m[2])
			} else {
				add(vars[m[3]])
			}
		}
		for _, f := range joinedPaths(h.body) {
			add(f)
		}
	}
	return found
}

// joinedPaths finds the files a Python script that writes or deletes files reaches through a folder held in a Path
// variable: `root / 'ReportView.java'`, and, when the script joins that folder with a variable (`p = base / file`
// in a helper or a loop), each file-like string literal in it, under that folder. A script that only reads finds
// none; a folder walked with glob or rglob is not named.
func joinedPaths(script string) []string {
	if !pyWrites.MatchString(script) {
		return nil
	}
	bases := map[string]string{}
	for _, m := range pyBaseVar.FindAllStringSubmatch(script, -1) {
		if pyFileLiteral.MatchString("'" + m[2] + "'") {
			continue // a file, not a folder: stringVars already has it
		}
		bases[m[1]] = m[2]
	}
	var out []string
	for _, m := range pyJoinLiteral.FindAllStringSubmatch(script, -1) {
		if dir, ok := bases[m[1]]; ok {
			out = append(out, filepath.Join(dir, m[3]))
		}
	}
	var joined []string
	for _, m := range pyJoinVar.FindAllStringSubmatch(script, -1) {
		if dir, ok := bases[m[1]]; ok && !slices.Contains(joined, dir) {
			joined = append(joined, dir)
		}
	}
	if len(joined) == 1 { // with two folders it is unclear which a literal belongs to
		for _, m := range pyFileLiteral.FindAllStringSubmatch(script, -1) {
			if !strings.HasPrefix(m[1], joined[0]) && !strings.HasPrefix(m[1], "/") {
				out = append(out, filepath.Join(joined[0], m[1]))
			}
		}
	}
	return out
}

// expandBraces expands one shell brace list: src/{A,B}.java → src/A.java, src/B.java.
func expandBraces(arg string) []string {
	m := braceList.FindStringSubmatch(arg)
	if m == nil {
		return []string{arg}
	}
	var out []string
	for _, part := range strings.Split(m[2], ",") {
		out = append(out, expandBraces(m[1]+part+m[3])...)
	}
	return out
}

type heredoc struct{ opener, body string }

// splitHeredocs separates a command's shell lines from its heredoc bodies (each with the line that opened it).
func splitHeredocs(command string) ([]string, []heredoc) {
	var shell []string
	var docs []heredoc
	lines := strings.Split(command, "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		shell = append(shell, line)
		m := heredocOpen.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		var body []string
		for i++; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == m[2] {
				break
			}
			body = append(body, lines[i])
		}
		docs = append(docs, heredoc{opener: line, body: strings.Join(body, "\n")})
	}
	return shell, docs
}

func isScriptOpener(line string) bool {
	for _, f := range strings.Fields(line) {
		base := filepath.Base(f)
		if strings.HasPrefix(base, "python") || base == "node" || base == "ruby" {
			return true
		}
	}
	return false
}

// stringVars maps `name = 'value'` (and Python's `name = Path('value')`) assignments in a script to their values.
var stringAssign = regexp.MustCompile(`(?m)\b([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(?:Path\(\s*)?(['"])([^'"\n]+)['"]`)

func stringVars(script string) map[string]string {
	vars := make(map[string]string)
	for _, m := range stringAssign.FindAllStringSubmatch(script, -1) {
		vars[m[1]] = m[3]
	}
	return vars
}
