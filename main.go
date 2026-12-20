// Command samling shuffles an Instapaper backlog: it keeps a local mirror of
// your unread list, picks articles at random, opens them in your browser, and
// archives what you've read on the next sync.
package main

import (
	"bufio"
	"context"
	crand "crypto/rand"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/nilsjesper/samling/internal/browse"
	"github.com/nilsjesper/samling/internal/config"
	"github.com/nilsjesper/samling/internal/instapaper"
	"github.com/nilsjesper/samling/internal/library"
	"github.com/nilsjesper/samling/internal/oauth1"
)

func main() {
	if len(os.Args) < 2 {
		usage(os.Stderr)
		os.Exit(2)
	}

	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "login":
		err = cmdLogin(args)
	case "sync":
		err = cmdSync(args)
	case "pick":
		err = cmdPick(args, true)
	case "list":
		err = cmdPick(args, false)
	case "status":
		err = cmdStatus(args)
	case "survivors":
		err = cmdSurvivors(args)
	case "undo":
		err = cmdUndo(args)
	case "folders":
		err = cmdFolders(args)
	case "update":
		err = cmdUpdate(args)
	case "help", "-h", "--help":
		usage(os.Stdout)
		return
	case "version", "--version":
		fmt.Println("samling", versionString())
		return
	default:
		fmt.Fprintf(os.Stderr, "samling: unknown command %q\n\n", cmd)
		usage(os.Stderr)
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, "samling: "+err.Error())
		os.Exit(1)
	}
}

// version is set at release time with -ldflags "-X main.version=...".
var version string

// versionString is the release version, or for `go install …@vX.Y.Z` the
// module version Go recorded, or "dev" for a build from a checkout.
func versionString() string {
	if version != "" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return "dev"
}

func usage(w *os.File) {
	fmt.Fprint(w, `samling - shuffle your way through an Instapaper backlog

Usage:
  samling <command> [flags]

Commands:
  login     Sign in to Instapaper and save an access token
  sync      Archive what you've read, then refresh the local unread mirror
  pick N    Open N random unread articles and mark them read locally
  list N    Same selection as pick, printed instead of opened
  status    Show unread / pending / archived counts
  survivors List the articles you keep re-saving, most-kept first
  undo      Put the most recent pick back (only works before the next sync)
  folders   List your Instapaper folder ids
  update    Install the latest samling with go install
  version   Print the version

Pick and list take the count as a bare argument (default 1):
  samling pick 20
  samling list 5 --older-than 1y
Pick opens at most 50 tabs at once; use 'list' or '--no-open' for more.

Pick and list flags:
  --folder NAME      Only articles in this folder (as stored locally)
  --domain HOST      Only articles from this host, e.g. nytimes.com
  --older-than SPAN  Only articles saved at least SPAN ago, e.g. 90d, 2w, 36h
  --newer-than SPAN  Only articles saved within the last SPAN
  --since DATE       Only articles saved on or after DATE: 2026, 2026-4 or
                     2026-4-15. Partial dates start at local midnight, so
                     --since 2026 keeps everything saved in 2026 or later.
                     Give it with the flag: samling pick 10 --since 2026-4.
                     Dates are not accepted as bare arguments.
  --starred          Only starred articles
  --unstarred        Only unstarred articles
  --kept [K]         Only articles kept at least K times (default 1), e.g.
                     samling pick 3 --kept 2
  --seed N           Reproducible shuffle
  --no-open          Mark read without opening tabs — burn down a chunk you
                     are never going to read (use 'list' to preview instead)
  --no-check         Don't check links first. By default pick replaces picks
                     whose link is dead (404, 410, no such domain) and sync
                     tags them samling-dead; list only reports them

Status flags:
  --domains N        How many top domains to show (default 5, 0 for none)

Survivors flags:
  N                  Show at most N (default all)
  --min K            Only articles kept at least K times (default 1)

Login flags:
  (none)             Sign in through your browser (OAuth 2). Needs
                     http://127.0.0.1:8919/callback registered as a callback
                     URI on your application's page
  --port N           Use another loopback port (register its URI instead)
  --no-open          Print the sign-in URL instead of opening a browser
  --token            Save a token from "Generate access token" on your
                     application's page; read from stdin or a hidden prompt
  --password         Deprecated xAuth username/password exchange. Instapaper
                     turns it off for new sign-ins on 2027-09-30
  --username NAME    With --password: skip the username prompt

Update flags:
  --check            Report whether a newer version exists, install nothing

Sync flags:
  --folder NAME      Instapaper folder to mirror: unread (default) or a
                     numeric id from 'samling folders'
  --full             Re-read the whole folder, not just what changed
  --dry-run          Report what would happen without changing anything
  --concurrency N    Parallel archive requests (default 4)

The triage loop:
  samling pick 20        open a batch of tabs
                         close the ones you do not care about
                         re-save the keepers with the Instapaper extension
  samling sync           archives the rest; re-saved keepers are detected
                         and kept, and tagged samling1, samling2, ...
                         for each time you keep them

Setup (create an application at
https://www.instapaper.com/developers/applications/create, then pick one):
  Token     On the application's page, select "Generate access token", then
            samling login --token
  Browser   Put the key in ~/.samling/config.json as
            {"consumer_key":"...","consumer_secret":"..."}, register
            http://127.0.0.1:8919/callback as a callback URI, then
            samling login
  Then:     samling sync && samling pick 3

State lives in ~/.samling (override with SAMLING_HOME).
Only 'sync', 'login' and 'folders' talk to Instapaper. 'update' asks the Go
module proxy for the latest version. 'pick' and 'list' fetch nothing but the
picked articles' own addresses, to check the links.
`)
}

