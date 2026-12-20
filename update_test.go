package main

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
)

func TestKindOfBuild(t *testing.T) {
	installed := &debug.BuildInfo{Main: debug.Module{Version: "v0.2.0", Sum: "h1:abc="}}
	checkout := &debug.BuildInfo{Main: debug.Module{Version: "v0.2.1-0.20261102234254-75b1f8b126dc+dirty"}}

	tests := []struct {
		name    string
		stamped string
		info    *debug.BuildInfo
		ok      bool
		want    buildKind
	}{
		{"go install", "", installed, true, installedBuild},
		{"go build in a checkout", "", checkout, true, checkoutBuild},
		{"no build info", "", nil, false, checkoutBuild},
		{"release", "0.2.0", checkout, true, releaseBuild},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := kindOfBuild(tt.stamped, tt.info, tt.ok); got != tt.want {
				t.Errorf("kindOfBuild = %v, want %v", got, tt.want)
			}
		})
	}
}

// fakeGo answers go commands from a table and records what was run.
type fakeGo struct {
	latest  string
	env     string // output of `go env GOBIN GOPATH`
	listErr error
	ran     []string
}

func (f *fakeGo) run(_ context.Context, args ...string) (string, error) {
	f.ran = append(f.ran, strings.Join(args, " "))
	switch args[0] {
	case "list":
		if f.listErr != nil {
			return "", f.listErr
		}
		return f.latest + "\n", nil
	case "install":
		return "", nil
	case "env":
		return f.env, nil
	}
	return "", errors.New("unexpected go command " + args[0])
}

func (f *fakeGo) installed() bool {
	for _, r := range f.ran {
		if strings.HasPrefix(r, "install ") {
			return true
		}
	}
	return false
}

func newTestUpdater(build buildVersion, g *fakeGo, exe string) (updater, *bytes.Buffer) {
	var out bytes.Buffer
	return updater{
		build:      build,
		goCmd:      g.run,
		executable: func() (string, error) { return exe, nil },
		out:        &out,
	}, &out
}

const (
	oldV = "v0.0.0-20261001000000-aaaaaaaaaaaa"
	newV = "v0.0.0-20261102234254-75b1f8b126dc"
)

func TestUpdateUpToDate(t *testing.T) {
	g := &fakeGo{latest: newV}
	u, out := newTestUpdater(buildVersion{newV, installedBuild}, g, "/home/me/go/bin/samling")
	if err := u.run(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "up to date") || g.installed() {
		t.Errorf("out = %q, ran %v", out, g.ran)
	}
}

func TestUpdateCheckOnlyReports(t *testing.T) {
	g := &fakeGo{latest: newV}
	u, out := newTestUpdater(buildVersion{oldV, installedBuild}, g, "/home/me/go/bin/samling")
	if err := u.run(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Update available: "+oldV+" → "+newV) {
		t.Errorf("out = %q", out)
	}
	if g.installed() {
		t.Errorf("--check installed something: %v", g.ran)
	}
}

func TestUpdateInstallsTheVersionItFound(t *testing.T) {
	dir := t.TempDir()
	g := &fakeGo{latest: newV, env: "\n" + filepath.Dir(dir) + string(filepath.ListSeparator) + "/other\n"}
	// GOPATH's first entry is dir's parent, so the install dir is parent/bin;
	// make the running binary live there.
	exe := filepath.Join(filepath.Dir(dir), "bin", "samling")
	u, out := newTestUpdater(buildVersion{oldV, installedBuild}, g, exe)
	if err := u.run(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	want := "install " + modulePath + "@" + newV
	if !contains(g.ran, want) {
		t.Errorf("ran %v, want %q", g.ran, want)
	}
	if !strings.Contains(out.String(), "Updated samling "+oldV+" → "+newV) {
		t.Errorf("out = %q", out)
	}
	if strings.Contains(out.String(), "the one you ran") {
		t.Errorf("warned about a binary in the install dir: %q", out)
	}
}

func TestUpdateWarnsWhenRunningCopyIsElsewhere(t *testing.T) {
	g := &fakeGo{latest: newV, env: "/home/me/bin\n/home/me/go\n"}
	u, out := newTestUpdater(buildVersion{oldV, installedBuild}, g, "/usr/local/bin/samling")
	if err := u.run(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "The new binary is in /home/me/bin, but the one you ran is /usr/local/bin/samling") {
		t.Errorf("out = %q", out)
	}
}

func TestUpdateRefusesCheckoutBuilds(t *testing.T) {
	g := &fakeGo{latest: newV}
	u, out := newTestUpdater(buildVersion{oldV + "+dirty", checkoutBuild}, g, "/src/samling/samling")
	if err := u.run(context.Background(), false); err == nil {
		t.Error("update of a checkout build succeeded")
	}
	if g.installed() || !strings.Contains(out.String(), "git pull") {
		t.Errorf("out = %q, ran %v", out, g.ran)
	}

	// --check reports the same thing without failing.
	g = &fakeGo{latest: newV}
	u, _ = newTestUpdater(buildVersion{oldV + "+dirty", checkoutBuild}, g, "/src/samling/samling")
	if err := u.run(context.Background(), true); err != nil {
		t.Errorf("--check on a checkout build: %v", err)
	}
}

func TestUpdateLeavesReleaseBinariesAlone(t *testing.T) {
	for _, check := range []bool{false, true} {
		g := &fakeGo{latest: newV}
		u, out := newTestUpdater(buildVersion{"0.2.0", releaseBuild}, g, "/opt/homebrew/bin/samling")
		if err := u.run(context.Background(), check); (err == nil) != check {
			t.Errorf("check=%v: err = %v", check, err)
		}
		if len(g.ran) != 0 {
			t.Errorf("check=%v: ran go: %v", check, g.ran)
		}
		if !strings.Contains(out.String(), "brew upgrade") || !strings.Contains(out.String(), releasesURL) {
			t.Errorf("check=%v: out = %q", check, out)
		}
	}
}

func TestUpdateDoesNotDowngrade(t *testing.T) {
	g := &fakeGo{latest: "v0.2.0"}
	u, out := newTestUpdater(buildVersion{"v0.2.1-0.20261220000000-aaaaaaaaaaaa", installedBuild}, g, "/home/me/go/bin/samling")
	if err := u.run(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if g.installed() || !strings.Contains(out.String(), "newer than the latest release") {
		t.Errorf("out = %q, ran %v", out, g.ran)
	}
}

func TestUpdateReportsLookupFailure(t *testing.T) {
	g := &fakeGo{listErr: errors.New("go isn't on your PATH")}
	u, _ := newTestUpdater(buildVersion{oldV, installedBuild}, g, "/home/me/go/bin/samling")
	err := u.run(context.Background(), false)
	if err == nil || !strings.Contains(err.Error(), "PATH") {
		t.Errorf("err = %v", err)
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
