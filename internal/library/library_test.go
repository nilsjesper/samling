package library

import (
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testRNG() *rand.Rand { return rand.New(rand.NewPCG(1, 2)) }

func seed(t *testing.T, n int) *Library {
	t.Helper()
	l := New()
	now := time.Now().Unix()
	for i := 0; i < n; i++ {
		id := string(rune('a' + i))
		l.Bookmarks[id] = Bookmark{
			ID:    id,
			URL:   "https://example.com/" + id,
			Title: "Article " + id,
			Time:  now - int64(i)*86400,
		}
	}
	return l
}

func TestKeptCountIsStrict(t *testing.T) {
	for tag, want := range map[string]int{
		"samling1": 1, "samling12": 12,
		"samling": 0, "samling0": 0, "samling02": 0, "Samling2": 0, "samling2x": 0,
		"xsamling2": 0, "samling99999999999999999999": 0, "ifttt": 0,
	} {
		got, ok := KeptCount(tag)
		if ok != (want > 0) || got != want {
			t.Errorf("KeptCount(%q) = %d, %v; want %d", tag, got, ok, want)
		}
	}
	if b := (Bookmark{Tags: []string{"samling2", "ifttt", "samling5"}}); b.Kept() != 5 {
		t.Errorf("Kept() = %d, want the highest of several", b.Kept())
	}
}

func TestMostKeptAndTheQueueRoundTrip(t *testing.T) {
	l := seed(t, 4)
	for id, tags := range map[string][]string{"a": {"samling2"}, "b": {"samling7", "ifttt"}, "c": {"ifttt"}} {
		l.SetTags(id, tags)
	}
	got := l.MostKept(5)
	if len(got) != 2 || got[0].ID != "b" || got[1].ID != "a" {
		t.Errorf("MostKept = %+v, want b then a", got)
	}

	l.QueueKept("d", 1)
	path := filepath.Join(t.TempDir(), "library.json")
	if err := l.Save(path); err != nil {
		t.Fatal(err)
	}
	r, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if r.PendingKept["d"] != 1 || r.Version != 2 {
		t.Errorf("reloaded queue %v, version %d", r.PendingKept, r.Version)
	}
	r.KeptDone("d")
	if r.PendingKept != nil {
		t.Errorf("queue = %v after the last entry was done", r.PendingKept)
	}
}

func TestPickIsDistinctAndDoesNotMutate(t *testing.T) {
	l := seed(t, 10)
	got := l.Pick(4, Filter{}, testRNG())
	if len(got) != 4 {
		t.Fatalf("picked %d, want 4", len(got))
	}
	seen := map[string]bool{}
	for _, b := range got {
		if seen[b.ID] {
			t.Errorf("duplicate pick: %s", b.ID)
		}
		seen[b.ID] = true
	}
	if len(l.Bookmarks) != 10 {
		t.Errorf("Pick mutated the library: %d bookmarks left", len(l.Bookmarks))
	}
}

func TestPickCapsAtAvailable(t *testing.T) {
	l := seed(t, 3)
	if got := l.Pick(10, Filter{}, testRNG()); len(got) != 3 {
		t.Errorf("picked %d, want 3", len(got))
	}
	if got := New().Pick(5, Filter{}, testRNG()); len(got) != 0 {
		t.Errorf("picked %d from an empty library, want 0", len(got))
	}
}

// The same seed must produce the same picks, which is what --seed promises.
func TestPickIsReproducibleForASeed(t *testing.T) {
	a := seed(t, 20).Pick(5, Filter{}, rand.New(rand.NewPCG(42, 42)))
	b := seed(t, 20).Pick(5, Filter{}, rand.New(rand.NewPCG(42, 42)))
	for i := range a {
		if a[i].ID != b[i].ID {
			t.Fatalf("pick %d differs between runs: %s vs %s", i, a[i].ID, b[i].ID)
		}
	}
}

func TestMarkReadUndoRoundTrip(t *testing.T) {
	l := seed(t, 5)
	picks := l.Pick(2, Filter{}, testRNG())
	batch := l.MarkRead(picks, time.Now())
	if batch == "" {
		t.Fatal("MarkRead returned no batch id")
	}
	if len(l.Bookmarks) != 3 || len(l.Read) != 2 {
		t.Fatalf("after MarkRead: %d unread, %d pending; want 3 and 2", len(l.Bookmarks), len(l.Read))
	}

	restored, err := l.Undo()
	if err != nil {
		t.Fatalf("Undo: %v", err)
	}
	if len(restored) != 2 {
		t.Errorf("restored %d, want 2", len(restored))
	}
	if len(l.Bookmarks) != 5 || len(l.Read) != 0 {
		t.Errorf("after Undo: %d unread, %d pending; want 5 and 0", len(l.Bookmarks), len(l.Read))
	}
	if _, err := l.Undo(); err == nil {
		t.Error("a second Undo should fail")
	}
}

// Once an article is archived remotely it must never come back, even if a later
// sync still reports it.
func TestArchivedArticlesAreNeverResurrected(t *testing.T) {
	l := seed(t, 3)
	picks := l.Pick(1, Filter{}, testRNG())
	l.MarkRead(picks, time.Now())
	id := picks[0].ID

	l.MarkArchived(id)
	if !l.IsArchived(id) {
		t.Fatal("MarkArchived did not record a tombstone")
	}
	if _, still := l.Read[id]; still {
		t.Error("archived article is still pending")
	}

	l.Upsert(Bookmark{ID: id, URL: "https://example.com/again", Title: "Back again"})
	if _, resurrected := l.Bookmarks[id]; resurrected {
		t.Error("an archived article came back through Upsert")
	}

	if _, err := l.Undo(); err == nil {
		t.Error("undoing an already-archived batch should fail")
	}
}

func TestUpsertSkipsPendingArticles(t *testing.T) {
	l := seed(t, 2)
	picks := l.Pick(1, Filter{}, testRNG())
	l.MarkRead(picks, time.Now())
	l.Upsert(Bookmark{ID: picks[0].ID, Title: "should not reappear"})
	if _, back := l.Bookmarks[picks[0].ID]; back {
		t.Error("a pending-archive article was re-added to unread")
	}
}

func TestFilters(t *testing.T) {
	now := time.Now().Unix()
	old := Bookmark{ID: "1", URL: "https://www.nytimes.com/a", Time: now - 200*86400}
	fresh := Bookmark{ID: "2", URL: "https://blog.example.com/b", Time: now - 2*3600, Starred: true}
	sub := Bookmark{ID: "3", URL: "https://cooking.nytimes.com/c", Time: now - 86400}

	l := New()
	for _, b := range []Bookmark{old, fresh, sub} {
		l.Bookmarks[b.ID] = b
	}

	yes, no := true, false
	for _, tc := range []struct {
		name string
		f    Filter
		want []string
	}{
		{"none", Filter{}, []string{"1", "2", "3"}},
		{"older than 100d", Filter{OlderThan: 100 * 24 * time.Hour}, []string{"1"}},
		{"newer than 1d", Filter{NewerThan: 24 * time.Hour}, []string{"2"}},
		{"domain matches subdomains", Filter{Domain: "nytimes.com"}, []string{"1", "3"}},
		{"domain ignores www", Filter{Domain: "www.nytimes.com"}, []string{"1", "3"}},
		{"starred", Filter{Starred: &yes}, []string{"2"}},
		{"unstarred", Filter{Starred: &no}, []string{"1", "3"}},
		{"combined", Filter{Domain: "nytimes.com", OlderThan: 100 * 24 * time.Hour}, []string{"1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := l.Candidates(tc.f)
			if len(got) != len(tc.want) {
				t.Fatalf("got %d candidates, want %d", len(got), len(tc.want))
			}
			for i, b := range got { // Candidates sorts by id
				if b.ID != tc.want[i] {
					t.Errorf("candidate %d = %s, want %s", i, b.ID, tc.want[i])
				}
			}
		})
	}
}

// Since is an absolute cutoff: at or after it, and inclusive. Bookmarks with
// no save time cannot satisfy it.
func TestSinceFilter(t *testing.T) {
	cutoff := time.Date(2026, 4, 1, 0, 0, 0, 0, time.Local)
	l := New()
	for _, b := range []Bookmark{
		{ID: "before", Time: cutoff.Add(-time.Nanosecond).Unix()},
		{ID: "boundary", Time: cutoff.Unix()},
		{ID: "after", Time: cutoff.Add(time.Hour).Unix()},
		{ID: "unknown"},
	} {
		l.Bookmarks[b.ID] = b
	}

	got := l.Candidates(Filter{Since: cutoff})
	want := []string{"after", "boundary"} // Candidates sorts by id
	if len(got) != len(want) {
		t.Fatalf("got %d candidates, want %d", len(got), len(want))
	}
	for i, b := range got {
		if b.ID != want[i] {
			t.Errorf("candidate %d = %s, want %s", i, b.ID, want[i])
		}
	}

	if n := len(l.Candidates(Filter{})); n != 4 {
		t.Errorf("a zero Since matched %d bookmarks, want all 4", n)
	}
}

func TestHost(t *testing.T) {
	for _, tc := range []struct{ url, want string }{
		{"https://www.NYTimes.com/x", "nytimes.com"},
		{"https://example.com:8443/x", "example.com"},
		{"not a url", ""},
	} {
		if got := (Bookmark{URL: tc.url}).Host(); got != tc.want {
			t.Errorf("Host(%q) = %q, want %q", tc.url, got, tc.want)
		}
	}
}

// Re-saving an article reuses its bookmark id, so a rescue has to clear the
// tombstone as well as the pending entry -- otherwise the keeper stays
// invisible forever.
func TestRescueClearsTombstoneAndPending(t *testing.T) {
	l := seed(t, 3)
	picks := l.Pick(1, Filter{}, testRNG())
	id := picks[0].ID
	l.MarkRead(picks, time.Now())
	l.MarkArchived(id)
	if !l.IsArchived(id) {
		t.Fatal("setup: expected a tombstone")
	}

	l.Rescue(Bookmark{ID: id, URL: "https://example.com/" + id, Title: "Kept"})

	if l.IsArchived(id) {
		t.Error("tombstone survived the rescue")
	}
	for _, got := range l.Archived {
		if got == id {
			t.Error("id still present in the Archived slice")
		}
	}
	if _, pending := l.Read[id]; pending {
		t.Error("rescued article is still pending archive")
	}
	if _, unread := l.Bookmarks[id]; !unread {
		t.Error("rescued article did not return to unread")
	}
	// And it is pickable again.
	if got := l.Candidates(Filter{}); len(got) != 3 {
		t.Errorf("%d candidates after rescue, want 3", len(got))
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	t.Setenv("SAMLING_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "library.json")

	l := seed(t, 4)
	picks := l.Pick(1, Filter{}, testRNG())
	l.MarkRead(picks, time.Now())
	l.MarkArchived("d")
	l.LastSync = 1700000000
	if err := l.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(got.Bookmarks) != len(l.Bookmarks) || len(got.Read) != len(l.Read) {
		t.Errorf("round trip lost data: %d/%d unread, %d/%d pending",
			len(got.Bookmarks), len(l.Bookmarks), len(got.Read), len(l.Read))
	}
	if !got.IsArchived("d") {
		t.Error("tombstone did not survive the round trip")
	}
	if got.LastSync != 1700000000 {
		t.Errorf("LastSync = %d, want 1700000000", got.LastSync)
	}
}

func TestLoadMissingFileReturnsEmptyLibrary(t *testing.T) {
	l, err := Load(filepath.Join(t.TempDir(), "nope.json"))
	if err != nil {
		t.Fatalf("Load of a missing file should succeed, got %v", err)
	}
	if len(l.Bookmarks) != 0 {
		t.Errorf("expected an empty library, got %d bookmarks", len(l.Bookmarks))
	}
}

func TestStats(t *testing.T) {
	l := New()
	now := time.Now().Unix()
	l.Bookmarks["1"] = Bookmark{ID: "1", URL: "https://a.com/x", Time: now - 500*86400}
	l.Bookmarks["2"] = Bookmark{ID: "2", URL: "https://a.com/y", Time: now - 86400}
	l.Bookmarks["3"] = Bookmark{ID: "3", URL: "https://b.com/z", Time: now - 2*86400}
	l.Read["4"] = ReadEntry{Bookmark: Bookmark{ID: "4"}}
	l.Archived = append(l.Archived, "5", "6")
	l.normalize()

	s := l.Stats(5)
	if s.Unread != 3 || s.Pending != 1 || s.Archived != 2 {
		t.Errorf("counts = %d/%d/%d, want 3/1/2", s.Unread, s.Pending, s.Archived)
	}
	if len(s.Domains) != 2 || s.Domains[0].Host != "a.com" || s.Domains[0].Count != 2 {
		t.Errorf("top domain = %+v, want a.com x2", s.Domains)
	}
	if s.Oldest == nil || s.Oldest.ID != "1" {
		t.Errorf("oldest = %+v, want id 1", s.Oldest)
	}
	if got := l.Stats(1).Domains; len(got) != 1 {
		t.Errorf("Stats(1) domains = %+v, want 1", got)
	}
	if got := l.Stats(0).Domains; len(got) != 0 {
		t.Errorf("Stats(0) domains = %+v, want none", got)
	}
}

// A library written by the v1 schema must load, keep everything the user has
// invested in it (pending picks and tombstones), and come up with no cursor so
// the next sync reads the whole backlog.
func TestLoadMigratesV1Library(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.json")
	v1 := `{
	  "version": 1,
	  "last_sync": 1760000000,
	  "bookmarks": {
	    "11": {"id":"11","url":"https://a.com/11","title":"Eleven","hash":"abc","time":1700000000,"folder":"unread"},
	    "12": {"id":"12","url":"https://a.com/12","title":"Twelve","hash":"def","time":1700000001,"folder":"starred"},
	    "13": {"id":"13","url":"https://a.com/13","title":"Thirteen","time":1700000002,"folder":"archive"},
	    "14": {"id":"14","url":"https://a.com/14","title":"Fourteen","time":1700000003,"folder":"555"}
	  },
	  "read": {
	    "21": {"id":"21","url":"https://a.com/21","title":"Picked","hash":"ghi","time":1700000004,"folder":"unread",
	           "picked_at":1760000100,"batch":"b-1760000100"}
	  },
	  "archived": ["31","32"],
	  "last_batch": "b-1760000100"
	}`
	if err := os.WriteFile(path, []byte(v1), 0o600); err != nil {
		t.Fatal(err)
	}

	l, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if l.Version != Version || l.Cursor != 0 || len(l.Synced) != 0 {
		t.Errorf("version %d cursor %d synced %v; want v%d with no cursor", l.Version, l.Cursor, l.Synced, Version)
	}
	for _, id := range []string{"11", "14"} {
		if _, ok := l.Bookmarks[id]; !ok {
			t.Errorf("bookmark %s was lost in migration", id)
		}
	}
	for _, id := range []string{"12", "13"} {
		if _, ok := l.Bookmarks[id]; ok {
			t.Errorf("bookmark %s from a pseudo-folder v2 cannot maintain survived", id)
		}
	}
	if e, ok := l.Pending("21"); !ok || e.PickedAt != 1760000100 || e.Batch != "b-1760000100" {
		t.Errorf("pending pick lost or damaged: %+v", e)
	}
	if !l.IsArchived("31") || !l.IsArchived("32") {
		t.Error("tombstones lost in migration")
	}
	if l.LastBatch != "b-1760000100" || l.LastSync != 1760000000 {
		t.Error("undo batch or last-sync time lost in migration")
	}

	// Saving writes the new schema, without the old hashes.
	if err := l.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), `"hash"`) || !strings.Contains(string(b), `"version": 2`) {
		t.Errorf("saved file is not clean v2:\n%s", b)
	}
}

func TestCursorAndSyncedFoldersRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.json")
	l := New()
	l.Cursor = 1773238168
	l.MarkSynced("unread")
	l.MarkSynced("555")
	l.MarkSynced("unread")
	l.Bookmarks["1"] = Bookmark{ID: "1", Tags: []string{"Recipes", "Long"}}
	if err := l.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Cursor != 1773238168 || !got.IsSynced("unread") || !got.IsSynced("555") || len(got.Synced) != 2 {
		t.Errorf("cursor %d synced %v", got.Cursor, got.Synced)
	}
	if tags := got.Bookmarks["1"].Tags; len(tags) != 2 || tags[0] != "Recipes" {
		t.Errorf("tags = %v", tags)
	}
}