// --- pick / list ----------------------------------------------------------------

// maxOpenTabs caps how many browser tabs `pick` will open in one run so a
// typo (or bare year) cannot freeze the machine. `list` and `--no-open` print
// or mark read locally without opening tabs, so they are uncapped.
const maxOpenTabs = 50

func cmdPick(args []string, open bool) error {
	name := "pick"
	if !open {
		name = "list"
	}
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	n := fs.Int("n", 1, "how many articles")
	folder := fs.String("folder", "", "only articles in this folder")
	domain := fs.String("domain", "", "only articles from this host")
	olderThan := fs.String("older-than", "", "only articles saved at least this long ago (90d, 2w, 36h)")
	newerThan := fs.String("newer-than", "", "only articles saved within this long")
	since := fs.String("since", "", "only articles saved on or after a date (2026, 2026-4, 2026-4-15)")
	starred := fs.Bool("starred", false, "only starred articles")
	unstarred := fs.Bool("unstarred", false, "only unstarred articles")
	seed := fs.Int64("seed", 0, "reproducible shuffle")
	noOpen := fs.Bool("no-open", false, "print instead of opening")
	var kept keptFlag
	fs.Var(&kept, "kept", "only articles kept at least this many times (bare: 1)")
	noCheck := fs.Bool("no-check", false, "don't check links before opening")
	// A leading bare count has to come off before Parse; flag stops at the first
	// non-flag argument, so anything after it would be silently ignored.
	leading := -1
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		if v, err := strconv.Atoi(args[0]); err == nil && !isYear(args[0]) {
			leading, args = v, args[1:]
		}
	}
	if err := fs.Parse(joinKeptValue(args)); err != nil {
		return err
	}
	// Dates are given with --since, never as bare arguments, so a date-looking
	// leftover is a mistake worth explaining.
	if *since == "" {
		if a := dateArg(fs.Args()); a != "" {
			return fmt.Errorf("unexpected argument %q (for a date filter use --since %s)", a, a)
		}
	}
	date := strings.TrimSpace(*since)
	if date != "" && strings.TrimSpace(*newerThan) != "" {
		return errors.New("--since and --newer-than both set a lower bound; give one")
	}

	count, err := resolvePickCount(leading, *n, fs.Args())
	if err != nil {
		return err
	}
	*n = count

	shouldOpen := open && !*noOpen
	if shouldOpen && count > maxOpenTabs {
		return fmt.Errorf("pick opens at most %d tabs at once (got %d; use `list` or `pick --no-open` for larger batches)", maxOpenTabs, count)
	}

	if *starred && *unstarred {
		return errors.New("--starred and --unstarred are mutually exclusive")
	}

	filter := library.Filter{Folder: *folder, Domain: *domain, MinKept: int(kept)}
	if filter.OlderThan, err = parseSpan(*olderThan); err != nil {
		return err
	}
	if filter.NewerThan, err = parseSpan(*newerThan); err != nil {
		return err
	}
	if filter.Since, err = parseSince(date); err != nil {
		return err
	}
	switch {
	case *starred:
		v := true
		filter.Starred = &v
	case *unstarred:
		v := false
		filter.Starred = &v
	}

	path := library.DefaultPath()
	lib, err := library.Load(path)
	if err != nil {
		return err
	}
	if len(lib.Bookmarks) == 0 {
		return errors.New("the local library is empty: run `samling sync` first")
	}

	var seeded bool
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "seed" {
			seeded = true
		}
	})
	// Links are checked only when someone will look at the result: pick with
	// --no-open is a burn-down, and every pick is archived anyway.
	var checked checkedPick
	if !*noCheck && !(open && *noOpen) {
		if checked, err = pickChecked(lib, filter, *n, newRNG(*seed, seeded), open); err != nil {
			return err
		}
	} else {
		checked.picks = lib.Pick(*n, filter, newRNG(*seed, seeded))
	}
	picks, dead := checked.picks, checked.dead
	if len(picks) == 0 && len(dead) == 0 {
		return errors.New("no unread articles match those filters")
	}

	// `pick` always commits; --no-open only suppresses the browser, which is how
	// you burn down a chunk you have no intention of reading. `list` is the
	// non-committing preview.
	commit := open

	// Commit the state change before opening anything, so an interrupted run
	// can't serve the same article twice. `samling undo` reverses it.
	if commit {
		batch := append([]library.Bookmark{}, picks...)
		for _, d := range dead {
			batch = append(batch, d.Bookmark)
		}
		lib.MarkRead(batch, time.Now())
		queueDeadTags(lib, dead)
		if err := lib.Save(path); err != nil {
			return err
		}
	}

	for i, b := range picks {
		fmt.Printf("%2d. %s\n    %s\n", i+1, titleOf(b), b.URL)
		if meta := describe(b); meta != "" {
			fmt.Printf("    %s\n", meta)
		}
		if note := checked.notes[b.ID]; note != "" {
			fmt.Printf("    %s\n", note)
		}
		if shouldOpen {
			if err := browse.Open(b.URL); err != nil {
				fmt.Fprintf(os.Stderr, "    warning: %v\n", err)
			}
		}
	}

	reportDead(dead, commit)
	if len(picks) < *n && len(dead) > 0 {
		fmt.Printf("\nOnly %s with a live link matched those filters.\n", plural(len(picks), "article", "articles"))
	}

	if commit && len(picks) > 0 {
		fmt.Printf("\n%s marked read locally; run `samling sync` to archive %s in Instapaper.\n",
			plural(len(picks), "article", "articles"), pronoun(len(picks)))
		fmt.Println("Re-save any you actually want to read — sync will spot it and keep them.")
		fmt.Println("Changed your mind entirely? `samling undo`")
	}
	return nil
}

