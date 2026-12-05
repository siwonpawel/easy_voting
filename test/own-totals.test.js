import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';

import {
  fetchVoterHistory,
  historyHasSubmission,
  pullOwnTotals,
  voterHistoryUrl,
} from '../js/logic/votings.js';

// A tab logged into an account opens the send dialog on its own vote: when this
// voting already holds a submission under the dialog's voter name, the
// "Aktualne wyniki" section is pulled right away instead of only after a send.

const ACCOUNT = { username: 'ola.n', pin: '1234', displayName: 'Ola Nowak' };
const KEY = 'v1,v2,v3';

/** A stub fetch answering one status/body and remembering its calls. */
function stubFetch(status, body, calls = []) {
  const impl = async (url, options) => {
    calls.push({ url, options });
    return { ok: status >= 200 && status < 300, status, json: async () => body };
  };
  impl.calls = calls;
  return impl;
}

/** A history payload with `count` submissions of this voter. */
function history(count) {
  return {
    voter: 'Ola Nowak',
    count,
    submissions: Array.from({ length: count }, (_, index) => ({
      id: `sub-${index + 1}`,
      createdAt: '2026-11-29T21:15:00Z',
      ranked: [],
    })),
  };
}

/** Collects the loadTotals calls of one pullOwnTotals run. */
function totalsSpy() {
  const calls = [];
  const loadTotals = () => calls.push('totals');
  loadTotals.calls = calls;
  return loadTotals;
}

test('voterHistoryUrl points at one voter of one voting', () => {
  assert.equal(voterHistoryUrl(KEY, 'Ola Nowak'), '/api/votings/v1%2Cv2%2Cv3/voters/Ola%20Nowak');
  assert.equal(
    voterHistoryUrl(KEY, 'Ala', 'http://localhost:8080/'),
    'http://localhost:8080/api/votings/v1%2Cv2%2Cv3/voters/Ala',
  );
  // No key or name must never build a half URL that hits another endpoint.
  assert.equal(voterHistoryUrl(null, null), '/api/votings//voters/');
});

test('fetchVoterHistory never throws', async () => {
  const ok = await fetchVoterHistory(stubFetch(200, history(1)), '/api/votings/k/voters/Ala');
  assert.equal(ok.ok, true);
  assert.equal(ok.data.count, 1);

  const missing = await fetchVoterHistory(stubFetch(404, { error: 'not found' }), '/api/votings/k/voters/Ala');
  assert.deepEqual(missing, { ok: false, data: null });

  const down = await fetchVoterHistory(async () => {
    throw new Error('connection refused');
  }, '/api/votings/k/voters/Ala');
  assert.deepEqual(down, { ok: false, data: null });
});

test('historyHasSubmission reads either half of the payload', () => {
  assert.equal(historyHasSubmission(history(2)), true);
  assert.equal(historyHasSubmission({ count: 1, submissions: [] }), true);
  assert.equal(historyHasSubmission({ count: 0, submissions: [] }), false);
  assert.equal(historyHasSubmission({ voter: 'Ala' }), false);
  assert.equal(historyHasSubmission(null), false);
});

test('a logged-in tab with a submission pulls the standings on open', async () => {
  const calls = [];
  const loadTotals = totalsSpy();
  const sent = await pullOwnTotals({
    account: ACCOUNT,
    voter: 'Ola Nowak',
    fetchImpl: stubFetch(200, history(1), calls),
    url: voterHistoryUrl(KEY, 'Ola Nowak'),
    loadTotals,
  });

  assert.equal(sent, true);
  assert.deepEqual(loadTotals.calls, ['totals']);
  assert.equal(calls.length, 1);
  assert.equal(calls[0].url, '/api/votings/v1%2Cv2%2Cv3/voters/Ola%20Nowak');
  assert.equal(calls[0].options.method, undefined, 'the history lookup must stay a GET');
});

test('a logged-in tab that has not voted here gets no chart', async () => {
  const calls = [];
  const loadTotals = totalsSpy();
  const sent = await pullOwnTotals({
    account: ACCOUNT,
    voter: 'Ola Nowak',
    fetchImpl: stubFetch(200, history(0), calls),
    url: voterHistoryUrl(KEY, 'Ola Nowak'),
    loadTotals,
  });

  assert.equal(sent, false);
  // The lookup happened (that is how we know), but the dialog stays untouched.
  assert.equal(calls.length, 1);
  assert.deepEqual(loadTotals.calls, []);
});

