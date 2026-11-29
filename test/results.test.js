import test from 'node:test';
import assert from 'node:assert/strict';

import { oembedUrl, parseOembed, resolveMetadata } from '../js/logic/metadata.js';
import { formatResults } from '../js/logic/results.js';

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
      'Moje wyniki głosowania na Eurowizję',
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
      'Moje wyniki głosowania na Eurowizję',
      `1. 12 pkt — Artist A – Song A (https://youtu.be/${A})`,
      '',
      'Nierankingowane',
      `- 0 pkt — Artist B – Song B (https://youtu.be/${B})`,
    ].join('\n'),
  );
});

test('formatResults handles an empty ranking', () => {
  const text = formatResults([], [{ id: A, artist: 'Artist A', title: 'Song A' }]);
  assert.equal(text, ['Moje wyniki głosowania na Eurowizję', '', 'Nierankingowane', `- 0 pkt — Artist A – Song A (https://youtu.be/${A})`].join('\n'));
});