// --- status ---------------------------------------------------------------------

func cmdStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	top := fs.Int("domains", 5, "how many top domains to show (0 for none)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *top < 0 {
		return fmt.Errorf("--domains must be 0 or more (got %d)", *top)
	}

	lib, err := library.Load(library.DefaultPath())
	if err != nil {
		return err
	}
	s := lib.Stats(*top)

	fmt.Printf("%s unread\n", comma(s.Unread))
	fmt.Printf("%s pending archive\n", comma(s.Pending))
	fmt.Printf("%s archived\n", comma(s.Archived))

	if s.LastSync.IsZero() {
		fmt.Println("\nNever synced. Run `samling sync`.")
		return nil
	}
	fmt.Printf("\nLast synced %s ago\n", formatAge(time.Since(s.LastSync)))

	if s.Oldest != nil {
		fmt.Printf("Oldest unread is %s old: %s\n", formatAge(s.Oldest.Age()), titleOf(*s.Oldest))
	}
	if len(s.Domains) > 0 {
		fmt.Println("\nTop domains:")
		for _, d := range s.Domains {
			fmt.Printf("  %5s  %s\n", comma(d.Count), d.Host)
		}
	}
	if kept := lib.MostKept(5); len(kept) > 0 {
		fmt.Println("\nMost re-saved:")
		for _, b := range kept {
			fmt.Printf("  %5s  %s\n", fmt.Sprintf("×%d", b.Kept()), titleOf(b))
		}
	}
	return nil
}

