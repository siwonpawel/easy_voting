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

## Project layout

- `index.html`, `js/app.js`, `css/` — SPA shell and UI wiring
- `js/logic/` — pure logic (parse, points, draft, metadata, results);
  mirrored in `backend/internal/voting`
- `backend/` — Go API: `cmd/server`, `internal/{api,db,store,voting}`,
  sqlc-generated queries (committed), golang-migrate migrations (embedded)
- `docs/BACKEND.md`, `backend/README.md`, `docs/PRD.md` — architecture and
  behavior references

## Conventions

- No frontend dependencies or build step; vanilla JS modules.
- Backend: stdlib `net/http` + pgx + golang-migrate only. All SQL goes
  through sqlc (`sqlc generate` from `backend/`); the committed
  `internal/db` code must always match. Schema changes need a paired
  `db/migrations/NNNNNN_*.up.sql`/`.down.sql` and a mirrored
  `db/schema.sql` edit; migrations run automatically on server start.
- Tests: `node --test` at the repo root, `go test ./...` in `backend/`.
- Run both test suites before considering backend or logic changes done.
