---
name: start-application
description: Start the Easy Voting app locally — the ev-postgres container on :55432 and the Go backend serving the SPA on :8080. Load when asked to start, run or restart the application, or before any live page or API check that needs the server up.
---

# Start the application

Goal: PostgreSQL (`ev-postgres`) listening on `127.0.0.1:55432` and the Go
server on `:8080` serving the SPA. Verify before declaring success; never
start a second server while the port is occupied.

## 1. Check whether it is already running

```sh
curl -s -o /dev/null -w "%{http_code}\n" http://localhost:8080/healthz
```

- `200` → done, nothing to start.
- Anything else → check `lsof -i :8080`. If a stale server holds the port
  (the `go run` binary is `exe/server`), kill it:
  `pkill -f "exe/server"` (or the `lsof` PID) before starting a new one.

## 2. PostgreSQL container

Container name `ev-postgres` (image `postgres:17-alpine`), user/db/password
`ev`, published on host port `55432`. Use `podman` if installed, otherwise
`docker` (on this machine: `/usr/local/bin/docker`).

```sh
<engine> ps --filter name=ev-postgres        # status
<engine> start ev-postgres                   # if created but stopped
<engine> run -d --name ev-postgres -p 55432:5432 \
  -e POSTGRES_USER=ev -e POSTGRES_PASSWORD=ev -e POSTGRES_DB=ev \
  docker.io/library/postgres:17-alpine       # only if it does not exist
<engine> exec ev-postgres pg_isready -U ev   # wait for "accepting connections"
```

## 3. Start the server

`go run ./cmd/server` is a **server process — it never exits on its own**. Do NOT
run it in the foreground and wait for it to finish: it will block the whole
command until killed, and "it hasn't exited" is not a success signal. Start it
in the background (a session-local process tool or `nohup`), from the repo
root:

```sh
cd backend
DATABASE_URL='postgres://ev:ev@127.0.0.1:55432/ev?sslmode=disable' \
STATIC_DIR="$(cd .. && pwd)" \
go run ./cmd/server
```

- Migrations are embedded and applied on startup — confirm the log line
  `database schema at migration version N` before testing anything.
- `ALLOWED_ORIGINS="*"` is only needed for cross-origin API use (the SPA
  served by the same server does not need it).

## 3b. How to WAIT for startup (the correct way)

Waiting means **polling for readiness, never waiting for the process to exit**.
There is exactly one success signal per component:

| Component | Ready when | Never do this |
|---|---|---|
| PostgreSQL container | `pg_isready` prints `accepting connections` | `docker/podman start` alone (returns before PG accepts) |
| Go backend (`go run`) | `curl http://localhost:8080/healthz` → 200, or the process output contains `database schema at migration version N` followed by `listening on :8080` | wait for `go run` to finish (it never finishes) |
| Frontend | nothing to wait for in dev — the SPA is served by the same Go process (`STATIC_DIR`); only a standalone `npm start` / `python3 -m http.server 8000` has its own port, same pattern: poll the port | assume it is up because the command started |

Poll with a bounded loop instead of a single curl (compile + migrate + boot
can take several seconds, and on a cold container PG init takes longer):

```sh
for i in $(seq 1 60); do
  curl -sf -o /dev/null http://localhost:8080/healthz && { echo up; break; }
  sleep 1
done
```

- Timeout after the loop without success → read the process output/logs for
  the actual error (bad `DATABASE_URL`, port clash, container not ready);
  fix that, don't just retry blindly.
- With a session-local process tool: start it, then read the process output
  with a cursor until the `listening on :8080` line appears (or poll /healthz);
  that line is the canonical "server is up" marker.
- Between a stop and a start, re-check readiness again — a killed process can
  leave the port in TIME_WAIT for a moment.

## 4. Verify

```sh
curl -s -o /dev/null -w "%{http_code}\n" http://localhost:8080/healthz   # 200
curl -s -o /dev/null -w "%{http_code}\n" http://localhost:8080/         # 200
```

Useful pages once up: `/` (SPA), `/create` (wizard), `/esc` (Eurovision
browse), `/stats/{code}` (PIN-locked organizer panel), `/me`.

## Notes

- The DB is live data (votings, submissions) — do not drop the container or
  the database; startup must be non-destructive. Migrations run automatically
  and are forward-only in effect.
- Alternative with live reload: `cd backend && cp .env.example .env` once,
  set `DATABASE_URL` there, then `air` (see `docs/agents/STARTUP.md` and
  `AGENTS.md`).
- To stop: interrupt the `go run` process and, if the DB should stop too,
  `<engine> stop ev-postgres`.
