# Easy Voting

A single-user song contest voting SPA that works together with a self-hosted
Go backend: open a voting link from the organizer, rank the songs, and send the
result straight to the server. The ranking flow runs entirely in the browser;
the backend creates votings and collects the results.

Voting links come from the organizer's server — either the `/create` wizard on
the backend or a short `/v/{code}` link you received. Without a backend (no
`api` parameter), the app shows a "Wymagany serwer głosowania" empty state.

## Run it

The backend serves the SPA itself (see [docs/BACKEND.md](docs/BACKEND.md) and
[backend/README.md](backend/README.md)); start it there and open the voting link
it gives you. For frontend development, serve the repository root with any
static file server and add the `api` parameter to your voting link:

```sh
python3 -m http.server 8000
# then open e.g. http://localhost:8000/?v=dQw4w9WgXcQ,abcdEFGH123&api=http://localhost:8080
```

The `v` query parameter is a comma-separated list of 11-character YouTube video
IDs; `api` points at the backend; `c` is the optional voting code from short
links. The send feature ("Wyślij wyniki", account, history) only appears when
`api` is present.

## Tests

The pure logic (URL/ID parsing, points scale, draft serialization, result formatting) is
covered by Node's built-in test runner. There are no dependencies to install:

```sh
node --test
# or: npm test
```

## Layout

```
index.html              single-page shell
css/styles.css          responsive, accessible styling
js/app.js               DOM/UI wiring (rendering, drag & drop, localStorage, backend calls)
js/logic/parse.js       v-parameter and YouTube URL/ID parsing
js/logic/points.js      classic song contest points scale
js/logic/draft.js       draft serialization and storage-key derivation
js/logic/metadata.js    YouTube oEmbed helpers and metadata precedence
js/logic/results.js     plain-text results formatting
test/*.test.js          pure-logic tests (node --test)
```

## Eurovision reference data (import)

The backend ships a normalized Eurovision Song Contest dataset
(1956–2026: entries, results, televote/jury splits, country-to-country
votes) and exposes it at `/esc`, `/esc/{year}` and `/api/esc/search` — the
`/create` wizard also uses it for its "Eurowizja" song picker. The data
files live in [`backend/escdata/`](backend/escdata/), so a fresh clone needs
nothing else on disk.

Migrations (schema only) run automatically at server startup. To populate
the data once after the first deploy:

```sh
cd backend
go run ./cmd/escimport -db "$DATABASE_URL" \
  -data ./escdata -escapi ./escdata/senior.json
```

The importer is idempotent and self-verifying (it re-checks that every
entry's final points equal the sum of its final-round votes and exits
non-zero on any mismatch), so re-running it is always safe. Expected
result: 53 countries, 71 editions, 1828 entries, 56337 votes, 0 point
mismatches. Details, provenance and licences:
[backend/README.md](backend/README.md).

## Privacy

The app only contacts YouTube: the public oEmbed endpoint for artist/title metadata,
`i.ytimg.com` for thumbnails, and `youtube.com` when the user follows a playback link.
Drafts are stored in `localStorage`, keyed by the sorted set of song IDs. Results are
sent to the organizer's backend (`api` parameter); the remembered voter name and
optional account username stay in `localStorage` — the PIN is never stored.
