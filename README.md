# Eurovision Easy Voting

A single-user Eurovision song voting SPA. Open a voting link, rank the songs, and
copy the result — or, with the optional self-hosted backend, send it to the organizer.
The app itself is fully static and runs in the browser — no accounts and no build step.

## Run it

Serve the repository root with any static file server:

```sh
python3 -m http.server 8000
# then open http://localhost:8000/?v=dQw4w9WgXcQ,abcdEFGH123
```

The `v` query parameter is a comma-separated list of 11-character YouTube video IDs. Open
the app without `v` to use the link builder, which turns YouTube links or raw IDs into a
voting URL.

By default the app is a fully static SPA: any static host works, and voters copy their
results manually. Optionally, a self-hosted Go backend (see
[docs/BACKEND.md](docs/BACKEND.md)) can collect results — voting links can then carry an
`api` parameter that adds a "Wyślij wyniki" (send results) button.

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
js/app.js               DOM/UI wiring (rendering, drag & drop, localStorage, clipboard)
js/logic/parse.js       v-parameter and YouTube URL/ID parsing
js/logic/points.js      Eurovision points scale
js/logic/draft.js       draft serialization and storage-key derivation
js/logic/metadata.js    YouTube oEmbed helpers and metadata precedence
js/logic/results.js     plain-text results formatting
test/*.test.js          pure-logic tests (node --test)
```

## Privacy

The app only contacts YouTube: the public oEmbed endpoint for artist/title metadata,
`i.ytimg.com` for thumbnails, and `youtube.com` when the user follows a playback link.
Drafts are stored in `localStorage`, keyed by the sorted set of song IDs. If a voting link
carries the `api` parameter, results are also sent to that organizer-provided server;
without it, nothing ever leaves the browser.
