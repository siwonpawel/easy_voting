import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';

import {
  VOTED_STORAGE_KEY,
  closedVotingsMarkup,
  fetchVotingList,
  formatVotingDeadline,
  localVotedCodes,
  openVotingsMarkup,
  openVotingsUrl,
  readVoted,
  recentVotingsUrl,
  rememberVoted,
  statsHref,
  votingHref,
  votingItems,
} from '../js/logic/votings.js';

// The home page lists the votings that still accept votes, fetched from the
// backend's public `GET /api/votings/open`. Everything here is DOM-free: the
// page only injects the markup these helpers build.

/** A minimal Storage stand-in (localStorage in the browser). */
function memoryStorage(initial = {}) {
  const data = new Map(Object.entries(initial));
  return {
    getItem: (key) => (data.has(key) ? data.get(key) : null),
    setItem: (key, value) => data.set(key, String(value)),
    removeItem: (key) => data.delete(key),
  };
}

/** A stub fetch answering with the given body (or failing). */
function stubFetch(body, { ok = true } = {}) {
  return async () => ({
    ok,
    json: async () => body,
  });
}

const PAYLOAD = {
  votings: [
    { code: 'giF2ztga', title: 'Finał 2026', deadline: '2026-12-31T21:00:00Z' },
    { code: 'AbCd1234', title: 'Półfinał', deadline: null },
  ],
};

test('openVotingsUrl targets the public endpoint on the chosen base', () => {
  assert.equal(openVotingsUrl(null), '/api/votings/open');
  assert.equal(openVotingsUrl('http://localhost:8080'), 'http://localhost:8080/api/votings/open');
  // A trailing slash must not double up.
  assert.equal(openVotingsUrl('https://vote.example.com/'), 'https://vote.example.com/api/votings/open');
});

test('votingHref points at the backend short link, URL-encoded', () => {
  assert.equal(votingHref('giF2ztga'), '/v/giF2ztga');
  assert.equal(votingHref('giF2ztga', 'http://localhost:8080'), 'http://localhost:8080/v/giF2ztga');
  assert.equal(votingHref('a b/c'), '/v/a%20b%2Fc');
});

test('formatVotingDeadline renders a Polish "do …" date and skips empty ones', () => {
  const formatted = formatVotingDeadline('2026-12-31T21:00:00Z');
  assert.match(formatted, /^do \d{2}\.\d{2}\.2026/);
  assert.equal(formatVotingDeadline(null), '');
  assert.equal(formatVotingDeadline(''), '');
  assert.equal(formatVotingDeadline('not a date'), '');
});

test('openVotingItems keeps usable entries and drops the rest', () => {
  const items = votingItems({
    votings: [
      { code: ' giF2ztga ', title: ' Finał 2026 ', deadline: '2026-12-31T21:00:00Z' },
      { code: 'AbCd1234', title: '', deadline: null },
      { code: 'giF2ztga', title: 'Duplikat', deadline: null },
      { code: '', title: 'Bez kodu', deadline: null },
      { title: 'Bez kodu 2' },
      null,
    ],
  });
  assert.deepEqual(items, [
    { code: 'giF2ztga', title: 'Finał 2026', deadline: '2026-12-31T21:00:00Z', voted: null },
    { code: 'AbCd1234', title: 'AbCd1234', deadline: null, voted: null },
  ]);
  assert.deepEqual(votingItems(null), []);
  assert.deepEqual(votingItems({}), []);
});

test('the rendered list links each open voting with its title and deadline', () => {
  const markup = openVotingsMarkup(votingItems(PAYLOAD));
  assert.match(markup, /^<li class="voting-list-item">/);
  assert.match(markup, /<a class="voting-list-link" href="\/v\/giF2ztga">Finał 2026<\/a>/);
  assert.match(markup, /<span class="voting-list-deadline">do \d{2}\.\d{2}\.2026/);
  // The deadline-less voting gets no deadline span at all.
  assert.match(markup, /<a class="voting-list-link" href="\/v\/AbCd1234">Półfinał<\/a><\/li>/);
  assert.equal((markup.match(/<li /g) ?? []).length, 2);
});

