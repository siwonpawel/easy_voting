import test from 'node:test';
import assert from 'node:assert/strict';

import { statsPanelHref } from '../js/logic/parse.js';

// The header's "Wyniki organizatora" button is driven by statsPanelHref: a
// null result hides it (no `?c=`, or no voting at all), otherwise the href
// points at that voting's organizer panel.

test('the stats link points at the backend panel of the voting code', () => {
  assert.equal(statsPanelHref('AbCd1234', 'http://localhost:8080'), 'http://localhost:8080/stats/AbCd1234');
});

test('a trailing slash on the api base does not double up', () => {
  assert.equal(statsPanelHref('AbCd1234', 'https://vote.example.com/'), 'https://vote.example.com/stats/AbCd1234');
});

test('without a valid api base the link stays same-origin', () => {
  assert.equal(statsPanelHref('AbCd1234', null), '/stats/AbCd1234');
  assert.equal(statsPanelHref('  AbCd1234  ', ''), '/stats/AbCd1234');
});

test('the code is URL-encoded', () => {
  assert.equal(statsPanelHref('a b/c', null), '/stats/a%20b%2Fc');
});

test('no code means no link (the button stays hidden)', () => {
  assert.equal(statsPanelHref(null, 'http://localhost:8080'), null);
  assert.equal(statsPanelHref(undefined), null);
  assert.equal(statsPanelHref('   '), null);
});

test('index.html ships the button hidden, styled like the other header buttons', async () => {
  const { readFile } = await import('node:fs/promises');
  const html = await readFile(new URL('../index.html', import.meta.url), 'utf8');
  const match = html.match(/<a [^>]*id="voting-stats-link"[^>]*>[^<]*<\/a\s*>/);
  assert.ok(match, 'the header has no #voting-stats-link anchor');
  const tag = match[0];
  assert.match(tag, /class="btn btn-ghost"/);
  assert.match(tag, /\shidden/);
  assert.match(match[0], /Wyniki organizatora/);
});

test('the header brand is the home link (clean URL, plain header look)', async () => {
  const { readFile } = await import('node:fs/promises');
  const html = await readFile(new URL('../index.html', import.meta.url), 'utf8');
  const brand = html.match(/<a class="brand" href="\/"[^>]*>/);
  assert.ok(brand, 'the header brand is not a link to /');
  assert.match(brand[0], /aria-label="Easy Voting — strona główna"/);
  // The title and its tagline stay inside the link, so nothing moved on screen.
  assert.match(html, /<a class="brand" href="\/"(?s:[\s\S])*<h1>Easy Voting<\/h1>[\s\S]*<p class="tagline">/);
  // No ?v=/?api=/?c= survives: "/" is the clean main page.
  assert.ok(!html.includes('class="brand" href="/?'));

  const css = await readFile(new URL('../css/styles.css', import.meta.url), 'utf8');
  assert.match(css, /\.brand \{[^}]*color: inherit;/);
  assert.match(css, /\.brand \{[^}]*text-decoration: none;/);
});

test('app.js reveals it only through statsPanelHref', async () => {
  const { readFile } = await import('node:fs/promises');
  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');
  assert.match(app, /import \{[^}]*statsPanelHref[^}]*\} from '\.\/logic\/parse\.js'/);
  assert.match(app, /votingStatsLink: \$\('#voting-stats-link'\)/);
  assert.match(app, /link\.hidden = false/);
});
