import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';

// The ranking panel's layout: "Wyślij wyniki" is the panel's own action (top
// right, where the ranking it sends is), and the points scale is a footnote
// under the list, right-aligned.

test('index.html puts the send slot in the ranking head and the scale under the list', async () => {
  const html = await readFile(new URL('../index.html', import.meta.url), 'utf8');

  const panel = html.match(/<section class="panel ranking-panel"[\s\S]*?\n        <\/section>/);
  assert.ok(panel, 'the page has no .ranking-panel');
  const source = panel[0];

  // The action slot sits in the panel head, next to the title and the count.
  const head = source.match(/<div class="panel-head">([\s\S]*?)\n          <\/div>/);
  assert.ok(head, 'the ranking panel has no .panel-head');
  assert.match(head[1], /id="ranking-title"/);
  assert.match(head[1], /id="ranking-summary"/);
  // The row holds the panel's own actions: clearing this ranking, plus the send
  // slot app.js fills once a backend answered.
  assert.match(
    head[1],
    /<div class="ranking-actions" id="ranking-actions">\s*<button class="btn btn-ghost btn-danger" id="reset-btn"/,
  );
  assert.ok(!head[1].includes('send-results-btn'), 'the send button is hard-coded instead of added');

  // The scale left the head and now follows the list.
  assert.ok(!head[1].includes('points-note'), 'the points scale is still in the panel head');
  assert.match(
    source,
    /<ol id="ranking-list"[\s\S]*?<\/ol>\s*<p class="points-note" id="points-note">\s*Klasyczna skala/,
  );
});

test('app.js appends the send button to that slot instead of the header', async () => {
  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');
  assert.match(app, /rankingActions: \$\('#ranking-actions'\)/);
  assert.match(app, /els\.rankingActions\?\.append\(button\)/);
  assert.match(app, /button\.className = 'btn btn-primary'/);
  // The header keeps its own controls only.
  assert.ok(!app.includes('els.resetBtn.before(button)'), 'the send button still goes into the header');
});

test('the points scale reads bottom-right, the action stays top-right', async () => {
  const css = await readFile(new URL('../css/styles.css', import.meta.url), 'utf8');
  assert.match(css, /\.ranking-actions \{[^}]*display: flex;[^}]*flex: 0 0 auto;/);
  assert.match(css, /\.ranking-actions:empty \{\s*display: none;/);
  // The head already spreads its children apart, so the slot lands on the right.
  assert.match(css, /\.panel-head \{[^}]*justify-content: space-between;/);
  assert.match(css, /\.ranking-panel \.points-note \{[^}]*text-align: right;/);
});
