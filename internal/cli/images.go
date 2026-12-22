package cli

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/aisdlcdev/aisdlc-cli/internal/api"
	"github.com/aisdlcdev/aisdlc-cli/internal/config"
)

// ComposeOverride points the mission's simulator images at the AISDLC.DEV learner registry. Docker Compose
// reads it next to docker-compose.yml with a plain `docker compose up`; it is git-excluded, so never submitted.
const ComposeOverride = "docker-compose.override.yml"

// dockerLogin signs Docker in to the learner registry, the password on stdin (never on the command line, never
// printed). Docker keeps it in its own credential store, as after any `docker login`. Tests replace it.
var dockerLogin = func(registry, username, password string) error {
	cmd := exec.Command("docker", "login", registry, "--username", username, "--password-stdin")
	cmd.Stdin = strings.NewReader(password)
	out, err := cmd.CombinedOutput()
	if err != nil {
		var nf *exec.Error
		if errors.As(err, &nf) {
			return fmt.Errorf("docker is not installed or not on PATH")
		}
		return dockerLoginError(string(out))
	}
	return nil
}

// dockerLoginError turns `docker login`'s output into the error shown. Only a daemon that cannot be reached is "not
// running": Docker starts every registry error with "Error response from daemon", and hiding those (a refused or
// timed-out request) behind "not running" sent people looking in the wrong place.
func dockerLoginError(out string) error {
	msg := strings.TrimSpace(out)
	if strings.Contains(msg, "Cannot connect to the Docker daemon") || strings.Contains(msg, "Is the docker daemon running") {
		return fmt.Errorf("Docker is not running")
	}
	return fmt.Errorf("docker login failed: %s", msg)
}

// freshLoginWaits are the pauses between sign-in attempts with credentials the API has just issued: the registry
// accepts a regenerated token password only after a while (seen on Azure Container Registry: every attempt within
// ~15 s refused). Tests replace them.
var freshLoginWaits = []time.Duration{5 * time.Second, 10 * time.Second, 15 * time.Second, 20 * time.Second, 30 * time.Second}

// loginFresh signs Docker in with just-issued credentials, trying again while the registry still refuses them.
// Any other failure (Docker not running, the registry unreachable) is returned at once.
func loginFresh(registry, username, password string) error {
	err := dockerLogin(registry, username, password)
	for _, wait := range freshLoginWaits {
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "unauthorized") {
			return err
		}
		time.Sleep(wait)
		err = dockerLogin(registry, username, password)
	}
	return err
}

// composeImages returns service → image for every service in the compose file whose image starts with prefix. The
// files are written by the mission generator (`yaml.dump`: two-space indents, `image:` four spaces in), so lines are enough.
func composeImages(compose, prefix string) map[string]string {
	found := map[string]string{}
	inServices, service := false, ""
	sc := bufio.NewScanner(strings.NewReader(compose))
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), " \r")
		if line == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		switch {
		case indent == 0:
			inServices, service = strings.TrimSpace(line) == "services:", ""
		case inServices && indent == 2 && strings.HasSuffix(line, ":"):
			service = strings.TrimSuffix(strings.TrimSpace(line), ":")
		case inServices && service != "" && indent == 4 && strings.HasPrefix(strings.TrimSpace(line), "image:"):
			img := strings.Trim(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "image:")), `"'`)
			if strings.HasPrefix(img, prefix) {
				found[service] = img
			}
		}
	}
	return found
}

// writeComposeOverride writes the override file for the repository's compose file; false when nothing to rewrite.
func writeComposeOverride(absDir string, pull *api.ImagePull) (bool, error) {
	if pull.Rewrite.From == "" || pull.Rewrite.To == "" {
		return false, nil
	}
	raw, err := os.ReadFile(filepath.Join(absDir, "docker-compose.yml"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	images := composeImages(string(raw), pull.Rewrite.From)
	if len(images) == 0 {
		return false, nil
	}
	services := make([]string, 0, len(images))
	for s := range images {
		services = append(services, s)
	}
	sort.Strings(services)
	var sb strings.Builder
	sb.WriteString("# Written by `aisdlc images`: pulls the simulator images from the AISDLC.DEV learner registry\n")
	sb.WriteString("# (the same images, by digest). Not part of your repository or your submission.\n")
	sb.WriteString("services:\n")
	for _, s := range services {
		fmt.Fprintf(&sb, "  %s:\n    image: %s\n", s, pull.Rewrite.To+strings.TrimPrefix(images[s], pull.Rewrite.From))
	}
	ensureGitExcluded(absDir, ComposeOverride)
	return true, os.WriteFile(filepath.Join(absDir, ComposeOverride), []byte(sb.String()), 0o644)
}

// setupImages writes the override file and signs Docker in. It returns whether the sign-in worked and a line saying
// so: at `start` a Docker problem is only reported (the session is usable; `aisdlc images` finishes the job later).
func setupImages(absDir string, pull *api.ImagePull, state *config.SessionState) (bool, string, error) {
	wrote, err := writeComposeOverride(absDir, pull)
	if err != nil {
		return false, "", fmt.Errorf("write %s: %w", ComposeOverride, err)
	}
	state.ImageRegistry, state.ImagesExpireAt = pull.Registry, pull.ExpiresAt
	if err := loginFresh(pull.Registry, pull.Username, pull.Password); err != nil {
		return false, fmt.Sprintf("not signed in (%v); run `aisdlc images` when Docker is running", err), nil
	}
	where := ""
	if wrote {
		where = fmt.Sprintf("; %s points docker compose at it", ComposeOverride)
	}
	return true, fmt.Sprintf("Docker signed in to %s until %s%s", pull.Registry, pull.ExpiresAt, where), nil
}

// cmdImages renews the session's pull credentials and signs Docker in again (after 14 days, or when Docker was not
// running at `aisdlc start`).
func cmdImages(args []string, stdout io.Writer, envOpts EnvOptions) error {
	fs := flag.NewFlagSet("images", flag.ContinueOnError)
	dir := fs.String("dir", ".", "Mission directory")
	if err := fs.Parse(reorderArgs(args, map[string]bool{})); err != nil {
		return err
	}
	absDir, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	state, err := config.LoadSessionState(absDir)
	if err != nil {
		return err
	}
	cfg, err := config.LoadUserConfig()
	if err != nil {
		return err
	}
	pull, err := api.NewClient(cfg.APIURL, cfg.Token).RenewImagePull(state.SessionID)
	if err != nil {
		return err
	}
	signedIn, line, err := setupImages(absDir, pull, state)
	if err != nil {
		return err
	}
	p := printer(stdout, envOpts)
	if signedIn {
		p.Success("Simulator images: " + line)
	} else {
		p.Warning("Simulator images: " + line)
	}
	if err := config.SaveSessionState(absDir, state); err != nil {
		return err
	}
	if !signedIn {
		return fmt.Errorf("Docker could not sign in to %s", pull.Registry)
	}
	return nil
}
