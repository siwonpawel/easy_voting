# Starting the application

The app has three parts: a static SPA (repo root, no build step), a Go
backend (`backend/`), and PostgreSQL. Choose the mode you need.

## Recommended local dev setup (Go + existing dev PostgreSQL)

This repo's local dev setup runs PostgreSQL as a podman container
(`ev-postgres`, user/db `ev`, password `ev`, published on host port `55432`)
and the Go backend directly, serving the SPA from the same port:

```sh
# 1. PostgreSQL (one-time; skip if it is already running)
podman run -d --name ev-postgres -p 55432:5432 \
  -e POSTGRES_USER=ev -e POSTGRES_PASSWORD=ev -e POSTGRES_DB=ev \
  docker.io/library/postgres:17-alpine

podman start ev-postgres   # on later runs, if stopped

# 2. Backend + SPA (one server on :8080)
cd backend
DATABASE_URL="postgres://ev:ev@127.0.0.1:55432/ev?sslmode=disable" \
ALLOWED_ORIGINS="*" \
STATIC_DIR="$(cd .. && pwd)" \
go run ./cmd/server
```

Migrations are embedded and applied automatically on startup (the log line
`database schema at migration version N` confirms it). Then open:

- `http://localhost:8080/create` — organizer wizard to create a voting
- `http://localhost:8080/` — the SPA (needs `?v=...&api=...` or a `/v/{code}`
  short link from the wizard)
- `http://localhost:8080/stats/{code}` — statistics behind the voting PIN
- `http://localhost:8080/me` — voter dashboard (Basic auth `username:pin`)

### Live reload instead of `go run`

`air` does the same thing but restarts on every change to `backend/` (`*.go` and
`*.sql` — migrations are embedded, so a schema edit is re-applied on restart).
It reads the env vars from `backend/.env`:

```sh
cd backend
cp .env.example .env      # once; set DATABASE_URL (and ADDR/STATIC_DIR) there
air
```

The build output lands in `backend/tmp/` (gitignored); `Ctrl-C` stops it. Config:
`backend/.air.toml`, explained in `AGENTS.md`.

Verify the server is up:

```sh
curl -s -o /dev/null -w "%{http_code}\n" http://localhost:8080/create   # 200
```

## Full stack with podman-compose (Go API + fresh PostgreSQL)

```sh
cd backend
podman-compose up -d --build
# app on http://localhost:8080, postgres not published to the host
podman logs -f easy-voting-app
```

To also serve the SPA from the container, uncomment the `STATIC_DIR` and
`volumes: - ../:/srv/static:ro` lines in `backend/compose.yaml`.

## Frontend only (no backend)

The ranking flow works standalone, but voting submission needs a backend
(the app shows the "Wymagany serwer głosowania" empty state without `api`):

```sh
python3 -m http.server 8000   # or: npm start
# open e.g. http://localhost:8000/?v=dQw4w9WgXcQ,abcdEFGH123&api=http://localhost:8080
```

## Tests

```sh
node --test   # or: npm test — pure-logic tests, no dependencies
cd backend && go vet ./... && go test ./...
```

## Stopping

- `go run` setup: interrupt the process (Ctrl-C). PostgreSQL: `podman stop ev-postgres`.
- compose setup: `cd backend && podman-compose down` (add `-v` to also drop the data volume).