test('votingItems keeps the backend\'s voted flag, and leaves it unknown otherwise', () => {
  const items = votingItems({
    votings: [
      { code: 'giF2ztga', title: 'Finał', deadline: null, voted: true },
      { code: 'AbCd1234', title: 'Półfinał', deadline: null, voted: false },
      { code: 'ZyXw9876', title: 'Bez flagi', deadline: null },
      { code: 'QwEr1234', title: 'Śmieci', deadline: null, voted: 'tak' },
    ],
  });
  assert.deepEqual(
    items.map((item) => item.voted),
    [true, false, null, null],
  );
});

test('each row says whether this browser already voted there', () => {
  const markup = openVotingsMarkup(
    [
      { code: 'votedHere', title: 'Zagłosowane', deadline: null, voted: true },
      { code: 'stillOpen', title: 'Otwarte', deadline: null, voted: false },
      { code: 'unknown', title: 'Nieznane', deadline: null, voted: null },
    ],
    null,
    new Set(['localOnly']),
  );
  // Voted: a badge, in both the backend's and the browser's own answer.
  assert.match(markup, /Zagłosowane<\/a><span class="voting-list-voted"/);
  assert.match(markup, /✓ Zagłosowano/);
  // A signed-in voter's untouched voting says so.
  assert.match(markup, /Otwarte<\/a><span class="voting-list-notvoted">Nie zagłosowano<\/span>/);
  // Unknown stays bare: no claim either way.
  assert.match(markup, /Nieznane<\/a><\/li>/);
});

test('the browser\'s own votes fill in where the backend said nothing', () => {
  const items = [
    { code: 'giF2ztga', title: 'Finał', deadline: null, voted: null },
    { code: 'AbCd1234', title: 'Półfinał', deadline: null, voted: null },
  ];
  const markup = openVotingsMarkup(items, null, new Set(['giF2ztga']));
  assert.match(markup, /Finał<\/a><span class="voting-list-voted"/);
  assert.match(markup, /Półfinał<\/a><\/li>/);
});

test('a vote this browser sends is remembered, and read back as codes', () => {
  const storage = memoryStorage();
  assert.deepEqual([...localVotedCodes(storage)], []);
  assert.equal(rememberVoted(storage, { code: 'giF2ztga', voter: 'Ola' }, new Date('2026-12-06T10:00:00Z')), true);
  assert.deepEqual([...localVotedCodes(storage)], ['giF2ztga']);
  // A second vote adds to the record instead of replacing it.
  rememberVoted(storage, { key: 'aaa,bbb', voter: 'Ola' });
  assert.deepEqual([...localVotedCodes(storage)].sort(), ['aaa,bbb', 'giF2ztga']);
  const record = readVoted(storage);
  assert.equal(record.ids.giF2ztga.voter, 'Ola');
  assert.equal(record.ids.giF2ztga.at, '2026-12-06T10:00:00.000Z');
  // Nothing to identify means nothing written.
  assert.equal(rememberVoted(storage, { voter: 'Ola' }), false);
  assert.equal(rememberVoted(null, { code: 'x' }), false);
  // A broken record never throws and never claims a vote.
  storage.setItem(VOTED_STORAGE_KEY, 'not json');
  assert.deepEqual([...localVotedCodes(storage)], []);
});

test('the markup escapes titles and codes', () => {
  const markup = openVotingsMarkup([{ code: 'x"><script>', title: '<b>A & B</b>', deadline: null }]);
  assert.ok(!markup.includes('<script>'));
  assert.ok(!markup.includes('<b>A'));
  assert.match(markup, /&lt;b&gt;A &amp; B&lt;\/b&gt;/);
});

test('an empty list renders no markup, so the section can show its note', () => {
  assert.equal(openVotingsMarkup([]), '');
  assert.equal(openVotingsMarkup(null), '');
});

test('fetchOpenVotings returns the items of a healthy backend', async () => {
  const result = await fetchVotingList(stubFetch(PAYLOAD), '/api/votings/open');
  assert.equal(result.ok, true);
  assert.deepEqual(result.items.map((item) => item.code), ['giF2ztga', 'AbCd1234']);
});

