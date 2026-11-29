import test from 'node:test';
import assert from 'node:assert/strict';

import {
  DRAFT_PREFIX,
  createDraft,
  deserializeDraft,
  draftKey,
  serializeDraft,
} from '../js/logic/draft.js';

const A = 'dQw4w9WgXcQ';
const B = 'abcdEFGH123';
const C = 'kJQP7kiw5Fk';
const D = 'zyxwVUTS987';

test('draftKey is independent of order and duplicates', () => {
  assert.equal(draftKey([A, B, C]), draftKey([C, A, B]));
  assert.equal(draftKey([A, B, C]), draftKey([B, B, A, C, A]));
  assert.equal(draftKey([A]), draftKey([A, A]));
});

test('different ID sets produce independent keys', () => {
  assert.notEqual(draftKey([A, B]), draftKey([A, B, C]));
  assert.notEqual(draftKey([A, B]), draftKey([A, C]));
  assert.notEqual(draftKey([A]), draftKey([B]));
});

test('draftKey has a stable prefix and sorted content', () => {
  assert.equal(draftKey([B, A]), `${DRAFT_PREFIX}${[A, B].sort().join(',')}`);
  assert.ok(draftKey([A]).startsWith(DRAFT_PREFIX));
});

test('createDraft puts every unique song in the sandbox and ranks none', () => {
  assert.deepEqual(createDraft([A, B, A]), {
    ranked: [],
    sandbox: [A, B],
    metadata: {},
  });
});

test('serializeDraft/deserializeDraft round-trips a draft', () => {
  const draft = {
    ranked: [C, A],
    sandbox: [B, D],
    metadata: {
      [A]: { artist: 'Artist A', title: 'Title A' },
      [B]: { title: 'Only a title' },
    },
  };
  const restored = deserializeDraft(serializeDraft(draft), [A, B, C, D]);
  assert.deepEqual(restored, draft);
});

test('serialization is stable enough to round-trip twice', () => {
  const draft = {
    ranked: [B],
    sandbox: [A, C],
    metadata: { [C]: { artist: 'C', title: 'Song C' } },
  };
  const first = serializeDraft(draft);
  const restored = deserializeDraft(first, [A, B, C]);
  assert.equal(serializeDraft(restored), first);
});

test('deserializeDraft rejects unreadable payloads', () => {
  assert.equal(deserializeDraft('', [A]), null);
  assert.equal(deserializeDraft('not json', [A]), null);
  assert.equal(deserializeDraft('null', [A]), null);
  assert.equal(deserializeDraft('[]', [A]), null);
  assert.equal(deserializeDraft('42', [A]), null);
});

test('deserializeDraft drops unknown and duplicate IDs', () => {
  const payload = JSON.stringify({
    ranked: [A, 'unknownID123', A, B],
    sandbox: [B, C, 'unknownID123'],
    metadata: {},
  });
  assert.deepEqual(deserializeDraft(payload, [A, B, C]), {
    ranked: [A, B],
    sandbox: [C],
    metadata: {},
  });
});

test('deserializeDraft appends IDs missing from an older draft to the sandbox', () => {
  const payload = JSON.stringify({ ranked: [A], sandbox: [B], metadata: {} });
  assert.deepEqual(deserializeDraft(payload, [A, B, C, D]), {
    ranked: [A],
    sandbox: [B, C, D],
    metadata: {},
  });
});

test('deserializeDraft keeps only metadata for known songs and trims values', () => {
  const payload = JSON.stringify({
    ranked: [],
    sandbox: [A, B],
    metadata: {
      [A]: { artist: '  Artist A  ', title: '  Title A  ' },
      [B]: { artist: '   ', title: '' },
      unknownID123: { artist: 'Ghost', title: 'Ghost' },
      [C]: { artist: 'Not in voting', title: 'Nope' },
    },
  });
  assert.deepEqual(deserializeDraft(payload, [A, B]), {
    ranked: [],
    sandbox: [A, B],
    metadata: { [A]: { artist: 'Artist A', title: 'Title A' } },
  });
});

test('deserializeDraft tolerates missing or malformed fields', () => {
  const payload = JSON.stringify({ ranked: 'nope', sandbox: null, metadata: 'nope' });
  assert.deepEqual(deserializeDraft(payload, [A, B]), {
    ranked: [],
    sandbox: [A, B],
    metadata: {},
  });
});
