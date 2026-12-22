package scripts_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeArchive is a tar.gz holding an `aisdlc` that prints a version, like a release archive.
func fakeArchive(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	body := []byte("#!/bin/sh\necho aisdlc 9.9.9\n")
	if err := tw.WriteHeader(&tar.Header{Name: "aisdlc", Mode: 0o755, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func runInstall(t *testing.T, sums func(name, digest string) string) (string, string, error) {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("installer is for macOS and Linux")
	}
	archive := fakeArchive(t)
	sum := sha256.Sum256(archive)
	name := "aisdlc_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cli/" + name:
			w.Write(archive)
		case "/cli/SHA256SUMS.txt":
			w.Write([]byte(sums(name, hex.EncodeToString(sum[:]))))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := filepath.Join(t.TempDir(), "bin")
	cmd := exec.Command("sh", "install.sh")
	cmd.Env = append(os.Environ(), "AISDLC_DOWNLOAD_BASE="+srv.URL+"/cli", "AISDLC_INSTALL_DIR="+dir)
	out, err := cmd.CombinedOutput()
	return dir, string(out), err
}

func TestInstallVerifiesAndInstalls(t *testing.T) {
	dir, out, err := runInstall(t, func(name, digest string) string {
		return "0000  aisdlc_other.tar.gz\n" + digest + "  " + name + "\n"
	})
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Installed aisdlc 9.9.9 to "+dir+"/aisdlc") {
		t.Fatalf("unexpected output:\n%s", out)
	}
	if st, err := os.Stat(filepath.Join(dir, "aisdlc")); err != nil || st.Mode().Perm() != 0o755 {
		t.Fatalf("binary not installed executable: %v", err)
	}
}

func TestInstallRefusesBadChecksum(t *testing.T) {
	dir, out, err := runInstall(t, func(name, _ string) string {
		return strings.Repeat("0", 64) + "  " + name + "\n"
	})
	if err == nil || !strings.Contains(out, "checksum mismatch") {
		t.Fatalf("expected checksum failure, got err=%v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "aisdlc")); !os.IsNotExist(err) {
		t.Fatal("nothing may be installed after a checksum mismatch")
	}
}