// Drop is for articles deleted remotely: gone from both sets, no tombstone.
func TestDropForgetsWithoutTombstoning(t *testing.T) {
	l := seed(t, 2)
	picks := l.Pick(1, Filter{}, testRNG())
	l.MarkRead(picks, time.Now())
	l.Drop(picks[0].ID)
	for id := range l.Bookmarks {
		l.Drop(id)
	}
	if len(l.Bookmarks) != 0 || len(l.Read) != 0 || len(l.Archived) != 0 {
		t.Errorf("after Drop: %d unread, %d pending, %d tombstones", len(l.Bookmarks), len(l.Read), len(l.Archived))
	}
}

func TestInFolderTreatsUnsetAsUnread(t *testing.T) {
	if !(Bookmark{}).InFolder(Unread) || (Bookmark{}).InFolder("555") {
		t.Error("a bookmark with no folder should count as unread only")
	}
	if !(Bookmark{Folder: "555"}).InFolder("555") || (Bookmark{Folder: "555"}).InFolder(Unread) {
		t.Error("a folder bookmark should match its own folder only")
	}
}

func TestSurvivorsOrder(t *testing.T) {
	l := New()
	for _, b := range []Bookmark{
		{ID: "undated", Tags: []string{"samling2"}},
		{ID: "new", Time: 300, Tags: []string{"samling2"}},
		{ID: "old", Time: 100, Tags: []string{"samling2"}},
		{ID: "most", Time: 900, Tags: []string{"samling5"}},
		{ID: "once", Time: 50, Tags: []string{"samling1"}},
		{ID: "never", Time: 10},
	} {
		l.Bookmarks[b.ID] = b
	}
	var ids []string
	for _, b := range l.Survivors(2) {
		ids = append(ids, b.ID)
	}
	if got := strings.Join(ids, " "); got != "most old new undated" {
		t.Errorf("Survivors(2) = %s, want most old new undated", got)
	}
	if got := len(l.Survivors(0)); got != 5 {
		t.Errorf("Survivors(0) returned %d, want the 5 kept at all", got)
	}
}

