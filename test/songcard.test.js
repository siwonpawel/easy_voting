import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';

import {
  DRAG_HANDLE_HINT,
  DRAG_HANDLE_LABEL,
  NOW_PLAYING_CAPTION,
  nowPlayingLabel,
} from '../js/logic/songcard.js';
import { totalsCatalog } from '../js/logic/totals.js';

// Two owner requests meet here: the bubble above a song card's drag grip, and
// the country and year on the line under a playing preview.

const A = 'dQw4w9WgXcQ';
const META = { id: A, artist: 'Justyna Steczkowska', title: 'Gaja' };
const CATALOG = { country: 'Polska', year: 2025 };

test('the now-playing line names the country and year of the catalog entry', () => {
  assert.equal(nowPlayingLabel(META, CATALOG), 'Polska 2025 — Justyna Steczkowska – Gaja');
});

test('without a catalog entry the line stays artist – title, with no dash artifacts', () => {
  for (const catalog of [undefined, null, {}, { country: '', year: null }]) {
    const label = nowPlayingLabel(META, catalog);
    assert.equal(label, 'Justyna Steczkowska – Gaja');
    assert.ok(!label.includes('—'), 'a stray em dash leaks an empty country/year');
    assert.ok(!label.includes('null') && !label.includes('undefined'));
  }
});

test('a country without a year, or a year without a country, is not shown', () => {
  assert.equal(nowPlayingLabel(META, { country: 'Polska' }), 'Justyna Steczkowska – Gaja');
  assert.equal(nowPlayingLabel(META, { country: 'Polska', year: 0 }), 'Justyna Steczkowska – Gaja');
  assert.equal(nowPlayingLabel(META, { year: 2025 }), 'Justyna Steczkowska – Gaja');
});

test('a song nothing is known about falls back to the video id', () => {
  assert.equal(nowPlayingLabel({ id: A, artist: A, title: A }, CATALOG), A);
  assert.equal(nowPlayingLabel({ id: A }, CATALOG), A);
  assert.equal(nowPlayingLabel(null, CATALOG), '');
});

test('the now-playing label uses the shared song label, never its own format', async () => {
  const source = await readFile(new URL('../js/logic/songcard.js', import.meta.url), 'utf8');
  assert.match(source, /import \{ songLabel \} from '\.\/results\.js';/);
  assert.match(source, /return songLabel\(\{/);
  // No second "–"/"—" join in the function: the format has one home.
  const body = source.slice(source.indexOf('export function nowPlayingLabel'));
  assert.ok(!body.includes('–') && !body.includes('—'), 'songcard.js builds its own label format');
});

test('the catalog comes from the totals payload, and only where it names both fields', () => {
  const catalog = totalsCatalog({
    totals: [
      { id: A, country: ' Polska ', year: 2025, points: 12 },
      { id: 'noYear', country: 'Polska', year: null },
      { id: 'noCountry', country: '', year: 2025 },
      { id: '  ', country: 'Polska', year: 1999 },
      { id: 'junk' },
      null,
      'nope',
    ],
  });
  assert.deepEqual(catalog, { [A]: { country: 'Polska', year: 2025 } });
  assert.deepEqual(totalsCatalog(null), {});
  assert.deepEqual(totalsCatalog({ totals: 'nope' }), {});
});

test('the grip tooltip is one short Polish imperative, and names the same thing as its label', () => {
  assert.equal(DRAG_HANDLE_HINT, 'Przeciągnij, aby zmienić kolejność');
  assert.equal(DRAG_HANDLE_LABEL, 'Przeciągnij piosenkę, aby zmienić kolejność');
  assert.ok(DRAG_HANDLE_HINT.length <= 40, 'the bubble must stay one short line');
  assert.ok(!/[.!]$/.test(DRAG_HANDLE_HINT), 'a tooltip needs no full stop');
  assert.equal(NOW_PLAYING_CAPTION, 'Teraz odtwarzane');
});

test('both song cards render the grip through dragHandleHtml, labelled and with a tooltip', async () => {
  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');

  // Two cards (the ranking row and the sandbox card) and one shared builder.
  assert.equal(app.match(/\$\{dragHandleHtml\(\)\}/g)?.length, 2);
  assert.match(app, /function dragHandleHtml\(\)/);
  assert.match(app, /class="drag-handle" draggable="true" role="img"/);
  assert.match(app, /aria-label="\$\{\s*esc\(\s*DRAG_HANDLE_LABEL/);
  assert.match(app, /data-tip="\$\{esc\(DRAG_HANDLE_HINT\)\}"/);
  // The old title-only, hidden grip is gone: a title is no accessible name.
  assert.ok(!app.includes('title="Przeciągnij, aby'), 'a leftover title attribute');
  assert.ok(!app.includes('class="drag-handle" draggable="true" title='));
});

test('the bubble is CSS, above the grip, on hover and keyboard focus, hidden while dragging', async () => {
  const css = await readFile(new URL('../css/styles.css', import.meta.url), 'utf8');

  assert.match(css, /\.drag-handle \{\s*position: relative;/);
  assert.match(css, /\.drag-handle::after \{[^}]*content: attr\(data-tip\);/);
  // "Above the grip": the bubble hangs off the top edge of the handle.
  assert.match(css, /\.drag-handle::after \{[^}]*bottom: calc\(100% \+ 6px\);/);
  assert.match(css, /\.drag-handle::before \{[^}]*bottom: calc\(100% \+ 2px\);/);
  // It must not swallow the drag itself.
  assert.match(css, /\.drag-handle::after,\s*\.drag-handle::before \{[^}]*pointer-events: none;/);
  // Shown on hover and on keyboard focus, hidden while a song is dragged.
  assert.match(css, /\.drag-handle:hover::after,/);
  assert.match(css, /\.song-card:focus-within \.drag-handle::after,/);
  assert.match(css, /\.rank-row:focus-within \.drag-handle::after,/);
  assert.match(css, /\.song-card\.is-dragging \.drag-handle::after,/);
  assert.match(css, /\.rank-row\.is-dragging \.drag-handle::after,/);
  assert.match(css, /body\.touch-dragging \.song-card \.drag-handle::after,/);
  // Reduced motion is respected for the fade.
  assert.match(css, /@media \(prefers-reduced-motion: reduce\) \{[\s\S]*?\.drag-handle::after,\s*\.drag-handle::before \{\s*transition: none;/);
});

test('a playing preview gets its now-playing line under the iframe', async () => {
  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');

  assert.match(app, /<\/iframe>\$\{nowPlayingHtml\(id, meta\)\}/);
  assert.match(app, /class="now-playing" data-now-playing aria-live="polite"/);
  assert.match(app, /data-now-playing-label>\$\{\s*esc\(\s*nowPlayingLabel\(/);
  // The catalog is asked for once, when a preview first plays.
  assert.match(app, /function playEmbed\(card, id\)[\s\S]*?ensureCatalog\(\);/);
  assert.match(app, /function ensureCatalog\(\) \{\s*if \(ui\.catalogLoaded/);
  // A late catalog relabels the line that is already on screen.
  assert.match(app, /function refreshNowPlaying\(\)/);
  assert.match(app, /function applyCatalog\(data\) \{[\s\S]*?refreshNowPlaying\(\);/);
});
