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

### Prebuilt images

`.github/workflows/docker.yml` publishes two images to ghcr.io on every push —
`ghcr.io/<owner>/<repo>-backend` (from `backend/Containerfile.ci`) and
`ghcr.io/<owner>/<repo>-frontend` (the static SPA in nginx, `Containerfile` at
the repository root) — for `linux/amd64` and `linux/arm64`, tagged `latest` plus
the release version from the repository's `VERSION` file (currently `0.1.0`).
The repository root's `compose.yaml` runs them with `postgres:17-alpine`:

```bash
podman compose up -d   # SPA on :8081, API on :8080, db not published
```

The frontend container is only the voter SPA; it reaches the API through the
`api` query parameter (`http://localhost:8081/?v=…&api=http://localhost:8080`),
and the organizer pages (`/create`, `/esc`, `/stats/{code}`, `/me`) live on the
backend's own origin. `backend/compose.yaml` remains the local-build dev stack.
`backend/escdata/` is not in the image — the bundled `escimport` binary reads it
from a mounted volume, as described in the root `README.md`.

### Releasing a version

`VERSION` at the repository root is the single source of truth. To release
`X.Y.Z`: edit that file, commit, push. The workflow reads it, tags both images
`X.Y.Z` in addition to `latest`, and bakes it into them, so the deployed pair can
always be identified:

```bash
curl -s http://localhost:8080/healthz     # {"status":"ok","version":"X.Y.Z"}
curl -s http://localhost:8081/VERSION     # X.Y.Z
podman inspect ghcr.io/siwonpawel/easy_voting-backend:X.Y.Z \
  --format '{{ index .Labels "org.opencontainers.image.version" }}'
```

A build without the version (`go build` directly, or a Containerfile build
without `--build-arg VERSION=…`) reports `dev`. Pin a deployment by replacing
`:latest` in `compose.yaml` with `:X.Y.Z`.

## The voting flow