// pick draws dead-link replacements from one long shuffle and relies on its
// first n matching a plain Pick(n) for the same seed, so list previews what
// pick starts from.
func TestPickPrefixIsStable(t *testing.T) {
	l := seed(t, 10)
	short := l.Pick(3, Filter{}, testRNG())
	long := l.Pick(10, Filter{}, testRNG())
	for i := range short {
		if short[i].ID != long[i].ID {
			t.Fatalf("Pick(3) = %v..., Pick(10) starts %v", short[i].ID, long[i].ID)
		}
	}
}

// pick queues samling-dead for sync; undoing the pick withdraws it, and the
// queue survives a save. A file written before the queue existed loads with
// none.
func TestDeadTagQueue(t *testing.T) {
	l := seed(t, 3)
	l.MarkRead([]Bookmark{l.Bookmarks["a"], l.Bookmarks["b"]}, time.Now())
	l.QueueTag("b", DeadTag)
	l.QueueTag("b", DeadTag)
	if got := len(l.PendingTags["b"]); got != 1 {
		t.Errorf("queued %d tags for b, want 1", got)
	}

	path := filepath.Join(t.TempDir(), "library.json")
	if err := l.Save(path); err != nil {
		t.Fatal(err)
	}
	l, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := l.PendingTags["b"]; len(got) != 1 || got[0] != "samling-dead" {
		t.Fatalf("queue after reload = %v", l.PendingTags)
	}
	if _, err := l.Undo(); err != nil {
		t.Fatal(err)
	}
	if l.PendingTags != nil {
		t.Errorf("undo left %v queued", l.PendingTags)
	}

	old := filepath.Join(t.TempDir(), "old.json")
	if err := os.WriteFile(old, []byte(`{"version":2,"bookmarks":{},"read":{},"archived":[],"pending_kept":{"7":2}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err = Load(old)
	if err != nil {
		t.Fatal(err)
	}
	if l.PendingKept["7"] != 2 || l.PendingTags != nil {
		t.Errorf("old file loaded as kept %v, tags %v", l.PendingKept, l.PendingTags)
	}
}
