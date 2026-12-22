package redact

import (
	"reflect"
	"testing"
)

func TestShellEditedFilesFindsWritesNotReads(t *testing.T) {
	const dir = "/work/m001"
	for cmd, want := range map[string][]string{
		// the shapes an OpenCode agent used in a real m001-pilot run
		"cd /work/m001 && cat > src/Idem.java <<'EOF'\npackage x;\nclass A { int b = c > d ? 1 : 2; }\nEOF":                                      {"src/Idem.java"},
		"cd /work/m001 && python3 - <<'PY'\np='src/Svc.java'\ns=open(p).read()\nold='''a > b'''\ns=s.replace(old,'c')\nopen(p,'w').write(s)\nPY": {"src/Svc.java"},
		"python3 - <<'PY'\nfrom pathlib import Path\nPath('SOLUTION.md').write_text('x')\nPY":                                                    {"SOLUTION.md"},
		"python3 - <<'PY'\nwith open('/work/m001/a.py', 'w') as f:\n    f.write('x')\nPY":                                                        {"a.py"},
		"node <<'JS'\nconst f = 'b.ts'\nrequire('fs').writeFileSync(f, 'x')\nJS":                                                                 {"b.ts"},
		"echo 'mode: x' >> local/sim.yaml && echo done":                                                                                          {"local/sim.yaml"},
		"printf 'a' | tee -a notes.txt":     {"notes.txt"},
		"sed -i '' 's/a > b/c/' src/A.java": {"src/A.java"},
		"apply_patch <<'PATCH'\n*** Begin Patch\n*** Update File: app/x.py\n@@\n-a\n+b\n*** End Patch\nPATCH": {"app/x.py"},
		"cd sub && cat > b.txt <<EOF\nx\nEOF": {"b.txt"},
		// the shapes an OpenHands agent used: Python scripts joining a Path folder, a deleting rm, an inline script
		"python3 - <<'PY'\nfrom pathlib import Path\nroot=Path('src/pay')\np=root/'View.java'; s=p.read_text(); p.write_text(s)\np=root / 'Snap.java'; p.write_text('x')\nPY":                                                            {"src/pay/View.java", "src/pay/Snap.java"},
		"python3 - <<'PY'\nfrom pathlib import Path\nbase = Path('src/main')\ndef replace(file, old, new):\n    p = base / file\n    p.write_text(p.read_text().replace(old, new))\nreplace('a/Rec.java', 'import x;', 'import y;')\nPY": {"src/main/a/Rec.java"},
		"python3 - <<'PY'\nfrom pathlib import Path\nr=Path('src/test')\nfor f in ('p/ATest.java','q/BTest.java'):\n    p=r/f; p.write_text(p.read_text())\nPY":                                                                          {"src/test/p/ATest.java", "src/test/q/BTest.java"},
		"git status; rm src/pay/{Dup,Unresolved}Exception.java && ./mvnw test": {"src/pay/DupException.java", "src/pay/UnresolvedException.java"},
		"git rm -q old.sql": {"old.sql"},
		`python3 -c 'from pathlib import Path; p=Path("SOLUTION.md"); p.write_text("x")' && git diff --check`: {"SOLUTION.md"},
		// reads and plumbing: no edit
		"cat SOLUTION.md && echo \"---DOCS--- -> here\" && ls -R docs": nil,
		"./mvnw test 2>&1 | tail -40":                                  nil,
		"cat README.md 2>/dev/null | head -50":                         nil,
		"echo hi >&2; git log --oneline | head":                        nil,
		"sed -n '1,240p' src/A.java":                                   nil,
		"python3 - <<'PY'\nprint(open('a.txt').read())\nPY":            nil,
		"docker compose logs app1 > /dev/null":                         nil,
		"cat > ~/notes.txt <<EOF\nx\nEOF":                              nil,
		"./mvnw test > /tmp/test.log 2>&1; rm -f /tmp/test.log":        nil,
		"docker rm -f app1; docker compose rm -sf":                     nil,
		"python3 - <<'PY'\nfrom pathlib import Path\nroot=Path('src')\nprint((root/'A.java').read_text())\nPY":                   nil,
		"python3 - <<'PY'\nfrom pathlib import Path\nfor p in Path('src').rglob('*.java'):\n    p.write_text(p.read_text())\nPY": nil,
	} {
		if got := ShellEditedFiles(cmd, "", dir); !reflect.DeepEqual(got, want) {
			t.Errorf("%q:\n got %v\nwant %v", cmd, got, want)
		}
	}
	if got := ShellEditedFiles("cat > b.txt <<EOF\nx\nEOF", dir+"/sub", dir); !reflect.DeepEqual(got, []string{"sub/b.txt"}) {
		t.Errorf("workdir: got %v", got)
	}
}
