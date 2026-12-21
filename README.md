# samling

Open random articles from your Instapaper Unread list, then archive them on the
next sync. A reading list is ordered and its top goes stale, so a large backlog
just grows; picking at random gets you into the rest of it.

![samling pick 10 opens ten random articles; after re-saving three, samling sync keeps those and archives the other seven](demo.gif)

## Inspiration

A port of [pickpocket](https://github.com/tiagoamaro/pickpocket-rust) (a Pocket
CLI that died with Pocket in July 2025) to Instapaper, archiving instead of
deleting.

## Install

```sh
brew install nilsjesper/tap/samling               # macOS or Linux
go install github.com/nilsjesper/samling@latest   # or, from a checkout: go build -o samling .
```

Binaries for macOS, Linux and Windows are on
[Releases](https://github.com/nilsjesper/samling/releases). They aren't signed:
Homebrew clears macOS's quarantine flag for you, and for a downloaded binary run
`xattr -d com.apple.quarantine samling` once. `samling version` says which
build you have.

To update, use whichever you installed with: `brew upgrade samling`,
`samling update` for a `go install` copy (it needs Go on your PATH), or a fresh
download from Releases. For a `go install` copy, `samling update --check` reports
whether there's a newer version without installing it.

## Set up

1. Create an Instapaper application at
   <https://www.instapaper.com/developers/applications/create>. It works for
   your own account straight away, and keeps your credentials yours: no shared
   keys, no rate limits shared with other users.
2. On the application's page, select "Generate access token" and copy it.
3. Save the token and do the first sync, which reads your whole Unread list:

   ```sh
   pbpaste | samling login --token   # or run without the pipe and paste at the hidden prompt
   samling sync
   ```

One token works on every machine. Generating a new one revokes the old one.
To sign in through the browser instead, see [Browser sign-in](#browser-sign-in).

## Triage

```sh
samling pick 20   # opens 20 random unread articles in tabs
```

Close the tabs you don't want. Re-save the ones you do with the Instapaper
browser extension. Then:

```sh
samling sync      # archives the batch, keeps the re-saves
```

To clear old articles without reading them:

```sh
samling list 100 --older-than 1y             # preview, changes nothing
samling pick 100 --older-than 1y --no-open   # mark read without opening
samling sync
```

`pick` refuses to open more than 50 tabs at once; `list` and `pick --no-open`
take any number.

`samling undo` puts the last pick back, as long as you haven't synced since.
`pick` marks articles read before it opens anything, so use `undo` after an
interrupted pick too. After a sync, unarchive in Instapaper.

## Keeping articles

To keep an article you picked, re-save it with the Instapaper browser
extension before the next `sync`. Sync sees the re-save and leaves the article
in Unread instead of archiving it. It goes back into the pool, so a later pick
can serve it again. This works even when the re-save lands at a different
address (see [Sync](#sync)).

I noticed some articles kept coming up in picks and I re-saved them every
time. That seemed worth tracking: an article I keep re-saving is probably one I
want to read when I get around to it, so samling counts them.

Each keep adds one to the article's count. The count lives in Instapaper as a
tag: `samling1` after the first keep, `samling2` after the second, and so on.
An article only ever has its latest tag. `pick`, `list`, `sync` and
`survivors` show the count as `kept ×2`.

```sh
samling survivors           # every kept article, most-kept first
samling survivors --min 3   # only articles kept 3 or more times
samling pick 3 --kept 2     # pick 3 from articles kept at least twice
```

In Instapaper, click a tag such as `samling4` to see every article kept four
times.

A number right after `--kept` is its value: `samling pick --kept 2` picks one
article. For three articles kept at least once, put the count first:
`samling pick 3 --kept`.

## Commands

| Command | |
|---|---|
| `samling login --token` | Save a token from "Generate access token" (or omit `--token` for [browser sign-in](#browser-sign-in)) |
| `samling sync` | Archive picked articles, then refresh the local mirror |
| `samling pick N` | Open N random unread articles and mark them read locally |
| `samling list N` | Same selection as `pick`, printed, nothing marked |
| `samling status` | Counts, top domains, oldest article, most re-saved |
| `samling survivors [N]` | Articles you've kept, most-kept first |
| `samling undo` | Put the last pick back (before the next sync) |
| `samling folders` | List your folder ids |
| `samling update` | Install the latest version with `go install`; `--check` only reports |
| `samling version` | Print the version |
| `samling help` | Usage and flags |

`pick` and `list` filters:

```sh
--older-than 1y        # spans: 30m, 36h, 90d, 2w, 1y
--newer-than 7d
--since 2026-4         # saved on or after a year, month or day: 2026, 2026-4, 2026-4-15
--domain nytimes.com   # includes subdomains
--starred              # or --unstarred
--folder 1234567       # id from `samling folders`; needs `samling sync --folder 1234567` first
--kept 2               # only articles kept at least twice; bare --kept means once
--seed 42              # reproducible shuffle
--no-open              # pick only: mark read without opening or checking links
--no-check             # skip the dead-link check
```

`--since` uses local time and filters on save time, so re-saving an article
moves it into a recent window. Give the date with the flag; a bare `2026` is
rejected. It can't be combined with `--newer-than`, as both are lower bounds,
but `--since 2026 --older-than 1y` is a date range.

Other flags:

```sh
samling sync --full          # re-read the folder and drop anything missing; fixes a mirror that looks wrong
samling sync --dry-run       # show what sync would do
samling sync --concurrency 8 # parallel archive requests (default 4)
samling status --domains 10  # top domains to show (default 5, 0 for none)
```

## Dead links

Before opening tabs, `pick` checks its links (5-second timeout) and replaces
dead ones with new random picks that match the same filters. If the pool runs
out, you get fewer than you asked for. A link is dead
only on 404, 410, a domain that no longer resolves, or a refused connection.
Everything else (401, 403, 429, 5xx, timeouts, TLS errors) counts as alive,
because bot-blocking sites like the NYT answer that way for live pages. A link
that redirects to a front page (`/`), even on another site, is flagged
"possibly dead" and opened anyway.

Skipped picks are marked read with the rest of the batch, so `undo` restores
them. The next sync tags them `samling-dead` and archives them. Instapaper may
still have the article text.

`list` reports dead links without replacing them. Every check is logged to
`~/.samling/linkcheck.log`.

## Sync

`pick` never talks to Instapaper. It reads the local mirror and records what
sync should do.

The first sync reads all of Unread, 500 articles per request. Later syncs fetch
only what changed, usually in one request. Articles you archived, deleted or
moved elsewhere drop out of the mirror.

Picked articles are archived, never deleted. A local tombstone list stops an
article from being picked twice.

Re-saving an old article often saves a redirected address, which Instapaper
treats as a new bookmark. Sync matches a bookmark saved after the pick back to
it when both are on the same site and share an address (ignoring scheme, `www`,
query and trailing slash), or one title contains the other (ignoring case,
punctuation and a trailing ` | Site` or ` - Site`). It archives the old copy,
removes its `samlingN` tag, tags the new copy with the next count up, and
reports it as "re-saved at a new address".

Tagging doesn't change an article's place in Unread. A failed tag write is
reported and retried on the next sync.

`samling sync --folder 1234567` adds one of your folders to the mirror, and it
stays synced from then on. Starred is a filter, not a folder. The Archive isn't
mirrored.

## Browser sign-in

Put the application's consumer key and secret in `~/.samling/config.json`:

```json
{ "consumer_key": "...", "consumer_secret": "..." }
```

`INSTAPAPER_CONSUMER_KEY` and `INSTAPAPER_CONSUMER_SECRET` override the file.

Add `http://127.0.0.1:8919/callback` to the application's Callback URIs, then
run `samling login`. Instapaper only accepts a local callback while the
application is in "Owner Only" mode, which is the default. If port 8919 is
taken, use `--port N` and register that port instead. `--no-open` prints the
sign-in URL instead of opening it.

`samling login --password` uses the old username/password exchange (xAuth),
which Instapaper turns off for new sign-ins on 2027-09-30. Tokens it already
issued keep working.

samling never stores your password. `login` tests the token before saving it.

## Files

Everything lives in `~/.samling`, or `$SAMLING_HOME` if set.

| File | |
|---|---|
| `config.json` | Consumer key and secret (browser sign-in and `--password` only) |
| `token.json` | Access token (mode `0600`) |
| `library.json` | The mirror: unread, pending archive, tombstones, queued tags, sync cursor |
| `linkcheck.log` | One line per link checked: time, verdict, reason, address |

`library.json` is plain JSON and written atomically.

## Development

```sh
go test ./...
go vet ./...
```

Tests use fake servers and a fake DNS resolver. Nothing calls Instapaper or real
article addresses. Notes on the Instapaper API for anyone changing the sync
code are in [DEVELOPING.md](DEVELOPING.md).

## Name

Norwegian, Danish and Swedish for "collection". MIT licensed.
