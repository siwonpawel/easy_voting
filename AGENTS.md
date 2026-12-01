# Easy Voting — agent instructions

Single-user song contest voting SPA (no build step) with a self-hosted Go
backend and PostgreSQL. UI text is Polish; keep it that way in user-facing
strings.

## Starting the application

The full startup process — recommended local dev setup (Go + dev
PostgreSQL on `:55432`), podman-compose full stack, frontend-only mode,
verification URLs, and how to stop — is documented in
**[docs/agents/STARTUP.md](docs/agents/STARTUP.md)**. Follow that file when
you need to run the app.

## Dev tooling

| Tool | Used for | Install |
|---|---|---|
| `air` | backend live reload (`backend/.air.toml`) | `go install github.com/air-verse/air@latest` |
| `sqlc` | SQL → Go codegen (`backend/sqlc.yaml`) | `go install github.com/sqlc-dev/sqlc/cmd/sqlc@latest` |
| `migrate` | golang-migrate CLI for the schema | `go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@latest` |

### Live reload — air

```sh
cd backend
cp .env.example .env   # once; fill in DATABASE_URL (.env is gitignored)
air                    # builds ./tmp/main, runs it, restarts on change
```

- `air` loads `backend/.env` into the server's environment (`env_files` in the
  config), so `DATABASE_URL` does not have to be exported. The server itself
  reads only real environment variables — `.env` is an air convenience.
- Watched: `*.go` and `*.sql` under `backend/`; `tmp/` is ignored and so is
  `*_test.go`. `*.sql` matters because `db/migrations/*.sql` are embedded
  (`db/embed.go`) — editing a migration rebuilds and restarts the server, which
  re-applies migrations on boot. That is the fastest migration loop.
- The build output `backend/tmp/` is gitignored; `Ctrl-C` stops the watcher.
  On a port clash set `ADDR=:8081` in `.env`.

### Regenerating the sqlc code

```sh
cd backend && sqlc generate
```

- Run it whenever `db/schema.sql` or `db/queries/*.sql` change, and commit the
  regenerated files under `internal/db/`.
- Never hand-edit `backend/internal/db/*.go` — the next `sqlc generate`
  overwrites it; behaviour changes belong in `internal/store/` instead.
- Generated code is committed, so the check is "no diff":
  `git status --short backend/internal/db` must be empty after generating.

### Migrations — golang-migrate

Files: `backend/db/migrations/NNNNNN_name.up.sql` + `NNNNNN_name.down.sql`
(sequential, zero-padded, both directions). They are applied automatically on
server start; the log line `database schema at migration version N` confirms it.

```sh
cd backend
export DATABASE_URL='postgres://ev:ev@127.0.0.1:55432/ev?sslmode=disable'

migrate -database "$DATABASE_URL" -path db/migrations version    # current version
migrate -database "$DATABASE_URL" -path db/migrations up         # apply pending
migrate -database "$DATABASE_URL" -path db/migrations down 1     # roll back one
```

To add a migration: add the next numbered `.up.sql`/`.down.sql` pair (never edit
an applied one), mirror the resulting schema into `backend/db/schema.sql`, then
run `sqlc generate` and restart the server.

## Project layout

- `index.html`, `js/app.js`, `css/` — SPA shell and UI wiring
- `js/logic/` — pure logic (parse, points, draft, metadata, results);
  mirrored in `backend/internal/voting`
- `backend/` — Go API: `cmd/server`, `internal/{api,db,store,voting}`,
  sqlc-generated queries (committed), golang-migrate migrations (embedded)
- `docs/BACKEND.md`, `backend/README.md`, `docs/PRD.md` — architecture and
  behavior references

## Conventions

- No frontend dependencies or build step; vanilla JS modules. Server-rendered
  backend pages (`create.go`, `panel.go`, `me.go`) are plain HTML + inline CSS
  with no client-side JavaScript — keep it that way.
- Backend: stdlib `net/http` + pgx + golang-migrate only. All SQL goes through
  sqlc, and every schema change needs a paired migration plus a mirrored
  `db/schema.sql` edit (see **Dev tooling** above for the commands).
- Backend handlers are tested against an in-memory store — no database, no
  network. oEmbed lookups are injected via `api.Config.OEmbedBaseURL`; keep
  tests hermetic.
- YouTube artwork is `https://i.ytimg.com/vi/<videoId>/hqdefault.jpg`; metadata
  comes from the key-less oEmbed endpoint (organizer/review time only, never on
  the vote path).
- Votes are keyed by the song set: the voting key is the YouTube IDs sorted and
  comma-joined. Changing that format breaks every stored voting.
- Tests: `node --test` at the repo root, `go test ./...` in `backend/`
  (+ `go vet ./...` and `gofmt -l .`). Run both suites before considering
  backend or logic changes done.
- Commit messages use a `type: summary` prefix (`feat:`, `chore:`, `fix:`,
  `merge:` …), as in the existing history.
