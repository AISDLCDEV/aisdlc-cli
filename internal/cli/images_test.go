package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aisdlcdev/aisdlc-cli/internal/api"
	"github.com/aisdlcdev/aisdlc-cli/internal/config"
)

// testCompose is shaped like a mission's docker-compose.yml (yaml.dump).
const testCompose = `# Local environment: see local/README.md
services:
  postgres:
    image: postgres:16.10-alpine@sha256:01
    environment:
      POSTGRES_DB: reports
  provider:
    image: ghcr.io/aisdlcdev/example-sim@sha256:aa
    ports:
    - ${EXAMPLE_SIM_PORT:-9090}:9090
  downstream:
    image: 'ghcr.io/aisdlcdev/example-stub@sha256:bb'
  app1:
    image: ${REPORTS_IMAGE:-report-service-local}
volumes:
  data:
    image: ghcr.io/aisdlcdev/not-a-service@sha256:cc
`

func stubDockerLogin(t *testing.T, fn func(registry, username, password string) error) {
	t.Helper()
	saved := dockerLogin
	dockerLogin = fn
	t.Cleanup(func() { dockerLogin = saved })
}

func testPull(password string) *api.ImagePull {
	p := &api.ImagePull{Registry: "acr.example", Username: "learner-s1", Password: password, ExpiresAt: "2099-01-01T00:00:00Z"}
	p.Rewrite.From, p.Rewrite.To = "ghcr.io/aisdlcdev/", "acr.example/learner/"
	return p
}

func TestComposeImagesFindsOnlyServicesUnderThePrefix(t *testing.T) {
	got := composeImages(testCompose, "ghcr.io/aisdlcdev/")
	want := map[string]string{
		"provider":   "ghcr.io/aisdlcdev/example-sim@sha256:aa",
		"downstream": "ghcr.io/aisdlcdev/example-stub@sha256:bb",
	}
	if len(got) != len(want) || got["provider"] != want["provider"] || got["downstream"] != want["downstream"] {
		t.Fatalf("composeImages = %v, want %v", got, want)
	}
}

