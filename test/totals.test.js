import test from 'node:test';
import assert from 'node:assert/strict';

import {
  TOTALS_CHART_HINT,
  TOTALS_CHART_LABEL,
  TOTALS_EMPTY_MESSAGE,
  TOTALS_ERROR_MESSAGE,
  chartAvailable,
  totalRows,
  totalsBarLabel,
  totalsChartData,
  totalsChartMarkup,
  totalsMarkup,
  totalsResultsMarkup,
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
    { id: 'abc', label: 'abc', points: 3, votes: null, best: null },
  ]);
});

test('totalRows orders by points, then votes, then best score, then label', () => {
  const rows = totalRows({
    totals: [
      { id: 'b', artist: 'B', title: 'B', points: 6 },
      { id: 'a', artist: 'A', title: 'A', points: 12 },
      { id: 'c', artist: 'C', title: 'C', points: 0 },
      { id: 'd', artist: 'D', title: 'D', points: 6, votes: 3 },
      { id: 'f', artist: 'F', title: 'F', points: 6, votes: 3, best: 5 },
      { id: 'e', artist: 'E', title: 'E', points: 6, votes: 3, best: 4 },
    ],
  });
  assert.deepEqual(
    rows.map((row) => [row.id, row.points, row.votes]),
    [
      ['a', 12, null],
      ['f', 6, 3],
      ['e', 6, 3],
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
    { id: 'x', label: 'x', points: 0, votes: null, best: null },
  ]);
  assert.deepEqual(totalRows({ totals: [{ id: 'x', points: -3 }] }), [
    { id: 'x', label: 'x', points: 0, votes: null, best: null },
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

// The standings are drawn as a horizontal bar chart when Chart.js is loaded,
// and stay the plain list when it is not. The chart data, its tooltip text and
// the choice between chart and list are decided here, in pure functions, so the
// page only has to hand them to Chart.js.

test('chartAvailable follows the vendored vendor script', () => {
  assert.equal(chartAvailable({ Chart: function Chart() {} }), true);
  assert.equal(chartAvailable({ Chart: class Chart {} }), true);
  assert.equal(chartAvailable({ Chart: null }), false);
  assert.equal(chartAvailable({ Chart: 'loaded' }), false);
  assert.equal(chartAvailable({}), false);
  assert.equal(chartAvailable(null), false);
  assert.equal(chartAvailable(undefined), false);
});

test('totalsChartData keeps the list order, labels, points and votes', () => {
  const data = totalsChartData(
    totalRows({
      totals: [
        { id: 'eg5RtEX1zJ0', artist: 'Justyna Steczkowska', title: 'Gaja', country: 'Polska', year: 2025, points: 10, votes: 2 },
        { id: 'UMq8ofCstMQ', artist: 'Bambie Thug', title: 'Doomsday Blue', country: 'Irlandia', year: 2024, points: 12 },
        { id: '5NrtXPjwLB4', artist: "David D'or", title: "Le'ha'amin", country: 'Izrael', year: 2004, points: 0 },
      ],
    }),
  );
  assert.deepEqual(data.labels, [
    'Irlandia 2024 — Bambie Thug – Doomsday Blue',
    'Polska 2025 — Justyna Steczkowska – Gaja',
    "Izrael 2004 — David D'or – Le'ha'amin",
  ]);
  assert.deepEqual(data.points, [12, 10, 0]);
  assert.deepEqual(data.votes, [null, 2, null]);
  assert.deepEqual(data.leaders, [true, false, false]);
});

test('totalsChartData turns every tie for the top score gold', () => {
  const tied = totalsChartData([
    { label: 'A', points: 12, votes: null },
    { label: 'B', points: 12, votes: 3 },
    { label: 'C', points: 8, votes: null },
  ]);
  assert.deepEqual(tied.leaders, [true, true, false]);

  // Nobody has points at all: no bar leads.
  const blank = totalsChartData([
    { label: 'A', points: 0, votes: null },
    { label: 'B', points: 0, votes: null },
  ]);
  assert.deepEqual(blank.leaders, [false, false]);
});

test('totalsChartData tolerates odd rows', () => {
  assert.deepEqual(totalsChartData([]), { labels: [], points: [], votes: [], leaders: [] });
  assert.deepEqual(totalsChartData(null), { labels: [], points: [], votes: [], leaders: [] });
  assert.deepEqual(totalsChartData([null, { label: 'A', points: '9', votes: -1 }]), {
    labels: ['A'],
    points: [0],
    votes: [null],
    leaders: [false],
  });
});

test('totalsBarLabel shows the points, and the votes when known', () => {
  assert.equal(totalsBarLabel({ points: 10, votes: 2 }), '10 pkt · 2 gł.');
  assert.equal(totalsBarLabel({ points: 12, votes: null }), '12 pkt');
  assert.equal(totalsBarLabel({ points: 12 }), '12 pkt');
  assert.equal(totalsBarLabel(), '0 pkt');
});

test('totalsChartMarkup renders one scrollable canvas for all songs', () => {
  const markup = totalsChartMarkup([
    { id: 'a', label: 'Polska 2025 — Justyna Steczkowska – Gaja', points: 10, votes: 2 },
    { id: 'b', label: 'Irlandia 2024 — Bambie Thug – Doomsday Blue', points: 12, votes: null },
  ]);
  assert.match(markup, /<div class="totals-chart"><div class="totals-chart-frame" style="height: \d+px">/);
  assert.ok(markup.includes(`<canvas id="send-totals-chart" role="img" aria-label="${TOTALS_CHART_LABEL}">`));
  assert.ok(markup.includes(`<p class="hint">${TOTALS_CHART_HINT}</p>`));
  // The bars are painted onto the canvas, so no song label reaches the markup.
  assert.ok(!markup.includes('Justyna Steczkowska'));
  assert.ok(!markup.includes('<li>'));

  // The frame grows with the song count, so ~30 songs stay one readable bar each.
  const height = (rows) => Number(totalsChartMarkup(rows).match(/height: (\d+)px/)[1]);
  const song = (index) => ({ id: String(index), label: `L${index}`, points: index, votes: null });
  const few = height([song(1)]);
  const many = height(Array.from({ length: 30 }, (_, index) => song(index)));
  assert.ok(many > few);
  assert.equal(many, 30 * 26 + 24);
});

test('with no rows the section says so instead of drawing a blank canvas', () => {
  const markup = totalsChartMarkup([]);
  assert.equal(markup, `<p class="totals-empty">${TOTALS_EMPTY_MESSAGE}</p>`);
  assert.ok(!markup.includes('<canvas'));
});

test('totalsResultsMarkup selects the chart only when Chart.js is there', () => {
  const rows = [{ id: 'a', label: 'A', points: 1, votes: null }];
  assert.ok(totalsResultsMarkup(rows, { chart: true }).includes('<canvas id="send-totals-chart"'));
  assert.equal(totalsResultsMarkup(rows), totalsMarkup(rows));
  assert.equal(totalsResultsMarkup(rows, { chart: false }), totalsMarkup(rows));
  assert.ok(totalsResultsMarkup(rows, { chart: false }).includes('<ol class="send-history-list totals-list">'));
});

test('the section draws its chart under the refresh button, and only there', () => {
  const rows = totalRows(PAYLOAD);
  const markup = totalsSectionMarkup({ rows, chart: true });
  assert.match(markup, /^<p class="send-history-title">Aktualne wyniki /);
  assert.ok(markup.includes('<canvas id="send-totals-chart"'));
  // Loading and failure keep the muted note: no stale chart either way.
  assert.ok(!totalsSectionMarkup({ loading: true, chart: true }).includes('<canvas'));
  assert.ok(!totalsSectionMarkup({ error: true, rows, chart: true }).includes('<canvas'));
});
