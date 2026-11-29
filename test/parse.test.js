import test from 'node:test';
import assert from 'node:assert/strict';

import {
  extractId,
  extractVideoIds,
  isValidId,
  parseVParam,
  parseVParamDetailed,
} from '../js/logic/parse.js';

const A = 'dQw4w9WgXcQ';
const B = 'abcdEFGH123';
const C = 'kJQP7kiw5Fk';

test('isValidId accepts exactly 11 URL-safe characters', () => {
  assert.equal(isValidId(A), true);
  assert.equal(isValidId('abcdEFGH12'), false, '10 chars');
  assert.equal(isValidId('abcdEFGH1234'), false, '12 chars');
  assert.equal(isValidId('abcdEFGH12!'), false, 'illegal character');
  assert.equal(isValidId(''), false);
  assert.equal(isValidId(null), false);
  assert.equal(isValidId(12345678901), false);
});

test('parseVParam parses comma-separated IDs in order', () => {
  assert.deepEqual(parseVParam(`${A},${B},${C}`), [A, B, C]);
});

test('parseVParam trims whitespace around entries', () => {
  assert.deepEqual(parseVParam(`  ${A} ,\t${B}\n,  ${C}  `), [A, B, C]);
});

test('parseVParam ignores empty and invalid entries', () => {
  assert.deepEqual(parseVParam(`,, ${A} ,not-an-id,,${B},toolongvalue123,`), [A, B]);
});

test('parseVParam de-duplicates with first occurrence winning', () => {
  assert.deepEqual(parseVParam(`${B},${A},${B},${C},${A}`), [B, A, C]);
});

test('parseVParam handles missing or empty input', () => {
  assert.deepEqual(parseVParam(undefined), []);
  assert.deepEqual(parseVParam(null), []);
  assert.deepEqual(parseVParam(''), []);
  assert.deepEqual(parseVParam('   '), []);
});

test('parseVParam preserves case because YouTube IDs are case-sensitive', () => {
  assert.deepEqual(parseVParam('dqw4w9wgxcq,DQW4W9WGXCQ'), ['dqw4w9wgxcq', 'DQW4W9WGXCQ']);
});

test('parseVParamDetailed reports duplicates and invalid entries', () => {
  assert.deepEqual(parseVParamDetailed(`${A},bad,${A},${B}`), {
    ids: [A, B],
    duplicates: [A],
    invalid: ['bad'],
  });
});

test('extractId accepts every FR2 URL form', () => {
  const forms = [
    `https://www.youtube.com/watch?v=${A}`,
    `https://youtube.com/watch?v=${A}`,
    `http://www.youtube.com/watch?v=${A}`,
    `https://m.youtube.com/watch?v=${A}`,
    `https://music.youtube.com/watch?v=${A}`,
    `https://youtu.be/${A}`,
    `https://www.youtu.be/${A}`,
    `https://youtube.com/shorts/${A}`,
    `https://www.youtube.com/shorts/${A}`,
    `https://youtube.com/embed/${A}`,
    `https://www.youtube.com/embed/${A}`,
    `https://m.youtube.com/shorts/${A}`,
    `https://youtube-nocookie.com/embed/${A}`,
    A,
  ];
  for (const form of forms) {
    assert.equal(extractId(form), A, form);
  }
});

test('extractId accepts URLs with extra query parameters and fragments', () => {
  const forms = [
    `https://www.youtube.com/watch?v=${A}&t=42s`,
    `https://www.youtube.com/watch?feature=share&v=${A}&list=PL123`,
    `https://www.youtube.com/watch?v=${A}#t=30`,
    `https://youtu.be/${A}?t=30`,
    `https://youtu.be/${A}?si=tracking`,
    `https://youtube.com/shorts/${A}?feature=share`,
    `https://www.youtube.com/embed/${A}?autoplay=1&start=5`,
    `https://m.youtube.com/watch?v=${A}&feature=youtu.be`,
    `youtube.com/watch?v=${A}&t=10`,
    `youtu.be/${A}?t=10`,
  ];
  for (const form of forms) {
    assert.equal(extractId(form), A, form);
  }
});

test('extractId accepts trailing slashes and the app v-token form', () => {
  assert.equal(extractId(`https://youtu.be/${A}/`), A);
  assert.equal(extractId(`https://www.youtube.com/watch/?v=${A}`), A);
  assert.equal(extractId(`?v=${A}`), A);
  assert.equal(extractId(`v=${A}`), A);
});

test('extractId rejects unknown hosts, malformed URLs and wrong ID shapes', () => {
  const bad = [
    'https://vimeo.com/123456789',
    'https://www.youtube.com/playlist?list=PL123',
    'https://www.youtube.com/watch?v=short',
    'https://youtu.be/short',
    'https://youtube.com/shorts/',
    'not a link',
    '',
  ];
  for (const value of bad) {
    assert.equal(extractId(value), null, value);
  }
});

test('extractVideoIds handles a mixed multi-line paste', () => {
  const text = `
    https://www.youtube.com/watch?v=${A}&t=1
    ${B}
    https://youtu.be/${C}?si=abc

    https://youtube.com/shorts/${A}?feature=share
    nonsense
  `;
  const result = extractVideoIds(text);
  assert.deepEqual(result.ids, [A, B, C]);
  assert.deepEqual(result.duplicates, [A]);
  assert.deepEqual(result.invalid, ['nonsense']);
});

test('extractVideoIds handles comma-separated links and IDs', () => {
  const result = extractVideoIds(`${A},https://youtu.be/${B}, ${C}`);
  assert.deepEqual(result.ids, [A, B, C]);
  assert.deepEqual(result.duplicates, []);
  assert.deepEqual(result.invalid, []);
});

test('extractVideoIds keeps commas inside a URL query string intact', () => {
  const url = `https://www.youtube.com/watch?v=${A}&list=PL1,PL2`;
  const result = extractVideoIds(url);
  assert.deepEqual(result.ids, [A]);
  assert.deepEqual(result.invalid, []);
});

test('extractVideoIds strips wrapping punctuation around pasted links', () => {
  const result = extractVideoIds(`<https://youtu.be/${A}> ("${B}")`);
  assert.deepEqual(result.ids, [A, B]);
});

test('extractVideoIds de-duplicates first occurrence wins and preserves order', () => {
  const result = extractVideoIds(`${B}\n${A}\nhttps://youtu.be/${B}\n${A}`);
  assert.deepEqual(result.ids, [B, A]);
  assert.deepEqual(result.duplicates, [B, A]);
});

test('extractVideoIds returns empty lists for empty input', () => {
  assert.deepEqual(extractVideoIds(''), { ids: [], duplicates: [], invalid: [] });
  assert.deepEqual(extractVideoIds(undefined), { ids: [], duplicates: [], invalid: [] });
});