// --- undo -----------------------------------------------------------------------

func cmdUndo(args []string) error {
	fs := flag.NewFlagSet("undo", flag.ExitOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}

	path := library.DefaultPath()
	lib, err := library.Load(path)
	if err != nil {
		return err
	}
	restored, err := lib.Undo()
	if err != nil {
		return err
	}
	if err := lib.Save(path); err != nil {
		return err
	}
	fmt.Printf("Put %s back:\n", plural(len(restored), "article", "articles"))
	for _, b := range restored {
		fmt.Printf("  %s\n", titleOf(b))
	}
	return nil
}

// --- folders ---------------------------------------------------------------------

func cmdFolders(args []string) error {
	fs := flag.NewFlagSet("folders", flag.ExitOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}

	client, err := newClient()
	if err != nil {
		return err
	}
	ctx, stop := signalContext()
	defer stop()

	folders, err := client.Folders(ctx)
	if err != nil {
		return err
	}
	// Only folders samling can mirror are listed. Starred and archive used to
	// be here as v1 pseudo-folders; v2 sync takes neither.
	fmt.Printf("%-10s %7s  %s\n", "unread", "", "(built in)")
	for _, f := range folders {
		fmt.Printf("%-10d %7s  %s\n", f.ID, comma(f.Count), f.Title)
	}
	return nil
}

// --- helpers -----------------------------------------------------------------------

// newClient is the client for sync and folders. Both only make v2 calls, which
// authenticate with the bearer token alone, so the consumer key is not needed:
// a machine set up with `login --token` has no config.json at all.
func newClient() (*instapaper.Client, error) {
	tok, err := config.LoadToken()
	if err != nil {
		return nil, err
	}
	return instapaper.New(oauth1.Credentials{Token: tok.Token}), nil
}

// signalContext cancels on Ctrl-C so a long sync can stop cleanly and save
// whatever progress it has made.
func signalContext() (context.Context, func()) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

func newRNG(seed int64, seeded bool) *rand.Rand {
	if seeded {
		// Two distinct streams from one user-supplied number.
		return rand.New(rand.NewPCG(uint64(seed), uint64(seed)^0x9e3779b97f4a7c15))
	}
	var b [16]byte
	if _, err := crand.Read(b[:]); err != nil {
		// crypto/rand only fails catastrophically; fall back to the clock.
		now := uint64(time.Now().UnixNano())
		return rand.New(rand.NewPCG(now, now>>7))
	}
	return rand.New(rand.NewPCG(
		binary.LittleEndian.Uint64(b[:8]),
		binary.LittleEndian.Uint64(b[8:]),
	))
}

// parseSpan accepts Go durations plus the day, week and year units that make
// sense for a reading backlog: "90d", "2w", "1y", "36h".
func parseSpan(s string) (time.Duration, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return 0, nil
	}
	if n := len(s); n > 1 {
		mult := map[byte]time.Duration{
			'd': 24 * time.Hour,
			'w': 7 * 24 * time.Hour,
			'y': 365 * 24 * time.Hour,
		}[s[n-1]]
		if mult > 0 {
			if v, err := strconv.ParseFloat(s[:n-1], 64); err == nil {
				return time.Duration(v * float64(mult)), nil
			}
		}
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q (try 90d, 2w, or 36h)", s)
	}
	return d, nil
}

