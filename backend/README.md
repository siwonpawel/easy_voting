# Eurovision Easy Voting — backend

A small, dependency-light Go HTTP service that stores voting submissions in
PostgreSQL. Designed to be self-hosted on a home server with podman. Stdlib
`net/http` plus `github.com/jackc/pgx/v5` (via its `database/sql` driver) are
the only dependencies.

## Layout

```
backend/
├── cmd/server/main.go        # env config, startup, DB connect with retries
├── internal/api/             # HTTP handlers, CORS, static file serving
├── internal/eurovision/      # points scale + voting key logic (mirrors js/logic)
├── internal/store/           # Store interface + PostgreSQL implementation
├── Containerfile             # multi-stage podman build
└── compose.yaml              # app + postgres:17-alpine stack
```

## Configuration (env vars)

| Variable         | Required | Default | Meaning                                                       |
|------------------|----------|---------|---------------------------------------------------------------|
| `ADDR`           | no       | `:8080` | Listen address                                                |
| `DATABASE_URL`   | **yes**  | —       | `postgres://user:pass@host:5432/dbname?sslmode=disable`        |
| `ALLOWED_ORIGINS`| no       | unset   | Comma-separated full origins or `*`; unset = no CORS headers   |
| `STATIC_DIR`     | no       | unset   | Serve this directory at `/` (API routes always win)            |
| `PUBLIC_BASE_URL` | no     | unset   | Base URL for generated links (`/v/…`, `/stats/…`), e.g. `https://vote.example.com`; unset = request scheme+host |

## Organizer side (wizard + per-voting panels)

There is **no administrator login** — the `DASHBOARD_USER`/`DASHBOARD_PASS`
env vars are gone and `/dashboard` returns 404. The organizer side is:

- **`GET /create`** — a public, guided creation wizard (no client-side
  JavaScript):
  1. Tytuł, Filmy (bulk paste, one song per line with optional metadata —
     see the line format below), optional Deadline and a required **PIN**
     (4–8 digits, entered twice).
  2. `POST /create/preview` — every line is parsed; the review step shows a
     table of **editable** rows (YouTube id, kraj, rok, artysta, tytuł), the
     per-line warnings, and clearly lists dropped lines (no link /
     duplicates). "Wróć do edycji" returns to step 1 with the original
     textarea; "Zapisz głosowanie" proceeds. The PIN fields are carried
     between the same-origin steps in hidden inputs (serve the app over
     HTTPS or keep it on a trusted home network).
  3. `POST /create/persist` — the voting is stored (songs + normalized
     records + bcrypt PIN hash in one transaction) and a success page shows
     the code, the voting link `/v/{code}` and the stats link `/stats/{code}`.

- **`GET /stats/{code}`** — a voting's **own statistics panel** behind its
  PIN: browser-native Basic auth where the username is ignored (enter
  anything) and the password is the voting's PIN. No PIN, wrong PIN → 401
  with `WWW-Authenticate: Basic realm="eurovision-stats"`. Unknown code → 404.
  Votings created before the PIN existed (empty `pin_hash`) → 404 until a
  PIN is set. The panel shows the vote count, Top 3 podium, "Statystyki
  utworów", the "Rozkład punktów" histogram and every submission (with the
  linked `(user: …)`), plus "Usuń głosowanie" behind a no-JS confirmation
  page (`POST /stats/{code}/delete` → "Czy na pewno…" → `/delete/confirm`;
  deleting removes the voting and its short link, but never the votes —
  they stay, anonymously).

- **`/create` is public by design.** On anything other than a trusted home
  network, put it behind a reverse proxy / network restriction — anyone who
  can reach it can create votings.

### Line format (Filmy textarea)

```
1. Armenia 2014 - Aram MP3 "Not Alone" https://www.youtube.com/watch?v=ChkJpnOgIwQ
Polska 2025 - Justyna Steczkowska - GAJA eg5RtEX1zJ0
https://youtu.be/c0kP074Mw0k?t=42
```

