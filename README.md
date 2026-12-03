# Easy Voting

A single-user song contest voting SPA that works together with a self-hosted
Go backend: open a voting link from the organizer, rank the songs, and send the
result straight to the server. The ranking flow runs entirely in the browser;
the backend creates votings and collects the results.

Voting links come from the organizer's server — either the `/create` wizard on
the backend or a short `/v/{code}` link you received. Without a backend (no
`api` parameter), the app shows a "Wymagany serwer głosowania" empty state.

## Run it

The backend serves the SPA itself (see [docs/BACKEND.md](docs/BACKEND.md) and
[backend/README.md](backend/README.md)); start it there and open the voting link
it gives you. For frontend development, serve the repository root with any
static file server and add the `api` parameter to your voting link:

```sh
python3 -m http.server 8000
# then open e.g. http://localhost:8000/?v=dQw4w9WgXcQ,abcdEFGH123&api=http://localhost:8080
```

The `v` query parameter is a comma-separated list of 11-character YouTube video
IDs; `api` points at the backend; `c` is the optional voting code from short
links. The send feature ("Wyślij wyniki", account, history) only appears when
`api` is present.

## Container images (ghcr.io)

A push to `master` (and a manual dispatch on `master`) builds and publishes two
multi-arch images (`linux/amd64` + `linux/arm64`) through
[`.github/workflows/docker.yml`](.github/workflows/docker.yml); a push to any
other branch or tag builds the same images but publishes nothing:

| Image | Contents | Dockerfile |
| --- | --- | --- |
| `ghcr.io/<owner>/<repo>-backend` | Go API; migrations apply on boot | `backend/Containerfile.ci` |
| `ghcr.io/<owner>/<repo>-frontend` | static SPA in unprivileged nginx | `Containerfile` |

The names follow the repository, so they are
`ghcr.io/siwonpawel/easy_voting-backend` and `…-frontend` today. Every published
build is tagged `latest` plus the release version, so `:0.1.0` names the same
image as `:latest` does right now.

### Versions

[`VERSION`](VERSION) at the repository root is the single source of truth (a
semver string, currently `0.1.0`). The workflow reads it and uses it three ways:
as the extra image tag, as the version baked into the backend
(`-ldflags "-X main.version=…"`, reported by `GET /healthz` as
`{"status":"ok","version":"0.1.0"}`), and as the `org.opencontainers.image.version`
label plus the `/VERSION` file the frontend serves.

To release a new version, bump that one file and push:

```sh
echo 0.2.0 > VERSION
git commit -am "chore: release 0.2.0"
git push
```

The workflow then publishes `:0.2.0` and `:latest` for both images. A local
build passes the same value in by hand:

```sh
podman build -f backend/Containerfile.ci \
  --build-arg VERSION="$(cat VERSION)" -t easy-voting-backend backend
podman build --build-arg VERSION="$(cat VERSION)" -t easy-voting-frontend .
```

`compose.yaml` in the repository root runs exactly those images plus
`postgres:17-alpine`:

```sh
podman compose up -d            # or: docker compose up -d
# SPA on http://localhost:8081, API on http://localhost:8080/healthz
```

The SPA talks to the API through the `api` query parameter, so open voting links
as `http://localhost:8081/?v=…&api=http://localhost:8080&c=…` (the compose file
sets `ALLOWED_ORIGINS: "*"` for that cross-origin call). The organizer pages —
`/create`, `/esc`, `/stats/{code}`, `/me` — are rendered by the backend, so use
`:8080` for them. To pin a release instead of `latest`, put its version tag (or a
digest) in `compose.yaml`:

```yaml
image: ghcr.io/siwonpawel/easy_voting-backend:0.1.0    # this release
image: ghcr.io/siwonpawel/easy_voting-frontend:0.1.0
```

`backend/compose.yaml` stays the dev variant: same services, but it builds the
backend from source (`podman-compose up -d --build`), which is what you want
while changing the Go code.

### ESC reference data and the image

`backend/escdata/` is not baked into the backend image: the server never reads
it, so bundling 25 MB of CSV/JSON would only slow the pull. The image does ship
the one-shot importer (`cmd/escimport`), so the import runs against the running
stack with the dataset mounted:

```sh
podman run --rm --network easy-voting_default --entrypoint escimport \
  -v "$PWD/backend/escdata:/escdata:ro" \
  ghcr.io/siwonpawel/easy_voting-backend:latest \
  -db "postgres://easyvoting:easyvoting@postgres:5432/easyvoting?sslmode=disable" \
  -data /escdata -escapi /escdata/senior.json
```

## Tests

The pure logic (URL/ID parsing, points scale, draft serialization, result formatting) is
covered by Node's built-in test runner. There are no dependencies to install:

```sh
node --test
# or: npm test
```

## Layout

```
index.html              single-page shell
css/styles.css          responsive, accessible styling
js/app.js               DOM/UI wiring (rendering, drag & drop, localStorage, backend calls)
js/logic/parse.js       v-parameter and YouTube URL/ID parsing
js/logic/points.js      classic song contest points scale
js/logic/draft.js       draft serialization and storage-key derivation
js/logic/metadata.js    YouTube oEmbed helpers and metadata precedence
js/logic/results.js     plain-text results formatting
test/*.test.js          pure-logic tests (node --test)
```

## Eurovision reference data (import)

The backend ships a normalized Eurovision Song Contest dataset
(1956–2026: entries, results, televote/jury splits, country-to-country
votes) and exposes it at `/esc`, `/esc/{year}` and `/api/esc/search` — the
`/create` wizard also uses it for its "Eurowizja" song picker. The data
files live in [`backend/escdata/`](backend/escdata/), so a fresh clone needs
nothing else on disk.

Migrations (schema only) run automatically at server startup. To populate
the data once after the first deploy:

```sh
cd backend
go run ./cmd/escimport -db "$DATABASE_URL" \
  -data ./escdata -escapi ./escdata/senior.json
```

The importer is idempotent and self-verifying (it re-checks that every
entry's final points equal the sum of its final-round votes and exits
non-zero on any mismatch), so re-running it is always safe. Expected
result: 53 countries, 71 editions, 1828 entries, 56337 votes, 0 point
mismatches. Details, provenance and licences:
[backend/README.md](backend/README.md).

## Privacy

The app only contacts YouTube: the public oEmbed endpoint for artist/title metadata,
`i.ytimg.com` for thumbnails, and `youtube.com` when the user follows a playback link.
Drafts are stored in `localStorage`, keyed by the sorted set of song IDs. Results are
sent to the organizer's backend (`api` parameter); the remembered voter name and
optional account username stay in `localStorage` — the PIN is never stored.
