package browse

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeBrowser points $BROWSER at a shell script with the given body.
func fakeBrowser(t *testing.T, body string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script launcher")
	}
	path := filepath.Join(t.TempDir(), "browser")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BROWSER", path)
}

func TestOpenWaitsForTheLauncher(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "opened")
	fakeBrowser(t, `sleep 0.2; echo "$1" > `+marker)
	if err := Open("https://example.com/a"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("Open returned before the launcher finished: %v", err)
	}
	if strings.TrimSpace(string(got)) != "https://example.com/a" {
		t.Errorf("launcher got %q", got)
	}
}

func TestOpenReportsAFailingLauncher(t *testing.T) {
	fakeBrowser(t, `echo "no browser here" >&2; exit 3`)
	err := Open("https://example.com/a")
	if err == nil || !strings.Contains(err.Error(), "no browser here") {
		t.Errorf("err = %v", err)
	}
}

func TestOpenStopsWaitingForABrowserThatStaysOpen(t *testing.T) {
	defer func(g time.Duration) { launchGrace = g }(launchGrace)
	launchGrace = 100 * time.Millisecond
	fakeBrowser(t, `sleep 5`)
	start := time.Now()
	if err := Open("https://example.com/a"); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("Open waited %v for a launcher that never exits", d)
	}
}

func TestOpenRetriesARateLimit(t *testing.T) {
	defer func(w []time.Duration) { rateLimitWaits = w }(rateLimitWaits)
	rateLimitWaits = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	// Refuse the first two attempts the way ChromeOS's garcon does.
	count := filepath.Join(t.TempDir(), "count")
	fakeBrowser(t, `n=$(cat `+count+` 2>/dev/null || echo 0); n=$((n+1)); echo $n > `+count+`
if [ $n -le 2 ]; then echo "error: OpenUrl rate limit exceeded, blocking request" >&2; exit 255; fi`)
	if err := Open("https://example.com/a"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(count); strings.TrimSpace(string(got)) != "3" {
		t.Errorf("launched %s times, want 3", got)
	}
}

func TestOpenGivesUpOnAPersistentRateLimit(t *testing.T) {
	defer func(w []time.Duration) { rateLimitWaits = w }(rateLimitWaits)
	rateLimitWaits = []time.Duration{time.Millisecond, time.Millisecond}
	fakeBrowser(t, `echo "OpenUrl rate limit exceeded" >&2; exit 255`)
	if err := Open("https://example.com/a"); err == nil || !strings.Contains(err.Error(), "rate limit") {
		t.Errorf("err = %v", err)
	}
}