Recognized descriptor shapes: `<country> <year> - <artist> - <title>`,
`<country> <year> - <artist> "<title>"` (quoted titles survive dashes),
`<artist> - <title>` and a bare `"<title>"`. A leading list numbering
(`12.` / `12)`) is stripped; country may contain spaces ("Wielka Brytania
2004"); years outside 1950–2100 are ignored; on the review step everything
is editable anyway. A link-only line keeps the old behaviour: artist/title
are filled later from voter submissions (oEmbed), never overwriting
non-empty catalog values.

### Normalized display

Everywhere votes are viewed — a voting's stats panel (podium, tables,
submissions), the /me personal dashboard, and the additive `country`/`year`
JSON fields on `GET .../totals` and `GET .../voters/{name}` — songs render
through the canonical label built from the normalized record:
`<country> <year> — <artist> – <title>` when the full record is known,
`<artist> – <title>` when only those are known, otherwise the video id
(kept visible and linked to YouTube).

## API summary

- `POST /api/votings/{votingKey}/submissions` — store a submission;
  `votingKey` is the voting's YouTube IDs, **unique, sorted lexicographically,
  comma-joined** (e.g. `abcdEFGH123,zyxwVUTS987`). Server computes Eurovision
  points (12,10,8,7,6,5,4,3,2,1; 0 from position 11 in votings with more than
  10 songs). `201 {"id":1,"received":3}`; validation errors are
  `400 {"error":"..."}`. Optional `"code"` field: when it names a voting whose
  deadline has passed → `410 {"error":"voting deadline passed"}`. Optional
  `"username"`+`"pin"` fields (both or neither, 3–64 char username, 4–8 digit
  PIN): the first vote creates the account, later votes verify the PIN
  (`401 {"error":"invalid pin"}` on mismatch) and link the submission to it.
- `GET /api/votings/{votingKey}/voters/{voterName}` — one voter's submissions
  for that voting, newest first (max 50):
  `200 {"voter":"…","count":N,"submissions":[…]}` where `count` is the total
  matching (not truncated) count. Public, no auth.
- `GET /api/votings/{votingKey}/submissions` — all submissions, oldest first.
- `GET /api/votings/{votingKey}/totals` — aggregated points per song, points
  desc then id asc; artist/title from the latest submission containing it.
- `GET /healthz` — `200 ok`.
- `GET /create` (+ `POST /create/preview`, `POST /create/persist`) — the
  public creation wizard; see "Organizer side" above.
- `GET /stats/{code}` (+ `POST /stats/{code}/delete[/confirm]`) — a voting's
  statistics panel behind its PIN (username ignored); see above.
- `GET /v/{code}` — public short link → 303 to
  `/?v=<videoIds>&api=<base>&c=<code>`; unknown code → 404. `<base>` is
  `PUBLIC_BASE_URL` when set, else the request's scheme+host.
- `GET /me` — personal dashboard, always on, behind browser-native HTTP
  Basic auth (`username:pin`): every submission the user ever sent, newest
  first, across all votings, with the voting title and the ranked songs.
  Wrong/missing credentials → 401 with
  `WWW-Authenticate: Basic realm="eurovision-user"`. Example:
  `curl -u ola.n:1234 http://localhost:8080/me`.

## Running locally (Go only)

```sh
# against any reachable PostgreSQL:
cd backend
DATABASE_URL="postgres://user:pass@localhost:5432/eurovision?sslmode=disable" \
ALLOWED_ORIGINS="*" \
go run ./cmd/server
```

## Running with podman (single container against your own PostgreSQL)

```sh
cd backend
podman build -t eurovision-backend .

podman run -d --name eurovision-backend -p 8080:8080 \
  -e DATABASE_URL="postgres://user:pass@10.0.0.5:5432/eurovision?sslmode=disable" \
  -e ALLOWED_ORIGINS="*" \
  eurovision-backend
```

To point `DATABASE_URL` at an existing PostgreSQL on the *host machine*, use
`host.containers.internal` instead of `localhost` (the container's localhost
is not your host):

```sh
-e DATABASE_URL="postgres://user:pass@host.containers.internal:5432/eurovision?sslmode=disable"
```

## Running with podman-compose (app + fresh PostgreSQL)

```sh
cd backend
podman-compose up -d --build   # or: podman compose up -d --build

# app on http://localhost:8080, postgres not published to the host
podman logs -f eurovision-app
```

