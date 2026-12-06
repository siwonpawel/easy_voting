import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';

import {
  DRAG_HINT_LIMIT,
  DRAG_HINT_STORAGE_KEY,
  LEGACY_DRAG_HINT_STORAGE_KEY,
  dragHintCount,
  dragHintSeen,
  dragHintSongId,
  markDragHintSeen,
  recordCompletedDrag,
} from '../js/logic/draghint.js';
import { DRAG_HANDLE_FIRST_HINT, DRAG_HANDLE_HINT } from '../js/logic/songcard.js';

// Owner request: the grip's tooltip must not wait for a hover. The first card
// shows its bubble from the start, through the voter's first drag, and it goes
// away for good after the second completed drag (or at once on a click/tap on
// the grip) — remembered per browser as a counter.

const APP = new URL('../js/app.js', import.meta.url);
const CSS = new URL('../css/styles.css', import.meta.url);

/** A minimal Storage stand-in (localStorage in the browser). */
function fakeStorage(initial = {}) {
  const data = new Map(Object.entries(initial));
  return {
    getItem: (key) => (data.has(key) ? data.get(key) : null),
    setItem: (key, value) => data.set(key, String(value)),
    removeItem: (key) => data.delete(key),
    dump: () => Object.fromEntries(data),
  };
}

/** A storage that refuses everything, like a browser in private mode. */
function throwingStorage() {
  return {
    getItem: () => {
      throw new Error('blocked');
    },
    setItem: () => {
      throw new Error('blocked');
    },
  };
}

/** One completed drag on a browser whose page holds `count` drags. */
function drag(storage) {
  return recordCompletedDrag(storage, dragHintCount(storage));
}

/** The source of one top-level function of app.js. */
async function functionSource(name) {
  const app = await readFile(APP, 'utf8');
  const start = app.indexOf(`function ${name}(`);
  assert.notEqual(start, -1, `app.js has no function ${name}`);
  const end = app.indexOf('\n}\n', start);
  return app.slice(start, end === -1 ? undefined : end);
}

test('the counter lives under the app storage prefix and reads as zero by default', () => {
  assert.equal(DRAG_HINT_STORAGE_KEY, 'easy-voting:drags');
  assert.equal(DRAG_HINT_LIMIT, 2);
  assert.equal(dragHintCount(fakeStorage()), 0);
  assert.equal(dragHintSeen(fakeStorage()), false);
  // Anything that is not a positive whole number reads as "nothing dragged yet".
  for (const value of ['nonsense', '', '0', '-1', '1.5', 'null', undefined]) {
    assert.equal(dragHintCount(fakeStorage({ [DRAG_HINT_STORAGE_KEY]: value })), 0, `${value}`);
  }
});

test('a count above the threshold reads as the threshold: every larger value means the same', () => {
  assert.equal(dragHintCount(fakeStorage({ [DRAG_HINT_STORAGE_KEY]: '2' })), 2);
  assert.equal(dragHintCount(fakeStorage({ [DRAG_HINT_STORAGE_KEY]: '7' })), DRAG_HINT_LIMIT);
  assert.equal(dragHintCount(fakeStorage({ [DRAG_HINT_STORAGE_KEY]: '1' })), 1);
});

test('the old boolean flag migrates to a dismissed browser', () => {
  assert.equal(LEGACY_DRAG_HINT_STORAGE_KEY, 'easy-voting:seen-drag');
  // A returning voter who answered the invitation under the old model: the
  // counter never existed for them, so the flag alone ends the invitation.
  const legacy = fakeStorage({ [LEGACY_DRAG_HINT_STORAGE_KEY]: '1' });
  assert.equal(dragHintCount(legacy), DRAG_HINT_LIMIT);
  assert.equal(dragHintSeen(legacy), true);
  // The old flag wins even when the counter says otherwise, and any other old
  // value (or none) reads as "never answered".
  assert.equal(
    dragHintCount(fakeStorage({ [LEGACY_DRAG_HINT_STORAGE_KEY]: '1', [DRAG_HINT_STORAGE_KEY]: '0' })),
    DRAG_HINT_LIMIT,
  );
  assert.equal(dragHintCount(fakeStorage({ [LEGACY_DRAG_HINT_STORAGE_KEY]: 'true' })), 0);
  assert.equal(dragHintSeen(fakeStorage({ [LEGACY_DRAG_HINT_STORAGE_KEY]: 'true' })), false);
});

