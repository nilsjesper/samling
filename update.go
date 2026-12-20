package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"

	"golang.org/x/mod/semver"
)

const modulePath = "github.com/nilsjesper/samling"

const releasesURL = "https://github.com/nilsjesper/samling/releases"

// buildKind is how this binary was made, which decides how to update it.
type buildKind int

const (
	checkoutBuild  buildKind = iota // go build in a checkout
	installedBuild                  // go install module@version
	releaseBuild                    // GoReleaser: Homebrew or a download
)

type buildVersion struct {
	Version string
	Kind    buildKind
}

func currentBuild() buildVersion {
	info, ok := debug.ReadBuildInfo()
	return buildVersion{versionString(), kindOfBuild(version, info, ok)}
}

// kindOfBuild tells the kinds apart: only releases have a version stamped with
// -ldflags, and Go records a module checksum for `go install module@version`
// but none for a build from a checkout.
func kindOfBuild(stamped string, info *debug.BuildInfo, ok bool) buildKind {
	switch {
	case stamped != "":
		return releaseBuild
	case ok && info != nil && info.Main.Sum != "":
		return installedBuild
	}
	return checkoutBuild
}

// --- update ---------------------------------------------------------------------

func cmdUpdate(args []string) error {
	fs := flag.NewFlagSet("update", flag.ExitOnError)
	check := fs.Bool("check", false, "report whether an update is available without installing it")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	ctx, stop := signalContext()
	defer stop()
	u := updater{
		build:      currentBuild(),
		goCmd:      runGo,
		executable: os.Executable,
		out:        os.Stdout,
	}
	return u.run(ctx, *check)
}

// updater holds everything update touches outside itself, so tests can fake it.
type updater struct {
	build      buildVersion
	goCmd      func(ctx context.Context, args ...string) (string, error)
	executable func() (string, error)
	out        io.Writer
}

func (u updater) run(ctx context.Context, check bool) error {
	if u.build.Kind == releaseBuild {
		// `go install` would put a second copy in GOBIN and leave this one to
		// Homebrew or whoever downloaded it. Don't ask Go for the latest
		// version either: people with a release binary may not have it.
		fmt.Fprintf(u.out, "This samling is a release binary (%s), which can't update itself.\n", u.build.Version)
		fmt.Fprintln(u.out, "With Homebrew, run `brew upgrade samling`. Otherwise download the latest from")
		fmt.Fprintln(u.out, releasesURL)
		if check {
			return nil
		}
		return errors.New("nothing updated")
	}

	latest, err := u.goCmd(ctx, "list", "-m", "-f", "{{.Version}}", modulePath+"@latest")
	if err != nil {
		return fmt.Errorf("finding the latest version: %w", err)
	}
	latest = strings.TrimSpace(latest)

	if u.build.Kind == checkoutBuild {
		// `go install` would leave this binary alone and put a second one in
		// GOBIN, so updating it is the checkout's job.
		fmt.Fprintf(u.out, "This samling was built from a checkout (%s). The latest version is %s.\n", u.build.Version, latest)
		fmt.Fprintln(u.out, "Update the checkout with `git pull && go build -o samling .`, or switch to an")
		fmt.Fprintf(u.out, "installed copy with `go install %s@latest`.\n", modulePath)
		if check {
			return nil
		}
		return errors.New("nothing updated")
	}

	if latest == u.build.Version {
		fmt.Fprintf(u.out, "samling is up to date (%s).\n", latest)
		return nil
	}
	// A copy installed from a branch can be ahead of the latest release, and
	// installing that release would be a downgrade.
	if semver.Compare(u.build.Version, latest) > 0 {
		fmt.Fprintf(u.out, "samling %s is newer than the latest release (%s).\n", u.build.Version, latest)
		return nil
	}
	if check {
		fmt.Fprintf(u.out, "Update available: %s → %s\nRun `samling update` to install it.\n", u.build.Version, latest)
		return nil
	}

	// Install the version just looked up, not @latest again, so what gets
	// installed is what was reported.
	if _, err := u.goCmd(ctx, "install", modulePath+"@"+latest); err != nil {
		return fmt.Errorf("installing %s: %w", latest, err)
	}
	fmt.Fprintf(u.out, "Updated samling %s → %s.\n", u.build.Version, latest)
	u.warnIfElsewhere(ctx)
	return nil
}

// warnIfElsewhere says so when go install wrote the new binary somewhere other
// than where the running one lives, which leaves the old one first on PATH.
func (u updater) warnIfElsewhere(ctx context.Context) {
	dir, err := u.installDir(ctx)
	if err != nil {
		return
	}
	exe, err := u.executable()
	if err != nil {
		return
	}
	if samePath(dir, filepath.Dir(exe)) {
		return
	}
	fmt.Fprintf(u.out, "\nThe new binary is in %s, but the one you ran is %s.\n", dir, exe)
	fmt.Fprintln(u.out, "Remove the old copy, or put that directory first on your PATH.")
}

// installDir is where `go install` writes binaries: GOBIN, or else the bin
// directory of the first GOPATH entry.
func (u updater) installDir(ctx context.Context) (string, error) {
	out, err := u.goCmd(ctx, "env", "GOBIN", "GOPATH")
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.TrimRight(out, "\r\n"), "\n")
	if len(lines) > 0 && strings.TrimSpace(lines[0]) != "" {
		return strings.TrimSpace(lines[0]), nil
	}
	if len(lines) < 2 {
		return "", errors.New("go env printed neither GOBIN nor GOPATH")
	}
	gopath := filepath.SplitList(strings.TrimSpace(lines[1]))
	if len(gopath) == 0 || gopath[0] == "" {
		return "", errors.New("GOPATH is empty")
	}
	return filepath.Join(gopath[0], "bin"), nil
}

func samePath(a, b string) bool {
	clean := func(p string) string {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = r
		}
		return filepath.Clean(p)
	}
	return clean(a) == clean(b)
}

// runGo runs the go command outside any module or workspace, so running
// update from inside a checkout doesn't resolve against its go.mod.
func runGo(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = os.TempDir()
	cmd.Env = append(os.Environ(), "GOWORK=off")
	out, err := cmd.CombinedOutput()
	if errors.Is(err, exec.ErrNotFound) {
		return "", errors.New("samling updates through the Go toolchain, and `go` isn't on your PATH (get it from https://go.dev/dl)")
	}
	if err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return "", fmt.Errorf("go %s: %s", args[0], msg)
		}
		return "", fmt.Errorf("go %s: %w", args[0], err)
	}
	return string(out), nil
}