test('fetchOpenVotings stays quiet when the backend is down or refuses', async () => {
  const unreachable = async () => {
    throw new Error('connection refused');
  };
  assert.deepEqual(await fetchVotingList(unreachable, '/api/votings/open'), { ok: false, items: [] });
  assert.deepEqual(await fetchVotingList(stubFetch(PAYLOAD, { ok: false }), '/api/votings/open'), {
    ok: false,
    items: [],
  });
  const broken = async () => ({
    ok: true,
    json: async () => {
      throw new Error('invalid JSON');
    },
  });
  assert.deepEqual(await fetchVotingList(broken, '/api/votings/open'), { ok: false, items: [] });
});

test('index.html ships both sections hidden, each with an accessible list', async () => {
  const html = await readFile(new URL('../index.html', import.meta.url), 'utf8');
  const section = html.match(/<section id="open-votings"[^>]*>/);
  assert.ok(section, 'the page has no #open-votings section');
  assert.match(section[0], /aria-labelledby="open-votings-title"/);
  assert.match(section[0], /\shidden/);
  assert.match(section[0], /class="panel voting-list-panel"/);
  assert.match(html, /<h2 id="open-votings-title">Otwarte głosowania<\/h2>/);
  assert.match(html, /<ul id="open-votings-list"[^>]*aria-label="[^"]+"/);
  assert.match(html, /<p id="open-votings-empty"[^>]*hidden>Brak otwartych głosowań\.<\/p>/);

  const closed = html.match(/<section id="closed-votings"[^>]*>/);
  assert.ok(closed, 'the page has no #closed-votings section');
  assert.match(closed[0], /aria-labelledby="closed-votings-title"/);
  assert.match(closed[0], /\shidden/);
  assert.match(closed[0], /class="panel voting-list-panel"/);
  assert.match(html, /<h2 id="closed-votings-title">Zakończone głosowania<\/h2>/);
  assert.match(html, /<ul id="closed-votings-list"[^>]*aria-label="Zakończone głosowania"/);
  assert.match(html, /<p id="closed-votings-empty"[^>]*hidden>Brak zakończonych głosowań\.<\/p>/);
  // The two lists are siblings, the closed one right after the open one.
  assert.ok(html.indexOf('id="open-votings"') < html.indexOf('id="closed-votings"'));
});

test('app.js fills both lists and keeps them hidden on failure', async () => {
  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');
  assert.match(app, /import \{[\s\S]*?closedVotingsMarkup[\s\S]*?\} from '\.\/logic\/votings\.js'/);
  assert.match(app, /async function showVotingLists\(apiBase\)/);
  assert.match(app, /fetchVotingList\(fetch, openVotingsUrl\(apiBase\)\)/);
  assert.match(app, /fetchVotingList\(fetch, recentVotingsUrl\(apiBase\)\)/);
  // Unreachable backend: return early, so the section keeps its `hidden`.
  assert.match(app, /if \(!result\.ok \|\| !section \|\| !list\) return;/);
  assert.match(app, /list\.innerHTML = markup\(result\.items\)/);
  assert.match(app, /if \(empty\) empty\.hidden = result\.items\.length > 0/);
  assert.match(app, /section\.hidden = false/);
});

// The closed list: the same rows plus a "Wyniki" link to the stats panel,
// which needs no PIN after the deadline.

test('recentVotingsUrl and statsHref point at the closed list and the panel', () => {
  assert.equal(recentVotingsUrl(null), '/api/votings/recent');
  assert.equal(recentVotingsUrl('http://localhost:8080'), 'http://localhost:8080/api/votings/recent');
  assert.equal(recentVotingsUrl('https://vote.example.com/'), 'https://vote.example.com/api/votings/recent');
  assert.equal(statsHref('giF2ztga'), '/stats/giF2ztga');
  assert.equal(statsHref('giF2ztga', 'http://localhost:8080'), 'http://localhost:8080/stats/giF2ztga');
  assert.equal(statsHref('a b/c'), '/stats/a%20b%2Fc');
});

