package config

import "testing"

func TestDefaultAPIURLIsProduction(t *testing.T) {
	t.Setenv("AISDLC_CONFIG_DIR", t.TempDir())
	t.Setenv("AISDLC_API_URL", "")
	cfg, err := LoadUserConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.APIURL != "https://api.aisdlc.dev" {
		t.Fatalf("default API URL = %q, want production's", cfg.APIURL)
	}
	t.Setenv("AISDLC_API_URL", "http://127.0.0.1:8000")
	if cfg, _ = LoadUserConfig(); cfg.APIURL != "http://127.0.0.1:8000" {
		t.Fatalf("AISDLC_API_URL ignored: %q", cfg.APIURL)
	}
}