test('the invitation survives the first drag and ends on the second', () => {
  const storage = fakeStorage();
  assert.equal(dragHintSeen(storage), false);

  assert.equal(drag(storage), 1);
  assert.equal(dragHintCount(storage), 1);
  // One drag is not enough: the bubble is still eligible for the next render.
  assert.equal(dragHintSeen(storage), false);

  assert.equal(drag(storage), 2);
  assert.equal(dragHintCount(storage), DRAG_HINT_LIMIT);
  assert.equal(dragHintSeen(storage), true);

  // Dragging more never grows past the threshold, and never brings it back.
  assert.equal(drag(storage), DRAG_HINT_LIMIT);
  assert.equal(dragHintSeen(storage), true);
  assert.equal(storage.dump()[DRAG_HINT_STORAGE_KEY], String(DRAG_HINT_LIMIT));
});

test('the counter survives a reload, and one drag is not an answer after it', () => {
  const storage = fakeStorage();
  drag(storage);
  // A reload builds a new view of the same browser storage.
  const reloaded = fakeStorage(storage.dump());
  assert.equal(dragHintCount(reloaded), 1);
  assert.equal(dragHintSeen(reloaded), false, 'the invitation came back after one drag');

  drag(reloaded);
  assert.equal(dragHintSeen(fakeStorage(reloaded.dump())), true, 'the second drag did not stick');
});

test('a click or tap answers it outright, at the threshold', () => {
  const storage = fakeStorage();
  drag(storage);
  assert.equal(dragHintSeen(storage), false);
  assert.equal(markDragHintSeen(storage), true);
  assert.equal(dragHintCount(storage), DRAG_HINT_LIMIT);
  assert.equal(dragHintSeen(storage), true);
  // Idempotent: answering again stays at the threshold.
  assert.equal(markDragHintSeen(storage), true);
  assert.equal(dragHintCount(storage), DRAG_HINT_LIMIT);
});

test('blocked or missing storage means "nothing dragged yet", never an exception', () => {
  for (const storage of [null, undefined, {}, throwingStorage()]) {
    assert.equal(dragHintCount(storage), 0);
    assert.equal(dragHintSeen(storage), false);
    assert.equal(markDragHintSeen(storage), false);
  }
  // The in-memory count still advances, so the bubble ends for this page even
  // when storage refuses the write.
  assert.equal(recordCompletedDrag(null, 0), 1);
  assert.equal(recordCompletedDrag(null, 1), DRAG_HINT_LIMIT);
  assert.equal(recordCompletedDrag(throwingStorage(), 1), DRAG_HINT_LIMIT);
});

test('the first queue card carries the invitation', () => {
  assert.equal(dragHintSongId(['a', 'b', 'c'], ['d']), 'a');
  // The queue wins even when the ranking already has rows.
  assert.equal(dragHintSongId(['a'], ['b', 'c']), 'a');
});

test('with an empty queue the first ranking row carries it', () => {
  assert.equal(dragHintSongId([], ['b', 'c']), 'b');
  assert.equal(dragHintSongId(undefined, ['b']), 'b');
});

test('with nothing to drag there is no invitation', () => {
  assert.equal(dragHintSongId([], []), null);
  assert.equal(dragHintSongId(undefined, undefined), null);
  assert.equal(dragHintSongId(null, null), null);
  assert.equal(dragHintSongId(['', '  '], null), null);
  assert.equal(dragHintSongId([1, 2], [{}, {}]), null);
});

