package main

import (
	"strings"
	"testing"
	"time"

	"github.com/nilsjesper/samling/internal/library"
)

func TestParseSince(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want time.Time
	}{
		{"", time.Time{}},
		{"2026", time.Date(2026, 1, 1, 0, 0, 0, 0, time.Local)},
		{"2026-4", time.Date(2026, 4, 1, 0, 0, 0, 0, time.Local)},
		{"2026-04", time.Date(2026, 4, 1, 0, 0, 0, 0, time.Local)},
		{"2026-4-15", time.Date(2026, 4, 15, 0, 0, 0, 0, time.Local)},
		{"2026-04-15", time.Date(2026, 4, 15, 0, 0, 0, 0, time.Local)},
		{"  2026-4-15  ", time.Date(2026, 4, 15, 0, 0, 0, 0, time.Local)},
	} {
		got, err := parseSince(tc.in)
		if err != nil {
			t.Errorf("parseSince(%q): %v", tc.in, err)
			continue
		}
		if !got.Equal(tc.want) {
			t.Errorf("parseSince(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}

	for _, in := range []string{
		"2026-13", "2026-0", "2026-2-30", "2026-4-31",
		"26", "2026-4-15-1", "abc", "2026-", "2026/4",
	} {
		if got, err := parseSince(in); err == nil {
			t.Errorf("parseSince(%q) = %v, want an error", in, got)
		}
	}
}

func savedAt(y int, m time.Month, d int) int64 {
	return time.Date(y, m, d, 12, 0, 0, 0, time.Local).Unix()
}

func sinceFixture() []library.Bookmark {
	return []library.Bookmark{
		{ID: "a", URL: "https://example.com/a", Title: "Article a", Time: savedAt(2025, 11, 30)},
		{ID: "b", URL: "https://example.com/b", Title: "Article b", Time: savedAt(2026, 3, 31)},
		{ID: "c", URL: "https://example.com/c", Title: "Article c", Time: savedAt(2026, 4, 1)},
		{ID: "d", URL: "https://example.com/d", Title: "Article d", Time: savedAt(2026, 5, 20)},
	}
}

// list --since keeps articles saved at or after the start of the period. The
// date is the flag's value and is not accepted as a bare argument.
func TestListSince(t *testing.T) {
	survivorHome(t, sinceFixture()...)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"10", "--since", "2026", "--no-check"}, "b c d"},
		{[]string{"10", "--since", "2026-4", "--no-check"}, "c d"},
		{[]string{"10", "--since", "2026-04-15", "--no-check"}, "d"},
		{[]string{"10", "--since", "2025-12", "--no-check"}, "b c d"},
		{[]string{"--since", "2026-4", "--no-check", "10"}, "c d"},
	} {
		out := captureStdout(t, func() error { return cmdPick(tc.args, false) })
		var ids []string
		for _, b := range sinceFixture() {
			if strings.Contains(out, "Article "+b.ID+"\n") {
				ids = append(ids, b.ID)
			}
		}
		if got := strings.Join(ids, " "); got != tc.want {
			t.Errorf("list %v picked %q, want %q\n%s", tc.args, got, tc.want, out)
		}
	}
}

func TestSinceErrors(t *testing.T) {
	survivorHome(t, sinceFixture()...)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"10", "--since", "2026-4", "--newer-than", "7d"}, "both set a lower bound"},
		{[]string{"10", "--since", "2026-13"}, "invalid date"},
		{[]string{"10", "2026"}, "for a date filter use --since 2026"},
		{[]string{"2026"}, "for a date filter use --since 2026"},
		{[]string{"2026", "10"}, "for a date filter use --since 2026"},
		{[]string{"10", "2026-4"}, "for a date filter use --since 2026-4"},
		{[]string{"2026-4", "10"}, "for a date filter use --since 2026-4"},
		{[]string{"10", "2026-13"}, "for a date filter use --since 2026-13"},
	} {
		err := cmdPick(tc.args, false)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("list %v: err = %v, want one containing %q", tc.args, err, tc.want)
		}
	}
}