func TestWriteComposeOverrideIsGitExcludedAndSkipsReposWithoutCompose(t *testing.T) {
	dir := t.TempDir()
	if wrote, err := writeComposeOverride(dir, testPull("p")); wrote || err != nil {
		t.Fatalf("no compose file: wrote=%v err=%v", wrote, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte(testCompose), 0o644); err != nil {
		t.Fatal(err)
	}
	if wrote, err := writeComposeOverride(dir, testPull("p")); !wrote || err != nil {
		t.Fatalf("wrote=%v err=%v", wrote, err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, ComposeOverride))
	for _, want := range []string{
		"services:\n  downstream:\n    image: acr.example/learner/example-stub@sha256:bb\n",
		"  provider:\n    image: acr.example/learner/example-sim@sha256:aa\n",
	} {
		if !strings.Contains(string(got), want) {
			t.Fatalf("override missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(string(got), "postgres") || strings.Contains(string(got), "not-a-service") {
		t.Fatalf("override rewrote an image outside the prefix:\n%s", got)
	}
	exclude, _ := os.ReadFile(filepath.Join(dir, ".git", "info", "exclude"))
	if !strings.Contains(string(exclude), ComposeOverride) {
		t.Fatalf("override not git-excluded: %q", exclude)
	}
}

func TestSetupImagesReportsDockerProblemsWithoutFailing(t *testing.T) {
	stubDockerLogin(t, func(string, string, string) error { return errors.New("Docker is not running") })
	state := &config.SessionState{}
	var out bytes.Buffer
	ok, line, err := setupImages(t.TempDir(), testPull("secret-pw"), state)
	out.WriteString(line)
	if ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if !strings.Contains(out.String(), "run `aisdlc images` when Docker is running") || strings.Contains(out.String(), "secret-pw") {
		t.Fatalf("unexpected output: %s", out.String())
	}
	if state.ImageRegistry != "acr.example" || state.ImagesExpireAt != "2099-01-01T00:00:00Z" {
		t.Fatalf("state not recorded: %+v", state)
	}
}

func TestImagesRenewsCredentialsAndSignsInAgain(t *testing.T) {
	t.Setenv("AISDLC_CONFIG_DIR", t.TempDir())
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/sessions/sess-9/image-pull" {
			http.NotFound(w, r)
			return
		}
		calls++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"image_pull": testPull("renewed-pw")})
	}))
	defer srv.Close()
	if err := config.SaveUserConfig(&config.UserConfig{APIURL: srv.URL, Token: "tok"}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := config.SaveSessionState(dir, &config.SessionState{SessionID: "sess-9"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte(testCompose), 0o644); err != nil {
		t.Fatal(err)
	}
	var passwords []string
	stubDockerLogin(t, func(_, _, password string) error { passwords = append(passwords, password); return nil })

	var out, errBuf bytes.Buffer
	if code := RunWithEnv([]string{"images", "--dir", dir}, strings.NewReader(""), &out, &errBuf, EnvOptions{}); code != 0 {
		t.Fatalf("images failed (%d): %s", code, errBuf.String())
	}
	if calls != 1 || len(passwords) != 1 || passwords[0] != "renewed-pw" || strings.Contains(out.String(), "renewed-pw") {
		t.Fatalf("calls=%d passwords=%v out=%s", calls, passwords, out.String())
	}
	state, _ := config.LoadSessionState(dir)
	if state.ImageRegistry != "acr.example" {
		t.Fatalf("session state not updated: %+v", state)
	}

	stubDockerLogin(t, func(string, string, string) error { return errors.New("Docker is not running") })
	if code := RunWithEnv([]string{"images", "--dir", dir}, strings.NewReader(""), &out, &errBuf, EnvOptions{}); code == 0 {
		t.Fatal("images must fail when Docker cannot sign in")
	}
}

func TestDockerLoginErrorNamesOnlyAnUnreachableDaemonNotRunning(t *testing.T) {
	down := "Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?"
	if err := dockerLoginError(down); err == nil || err.Error() != "Docker is not running" {
		t.Fatalf("unreachable daemon: got %v", err)
	}
	refused := `Error response from daemon: Get "https://registry.example/v2/": net/http: TLS handshake timeout`
	err := dockerLoginError(refused)
	if err == nil || !strings.Contains(err.Error(), "TLS handshake timeout") || strings.Contains(err.Error(), "not running") {
		t.Fatalf("registry error must show Docker's own message: got %v", err)
	}
}

func TestFreshCredentialsAreRetriedOnlyWhileTheRegistrySaysUnauthorized(t *testing.T) {
	saved := freshLoginWaits
	freshLoginWaits = []time.Duration{0, 0, 0}
	t.Cleanup(func() { freshLoginWaits = saved })

	calls := 0
	stubDockerLogin(t, func(_, _, pw string) error {
		calls++
		if pw != "pw" {
			t.Fatalf("retried with another password %q", pw)
		}
		if calls < 3 {
			return errors.New(`docker login failed: Error response from daemon: Get "https://acr.example/v2/": unauthorized`)
		}
		return nil
	})
	if err := loginFresh("acr.example", "u", "pw"); err != nil || calls != 3 {
		t.Fatalf("got %v after %d calls, want success on the third", err, calls)
	}

	calls = 0
	stubDockerLogin(t, func(string, string, string) error { calls++; return errors.New("Docker is not running") })
	if err := loginFresh("acr.example", "u", "pw"); err == nil || calls != 1 {
		t.Fatalf("a non-credential failure must not be retried: %v after %d calls", err, calls)
	}

	calls = 0
	stubDockerLogin(t, func(string, string, string) error { calls++; return errors.New("unauthorized") })
	if err := loginFresh("acr.example", "u", "pw"); err == nil || calls != 4 {
		t.Fatalf("gives up after the waits: %v after %d calls", err, calls)
	}
}
