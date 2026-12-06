import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';

import { fetchVersion, healthUrl, versionLabel } from '../js/logic/version.js';

// The footer says where the project lives and which release is running. The SPA
// is static, so the version comes from the backend's /healthz, where the
// pipeline stamps the repository's VERSION file into the image.

test('healthUrl asks the chosen backend, same origin by default', () => {
  assert.equal(healthUrl(null), '/healthz');
  assert.equal(healthUrl(''), '/healthz');
  assert.equal(healthUrl('http://localhost:8080'), 'http://localhost:8080/healthz');
  // A trailing slash must not double up.
  assert.equal(healthUrl('https://vote.example.com/'), 'https://vote.example.com/healthz');
});

test('versionLabel prints a tag, a dev build, or nothing at all', () => {
  assert.equal(versionLabel('0.1.10'), 'Wersja 0.1.10');
  assert.equal(versionLabel(' 0.1.10 '), 'Wersja 0.1.10');
  assert.equal(versionLabel('dev'), 'Wersja dev');
  // A pipeline hash is a version too.
  assert.equal(versionLabel('a094052'), 'Wersja a094052');
  // Nothing to print: the footer leaves the line out instead of a bare label.
  assert.equal(versionLabel(''), '');
  assert.equal(versionLabel('   '), '');
  assert.equal(versionLabel(null), '');
  assert.equal(versionLabel(42), '');
  // Not a version: never injected into the page.
  assert.equal(versionLabel('<script>'), '');
});

test('fetchVersion reads /healthz and never throws', async () => {
  const ok = async () => ({ ok: true, json: async () => ({ status: 'ok', version: '0.1.10' }) });
  assert.equal(await fetchVersion(ok, '/healthz'), '0.1.10');

  const down = async () => ({ ok: false, json: async () => ({}) });
  assert.equal(await fetchVersion(down, '/healthz'), null);

  const unreachable = async () => {
    throw new Error('connection refused');
  };
  assert.equal(await fetchVersion(unreachable, '/healthz'), null);

  const empty = async () => ({ ok: true, json: async () => ({ status: 'ok' }) });
  assert.equal(await fetchVersion(empty, '/healthz'), null);

  const broken = async () => ({ ok: true, json: async () => null });
  assert.equal(await fetchVersion(broken, '/healthz'), null);
});

test('index.html carries the GitHub link and the version slot', async () => {
  const html = await readFile(new URL('../index.html', import.meta.url), 'utf8');
  const footer = html.match(/<footer class="site-footer">[\s\S]*?<\/footer>/);
  assert.ok(footer, 'the page has no footer');

  const link = footer[0].match(/<a\s+class="footer-link"\s+id="github-link"\s+href="([^"]+)"([\s\S]*?)>/);
  assert.ok(link, 'the footer has no GitHub link');
  assert.equal(link[1], 'https://github.com/siwonpawel/eurovision_easy_voting');
  // It leaves the site, so it opens on its own and cannot reach back.
  assert.match(link[2], /target="_blank"/);
  assert.match(link[2], /rel="noopener noreferrer"/);
  assert.match(footer[0], />GitHub /);

  // The version line starts hidden and is filled only by an answer from the
  // backend, so a copy with no server shows the link alone.
  const version = footer[0].match(/<span class="footer-version" id="footer-version"[^>]*><\/span>/);
  assert.ok(version, 'the footer has no #footer-version span');
  assert.match(version[0], /\shidden/);
});

test('app.js fills the footer line from the running backend', async () => {
  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');
  assert.match(app, /import \{ fetchVersion, healthUrl, versionLabel \} from '\.\/logic\/version\.js'/);
  assert.match(app, /footerVersion: \$\('#footer-version'\)/);
  assert.match(app, /loadFooterVersion\(\);/);
  const loader = app.match(/async function loadFooterVersion\(\) \{([\s\S]*?)\n\}/);
  assert.ok(loader, 'app.js has no loadFooterVersion');
  // The ?api= backend when the link named one, the same origin otherwise.
  assert.match(loader[1], /await fetchVersion\(fetch, healthUrl\(ui\.apiBase\)\)/);
  assert.match(loader[1], /els\.footerVersion\.textContent = label;/);
  assert.match(loader[1], /els\.footerVersion\.hidden = false;/);

  const css = await readFile(new URL('../css/styles.css', import.meta.url), 'utf8');
  assert.match(css, /\.footer-meta \{[^}]*display: flex;/);
  assert.match(css, /\.footer-version \{[^}]*font-family: ui-monospace/);
});
