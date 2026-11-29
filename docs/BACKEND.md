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

## Zarządzanie głosowaniami (voting manager)

The dashboard is also a small **voting manager** — the role the Google Form
used to play — with plain HTML forms (no client-side JavaScript). The whole
flow:

1. **Organizer creates a voting** at `/dashboard`: Tytuł (e.g.
   "Ćwierćfinał 1"), a list of **Filmy** (full YouTube URLs or bare IDs, one or
   more per line — the same extraction rules as the app's link builder), and
   an optional **Deadline**. The server stores it in its `votings` table and
   gives it an 8-character short code.
2. **Organizer shares the short link** `https://<server>/v/<code>` (shown in
   the dashboard's Link column, e.g. `https://vote.example.com/v/aB3xZ9kQ`).
   The `PUBLIC_BASE_URL` env var fixes the base when the server sits behind a
   proxy or runs on another port; otherwise the request's scheme+host is
   used.
3. **Voters open the short link** — no auth needed. `GET /v/<code>`
   redirects (303) to the app with everything it needs:
   `/?v=<videoIds>&api=<base>&c=<code>`. The app shows the voting exactly as
   before; the frontend remembers `c` and sends it as `"code"` when
   submitting. Old, hand-built `?v=…` links keep working forever — without a
   code there is simply no deadline check.
4. **After the deadline**, submissions for that voting are rejected with
   `410 {"error":"voting deadline passed"}`. Viewing the link still works;
   only new submissions stop. Deleting a voting (the **Usuń** button) removes
   only the short link and metadata — its submissions and the per-key
   statistics below stay intact.

Env vars: `PUBLIC_BASE_URL` (base for short links, optional — see
[backend/README.md](../backend/README.md)); the manager lives behind the same
`DASHBOARD_USER`/`DASHBOARD_PASS` gate as the rest of `/dashboard`.

## Statistics per voting (dashboard)

For every managed voting the dashboard also renders rich, server-side
statistics (no client-side JavaScript):

- **Top 3** — a podium of the three songs with the highest total points, with
  a YouTube link, artist – title and the points total.
- **Statystyki utworów** — one row per song of the voting (even never-voted
  ones, which show zeros): sum of points, average over all votes (unranked
  counts 0), average among voters who ranked the song, max and min points
  (among ranked), times in/out of the ranking, first places, average and best
  position. The top-3 rows are highlighted.
- **Rozkład punktów** — a histogram per song: how often it received 12, 10,
  8, 7, 6, 5, 4, 3, 2, 1 and 0 points. The counts are drawn as background
  bars (inline CSS widths relative to each column's maximum), so the table
  reads like a bar chart without any JavaScript.

The numbers are computed in SQL from the normalized tables (`song_votes`
joined with `submissions` of the voting's key, plus the `voting_songs`
catalog), so legacy submissions sent through plain `?v=` links count too.
Each voting shows "Brak głosów" until it has votes. The plain per-key
statistics sections (totals + every submission) remain below, for voting keys
that have no managed voting.

## Voter history and accounts

Two features work directly from the voting page, with no organizer action:

- **"Pokaż historię" (voter history).** The frontend can fetch a single
  voter's past submissions for the current voting:

  ```
  GET {api}/api/votings/{votingKey}/voters/{voterName}
  ```

  The name is matched exactly (after trimming spaces, case-sensitive). The
  response lists that voter's submissions for the voting **newest first**
  (up to 50), with `count` giving the total. Points come from the stored
  payload, so they match what was submitted. Public endpoint, no
  authentication.

- **User accounts (username + PIN).** A voter who adds a **username**
  (3–64 chars, `A–Z a–z 0–9 . _ -`) and a **PIN** (4–8 digits) to their
  submission gets a personal history:

  - The **first vote** with a given username + PIN **creates the account**
    — the PIN is stored as a bcrypt hash only, never in plaintext. The
    submission is linked to the account.
  - Later votes with the same username verify the PIN; a wrong PIN gets
    `401 {"error":"invalid pin"}` and the vote is not stored. The
    account's display name is filled from the `voter` field of the first
    vote that carries it.
  - **Anonymous voting is unchanged**: submissions without
    username/PIN work exactly as before and stay unlinked.

  The personal dashboard at **`/me`** shows every submission the logged-in
  user ever sent, **newest first across all votings**, with the voting
  titles (plain voting keys for legacy `?v=` votings), dates and the ranked
  songs. It uses browser-native HTTP Basic auth — the username is the
  account username and the password is the PIN:

  ```
  https://<server>/me    → browser asks for username + PIN
  curl -u ola.n:1234 http://localhost:8080/me
  ```

  Wrong or missing credentials get `401` with the challenge
  `WWW-Authenticate: Basic realm="eurovision-user"`. The page works even
  when the organizer dashboard (`DASHBOARD_USER`/`DASHBOARD_PASS`) is off.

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