// parseSince accepts a year, month or full date: "2026", "2026-4", "2026-4-15".
// A partial date means the start of that period, in local time, so `--since
// 2026` keeps everything saved in 2026 or later.
func parseSince(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{"2006-1-2", "2006-1", "2006"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid date %q (use 2026, 2026-4, or 2026-4-15)", s)
}

// isYear reports whether s is a bare four-digit year.
func isYear(s string) bool {
	if len(s) != 4 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// looksLikeDate reports whether s is shaped like a partial date: digits and
// dashes, starting with a digit.
func looksLikeDate(s string) bool {
	if len(s) < 4 || s[0] < '0' || s[0] > '9' || !strings.Contains(s, "-") {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

// dateArg returns the first positional that looks like a date, so an error can
// point at --since. Dates are only accepted as the flag's value.
func dateArg(args []string) string {
	for _, a := range args {
		if isYear(a) || looksLikeDate(a) {
			return a
		}
	}
	return ""
}

func prompt(msg string) (string, error) {
	fmt.Print(msg)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return "", fmt.Errorf("reading input: %w", err)
	}
	return strings.TrimSpace(line), nil
}

func promptPassword(msg string) (string, error) {
	fd := int(syscall.Stdin)
	if !term.IsTerminal(fd) {
		// Piped input: read a line normally so scripts still work. Nothing was
		// echoed, so supply the newline the terminal path would have produced.
		s, err := prompt(msg)
		fmt.Println()
		return s, err
	}
	fmt.Print(msg)
	b, err := term.ReadPassword(fd)
	fmt.Println()
	if err != nil {
		return "", fmt.Errorf("reading password: %w", err)
	}
	return string(b), nil
}

func titleOf(b library.Bookmark) string {
	if t := strings.TrimSpace(b.Title); t != "" {
		return t
	}
	if h := b.Host(); h != "" {
		return "(untitled — " + h + ")"
	}
	return "(untitled)"
}

func describe(b library.Bookmark) string {
	var parts []string
	if h := b.Host(); h != "" {
		parts = append(parts, h)
	}
	if b.Time > 0 {
		parts = append(parts, "saved "+formatAge(b.Age())+" ago")
	}
	if b.Starred {
		parts = append(parts, "starred")
	}
	if b.Progress > 0.01 {
		parts = append(parts, fmt.Sprintf("%.0f%% read", b.Progress*100))
	}
	if n := b.Kept(); n > 0 {
		parts = append(parts, keptTimes(n))
	}
	return strings.Join(parts, " · ")
}

func formatAge(d time.Duration) string {
	switch days := int(d.Hours() / 24); {
	case d < time.Minute:
		return "moments"
	case d < time.Hour:
		return plural(int(d.Minutes()), "minute", "minutes")
	case days < 1:
		return plural(int(d.Hours()), "hour", "hours")
	case days < 14:
		return plural(days, "day", "days")
	case days < 60:
		return plural(days/7, "week", "weeks")
	case days < 730:
		return plural(days/30, "month", "months")
	default:
		return plural(days/365, "year", "years")
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return comma(n) + " " + many
}

func pronoun(n int) string {
	if n == 1 {
		return "it"
	}
	return "them"
}

// comma formats an integer with thousands separators.
func comma(n int) string {
	s := strconv.Itoa(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if neg {
		return "-" + s
	}
	return s
}

// resolvePickCount reconciles the three ways a count can arrive: a bare
// argument before the flags, one after them, or the legacy -n.
func resolvePickCount(leading, nFlag int, trailing []string) (int, error) {
	count := leading
	for _, extra := range trailing {
		v, err := strconv.Atoi(extra)
		if err != nil {
			return 0, fmt.Errorf("unexpected argument %q", extra)
		}
		if count >= 0 {
			return 0, fmt.Errorf("give the count once, not twice (%d and %d)", count, v)
		}
		count = v
	}
	if count < 0 {
		count = nFlag
	}
	if count < 1 {
		return 0, fmt.Errorf("the count must be at least 1, got %d", count)
	}
	return count, nil
}

// parsePickCount runs the same argument handling as cmdPick, for tests.
func parsePickCount(args []string) (int, error) {
	leading := -1
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		if v, err := strconv.Atoi(args[0]); err == nil {
			leading, args = v, args[1:]
		}
	}
	fs := flag.NewFlagSet("pick", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	n := fs.Int("n", 1, "")
	fs.String("older-than", "", "")
	if err := fs.Parse(args); err != nil {
		return 0, err
	}
	return resolvePickCount(leading, *n, fs.Args())
}
