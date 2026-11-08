// Package browse opens a URL in the user's default browser.
package browse

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// launchGrace is how long Open waits for the launcher to exit. Launchers like
// xdg-open hand the URL to a running browser and exit almost at once; one that
// is still going after this is the browser itself, so Open stops waiting.
var launchGrace = 3 * time.Second

// rateLimitWaits are the pauses Open takes when the launcher reports a rate
// limit. ChromeOS's Linux container refuses links past about ten in a burst
// ("OpenUrl rate limit exceeded"), and lets more through once things calm down.
var rateLimitWaits = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second, 30 * time.Second}

// Open launches rawURL in the default browser. It waits for the launcher to
// hand the URL off, so a burst of calls reaches the browser one at a time and
// a launcher that fails says why. When the launcher reports a rate limit, Open
// waits and tries again. $BROWSER, if set, takes precedence on every platform.
func Open(rawURL string) error {
	err := launch(rawURL)
	for _, wait := range rateLimitWaits {
		if err == nil || !strings.Contains(err.Error(), "rate limit") {
			break
		}
		time.Sleep(wait)
		err = launch(rawURL)
	}
	return err
}

func launch(rawURL string) error {
	name, args := command(rawURL)
	cmd := exec.Command(name, args...)
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = nil, &stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("opening %s with %s: %w", rawURL, name, err)
	}
	done := make(chan error, 1)
	// Reap the child even if Open stops waiting, so it does not linger as a zombie.
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			if msg := strings.TrimSpace(stderr.String()); msg != "" {
				return fmt.Errorf("opening %s with %s: %w: %s", rawURL, name, err, msg)
			}
			return fmt.Errorf("opening %s with %s: %w", rawURL, name, err)
		}
		return nil
	case <-time.After(launchGrace):
		return nil
	}
}

func command(rawURL string) (string, []string) {
	if b := strings.TrimSpace(os.Getenv("BROWSER")); b != "" {
		fields := strings.Fields(b)
		return fields[0], append(fields[1:], rawURL)
	}
	switch runtime.GOOS {
	case "darwin":
		return "open", []string{rawURL}
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler", rawURL}
	default:
		return "xdg-open", []string{rawURL}
	}
}
