import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';

import { dashboardLogin, dashboardUrl } from '../js/logic/account.js';

// /me is its own page with its own cookie: it does not read the SPA's session.
// So "Twoje głosowania" hands it the account the tab is already logged in with —
// a hidden POST to the dashboard's own login form — instead of asking the voter
// to type the same username + PIN again.

const ACCOUNT = { username: 'ola.n', pin: '1234', displayName: 'Ola Nowak' };

test('dashboardUrl points at /me on the chosen base', () => {
  assert.equal(dashboardUrl(null), '/me');
  assert.equal(dashboardUrl(''), '/me');
  assert.equal(dashboardUrl('http://localhost:8080'), 'http://localhost:8080/me');
  // A trailing slash must not double up.
  assert.equal(dashboardUrl('https://vote.example.com/'), 'https://vote.example.com/me');
});

test('dashboardLogin hands over the session credentials and nothing else', () => {
  assert.deepEqual(dashboardLogin(ACCOUNT), { username: 'ola.n', pin: '1234' });
  // No session means no handover: /me shows its own login form instead.
  assert.equal(dashboardLogin(null), null);
  assert.equal(dashboardLogin({ username: 'ola.n' }), null);
  assert.equal(dashboardLogin({ pin: '1234' }), null);
  assert.equal(dashboardLogin({ username: 'ola.n', pin: 1234 }), null);
});

test('app.js posts the session to the dashboard instead of navigating blind', async () => {
  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');
  // The pure helpers decide the address and the fields.
  assert.match(app, /import \{[\s\S]*?\bdashboardLogin\b[\s\S]*?\bdashboardUrl\b[\s\S]*?\} from '\.\/logic\/account\.js'/);
  assert.match(app, /els\.accountMeLink\.href = dashboardUrl\(ui\.accountBase\)/);
  // The click becomes that POST, and only a session makes it so: without one the
  // link runs as usual and /me asks for the credentials.
  assert.match(app, /if \(openDashboard\(els\.accountMeLink\.href\)\) event\.preventDefault\(\)/);
  const helper = app.match(/function openDashboard\(action, \{ newTab = false \} = \{\}\) \{([\s\S]*?)\n\}/);
  assert.ok(helper, 'app.js has no openDashboard');
  assert.match(helper[1], /const login = dashboardLogin\(ui\.account\);/);
  assert.match(helper[1], /if \(!login \|\| !action\) return false;/);
  assert.match(helper[1], /form\.method = 'post';/);
  assert.match(helper[1], /form\.action = action;/);
  assert.match(helper[1], /for \(const \[name, value\] of Object\.entries\(login\)\)/);
  assert.match(helper[1], /form\.submit\(\);/);
  // The send dialog's dashboard hint uses the same shortcut, in a new tab.
  assert.match(app, /const hintLink = \$\('\.me-hint a', dialog\);/);
  assert.match(app, /if \(openDashboard\(hintLink\.href, \{ newTab: true \}\)\) event\.preventDefault\(\)/);
});
