import test from 'node:test';
import assert from 'node:assert/strict';

import {
  TOTALS_EMPTY_MESSAGE,
  TOTALS_ERROR_MESSAGE,
  totalRows,
  totalsMarkup,
  totalsSectionMarkup,
  totalsUrl,
} from '../js/logic/totals.js';

// The send dialog shows the voting's live standings once a vote was saved,
// from the public `GET /api/votings/{key}/totals`. Everything here is
// DOM-free: the page only injects the markup these helpers build, so a failed
// fetch can never damage the saved-vote note next to it.

// The endpoint's real payload (trimmed): id, catalog names, summed points.
const PAYLOAD = {
  totals: [
    { id: 'UMq8ofCstMQ', artist: 'Bambie Thug', title: 'Doomsday Blue', country: 'Irlandia', year: 2024, points: 12 },
    { id: 'eg5RtEX1zJ0', artist: 'Justyna Steczkowska', title: 'Gaja', country: 'Polska', year: 2025, points: 10 },
    { id: '5NrtXPjwLB4', artist: "David D'or", title: "Le'ha'amin", country: 'Izrael', year: 2004, points: 0 },
  ],
};

test('totalsUrl targets the public endpoint on the chosen base', () => {
  assert.equal(totalsUrl('a,b'), '/api/votings/a%2Cb/totals');
  assert.equal(
    totalsUrl('a,b', 'http://localhost:8080'),
    'http://localhost:8080/api/votings/a%2Cb/totals',
  );
  // A trailing slash must not double up.
  assert.equal(
    totalsUrl('a,b', 'https://vote.example.com/'),
    'https://vote.example.com/api/votings/a%2Cb/totals',
  );
});

test('totalRows keeps the labels the API serves and drops unusable entries', () => {
  const rows = totalRows({
    totals: [
      ...PAYLOAD.totals,
      { id: '', points: 5 },
      { id: '  ', points: 5 },
      { points: 5 },
      { id: 'UMq8ofCstMQ', points: 99 }, // a duplicate id never counts twice
      null,
    ],
  });
  assert.deepEqual(
    rows.map((row) => row.id),
    ['UMq8ofCstMQ', 'eg5RtEX1zJ0', '5NrtXPjwLB4'],
  );
  assert.equal(rows[0].label, 'Irlandia 2024 — Bambie Thug – Doomsday Blue');
  assert.equal(rows[0].points, 12);
  assert.equal(rows[1].label, 'Polska 2025 — Justyna Steczkowska – Gaja');
  // A song without catalog names falls back to its video id.
  assert.deepEqual(totalRows({ totals: [{ id: 'abc', points: 3 }] }), [
    { id: 'abc', label: 'abc', points: 3, votes: null },
  ]);
});

test('totalRows orders by points, then votes, then label', () => {
  const rows = totalRows({
    totals: [
      { id: 'b', artist: 'B', title: 'B', points: 6 },
      { id: 'a', artist: 'A', title: 'A', points: 12 },
      { id: 'c', artist: 'C', title: 'C', points: 0 },
      { id: 'd', artist: 'D', title: 'D', points: 6, votes: 3 },
    ],
  });
  assert.deepEqual(
    rows.map((row) => [row.id, row.points, row.votes]),
    [
      ['a', 12, null],
      ['d', 6, 3],
      ['b', 6, null],
      ['c', 0, null],
    ],
  );

  // Equal points and equal votes fall back to the label, deterministically.
  const tied = totalRows({
    totals: [
      { id: 'z', artist: 'Zeta', title: 'Z', points: 5 },
      { id: 'y', artist: 'Alfa', title: 'A', points: 5 },
    ],
  });
  assert.deepEqual(
    tied.map((row) => row.label),
    ['Alfa – A', 'Zeta – Z'],
  );
});

test('totalRows tolerates odd payloads and odd scores', () => {
  assert.deepEqual(totalRows(null), []);
  assert.deepEqual(totalRows({}), []);
  assert.deepEqual(totalRows({ totals: 'nope' }), []);
  assert.deepEqual(totalRows({ totals: [{ id: 'x', points: '9' }] }), [
    { id: 'x', label: 'x', points: 0, votes: null },
  ]);
  assert.deepEqual(totalRows({ totals: [{ id: 'x', points: -3 }] }), [
    { id: 'x', label: 'x', points: 0, votes: null },
  ]);
});

test('totalsMarkup renders one row per song with points and optional votes', () => {
  const rows = [
    { id: 'a', label: 'Polska 2025 — Justyna Steczkowska – Gaja', points: 10, votes: 2 },
    { id: 'b', label: 'Irlandia 2024 — Bambie Thug – Doomsday Blue', points: 12, votes: null },
  ];
  assert.equal(
    totalsMarkup(rows),
    '<ol class="send-history-list totals-list">' +
      '<li><span class="send-review-points">10 pkt</span> — Polska 2025 — Justyna Steczkowska – Gaja <span class="totals-votes">2 gł.</span></li>' +
      '<li><span class="send-review-points">12 pkt</span> — Irlandia 2024 — Bambie Thug – Doomsday Blue</li>' +
      '</ol>',
  );
});

test('totalsMarkup says so when nobody has voted yet', () => {
  assert.equal(totalsMarkup([]), `<p class="totals-empty">${TOTALS_EMPTY_MESSAGE}</p>`);
  assert.equal(totalsMarkup(null), `<p class="totals-empty">${TOTALS_EMPTY_MESSAGE}</p>`);
});

test('totalsMarkup escapes every part of the payload', () => {
  const markup = totalsMarkup([
    { id: 'a"b', label: '<script>alert(1)</script> & "quote"', points: 1, votes: 1 },
  ]);
  assert.ok(!markup.includes('<script>'));
  assert.match(markup, /&lt;script&gt;alert\(1\)&lt;\/script&gt; &amp; &quot;quote&quot;/);
});

test('the section shows its title, the refresh button and the rows', () => {
  const markup = totalsSectionMarkup({ rows: totalRows(PAYLOAD) });
  assert.match(markup, /^<p class="send-history-title">Aktualne wyniki <button class="totals-refresh" type="button" data-totals-refresh>Odśwież<\/button><\/p>/);
  assert.equal((markup.match(/<li>/g) ?? []).length, 3);
  assert.ok(!markup.includes(TOTALS_ERROR_MESSAGE));
});

test('a failed fetch only adds the muted line, never a stale list', () => {
  const markup = totalsSectionMarkup({ error: true, rows: totalRows(PAYLOAD) });
  assert.ok(markup.includes(`<p class="totals-error">${TOTALS_ERROR_MESSAGE}</p>`));
  assert.ok(!markup.includes('<li>'));
});

test('while loading the section says so and disables the refresh button', () => {
  const markup = totalsSectionMarkup({ loading: true });
  assert.match(markup, /Pobieram aktualne wyniki…/);
  assert.match(markup, /data-totals-refresh disabled>Odśwież/);
  assert.ok(!markup.includes('<li>'));
});
