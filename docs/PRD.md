# Eurovision Easy Voting — Product Requirements Document

## 1. Overview

A single-user web application for ranking Eurovision songs. The user opens a voting page
that contains the songs of the current voting (defined only by YouTube video IDs passed
in the URL), ranks them from best to worst, and copies the finished ranking as text when
done. The app is **fully frontend**: no backend, no accounts, no database. All state lives
in the URL and the browser's local storage (draft cache).

## 2. Scope

**In scope**
- Fully static single-page application (SPA); deployable to any static host (GitHub Pages,
  Netlify drop, or a local static file server).
- Voting content defined by a URL query parameter containing **YouTube video IDs only**.
- An in-app helper panel that builds such voting URLs from pasted YouTube links/IDs.
- Ranking table with fixed positions, movable song rows, and Eurovision points.
- Sandbox containing all songs of the current voting that are not yet ranked.
- Automatic draft saving to browser cache (localStorage) after every change; reopening
  the page restores the user's votes in progress.
- "Copy results" action producing a plain-text ranking the user can paste anywhere.

**Out of scope**
- Any backend or server-side logic, user accounts, authentication.
- Multi-user aggregation of votes (the user copies and shares their results manually).
- Mobile apps, offline PWA, internationalization.

## 3. User stories

1. **Prepare voting** — As the organizer, I paste YouTube links for all competing songs
   into the link-builder panel, get a single voting URL, and share it (e.g. with friends
   or open it myself).
2. **Vote** — As a voter, I open the voting URL, see all songs in a sandbox, move them
   one by one into the ranking table, adjust the order by moving rows up/down (or
   dragging), and can close the tab at any moment — reopening restores my draft.
3. **Finish** — As a voter, I press "Copy results" and paste my final ranking (positions,
   points, artists, titles, YouTube links) wherever the votes are collected.

## 4. Functional requirements

### FR1 — Song source: URL query parameter
- The list of songs is passed via a URL query parameter that contains **only YouTube
  video IDs**, comma-separated: `?v=<id1>,<id2>,…,<idN>`
  (example: `?v=abcdEFGH123,zyxwVUTS987`).
- IDs are parsed, trimmed, de-duplicated (first occurrence wins), and validated against
  the YouTube ID shape (`[A-Za-z0-9_-]{11}`); invalid entries are ignored.
- The order of IDs in the URL defines the initial sandbox order.
- Opening the app without a `v` parameter shows the link-builder panel (FR2) with an
  explanatory empty state.