test('the closed list links each voting and its results', () => {
  const items = votingItems({
    votings: [{ code: 'giF2ztga', title: 'Ćwierćfinał 1', deadline: '2026-11-30T21:00:00Z' }],
  });
  const markup = closedVotingsMarkup(items);
  assert.match(markup, /<a class="voting-list-link" href="\/v\/giF2ztga">Ćwierćfinał 1<\/a>/);
  assert.match(markup, /<a class="voting-list-results" href="\/stats\/giF2ztga">Wyniki<\/a>/);
  assert.match(markup, /<span class="voting-list-deadline">do \d{2}\.\d{2}\.2026/);
  // The open list never gets a results link.
  assert.ok(!openVotingsMarkup(items).includes('voting-list-results'));
  assert.equal(closedVotingsMarkup([]), '');
  assert.equal(closedVotingsMarkup(null), '');
});

test('the closed markup escapes a hostile title and code', () => {
  const markup = closedVotingsMarkup([{ code: 'x"><script>', title: '<b>A & B</b>', deadline: null }]);
  assert.ok(!markup.includes('<script>'));
  assert.ok(!markup.includes('<b>A'));
  assert.match(markup, /&lt;b&gt;A &amp; B&lt;\/b&gt;/);
});

test('fetchVotingList serves the closed list the same way as the open one', async () => {
  const payload = {
    votings: [{ code: 'giF2ztga', title: 'Ćwierćfinał 1', deadline: '2026-11-30T21:00:00Z' }],
  };
  const result = await fetchVotingList(stubFetch(payload), '/api/votings/recent');
  assert.equal(result.ok, true);
  assert.equal(result.items.length, 1);
  assert.equal(result.items[0].code, 'giF2ztga');

  const down = async () => {
    throw new Error('connection refused');
  };
  assert.deepEqual(await fetchVotingList(down, '/api/votings/recent'), { ok: false, items: [] });
});

test('the create action sits in the open list head, as a plus button', async () => {
  const html = await readFile(new URL('../index.html', import.meta.url), 'utf8');

  // It belongs to the list it leads to, top-right of its head.
  const section = html.match(/<section id="open-votings"[\s\S]*?\n      <\/section>/);
  assert.ok(section, 'the page has no #open-votings section');
  assert.match(
    section[0],
    /<div class="voting-list-head">[\s\S]*id="open-votings-title"[\s\S]*id="create-voting-link"[\s\S]*<\/div>/,
  );
  const link = html.match(/<a [^>]*id="create-voting-link"[^>]*>([\s\S]*?)<\/a\s*>/);
  assert.ok(link, 'the page has no #create-voting-link');
  assert.match(link[1], /<span aria-hidden="true">\+<\/span>\s*Utwórz głosowanie/);
  // Hidden until a backend answered: a standalone copy has nothing to create on.
  const tag = html.match(/<a [^>]*id="create-voting-link"[^>]*>/);
  assert.match(tag[0], /\shidden/);
  assert.match(tag[0], /class="btn btn-primary"/);

  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');
  assert.match(app, /createVotingLink: \$\('#create-voting-link'\)/);
  assert.match(app, /els\.createVotingLink\.href = href;/);
  assert.match(app, /els\.createVotingLink\.hidden = false;/);
});

test('the "Wymagany serwer" panel is gone; no backend gets one banner line', async () => {
  const html = await readFile(new URL('../index.html', import.meta.url), 'utf8');
  assert.ok(!html.includes('id="empty-state"'), 'the empty-state panel is still in the page');
  assert.ok(!html.includes('Wymagany serwer głosowania'), 'the panel copy is still in the page');

  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');
  assert.ok(!app.includes('emptyState'), 'app.js still drives the empty-state panel');
  // The probe that reveals the create button also explains a copy with no
  // backend, through the notice banner instead of a panel of its own.
  assert.match(app, /if \(!healthy\) \{\s*showNoServerNotice\(\);/);
  assert.match(app, /function showNoServerNotice\(\)/);
  assert.match(app, /Głosowania są tworzone na serwerze organizatora\./);

  const css = await readFile(new URL('../css/styles.css', import.meta.url), 'utf8');
  assert.ok(!css.includes('.empty-state'), 'styles.css still styles the empty-state panel');
  assert.match(css, /\.voting-list-head \{[^}]*justify-content: space-between;/);
});