test('app.js reads the counter once and stops showing the bubble at the threshold', async () => {
  const app = await readFile(APP, 'utf8');
  assert.match(
    app,
    /import \{\s*DRAG_HINT_LIMIT,\s*dragHintCount,\s*dragHintSongId,\s*markDragHintSeen,\s*recordCompletedDrag,\s*\} from '\.\/logic\/draghint\.js';/,
  );
  assert.match(app, /ui\.dragHintCount = dragHintCount\(safeLocalStorage\(\)\);/);
  assert.match(app, /function safeLocalStorage\(\) \{\s*try \{\s*return window\.localStorage;/);

  const apply = await functionSource('applyDragHint');
  assert.match(apply, /if \(ui\.dragHintCount >= DRAG_HINT_LIMIT\) return;/);
  assert.match(apply, /const id = dragHintSongId\(state\.sandbox, state\.ranked\);/);
  // One grip at a time: the previous mark is cleared first, so a re-render
  // never leaves two bubbles floating — and the first drag re-attaches it to
  // the card that is first now.
  assert.match(apply, /classList\.remove\('is-hinted'\)/);
  assert.match(apply, /classList\.add\('is-hinted'\)/);
});

test('the invitation is applied after both lists render', async () => {
  const body = await functionSource('render');
  const ranking = body.indexOf('renderRanking();');
  const sandbox = body.indexOf('renderSandbox();');
  const hint = body.indexOf('applyDragHint();');
  assert.ok(ranking !== -1 && sandbox !== -1 && hint !== -1);
  assert.ok(hint > ranking && hint > sandbox, 'applyDragHint must run after both innerHTML writes');
});

test('a completed drag counts up, re-attaches the bubble, and only ends it at the threshold', async () => {
  const body = await functionSource('recordDragHint');
  assert.match(body, /if \(ui\.dragHintCount >= DRAG_HINT_LIMIT\) return;/);
  assert.match(body, /ui\.dragHintCount = recordCompletedDrag\(safeLocalStorage\(\), ui\.dragHintCount\);/);
  // Re-applied instead of re-rendered: with the count still below the
  // threshold this is what moves the bubble to the card that is first now.
  assert.match(body, /applyDragHint\(\);/);
  assert.ok(!body.includes('render()'), 'counting a drag re-rendered the whole page');
});

test('a click or tap on a grip answers the invitation at once, in both lists', async () => {
  for (const handler of ['onSandboxClick', 'onRankingClick']) {
    const body = await functionSource(handler);
    assert.match(
      body,
      /if \(event\.target\.closest\('\.drag-handle'\)\) \{\s*dismissDragHint\(\);\s*return;/,
      `${handler} does not dismiss the bubble on a click on the grip`,
    );
  }

  // The keyboard "Dodaj do rankingu" button must not: it moves a song without
  // ever teaching the drag.
  const add = await functionSource('addToRanking');
  assert.ok(!add.includes('dismissDragHint'), 'the add button dismissed the invitation');
  assert.ok(!add.includes('recordDragHint'), 'the add button counted a drag');
  const move = await functionSource('moveRanked');
  assert.ok(!move.includes('dismissDragHint'), 'the up/down buttons dismissed the invitation');
  assert.ok(!move.includes('recordDragHint'), 'the up/down buttons counted a drag');

  // The touch path: pointerdown preventDefaults the click, so a tap is handled
  // where the pointer is released.
  const pointerUp = await functionSource('onPointerUp');
  assert.match(pointerUp, /if \(!drag\.active\) \{\s*[^}]*?dismissDragHint\(\);/s);
});

test('every completed drop counts one drag; a canceled one counts nothing', async () => {
  const rankingDrop = await functionSource('onRankingDrop');
  assert.equal(rankingDrop.split('recordDragHint()').length - 1, 2, 'a ranking drop is two branches');
  assert.ok(!rankingDrop.includes('dismissDragHint'), 'a ranking drop dismissed it outright');

  const sandboxDrop = await functionSource('onSandboxDrop');
  assert.match(
    sandboxDrop,
    /if \(state\.ranked\.includes\(id\)\) \{\s*removeFromRanking\(id\);\s*[^}]*?recordDragHint\(\);/s,
  );
  assert.ok(!sandboxDrop.includes('dismissDragHint'), 'a queue drop dismissed it outright');

  // The touch drag: a drop back on the queue, then a drop on a ranking row or
  // the end slot. A tap (no drag) still dismisses instead, and a touch drop
  // that lands nowhere counts nothing.
  const pointerUp = await functionSource('onPointerUp');
  assert.equal(pointerUp.split('recordDragHint()').length - 1, 2, 'a touch drop is two branches');
  assert.equal(pointerUp.split('dismissDragHint()').length - 1, 1, 'only the tap path dismisses');
  assert.match(pointerUp, /moveToPosition\(drag\.id, state\.ranked\.length\);\s*\}\s*recordDragHint\(\);/);

  // Cancelling is not an answer: a drag that was started and dropped nowhere,
  // or a dragend without a drop, leaves the invitation in place.
  for (const handler of ['onDragStart', 'onDragEnd', 'cleanupDrag', 'onPointerCancel', 'cleanupTouchDrag']) {
    const body = await functionSource(handler);
    assert.ok(!body.includes('dismissDragHint'), `${handler} dismissed the invitation`);
    assert.ok(!body.includes('recordDragHint'), `${handler} counted a drag`);
  }
});

test('dismissing answers it at the threshold and clears the bubble without a re-render', async () => {
  const body = await functionSource('dismissDragHint');
  assert.match(body, /if \(ui\.dragHintCount >= DRAG_HINT_LIMIT\) return;/);
  assert.match(body, /ui\.dragHintCount = DRAG_HINT_LIMIT;/);
  assert.match(body, /markDragHintSeen\(safeLocalStorage\(\)\);/);
  assert.match(body, /applyDragHint\(\);/);
  // The class is cleared in place: the ranking keeps its focus.
  assert.ok(!body.includes('render()'), 'dismissing re-rendered the whole page');
});

test('the invitation has its own words: into the ranking, not a general reorder', async () => {
  assert.equal(DRAG_HANDLE_FIRST_HINT, 'Przeciągnij i upuść w rankingu');
  // The hover tooltip keeps the text it always had; the two never share one
  // constant, so changing one cannot silently change the other.
  assert.equal(DRAG_HANDLE_HINT, 'Przeciągnij, aby zmienić kolejność');
  assert.notEqual(DRAG_HANDLE_FIRST_HINT, DRAG_HANDLE_HINT);

  const app = await readFile(APP, 'utf8');
  // The shared builder carries both texts; only CSS decides which one shows.
  assert.match(app, /data-tip="\$\{esc\(DRAG_HANDLE_HINT\)\}" data-tip-first="\$\{esc\(DRAG_HANDLE_FIRST_HINT\)\}"/);

  const css = await readFile(CSS, 'utf8');
  assert.match(css, /\.drag-handle\.is-hinted::after \{\s*content: attr\(data-tip-first\);\s*\}/);
  assert.match(css, /\.drag-handle::after \{\s*content: attr\(data-tip\);/);
});

test('the hinted grip shows the same bubble and bob as hover, with no hover', async () => {
  const css = await readFile(CSS, 'utf8');
  assert.match(
    css,
    /\.drag-handle\.is-hinted::after,\s*\.drag-handle\.is-hinted::before \{\s*opacity: 1;\s*visibility: visible;\s*translate: 0 0;\s*animation: tip-float 1\.6s ease-in-out infinite;/,
  );
  // The same bubble content and geometry as the hover state, not a second one.
  assert.match(css, /\.drag-handle::after \{\s*content: attr\(data-tip\);/);
  assert.match(css, /@keyframes tip-float \{/);
  // Hidden while its card is dragged, so the bubble never covers the ghost.
  assert.match(css, /\.song-card\.is-dragging \.drag-handle::after,/);
  assert.match(css, /\.rank-row\.is-dragging \.drag-handle::after,/);
  // The bob is switched off for a reduced-motion visitor by the global rule.
  assert.match(
    css,
    /@media \(prefers-reduced-motion: reduce\) \{\s*\*,\s*\*::before,\s*\*::after \{\s*[^}]*animation-duration: 0\.01ms !important;/s,
  );
});

test('the ranking list only reserves room for the bubble while it shows one', async () => {
  const css = await readFile(CSS, 'utf8');
  assert.match(css, /\.ranking-list\.is-hinted \{\s*padding-top: 20px;\s*\}/);
  const apply = await functionSource('applyDragHint');
  assert.match(apply, /els\.rankingList\.classList\.add\('is-hinted'\)/);
});

test('the class is added by the page, never baked into the markup: without JS no bubble', async () => {
  const app = await readFile(APP, 'utf8');
  const builder = app.slice(
    app.indexOf('function dragHandleHtml('),
    app.indexOf('\n}\n', app.indexOf('function dragHandleHtml(')),
  );
  assert.ok(!builder.includes('is-hinted'), 'dragHandleHtml hard-codes the hint class');
  assert.match(builder, /class="drag-handle"/);
});