test('an anonymous tab never asks the server for its history', async () => {
  const calls = [];
  const loadTotals = totalsSpy();
  const sent = await pullOwnTotals({
    account: null,
    voter: 'Ola Nowak',
    fetchImpl: stubFetch(200, history(1), calls),
    url: voterHistoryUrl(KEY, 'Ola Nowak'),
    loadTotals,
  });

  assert.equal(sent, false);
  assert.equal(calls.length, 0, 'an anonymous open must not fetch anything');
  assert.deepEqual(loadTotals.calls, []);
});

test('a dialog closed before the history answer loads no totals', async () => {
  const loadTotals = totalsSpy();
  let current = true;
  const sent = await pullOwnTotals({
    account: ACCOUNT,
    voter: 'Ola Nowak',
    fetchImpl: async () => {
      // The voter closes the dialog while the answer travels back.
      current = false;
      return { ok: true, status: 200, json: async () => history(3) };
    },
    url: voterHistoryUrl(KEY, 'Ola Nowak'),
    isCurrent: () => current,
    loadTotals,
  });

  assert.equal(sent, false);
  assert.deepEqual(loadTotals.calls, [], 'a stale answer must not pull the standings');
});

test('an empty voter name, a refused lookup and a broken body all stay silent', async () => {
  const loadTotals = totalsSpy();

  const noName = await pullOwnTotals({
    account: ACCOUNT,
    voter: '   ',
    fetchImpl: stubFetch(200, history(1)),
    url: voterHistoryUrl(KEY, '   '),
    loadTotals,
  });
  assert.equal(noName, false);

  const refused = await pullOwnTotals({
    account: ACCOUNT,
    voter: 'Ola Nowak',
    fetchImpl: stubFetch(500, {}),
    url: voterHistoryUrl(KEY, 'Ola Nowak'),
    loadTotals,
  });
  assert.equal(refused, false);

  const broken = await pullOwnTotals({
    account: ACCOUNT,
    voter: 'Ola Nowak',
    fetchImpl: stubFetch(200, null),
    url: voterHistoryUrl(KEY, 'Ola Nowak'),
    loadTotals,
  });
  assert.equal(broken, false);

  assert.deepEqual(loadTotals.calls, []);
});

test('app.js wires the open-time pull to the existing totals and history helpers', async () => {
  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');

  // The dialog asks on open, with the voter name it was opened with.
  const open = app.match(/function openSendDialog\(\) \{([\s\S]*?)\n\}/);
  assert.ok(open, 'app.js has no openSendDialog');
  assert.match(open[1], /loadOwnTotals\(\);/);
  // A reopen invalidates the answer of the previous open.
  assert.match(open[1], /sendEls\.ownVotesRequest \+= 1/);

  // A closed dialog drops the answer instead of rendering it.
  const close = app.match(/function closeSendDialog\(\) \{([\s\S]*?)\n\}/);
  assert.ok(close, 'app.js has no closeSendDialog');
  assert.match(close[1], /sendEls\.ownVotesRequest \+= 1/);

  // The check reuses the pure helper, the history URL and the totals flow.
  const own = app.match(/async function loadOwnTotals\(\) \{([\s\S]*?)\n\}/);
  assert.ok(own, 'app.js has no loadOwnTotals');
  assert.match(own[1], /pullOwnTotals\(\{/);
  assert.match(own[1], /account: ui\.account,/);
  assert.match(own[1], /url: voterHistoryUrl\(votingKey\(\), voter\.trim\(\), ui\.apiBase\)/);
  assert.match(own[1], /isCurrent: \(\) => request === sendEls\.ownVotesRequest/);
  assert.match(own[1], /loadTotals,/);
  // "Pokaż historię" goes through the very same URL + fetch helpers.
  assert.match(app, /fetchVoterHistory\(fetch, voterHistoryUrl\(votingKey\(\), voter, ui\.apiBase\)\)/);
  // The standings are only ever rendered by the existing flow.
  assert.equal((app.match(/function renderTotals\(/g) ?? []).length, 1);
  assert.equal((app.match(/totalsSectionMarkup\(\{/g) ?? []).length, 1);
});
