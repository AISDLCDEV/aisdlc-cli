// Package config manages user-level CLI credentials and mission-directory session state.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Version is the CLI version; release builds set it with -ldflags "-X .../internal/config.Version=…" (scripts/release.sh).
var Version = "0.6.2"

// DefaultAPIURL is production's API: a learner only runs `aisdlc login`. Staging and local runs pass
// `login --api-url` (saved in the config) or set $AISDLC_API_URL.
const DefaultAPIURL = "https://api.aisdlc.dev"

// UserConfig is persisted in ~/.config/aisdlc/config.json (or $AISDLC_CONFIG_DIR/config.json).
type UserConfig struct {
	APIURL string `json:"api_url"`
	// WebURL is the web app the API sent the device login to; `aisdlc report` links there.
	WebURL string `json:"web_url,omitempty"`
	Token  string `json:"token"`
	UserID string `json:"user_id"`
	Email  string `json:"email"`
	Name   string `json:"name,omitempty"`
}

// SessionState is persisted in <mission_dir>/.aisdlc/session.json on `aisdlc start`.
type SessionState struct {
	SessionID    string `json:"session_id"`
	InstanceID   string `json:"instance_id"`
	MissionID    string `json:"mission_id"`
	Stack        string `json:"stack"`
	Level        string `json:"level"`
	Skin         string `json:"skin"`
	Mode         string `json:"mode"`
	BaseCommit   string `json:"base_commit"`
	StartedAt    string `json:"started_at"`
	BundleSHA256 string `json:"bundle_sha256"`
	// The learner registry Docker was last signed in to, and when that login's password expires
	ImageRegistry  string `json:"image_registry,omitempty"`
	ImagesExpireAt string `json:"images_expire_at,omitempty"`
	// The learner's answer to uploading redacted agent transcripts, given at `aisdlc start` or `aisdlc consent`;
	// nil means not asked yet
	TranscriptConsent   *bool  `json:"transcript_consent,omitempty"`
	TranscriptConsentAt string `json:"transcript_consent_at,omitempty"`
}

// ConfigDir returns the directory used for user-level CLI configuration.
func ConfigDir() (string, error) {
	if override := os.Getenv("AISDLC_CONFIG_DIR"); override != "" {
		return override, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".config", "aisdlc"), nil
}

// LoadUserConfig loads the user config or returns a default pointing at $AISDLC_API_URL or DefaultAPIURL.
func LoadUserConfig() (*UserConfig, error) {
	defaultURL := os.Getenv("AISDLC_API_URL")
	if defaultURL == "" {
		defaultURL = DefaultAPIURL
	}
	dir, err := ConfigDir()
	if err != nil {
		return &UserConfig{APIURL: defaultURL}, nil
	}
	path := filepath.Join(dir, "config.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return withEnvToken(&UserConfig{APIURL: defaultURL}), nil
		}
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	var cfg UserConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	if envURL := os.Getenv("AISDLC_API_URL"); envURL != "" {
		cfg.APIURL = envURL
	} else if cfg.APIURL == "" {
		cfg.APIURL = defaultURL
	}
	return withEnvToken(&cfg), nil
}

// withEnvToken lets $AISDLC_TOKEN stand in for `aisdlc login`: a browser-mode workspace gets a token limited to
// its own session that way, and it wins over a token in the config file.
func withEnvToken(cfg *UserConfig) *UserConfig {
	if tok := os.Getenv("AISDLC_TOKEN"); tok != "" {
		cfg.Token = tok
	}
	return cfg
}

// SaveUserConfig writes the user config with 0600 permissions.
func SaveUserConfig(cfg *UserConfig) error {
	dir, err := ConfigDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "config.json")
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

// SaveSessionState writes <missionDir>/.aisdlc/session.json.
func SaveSessionState(missionDir string, state *SessionState) error {
	metaDir := filepath.Join(missionDir, ".aisdlc")
	if err := os.MkdirAll(metaDir, 0o755); err != nil {
		return fmt.Errorf("create .aisdlc directory: %w", err)
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(metaDir, "session.json"), append(data, '\n'), 0o600)
}

// LoadSessionState reads <missionDir>/.aisdlc/session.json.
func LoadSessionState(missionDir string) (*SessionState, error) {
	path := filepath.Join(missionDir, ".aisdlc", "session.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s (are you inside an active mission directory?): %w", path, err)
	}
	var state SessionState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return &state, nil
}

// AppendLocalQA appends a Q&A log line to <missionDir>/.aisdlc/qa.jsonl.
func AppendLocalQA(missionDir string, entry map[string]any) error {
	metaDir := filepath.Join(missionDir, ".aisdlc")
	if err := os.MkdirAll(metaDir, 0o755); err != nil {
		return err
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(metaDir, "qa.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	return err
}