### FR2 — Link-builder panel
- A panel (visible when no `v` parameter is present; reachable anytime via a "Build
  voting link" button) where the user pastes one or many YouTube links or raw video IDs.
- It accepts full YouTube URLs in all common forms:
  `youtube.com/watch?v=<id>`, `youtu.be/<id>`, `youtube.com/shorts/<id>`,
  `youtube.com/embed/<id>`, `m.youtube.com/...`, with or without extra query parameters,
  plus bare 11-character IDs.
- Extracted IDs are listed live as chips/cards with a remove option; duplicates are
  flagged or dropped.
- The panel generates the full voting URL (`<app-url>?v=<id1>,<id2>,…`) with:
  - a **Copy link** button (clipboard), and
  - an **Open voting** button that navigates to the generated URL in the same tab.
- The generated URL is always visible and selectable as plain text.

### FR3 — Sandbox
- The sandbox lists **all songs of the current voting** that are not currently in the
  ranking.
- Every song entry shows thumbnail (from YouTube's public image endpoint
  `https://i.ytimg.com/vi/<id>/hqdefault.jpg`), artist, title, and a link/button to open
  the video on YouTube.
- Songs can be moved from the sandbox into the ranking:
  - by dragging a song onto a ranking row position, or
  - by an "Add to ranking" action that appends it to the bottom of the ranking.
- Ranked songs can be sent back to the sandbox (per-row "Remove" action or drag-out).

### FR4 — Ranking table
- A table-like list of ranked songs with three columns:
  - **Left: constant positions** — the numbers 1, 2, 3, … N stay fixed in place; only
    song rows move between them.
  - **Middle: artist and song title** — with the song thumbnail and a YouTube link
    (and optionally an inline player preview).
  - **Right: points** — points derived from the current position.
- **Classic Eurovision points scale** (confirmed): position 1 → 12 pts, 2 → 10, 3 → 8,
  4 → 7, 5 → 6, 6 → 5, 7 → 4, 8 → 3, 9 → 2, 10 → 1; positions 11 and below → 0 pts.
- When the voting contains 10 or fewer songs, the scale is simply 12, 10, 8, …, 1 down to
  the last position (no zeros).
- Position numbers and points are never reordered themselves; they are computed from the
  song's current row index.

### FR5 — Moving songs
- Every ranked row has explicit **Move up / Move down** controls (keyboard accessible).
- Rows support **drag-and-drop** reordering (HTML5 drag events or equivalent), including
  dropping onto a specific position and dragging between the sandbox and the ranking.
- Every mutation (move, add, remove, metadata edit) immediately recomputes positions and
  points and triggers a draft save (FR6).
- The list may be presented as a carousel-style vertical list; the interaction model is
  always "the song moves, the position stays".

### FR6 — Draft persistence (cache)
- After **every change**, the current draft is saved to `localStorage`:
  - ranked song IDs in order, sandbox IDs in order, and manually edited song metadata.
- The storage key is derived from the **sorted set of song IDs** of the voting, so
  different votings (different URL ID sets) keep independent drafts, and any permutation
  of the same ID set shares one draft.
- On page load with a `v` parameter, the app restores the draft for that song set if one
  exists (sandbox + ranking + edited metadata); otherwise it starts with everything in
  the sandbox.
- A **Clear / Restart voting** action deletes the draft for the current song set.
- Draft saving must be resilient (wrapped in try/catch; storage-full or blocked storage
  must not break the app, just warn).

### FR7 — Song metadata (artist & title)
- For each song, artist and title are auto-filled where possible via YouTube's public
  oEmbed endpoint (`https://www.youtube.com/oembed?url=https://www.youtube.com/watch?v=<id>&format=json`),
  which requires no API key. The oEmbed author is offered as the artist, the title as
  the song title.
- Both fields are editable inline by the user; manual edits are stored in the draft and
  take precedence over fetched values.
- If fetching fails (offline, CORS in restrictive contexts), the song shows the video ID
  as a placeholder and remains fully usable with manual entry. Fetching must never block
  interaction.

### FR8 — Playback
- Every song entry (sandbox and ranking) links to `https://www.youtube.com/watch?v=<id>`
  opening in a new tab; an inline embed preview (YouTube iframe) is optional and must be
  click-to-load (privacy-friendly, keeps initial load fast).

### FR9 — Copy results
- A prominent **Copy results** button produces the finished ranking as plain text, e.g.:

  ```
  My Eurovision voting results
  1. 12 pts — Artist – Song Title (https://youtu.be/<id>)
  2. 10 pts — Artist – Song Title (https://youtu.be/<id>)
  ...
  ```

- The same text is shown in a selectable textarea/modal so it can also be copied
  manually; the clipboard write is attempted programmatically with a manual-copy
  fallback.
- Songs still in the sandbox are appended in a "Unranked" section (with 0 pts) so no vote
  is silently lost, or the app warns if the ranking is incomplete.

## 5. Non-functional requirements

- **Fully frontend**: builds to static assets; works from any static file server. No
  server-side rendering required. Minimal or no build tooling is preferred; if a bundler
  is used (e.g. Vite), the output must be a static `dist/` folder and `npm run dev` must
  work for local development.
- **Network**: the app may call only the YouTube oEmbed endpoint and YouTube's public
  image/iframe hosts. No analytics, no other third parties, no API keys.
- **Performance**: initial render must not wait for network fetches; metadata fills in
  progressively.
- **Responsiveness**: usable on mobile (stacked controls, touch drag) and desktop.
- **Accessibility**: move controls keyboard-operable, visible focus, sensible alt texts.
- **Browsers**: current Chrome, Firefox, Safari, Edge.
- **Quality**: lint-clean, no console errors in the happy path; a small automated test
  suite for the pure logic (URL/ID parsing, points scale, draft serialization) is
  desirable if the chosen stack supports it without backend tooling.

## 6. Acceptance criteria

1. Opening `index.html?v=<ids>` shows a sandbox with all songs; the ranking starts empty.
2. Moving songs into the ranking and reordering them via up/down and drag updates
   positions and points instantly; the left column numbers never move.
3. Points follow the classic Eurovision scale (12, 10, 8, 7, 6, 5, 4, 3, 2, 1, then 0).
4. Reloading the page after any change restores the exact draft (ranking order, sandbox,
   edited names) without user action.
5. Two different `v` ID sets produce two independent drafts; "Clear voting" resets the
   current one.
6. The link-builder panel converts any supported YouTube URL forms into the voting URL
   `?v=<id1>,<id2>,…` and offers copy + open actions.
7. "Copy results" yields the formatted ranking text including points and YouTube links;
   unranked songs are not silently dropped.
8. The app runs fully client-side from a static server; no backend calls except YouTube
   oEmbed/images/iframe.

## 7. Implementation notes

- Recommended shape: one static SPA, small dependency footprint. Vanilla JS or a
  lightweight framework are both acceptable; correctness and UX matter more than stack.
- Keep the URL parsing, points computation, and draft (de)serialization as pure,
  testable modules.