`compose.yaml` runs `postgres:17-alpine` with a named volume
(`eurovision-pgdata`) for persistence, and the app with
`DATABASE_URL=postgres://eurovision:eurovision@postgres:5432/eurovision?sslmode=disable`.
The app waits for the `pg_isready` healthcheck. Postgres data survives
`podman-compose down` and is removed only with `podman-compose down -v`.

To serve the SPA from the same binary, mount the repo (or built site) read-only
and set `STATIC_DIR`, e.g. in compose.yaml:

```yaml
    environment:
      STATIC_DIR: "/srv/static"
    volumes:
      - ..:/srv/static:ro
```

## Curl examples

```sh
KEY="aaaaaaaaaaa,bbbbbbbbbbb,ccccccccccc"

# Submit a ranking (all songs of the voting, ranked + unranked):
curl -i -X POST "http://localhost:8080/api/votings/$KEY/submissions" \
  -H "Content-Type: application/json" \
  -d '{
        "voter": "Alice",
        "ranked":   [{"id":"ccccccccccc","artist":"C Artist","title":"C Song"},
                     {"id":"aaaaaaaaaaa","artist":"A Artist","title":"A Song"}],
        "unranked": [{"id":"bbbbbbbbbbb","artist":"B Artist","title":"B Song"}]
      }'
# -> 201 {"id":1,"received":2}

# List submissions (oldest first):
curl "http://localhost:8080/api/votings/$KEY/submissions"

# Aggregated totals (points desc, then id asc):
curl "http://localhost:8080/api/votings/$KEY/totals"

# Health:
curl "http://localhost:8080/healthz"   # -> ok
```

## Tests

No database needed — handlers are tested against an in-memory store:

```sh
cd backend && go test ./...
```

## Database schema

Applied and backfilled automatically on every startup by an idempotent
migration (`internal/store/migration.go`), inside one transaction. It only
adds what is missing — nothing is dropped or overwritten — so it is safe to
run against a database with existing data.

| Table          | Purpose |
|----------------|---------|
| `submissions`  | One row per submitted ranking: `voting_key`, `voter`, the full `payload` JSONB (kept for audit), `voting_code` (NULL for legacy/codeless submissions, `ON DELETE SET NULL`), `user_id` (NULL = anonymous, `ON DELETE SET NULL`). |
| `votings`      | Managed votings created through the wizard: short `code`, `title`, ordered `video_ids`, canonical `voting_key` (unique), the stats-panel `pin_hash` (bcrypt; `''` = panel disabled for that voting), optional `deadline`. |
| `voting_songs` | A voting's song catalog: one row per `(voting_code, video_id)` with creation `position` (1..N), the normalized record (`country`, `year`, `artist`, `title` — the latter two filled opportunistically from the first payload that carries them), `ON DELETE CASCADE`. |
| `song_votes`   | Normalized votes: one row per `(submission_id, video_id)` — `position` (NULL = unranked) and `points` (`ON DELETE CASCADE`). |
| `users`        | Personal accounts: `username` (3–64 chars, `[A-Za-z0-9._-]`, case-sensitive, PK), `pin_hash` (bcrypt, cost 10 — the 4–8 digit PIN is never stored in plaintext), `display_name`, `created_at`. Created automatically on a voter's first submission with `"username"`+`"pin"`. |

The write path (`POST .../submissions`) inserts the submission payload and
its `song_votes` rows in one transaction, attaching `voting_code` when the
optional body `code` names a voting with the same key. Voting creation writes
the `votings` row plus its `voting_songs` catalog.

### Statistics data sources

The per-voting statistics (`Store.VotingStats`, used by the stats panel's
"Top 3", "Statystyki utworów" and "Rozkład punktów" tables) are
computed entirely in SQL over `song_votes` JOIN `submissions` (by the voting's
key, so legacy codeless submissions count too), LEFT JOINed onto
`voting_songs` — never-voted songs appear with zeros. Per song: total points,
times ranked/unranked, averages (over all votes and over ranking voters only),
max/min points, average/best/worst position, first places and the counts of
each points value (12, 10, 8, …, 0), ordered by total points desc, then video
id asc. The `GET .../totals` endpoint stays payload-based (unchanged shape).