1. **Create** — the organizer opens the **`/create` wizard** on the backend and
   defines a voting (a set of YouTube songs). **Only links to Eurovision songs
   are allowed**: each pasted video is verified against YouTube's oEmbed
   metadata at the review step, and lines whose title/channel carry no
   "Eurovision"/"Eurowizja" marker are dropped. Two of its fields are about *when*
   the voting exists: the optional **„Rozpoczęcie”** (a date + 24-hour time pair,
   empty = it opens immediately) and the optional **„Termin”** (its deadline).
   The wizard also takes an optional **„Twórca”** — a username + PIN pair, the
   same account rules as the send dialog (an existing username must repeat its
   own PIN, a new one gets its account on save). Together they make a **scheduled
   voting**: it exists for its creator and its stats panel, and for nobody else
   until the start date passes. See
   [Visibility of a voting that has not started yet](../backend/README.md#visibility-of-a-voting-that-has-not-started-yet).
2. **Share** — the backend hands out a short link **`/v/{code}`**. Until the
   voting starts that link answers a **countdown page**
   (**`200`**, "Głosowanie jeszcze się nie rozpoczęło", the planned start in the
   visitor's timezone and a live timer ticking every second — and nothing else:
   no title, no songs, `robots: noindex`; without JavaScript the server-rendered
   sentence names the start in the app's zone, `APP_TIMEZONE`). The voting is missing from
   the public open list, its totals/history endpoints answer 404 and the send
   endpoint refuses
   votes with **`403 {"error":"Głosowanie jeszcze się nie rozpoczęło."}`** (the
   SPA shows that sentence in the dialog). Once the start date passes the same
   link redirects into the app as always. The organizer keeps working through
   `/stats/{code}` (PIN, as always) — including the panel's **„Rozpoczęcie
   głosowania”** editor, which can move the date or start the voting right away
   („Rozpocznij teraz”) — and `/me` lists the voting under **„Utworzone
   głosowania”** with its status (Nierozpoczęte / Trwa / Zakończone), both dates
   and a link. The app's
   home page also lists every voting that still accepts votes (its public
   `GET {api}/api/votings/open`) and, underneath, the closed ones
   (`GET {api}/api/votings/recent`) with a **"Wyniki"** link to their stats
   panel — public once the deadline passed — so a voter who opens the backend
   root sees what can be voted on and what already finished. The short link
   redirects to the app with the `v` (song IDs), `api` (backend base URL) and
   `c` (voting code) query parameters. A full link looks like:

   ```
   http://192.168.1.10:8080/?v=ChkJpnOgIwQ,c0kP074Mw0k,V-Di9A28e5E&api=http://192.168.1.10:8080&c=aB3xY9zQ
   ```

3. **Vote** — the voter ranks the songs in the browser (drafts are saved
   locally) and clicks **"Wyślij wyniki"**. **Only the newest vote counts**:
   sending again under the same name (or with the same account) replaces the
   earlier submission — "głos zaktualizowany" — so improving a ranking never
   doubles a voter's points. The dialog reviews the ranking,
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

   While the voting runs, the dialog shows how much time is left. It asks the
   voting's timing endpoint on every open:

   ```
   GET {api}/api/votings/{votingKey}   ->   {"started":true,"deadline":"2026-12-31T21:00:00Z"}
   ```

   and renders "Głosowanie kończy się za 3 d 04 godz. 12 min" under its note
   (minutes/seconds once less than an hour is left), re-formatting every second
   and stopping the timer when the dialog closes. `deadline` is `null` for a
   voting that never closes — then no line appears — and a failed request simply
   leaves the line out. The payload carries no title, no songs and no votes.

   The **„Aktualne wyniki”** section (the running standings, `GET
   {api}/api/votings/{votingKey}/totals`) appears after a successful send — and
   by itself when a tab that is logged into an account opens the dialog on a
   vote it already sent: the dialog asks `GET
   {api}/api/votings/{votingKey}/voters/{name}` for the name it opens with (the
   account's display name, unless a remembered pseudonym wins) and, when that
   name has a submission here, renders the same section a send does. No
   submission means no section, an anonymous tab never asks, and a failed lookup
   is silent — the dialog stays exactly as it was. „Odśwież” re-fetches it.

4. **Review** — voters can reopen their own submissions with **"Pokaż
   historię"** (name lookup for the current voting) or log into the personal
   dashboard at **`{api}/me`** to see all their votings. `/me` asks for the
   username + PIN in an ordinary page form (an in-page lock like the
   organizer's, no browser user/password popup) and remembers the login in a
   stateless 30-day cookie; each voting on the page links to its public short
   link `/v/{code}`, so the voter can jump straight back into it. Under its own
   votes the dashboard shows **„Utworzone głosowania”**: the votings this account
   created (the wizard's „Twórca” field), each with the start date, the deadline
   and a Polish status word derived server-side, so a voting that has not opened
   yet is still one click away for its organizer. The main
   page's header carries the **"Twoje głosowania"** button next to the other
   backend pages' links ("Wyniki Eurowizji", "Statystyki Eurowizji"), so the
   dashboard is one click away without logging in first — and it opens in the
   same tab, so Back or the "← Easy Voting" header link on `/me` returns to
   the app exactly as from `/esc` or `/stats/{code}`.

5. **Account** — the app has a **"Twoje konto"** panel, reachable from every
   view through the **„Twoje konto”** button in the header (on the main page and
   on a voting page alike, which is where the button carries the logged-in
   account's name); the panel itself starts open on the main page and folded on
   a voting page, so it never pushes the ranking aside. The voter logs in with
   the username + PIN they set when voting (`POST {api}/api/login`), and the
   voting dialog then reuses exactly those credentials (pre-filled and
   read-only) so the next votes land on the same account. A vote sent with a
   known username but the wrong PIN is refused (`401`, nothing stored) —
   accounts are never silently duplicated. The session is kept in
   `sessionStorage` for the tab, so it ends with the tab, and the panel's
   **"Wyloguj"** returns to anonymous voting — on the voting page too, without
   going back to the main page. The header's **"Twoje głosowania"** link opens
   the dashboard already logged in once `/me` has set its cookie, and asks for
   the same username + PIN on its own page otherwise; the send dialog's hint
   links there too, without spelling out the login.

The organizer's own view is the statistics panel at
**`{api}/stats/{code}`** — the **"Wyniki organizatora"** button in the app
header, shown only when the link carried `c` (the voting code). It asks for the
voting's PIN in an ordinary page form (an in-page lock, no browser
user/password popup) and remembers it in a cookie for 30 days. Once the
voting's deadline has passed the panel opens without the PIN — results are
public by then — while deleting the voting keeps asking for it.

Next to deleting the voting, the organizer can **remove one voter's vote**: every
row of the panel's "Głosy" list carries an "Usuń" button (a plain POST form, no
JS) behind the same PIN cookie, which opens a Polish confirmation page naming
the voter and their song/point totals. Confirming drops that one submission and
its `song_votes` rows and returns to the panel with "Głos usunięty." — the
voting and every other voter's vote stay as they were. An account exists only
to own its votes, so removing the vote that was an account's last submission in
**any** voting deletes the account in the same transaction — unless the account
**created a voting** (`votings.created_by` still names it), because that voting
would otherwise lose its owner (anonymous votes never touch accounts, and an
account that still votes elsewhere stays); the
panel then notes "Głos usunięty. Konto `<username>` też usunięte — nie miało już
żadnych głosów." The public panel of a closed voting shows the votes without
those buttons, and both `/stats/{code}/votes/delete[/confirm]` still answer 401
(PIN page) without the cookie.

Each entry of "Głosy" is numbered as "Głos 1/N". Above that list, **„Zmiany
miejsc”** is an interactive, server-rendered SVG bump chart of the running
standings: one line per song, starting at the voting's catalog order
(„Start”) and moving through the cumulative places after each vote. The
standings use the same tie-break as the final table (points, scoring voters,
best single score, video id), and every song stays on the chart, including
those on 0 points. Hovering or keyboard-focusing a line isolates that song;
each point has a native tooltip with its place and cumulative points. The
chart is HTML + inline SVG + CSS only — still no client-side JavaScript.

The exact endpoint reference is documented in
[backend/README.md](../backend/README.md).

## Timezones: `APP_TIMEZONE`

Every date an organizer types is a **wall clock**, not an instant: the wizard
and the panel send a date plus a 24-hour time (`start_date` + `start_time`,
`deadline_date` + `deadline_time`), which the server assembles into
`2006-01-02T15:04`. The columns are `TIMESTAMPTZ`, so storage and the
`starts_at <= now()` / `deadline < now()` comparisons were always correct — the
only free variable is the zone that wall clock is read in.

That zone is **`APP_TIMEZONE`**, an IANA name such as `Europe/Warsaw`, set in
the backend container's environment:

| Value | Behaviour |
|-------|-----------|
| `Europe/Warsaw` | "21:00" is 21:00 Polish time: stored as 20:00Z on a winter date, 19:00Z on a summer one, and rendered back as 21:00 everywhere the server writes a page |
| unset / empty | the process zone, i.e. **UTC** in the container: "21:00" is stored as 21:00Z. This is what the server did before the variable existed, so leaving it out changes nothing |
| a name that is not an IANA zone | the boot stops with `APP_TIMEZONE: "…" is not an IANA timezone name (expected e.g. Europe/Warsaw)` — fail-fast, rather than silently writing every date in UTC |

The zone database is compiled into the binary (`import _ "time/tzdata"`), so the
name resolves in the bare-alpine image without `/usr/share/zoneinfo`, and the
effective zone is logged at startup (`app timezone: Europe/Warsaw`). RFC3339
values (`2026-12-12T21:00:00Z`) stay absolute — only the zoneless wire value is
wall clock.

**Display policy.** Server-rendered surfaces — the panel header and both of its
editors (deadline and start date), `/me`, the countdown page's no-JavaScript
sentence — show `APP_TIMEZONE`. Anything the browser writes uses the
**visitor's** own zone: the SPA's dates and the countdown page's JavaScript
(`Intl.DateTimeFormat`), so a voter abroad still reads their own clock.

A wall clock that DST makes impossible or ambiguous follows Go's rules and is
pinned by `backend/internal/api/timezone_test.go`: 02:30 on the spring-forward
night becomes 03:30 CEST, and an ambiguous 02:30 on the fall-back night is the
later (CET) occurrence.

## Eurovision reference data (ESC catalog)

The backend ships a normalized Eurovision Song Contest dataset (1956–2026,
country-to-country votes, televote/jury splits where available, places and
points per entry) in four `esc_*` tables. It is **not part of the default
migrations' data** — after the first deploy, populate it once with:

```bash
cd backend
DATABASE_URL='postgres://…' go run ./cmd/escimport \
    -data ./escdata -escapi ./escdata/senior.json
```

The dataset itself is committed in `backend/escdata/`, so a fresh clone needs no
downloads ([provenance](../backend/escdata/README.md)). `-data` is the Spijkervet
CSV export bundled there (1956–2023); `-escapi` is the EurovisionAPI
`senior.json`, which is authoritative from 2023 on (it replaces those editions
wholesale, filling the 2023 semi-finals and the 2024–2026 editions the CSV
export lacks). Either flag works alone, and both accept your own export instead.

The importer is idempotent and self-verifying (it re-checks that every
entry's `points_final` equals the sum of its final-round votes). On top of
the data the server exposes:

- **`GET /api/esc/search?q=…`** — dynamic search (`Polska 2023`, `Blanka`,
  `Sweden 2015 Heroes`; tokens match country names in Polish and English,
  performers and song titles, diacritic-insensitively).
- **`/esc` and `/esc/{year}`** — browsable, server-rendered results for every
  edition (final and semi-final tables, total/televote/jury points).
- The **`/create` wizard** gains a progressive-enhancement search box
  ("Dodaj utwory z Eurowizji"): type a country and year, click a hit, and
  the song line — including its YouTube link and metadata — is appended to
  the "Filmy" list automatically.
- **`GET /admin`** — the admin panel, the one place the catalog is edited
  outside the importer. List `ADMIN_USERS=ola,bartek` (comma-separated,
  trimmed, case-insensitive) in the backend container's environment to enable
  it; the page lists every entry without a YouTube link and searches the
  catalog with the same trigram search as `/api/esc/search`, rendering one
  server-rendered form per hit for `performer`, `song` and `youtube_url`
  (empty clears the link). Admin-ness is re-checked on every request against
  `ADMIN_USERS` — no schema change, no flag column: with the variable unset,
  or for a logged-in account it does not list, the page answers 404; an
  anonymous visitor is redirected to the `/me` login form with
  `?next=/admin` and lands on the panel after logging in (the dashboard
  cookie is now scoped to `Path=/` for that reason, and `/me` shows the panel
  link only to an admin). A successful save re-renders the page with
  "Zapisano."; a rename colliding with another entry's
  `(year, country_code, performer, song)` answers 409 with a Polish message,
  and an entry that no longer matches the form's identity answers 404.

### Hidden for now: the all-time dashboard (`/esc/stats`)

The aggregated dashboard — winners per country, the all-time win chart, and the
favourite / jury / televote rankings — is **hidden, not deleted**. The route and
everything behind it stay in place (`GET /esc/stats`, `escStatsTemplate`, the
`esc_*` queries, `esc_test.go`), but no page links to it any more:

| surface | where | state |
|---|---|---|
| SPA header button "Statystyki Eurowizji" | `index.html` `#esc-stats-link` | in the markup, stays `hidden` |
| SPA reveal | `js/app.js`, `ESC_STATS_VISIBLE` | `false` — the button keeps its `href` but is never unhidden |
| `/esc` index | `internal/api/esc.go`, "Statystyki ogólne" line | wrapped in `{{if escStatsOn}}`, not rendered |
| `/esc/country/{code}` | `internal/api/esc.go`, next to the back link | same guard, no dangling `·` |
| the route itself | `GET /esc/stats` | **still answers 200**; reach it by typing the URL |

Two flags, one decision: `escStatsVisible` in `backend/internal/api/esc.go`
(templates read it through `escStatsOn`, registered in `meta.go`) and
`ESC_STATS_VISIBLE` in `js/app.js`. Set both to `true` to bring the feature back
everywhere; nothing else has to change. `TestESCStatsHiddenFromEveryPage` pins
the hidden state — including that the route keeps answering and that these two
flags are still the switch — so flipping them is a one-line change plus that
test's expectations.

Why it is hidden rather than removed: the data and the page are wanted later, but
the dashboard is not part of the voting story the app tells right now, and its
numbers (aggregated over imported ESC results) would be the first thing a visitor
reads as "the app's own results".

## Aggregated results (totals)

Submitted rankings are aggregated server-side. The API exposes the running
totals per voting, computed from the classic points scale the SPA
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
