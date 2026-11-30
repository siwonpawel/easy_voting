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

### Data layer (sqlc + golang-migrate)

The backend's SQL is not hand-written: queries live in
`backend/db/queries/*.sql` and are compiled by [sqlc](https://sqlc.dev) into
`backend/internal/db/` (the generated code is committed). Schema changes are
[golang-migrate](https://github.com/golang-migrate/migrate) files in
`backend/db/migrations/`, embedded into the binary and applied automatically
on every startup before anything else runs. See
[backend/README.md](../backend/README.md) for the table overview and manual
`migrate` / `sqlc generate` commands.

Song records are **canonical and shared across votings**: the `songs` table
holds one row per known (country, year); a voting's catalog rows link to it
via `song_id` (songs without a country+year identity keep fallback
artist/title on the catalog row). The last non-empty organizer decision
wins, and deleting a voting never deletes its songs — other votings may
still link to them.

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

## Organizer side: creation wizard + per-voting panels

The **administrator login is discarded**: there are no
`DASHBOARD_USER`/`DASHBOARD_PASS` env vars and `/dashboard` returns 404.
Instead, the organizer works per voting:

### Creating a voting — the wizard at `/create`

`/create` is a public, server-rendered, guided page (no client-side
JavaScript), Polish, in the app's dark style:

1. **Step 1** — Tytuł, the **Filmy** bulk textarea (one song per line with
   optional metadata — see "Structured song records" below for the line
   format), an optional Deadline and a required **PIN** (4–8 digits, entered
   twice). The PIN protects this voting's statistics.
2. **Step 2 — review** (`POST /create/preview`) — every line is parsed
   before anything is stored: a table of **editable** rows (YouTube id,
   kraj, rok, artysta, tytuł) where misparses can be fixed by hand, the
   per-line warnings, and a clear list of dropped lines (no YouTube link or
   duplicates — the valid rows still persist). Rows whose artysta/tytuł
   came out empty (e.g. a bare link) are **prefilled from YouTube's public
   oEmbed endpoint** server-side — organizer-time only, once per song at
   creation, never overwriting parsed values; video titles in the common
   "Artist - Title (Country) … Year …" upload shape are parsed into
   artist/title/country/year. Offline the fields simply stay empty with a
   "uzupełnij ręcznie" hint. "Wróć do edycji" returns to
   step 1 with the original textarea; "Zapisz głosowanie" proceeds. The PIN
   travels between these same-origin steps in hidden inputs — run the app
   over HTTPS or keep it on a trusted home network.
3. **Step 3 — done** (`POST /create/persist`) — the voting (songs,
   normalized records, bcrypt PIN hash) is stored in one transaction and a
   success page shows the code, the **voting link** `https://<server>/v/<code>`
   (no login needed for voters) and the **stats link**
   `https://<server>/stats/<code>` (only for the organizer).

### A voting's statistics panel — `/stats/<code>`

Each voting has its own panel behind **its own PIN**: browser-native Basic
auth where the **username is ignored** (enter anything) and the **password
is the voting's PIN**. A missing or wrong PIN gets `401` with
`WWW-Authenticate: Basic realm="eurovision-stats"`. An unknown code — or a
voting created before PINs existed (empty `pin_hash`) — answers **404**
until a PIN is set.

The panel shows everything about that one voting: vote count, the Top 3
podium, "Statystyki utworów", the "Rozkład punktów" histogram and the full
submissions list (with linked `(user: …)` names). "Usuń głosowanie" sits
behind a no-JS confirmation page ("Czy na pewno usunąć…?" → TAK/ANULUJ);
deleting removes the voting and its short link but **never the votes** —
they remain, anonymously.

> `/create` is public by design (the user's call). On a public host, put it
> behind a reverse proxy or a network restriction.

## Structured song records (paste like in the Google Form)

The "Filmy" textarea of the create-voting form accepts **one song per line**
with the song's metadata next to the YouTube link, in the same shape the old
Google Form used:

```
1. Armenia 2014 - Aram MP3 "Not Alone" https://www.youtube.com/watch?v=ChkJpnOgIwQ
Polska 2025 - Justyna Steczkowska - GAJA eg5RtEX1zJ0
https://youtu.be/c0kP074Mw0k?t=42
```

The server parses each line **before** creating the voting and stores a
normalized song record (kraj, rok, artysta, tytuł) in the voting's catalog:
`"<kraj> <rok> - <artysta> - <tytuł>"`, a quoted title instead of the last
dash part, `"<artysta> - <tytuł>"` without country/year, or just a quoted
title. A leading numbering (`1.`) is stripped and countries may contain
spaces ("Wielka Brytania 2004"). A line with only a link works too — its
metadata stays empty and is filled later from voter submissions (oEmbed),
without ever overwriting a non-empty value. Lines with a link but an
unrecognizable descriptor produce a per-line warning on the re-rendered
dashboard; lines without any link are rejected.

Everywhere votes are viewed — the admin dashboard (Top 3, statistics,
distribution, submissions), the voter's `/me` page, and the `totals`/`voters`
API responses (as additive `country`/`year` fields) — songs are displayed
through the canonical label built from the normalized record:
`<country> <year> — <artist> – <title>` (or `<artist> – <title>`, or the video
id when nothing is known), with the id still linked to YouTube.

## What the statistics panel shows

The per-voting panel renders rich, server-side statistics (no client-side
JavaScript):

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
  `WWW-Authenticate: Basic realm="eurovision-user"`. The page is always on.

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
