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
| `DASHBOARD_USER` | no       | unset   | Basic-auth user for the statistics dashboard at `/dashboard`    |
| `DASHBOARD_PASS` | no       | unset   | Basic-auth password for the statistics dashboard               |
| `PUBLIC_BASE_URL` | no     | unset   | Base URL for short links (`/v/…`) and dashboard links, e.g. `https://vote.example.com`; unset = request scheme+host |

The **dashboard is off until both** `DASHBOARD_USER` **and** `DASHBOARD_PASS`
are set: while either is empty, `GET /dashboard` returns a plain 404. With both
set, the page requires HTTP Basic Auth (wrong or missing credentials → 401):

```sh
curl -u admin:secret http://localhost:8080/dashboard
```

## Voting management (dashboard)

The dashboard is a small voting manager (no client-side JavaScript — plain
HTML forms with POST + 303 redirects):

- **Utwórz głosowanie**: Tytuł (required, ≤200 chars), Filmy (one or more per
  line: full YouTube URLs or bare 11-char IDs — the same extraction rules as
  the frontend), optional Deadline (`datetime-local`, parsed in the server's
  local timezone, or RFC3339).
- Every voting gets a **short code** (8 base62 chars) and a public short link
  `GET /v/{code}` that 303-redirects to the app with
  `?v=<videoIds>&api=<base>&c=<code>`. `PUBLIC_BASE_URL` overrides the base;
  otherwise the request's scheme+host is used.
- The votings table shows Tytuł, Kod, Link, Deadline and Liczba głosów, plus an
  **Usuń** button (`POST /dashboard/votings/{code}/delete` — removes only the
  voting row, never its submissions).
- After a voting's **deadline** passes, new submissions POSTed with its `code`
  are rejected with `410 {"error":"voting deadline passed"}`. Old plain `?v=`
  links have no code, so they keep working forever.

Example — create a voting from the command line:

```sh
curl -u admin:secret -X POST http://localhost:8080/dashboard/votings \
  --data-urlencode "title=Ćwierćfinał 1" \
  --data-urlencode "videos=https://www.youtube.com/watch?v=abcdEFGH123
https://youtu.be/zyxwVUTS987" \
  --data-urlencode "deadline=2026-12-31T23:59"
```

On startup the server applies its schema with `CREATE TABLE IF NOT EXISTS`
(one `submissions` table + an index on `(voting_key, created_at)`) and retries
the connection for ~30 s, so the app can start before PostgreSQL is up.

## API summary

- `POST /api/votings/{votingKey}/submissions` — store a submission;
  `votingKey` is the voting's YouTube IDs, **unique, sorted lexicographically,
  comma-joined** (e.g. `abcdEFGH123,zyxwVUTS987`). Server computes Eurovision
  points (12,10,8,7,6,5,4,3,2,1; 0 from position 11 in votings with more than
  10 songs). `201 {"id":1,"received":3}`; validation errors are
  `400 {"error":"..."}`. Optional `"code"` field: when it names a voting whose
  deadline has passed → `410 {"error":"voting deadline passed"}`.
- `GET /api/votings/{votingKey}/submissions` — all submissions, oldest first.
- `GET /api/votings/{votingKey}/totals` — aggregated points per song, points
  desc then id asc; artist/title from the latest submission containing it.
- `GET /healthz` — `200 ok`.
- `GET /dashboard` — server-rendered voting manager + statistics page for the
  organizer, protected by HTTP Basic Auth; see the env vars above (off → 404).
  - `POST /dashboard/votings` — create a voting (form-encoded `title`,
    `videos`, `deadline`) → 303 `/dashboard`; invalid input re-renders with a
    Polish error and the entered values.
  - `POST /dashboard/votings/{code}/delete` — delete a voting row → 303
    (submissions are kept).
- `GET /v/{code}` — public short link → 303 to
  `/?v=<videoIds>&api=<base>&c=<code>`; unknown code → 404. `<base>` is
  `PUBLIC_BASE_URL` when set, else the request's scheme+host.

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
