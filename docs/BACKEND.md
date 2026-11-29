# Backend: self-hosted results API

The app remains a fully static, vanilla-JS SPA — all voting and drafting happen in
the browser, exactly as before. This optional backend adds one thing: a
**"Wyślij wyniki" (Send results) button** that lets voters submit their ranking
straight to a server instead of copying text around by hand.

Without the backend nothing changes: the SPA works from any static host
(GitHub Pages, Netlify, a plain file server), and the submit UI is never shown.

## Architecture

Three pieces, all run on your own machine:

```
Browser (SPA)  ──HTTP──▶  Go API (backend/)  ──▶  PostgreSQL
```

- **Static SPA** — `index.html`, `js/`, `css/`. No build step.
- **Go API** — a small service in `backend/` that accepts ranking submissions
  and serves aggregated totals.
- **PostgreSQL** — stores the submissions.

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

## Voting links with the API

The optional `api` query parameter carries the base URL of the Go API. When it
is present and parseable, the app shows a **"Wyślij wyniki"** button next to
"Kopiuj wyniki". Clicking it opens a review dialog with the formatted results,
a summary line ("Ocenione: X z Y · Nieocenione: Z") and a required
**Imię/pseudonim** field (min. 4 characters). "Wyślij" then POSTs the current
order:

```
POST {api}/api/votings/{votingKey}/submissions
Content-Type: application/json

{
  "voter": "Twoje imię",
  "ranked":   [{ "id": "…", "artist": "…", "title": "…" }, …],
  "unranked": [{ "id": "…", "artist": "…", "title": "…" }, …]
}
```

`votingKey` is the voting's YouTube video IDs — **unique, sorted
lexicographically, joined by commas** — so every permutation of the same set of
songs maps to the same voting. Example link:

```
http://192.168.1.10:8080/?v=ChkJpnOgIwQ,c0kP074Mw0k,V-Di9A28e5E&api=http://192.168.1.10:8080
```

## Aggregated results (totals)

Submitted rankings are aggregated server-side. The API exposes the running
totals per voting, computed from the classic Eurovision points scale the SPA
already uses (12, 10, 8, 7, 6, 5, 4, 3, 2, 1, then 0):

```
GET {api}/api/votings/{votingKey}/totals
```

The exact response shape and any extra endpoints are documented in
[backend/README.md](../backend/README.md).

## Dashboard

The Go server also serves a **statistics dashboard for the organizer** at:

```
GET {api}/dashboard
```

It is a single server-rendered HTML page (dark theme, Polish labels, no
client-side JavaScript) that shows, for **every voting stored in the
database** (ordered by the time of its first submission):

- the voting key and the number of submissions ("Liczba głosów: N"),
- a totals table (songs by points, desc — the same aggregation as the
  `/totals` endpoint),
- every submission: date, voter name and the ranked songs with their points.

The page is protected with **HTTP Basic Auth**. It is enabled only when both
environment variables are set on the server:

| Variable         | Meaning                          |
|------------------|----------------------------------|
| `DASHBOARD_USER` | basic-auth username              |
| `DASHBOARD_PASS` | basic-auth password              |

While either is unset or empty, `/dashboard` returns **404** — the feature is
simply off. With both set, opening the page without (or with wrong)
credentials returns **401** ("Wymagana autoryzacja."). Example:

```sh
curl -u admin:secret http://localhost:8080/dashboard
```

or just open `http://localhost:8080/dashboard` in a browser and log in with
those credentials. The dashboard reads everything from the submissions
table; the voting API itself stays unauthenticated and unchanged.

## IMPORTANT: HTTPS vs. plain-HTTP home servers (mixed content)

A page served over **HTTPS** (for example from GitHub Pages) **cannot** call a
plain-**HTTP** home-server API: browsers block such requests as *mixed
content*, so "Wyślij wyniki" would always fail with the "Nie udało się wysłać
wyników…" message. The `api` parameter only works when the page's origin and
the API are both HTTP, or both HTTPS on the same origin.

Therefore, to use the submit feature, host the SPA **from the Go server
itself** (set `STATIC_DIR` to the repository root and open the voting link on
the server's own address), or put both behind a reverse proxy that terminates
TLS (e.g. Caddy/nginx with self-signed or Let's Encrypt certificates) so the
SPA and the API are served from the same HTTPS origin.
