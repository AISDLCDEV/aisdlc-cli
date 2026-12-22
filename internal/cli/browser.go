package cli

import (
	"net/url"
	"os"
	"os/exec"
	"runtime"
)

// openBrowser opens a URL in the default browser without waiting for it; tests replace it.
var openBrowser = func(target string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", target)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	default:
		cmd = exec.Command("xdg-open", target)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() //nolint:errcheck // the opener's exit status says nothing about the browser
	return nil
}

// browserAvailable is false over SSH, on Linux without a display, and when AISDLC_NO_BROWSER is set: the URL is only
// printed then.
var browserAvailable = func() bool {
	if os.Getenv("AISDLC_NO_BROWSER") != "" || os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" {
		return false
	}
	if runtime.GOOS == "linux" {
		return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
	}
	return true
}

// approvalURL is the device login page with the user code filled in; the user still checks it and approves there.
func approvalURL(verificationURL, userCode string) string {
	u, err := url.Parse(verificationURL)
	if err != nil {
		return verificationURL
	}
	q := u.Query()
	q.Set("code", userCode)
	u.RawQuery = q.Encode()
	return u.String()
}
