import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';

import {
  fetchOpenVotings,
  formatVotingDeadline,
  openVotingItems,
  openVotingsMarkup,
  openVotingsUrl,
  votingHref,
} from '../js/logic/votings.js';

// The home page lists the votings that still accept votes, fetched from the
// backend's public `GET /api/votings/open`. Everything here is DOM-free: the
// page only injects the markup these helpers build.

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
  const items = openVotingItems({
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
    { code: 'giF2ztga', title: 'Finał 2026', deadline: '2026-12-31T21:00:00Z' },
    { code: 'AbCd1234', title: 'AbCd1234', deadline: null },
  ]);
  assert.deepEqual(openVotingItems(null), []);
  assert.deepEqual(openVotingItems({}), []);
});

test('the rendered list links each open voting with its title and deadline', () => {
  const markup = openVotingsMarkup(openVotingItems(PAYLOAD));
  assert.match(markup, /^<li class="open-votings-item">/);
  assert.match(markup, /<a class="open-votings-link" href="\/v\/giF2ztga">Finał 2026<\/a>/);
  assert.match(markup, /<span class="open-votings-deadline">do \d{2}\.\d{2}\.2026/);
  // The deadline-less voting gets no deadline span at all.
  assert.match(markup, /<a class="open-votings-link" href="\/v\/AbCd1234">Półfinał<\/a><\/li>/);
  assert.equal((markup.match(/<li /g) ?? []).length, 2);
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
  const result = await fetchOpenVotings(stubFetch(PAYLOAD), '/api/votings/open');
  assert.equal(result.ok, true);
  assert.deepEqual(result.items.map((item) => item.code), ['giF2ztga', 'AbCd1234']);
});

test('fetchOpenVotings stays quiet when the backend is down or refuses', async () => {
  const unreachable = async () => {
    throw new Error('connection refused');
  };
  assert.deepEqual(await fetchOpenVotings(unreachable, '/api/votings/open'), { ok: false, items: [] });
  assert.deepEqual(await fetchOpenVotings(stubFetch(PAYLOAD, { ok: false }), '/api/votings/open'), {
    ok: false,
    items: [],
  });
  const broken = async () => ({
    ok: true,
    json: async () => {
      throw new Error('invalid JSON');
    },
  });
  assert.deepEqual(await fetchOpenVotings(broken, '/api/votings/open'), { ok: false, items: [] });
});

test('index.html ships the section hidden, with an accessible list', async () => {
  const html = await readFile(new URL('../index.html', import.meta.url), 'utf8');
  const section = html.match(/<section id="open-votings"[^>]*>/);
  assert.ok(section, 'the page has no #open-votings section');
  assert.match(section[0], /aria-labelledby="open-votings-title"/);
  assert.match(section[0], /\shidden/);
  assert.match(html, /<h2 id="open-votings-title">Otwarte głosowania<\/h2>/);
  assert.match(html, /<ul id="open-votings-list"[^>]*aria-label="[^"]+"/);
  assert.match(html, /<p id="open-votings-empty"[^>]*hidden>Brak otwartych głosowań\.<\/p>/);
});

test('app.js reveals the section only after a successful fetch', async () => {
  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');
  assert.match(app, /import \{ fetchOpenVotings, openVotingsMarkup, openVotingsUrl \} from '\.\/logic\/votings\.js'/);
  assert.match(app, /async function showOpenVotings\(apiBase\)/);
  // Unreachable backend: return early, so the section keeps its `hidden`.
  assert.match(app, /if \(!ok\) return;/);
  assert.match(app, /els\.openVotingsList\.innerHTML = openVotingsMarkup\(items, apiBase\)/);
  assert.match(app, /els\.openVotingsEmpty\.hidden = items\.length > 0/);
  assert.match(app, /els\.openVotings\.hidden = false/);
});
