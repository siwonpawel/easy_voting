import test from 'node:test';
import assert from 'node:assert/strict';

import { oembedUrl, parseOembed, resolveMetadata } from '../js/logic/metadata.js';
import { formatResults, songLabel } from '../js/logic/results.js';

const A = 'dQw4w9WgXcQ';
const B = 'abcdEFGH123';

test('manual metadata takes precedence over fetched metadata', () => {
  assert.deepEqual(
    resolveMetadata(A, { artist: 'My Artist', title: 'My Title' }, { artist: 'Fetched', title: 'Fetched' }),
    { artist: 'My Artist', title: 'My Title' },
  );
});

test('manual and fetched metadata merge field by field', () => {
  assert.deepEqual(
    resolveMetadata(A, { title: 'My Title' }, { artist: 'Channel', title: 'Fetched' }),
    { artist: 'Channel', title: 'My Title' },
  );
});

test('the video ID is the placeholder when nothing is known', () => {
  assert.deepEqual(resolveMetadata(A, null, null), { artist: A, title: A });
  assert.deepEqual(resolveMetadata(A, {}, {}), { artist: A, title: A });
  assert.deepEqual(resolveMetadata(A, { artist: '   ' }, { title: '  ' }), { artist: A, title: A });
});

test('oembedUrl points at the key-less public endpoint', () => {
  const url = oembedUrl(A);
  assert.ok(url.startsWith('https://www.youtube.com/oembed?'));
  assert.ok(url.includes(encodeURIComponent(`https://www.youtube.com/watch?v=${A}`)));
  assert.ok(url.endsWith('&format=json'));
});

test('parseOembed normalises usable responses and rejects junk', () => {
  assert.deepEqual(parseOembed({ author_name: ' Channel ', title: ' Song ' }), {
    artist: 'Channel',
    title: 'Song',
  });
  assert.equal(parseOembed(null), null);
  assert.equal(parseOembed('nope'), null);
  assert.equal(parseOembed({}), null);
  assert.equal(parseOembed({ author_name: '', title: '' }), null);
});

test('formatResults renders numbered points and YouTube links', () => {
  const text = formatResults(
    [
      { id: A, artist: 'Artist A', title: 'Song A', points: 12 },
      { id: B, artist: 'Artist B', title: 'Song B', points: 10 },
    ],
    [],
  );
  assert.equal(
    text,
    [
      'Moje wyniki głosowania',
      `1. 12 pkt — Artist A – Song A (https://youtu.be/${A})`,
      `2. 10 pkt — Artist B – Song B (https://youtu.be/${B})`,
    ].join('\n'),
  );
});

test('formatResults appends unranked songs with 0 pts', () => {
  const text = formatResults(
    [{ id: A, artist: 'Artist A', title: 'Song A', points: 12 }],
    [{ id: B, artist: 'Artist B', title: 'Song B' }],
  );
  assert.equal(
    text,
    [
      'Moje wyniki głosowania',
      `1. 12 pkt — Artist A – Song A (https://youtu.be/${A})`,
      '',
      'Nierankingowane',
      `- 0 pkt — Artist B – Song B (https://youtu.be/${B})`,
    ].join('\n'),
  );
});

test('formatResults handles an empty ranking', () => {
  const text = formatResults([], [{ id: A, artist: 'Artist A', title: 'Song A' }]);
  assert.equal(text, ['Moje wyniki głosowania', '', 'Nierankingowane', `- 0 pkt — Artist A – Song A (https://youtu.be/${A})`].join('\n'));
});

// songLabel labels the votes the API serves from song_votes: the submitter's
// own artist/title are no longer stored, so the label comes from the voting's
// catalog and falls back to the video id when no catalog row knows the song.

test('songLabel prefers country, year, artist and title when all are known', () => {
  assert.equal(
    songLabel({ id: A, country: 'Polska', year: 2025, artist: 'Justyna', title: 'GAJA' }),
    'Polska 2025 — Justyna – GAJA',
  );
});

test('songLabel falls back to artist – title without a country/year', () => {
  assert.equal(songLabel({ id: A, artist: 'Artist A', title: 'Song A' }), 'Artist A – Song A');
  assert.equal(
    songLabel({ id: A, country: 'Polska', artist: 'Artist A', title: 'Song A' }),
    'Artist A – Song A',
  );
});

test('songLabel falls back to the video id when nothing is known', () => {
  assert.equal(songLabel({ id: A }), A);
  assert.equal(songLabel({}), '');
  assert.equal(songLabel(null), '');
  // The metadata placeholder (artist and title both the id) is not a name.
  assert.equal(songLabel({ id: A, artist: A, title: A }), A);
});

test('songLabel ignores a year without a country and vice versa', () => {
  assert.equal(songLabel({ id: A, year: 2025, artist: 'A', title: 'T' }), 'A – T');
  assert.equal(songLabel({ id: A, country: 'Polska', year: 0, artist: 'A', title: 'T' }), 'A – T');
});

// The "Wyślij wyniki" dialog used to echo the whole ranking as a read-only
// textarea. Votes are stored per song now, so the review is a per-song list
// and the plain-text form is only a fold away.

test('the send dialog reviews the votes as a list, not as a wall of text', async () => {
  const { readFile } = await import('node:fs/promises');
  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');
  assert.match(app, /<ul id="send-review" class="send-history-list"><\/ul>/);
  assert.match(app, /<details class="send-raw">/);
  assert.match(app, /function renderSendReview\(\)/);
  assert.match(app, /sendEls\.review\.innerHTML = ranked \+ rest/);
  // Labels of the served votes come from songLabel, never from an echo.
  assert.match(app, /import \{ formatResults, songLabel \} from '\.\/logic\/results\.js'/);
  assert.match(app, /esc\(songLabel\(song \?\? \{\}\)\)/);
});

test('the send dialog still offers the plain-text form for copying', async () => {
  const { readFile } = await import('node:fs/promises');
  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');
  assert.match(app, /<textarea id="send-text" readonly rows="10" spellcheck="false"><\/textarea>/);
  assert.match(app, /sendEls\.text\.value = buildResultsText\(\)/);
});

// "Newest wins": the send dialog tells the voter that a repeated send replaces
// their earlier vote, and the success line distinguishes the two cases.

test('the send dialog announces the replace-on-resend rule and the update result', async () => {
  const { readFile } = await import('node:fs/promises');
  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');
  assert.match(app, /Wysyłając ponownie pod tym samym imieniem, zastąpisz swój poprzedni głos\./);
  assert.match(app, /updated = data\.updated === true/);
  assert.match(app, /'Głos zaktualizowany — poprzednie głosy z tym imieniem zostały zastąpione\.'/);
  assert.match(app, /'Głos zapisany\. Dziękujemy za głos!'/);
});
