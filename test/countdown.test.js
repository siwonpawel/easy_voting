import test from 'node:test';
import assert from 'node:assert/strict';

import {
  fetchVotingMeta,
  formatRemainingTime,
  votingMetaUrl,
} from '../js/logic/votings.js';

// The send dialog's countdown: it asks `GET /api/votings/{key}` how long the
// voting still runs and re-formats the deadline every second. Everything here
// is DOM-free, like the app's other logic modules.

/** A stub fetch answering with the given body (or failing). */
function stubFetch(body, { ok = true } = {}) {
  return async () => ({
    ok,
    json: async () => body,
  });
}

/** A moment `seconds` in the future, as an RFC3339 deadline. */
function inSeconds(seconds) {
  return new Date(Date.now() + seconds * 1000).toISOString();
}

test('votingMetaUrl addresses one voting on the chosen base', () => {
  assert.equal(votingMetaUrl('aaaa,bbbb'), '/api/votings/aaaa%2Cbbbb');
  assert.equal(
    votingMetaUrl('aaaa,bbbb', 'http://localhost:8080'),
    'http://localhost:8080/api/votings/aaaa%2Cbbbb',
  );
  // A trailing slash must not double up.
  assert.equal(
    votingMetaUrl('aaaa', 'https://vote.example.com/'),
    'https://vote.example.com/api/votings/aaaa',
  );
});

test('formatRemainingTime counts days and hours while more than a day is left', () => {
  const now = new Date('2026-01-01T12:00:00Z');
  // 3 days, 4 hours, 12 minutes (seconds round up to 30 of the 30th second).
  const text = formatRemainingTime('2026-01-04T16:12:00Z', now);
  assert.equal(text, 'Głosowanie kończy się za 3 d 04 godz. 12 min 00 s');
});

test('formatRemainingTime uses hours and minutes under a day', () => {
  const now = new Date('2026-01-01T12:00:00Z');
  assert.equal(
    formatRemainingTime('2026-01-01T15:30:10Z', now),
    'Głosowanie kończy się za 03 godz. 30 min 10 s',
  );
  // Exactly one hour still shows hours.
  assert.equal(
    formatRemainingTime('2026-01-01T13:00:00Z', now),
    'Głosowanie kończy się za 01 godz. 00 min 00 s',
  );
});

test('formatRemainingTime shows minutes and seconds under an hour', () => {
  const now = new Date('2026-01-01T12:00:00Z');
  assert.equal(
    formatRemainingTime('2026-01-01T12:12:30Z', now),
    'Głosowanie kończy się za 12 min 30 s',
  );
});

test('formatRemainingTime shows seconds alone in the last minute', () => {
  const now = new Date('2026-01-01T12:00:00Z');
  assert.equal(formatRemainingTime('2026-01-01T12:00:45Z', now), 'Głosowanie kończy się za 45 s');
  // The last moment before the deadline still reads one second, never zero.
  assert.equal(formatRemainingTime('2026-01-01T12:00:00.200Z', now), 'Głosowanie kończy się za 01 s');
});

test('formatRemainingTime is empty without a usable or future deadline', () => {
  const now = new Date('2026-01-01T12:00:00Z');
  assert.equal(formatRemainingTime(null, now), '');
  assert.equal(formatRemainingTime(undefined, now), '');
  assert.equal(formatRemainingTime('', now), '');
  assert.equal(formatRemainingTime('not a date', now), '');
  // A passed deadline has nothing left to count down.
  assert.equal(formatRemainingTime('2026-01-01T11:59:00Z', now), '');
  assert.equal(formatRemainingTime('2026-01-01T12:00:00Z', now), '');
});

test('formatRemainingTime parses the deadline as the instant it is', () => {
  // The same moment written in two offsets counts down identically: the
  // browser's own timezone is irrelevant to the remaining time.
  const now = new Date('2026-01-01T12:00:00Z');
  assert.equal(
    formatRemainingTime('2026-01-01T18:12:30+05:00', now),
    formatRemainingTime('2026-01-01T13:12:30Z', now),
  );
});

test('fetchVotingMeta reads the started flag and the deadline', async () => {
  const deadline = inSeconds(3600);
  const meta = await fetchVotingMeta(stubFetch({ started: true, deadline }), '/api/votings/aaaa');
  assert.deepEqual(meta, { ok: true, started: true, deadline });

  // No deadline (the voting never closes) keeps it null.
  const open = await fetchVotingMeta(stubFetch({ started: true, deadline: null }), '/x');
  assert.deepEqual(open, { ok: true, started: true, deadline: null });

  // A voting that has not started yet is still a usable answer.
  const later = await fetchVotingMeta(stubFetch({ started: false, deadline: null }), '/x');
  assert.deepEqual(later, { ok: true, started: false, deadline: null });
});

test('fetchVotingMeta stays quiet when the backend fails', async () => {
  const notFound = await fetchVotingMeta(stubFetch({ error: 'not found' }, { ok: false }), '/x');
  assert.deepEqual(notFound, { ok: false, started: false, deadline: null });

  const broken = await fetchVotingMeta(async () => {
    throw new Error('offline');
  }, '/x');
  assert.deepEqual(broken, { ok: false, started: false, deadline: null });

  const garbage = await fetchVotingMeta(stubFetch({ started: 'yes', deadline: 42 }), '/x');
  assert.deepEqual(garbage, { ok: true, started: false, deadline: null });
});

test('app.js wires the dialog countdown and stops its interval on close', async () => {
  const { readFile } = await import('node:fs/promises');
  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');

  // The line lives in the dialog, right under the note, muted and hidden.
  assert.match(app, /<p id="send-note" class="muted"><\/p>\s*\n\s*<p id="send-countdown" class="send-countdown hint"[^>]*hidden><\/p>/);

  // Opening the dialog asks the metadata endpoint for the deadline …
  const open = app.slice(app.indexOf('function openSendDialog'), app.indexOf('function closeSendDialog'));
  assert.match(open, /loadDeadlineCountdown\(\);/);
  const loader = app.slice(
    app.indexOf('async function loadDeadlineCountdown'),
    app.indexOf('function renderDeadlineCountdown'),
  );
  assert.match(loader, /fetchVotingMeta\(fetch, votingMetaUrl\(votingKey\(\), ui\.apiBase\)\)/);
  assert.match(loader, /setInterval\(renderDeadlineCountdown, 1000\)/);

  // … and closing it drops the timer instead of leaving it ticking.
  const close = app.slice(app.indexOf('function closeSendDialog'), app.indexOf('async function loadDeadlineCountdown'));
  assert.match(close, /stopDeadlineCountdown\(\);/);
  const stop = app.slice(
    app.indexOf('function stopDeadlineCountdown'),
    app.indexOf('function accountEnabled'),
  );
  assert.match(stop, /window\.clearInterval\(sendEls\.countdownTimer\)/);
  assert.match(stop, /sendEls\.countdownTimer = 0;/);
});
