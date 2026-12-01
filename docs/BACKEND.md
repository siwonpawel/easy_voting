# Backend: self-hosted voting server

The app is the client of a self-hosted Go backend. All voting and drafting still
happen in the browser, but votings are created on the server, and voters submit
their rankings with the **"Wyślij wyniki" (Send results)** button — there is no
copy-results or local link-building mode anymore.

Without a reachable backend the app only shows a "Wymagany serwer głosowania"
empty state with a link to the server's voting wizard.

## Architecture

Three pieces, all run on your own machine:

```
Browser (SPA)  ──HTTP──▶  Go API (backend/)  ──▶  PostgreSQL
```

- **Static SPA** — `index.html`, `js/`, `css/`. No build step.
- **Go API** — a small service in `backend/` that creates votings, accepts
  ranking submissions, serves aggregated totals and the voter's personal
  dashboard.
- **PostgreSQL** — stores the votings and submissions.

## Build & run

See **[backend/README.md](../backend/README.md)** for prerequisites and the
exact commands, and **[backend/compose.yaml](../backend/compose.yaml)** for the
podman-compose service definitions. In short, on a home server with
[podman](https://podman.io) and podman-compose installed:

```bash
cd backend
podman-compose up -d   # starts the Go API + PostgreSQL
```

The Go server can also serve the SPA itself: point its `STATIC_DIR` environment
variable at the repository root (see `backend/README.md` for all options and
the exposed port).

## The voting flow

1. **Create** — the organizer opens the **`/create` wizard** on the backend and
   defines a voting (a set of YouTube songs). **Only links to Eurovision songs
   are allowed**: each pasted video is verified against YouTube's oEmbed
   metadata at the review step, and lines whose title/channel carry no
   "Eurovision"/"Eurowizja" marker are dropped.
2. **Share** — the backend hands out a short link **`/v/{code}`**, which
   redirects to the app with the `v` (song IDs), `api` (backend base URL) and
   `c` (voting code) query parameters. A full link looks like:

   ```
   http://192.168.1.10:8080/?v=ChkJpnOgIwQ,c0kP074Mw0k,V-Di9A28e5E&api=http://192.168.1.10:8080&c=aB3xY9zQ
   ```

3. **Vote** — the voter ranks the songs in the browser (drafts are saved
   locally) and clicks **"Wyślij wyniki"**. The dialog reviews the ranking,
   takes the voter's **Imię/pseudonim** (min. 4 characters) and optional
   account fields (**Nazwa użytkownika** + **PIN**), then POSTs the current
   order:

   ```
   POST {api}/api/votings/{votingKey}/submissions
   Content-Type: application/json

   {
     "voter": "Twoje imię",
     "ranked":   [{ "id": "…", "artist": "…", "title": "…" }, …],
     "unranked": [{ "id": "…", "artist": "…", "title": "…" }, …],
     "code": "aB3xY9zQ",
     "username": "jan123",   // optional, together with "pin"
     "pin": "1234"
   }
   ```

   `votingKey` is the voting's YouTube video IDs — **unique, sorted
   lexicographically, joined by commas** — so every permutation of the same set
   of songs maps to the same voting.

4. **Review** — voters can reopen their own submissions with **"Pokaż
   historię"** (name lookup for the current voting) or log into the personal
   dashboard at **`{api}/me`** (username + PIN, browser-native HTTP Basic
   auth) to see all their votings.

The exact endpoint reference is documented in
[backend/README.md](../backend/README.md).

## Aggregated results (totals)

Submitted rankings are aggregated server-side. The API exposes the running
totals per voting, computed from the classic Eurovision points scale the SPA
already uses (12, 10, 8, 7, 6, 5, 4, 3, 2, 1, then 0):

```
GET {api}/api/votings/{votingKey}/totals
```

## IMPORTANT: HTTPS vs. plain-HTTP home servers (mixed content)

A page served over **HTTPS** cannot call a plain-**HTTP** home-server API:
browsers block such requests as *mixed content*, so "Wyślij wyniki" would
always fail with the "Nie udało się wysłać wyników…" message. The `api`
parameter only works when the page's origin and the API are both HTTP, or both
HTTPS on the same origin.

Therefore, host the SPA **from the Go server itself** (set `STATIC_DIR` to the
repository root and open the voting link on the server's own address), or put
both behind a reverse proxy that terminates TLS (e.g. Caddy/nginx with
self-signed or Let's Encrypt certificates) so the SPA and the API are served
from the same HTTPS origin.
