import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';

import {
  ACCOUNT_STORAGE_KEY,
  accountGreeting,
  accountToggleLabel,
  accountValidation,
  clearAccount,
  login,
  loginUrl,
  normalizeAccount,
  readAccount,
  saveAccount,
} from '../js/logic/account.js';

// The main page logs the voter in with the username + PIN they set when
// voting; the voting dialog then reuses exactly those credentials, so a vote
// never creates a second account by accident.

/** A minimal Storage stand-in (sessionStorage in the browser). */
function fakeStorage(initial = {}) {
  const data = new Map(Object.entries(initial));
  return {
    getItem: (key) => (data.has(key) ? data.get(key) : null),
    setItem: (key, value) => data.set(key, String(value)),
    removeItem: (key) => data.delete(key),
    dump: () => Object.fromEntries(data),
  };
}

/** A stub fetch answering one status/body. */
function stubFetch(status, body) {
  return async () => ({
    ok: status >= 200 && status < 300,
    status,
    json: async () => body,
  });
}

const ACCOUNT = { username: 'ola.n', pin: '1234', displayName: 'Ola Nowak' };

test('loginUrl targets the JSON login endpoint on the chosen base', () => {
  assert.equal(loginUrl(null), '/api/login');
  assert.equal(loginUrl('http://localhost:8080'), 'http://localhost:8080/api/login');
  assert.equal(loginUrl('https://vote.example.com/'), 'https://vote.example.com/api/login');
});

test('accountValidation mirrors the backend rules', () => {
  assert.equal(accountValidation('ola.n', '1234'), '');
  assert.equal(accountValidation('  ola.n  ', ' 1234 '), '');
  assert.match(accountValidation('ab', '1234'), /Nazwa użytkownika/);
  assert.match(accountValidation('ola n', '1234'), /Nazwa użytkownika/);
  assert.match(accountValidation('ola.n', '12'), /PIN/);
  assert.match(accountValidation('ola.n', 'abcd'), /PIN/);
  assert.match(accountValidation('', ''), /Nazwa użytkownika/);
});

test('login returns the account of valid credentials', async () => {
  const calls = [];
  const fetchImpl = async (url, options) => {
    calls.push({ url, options });
    return { ok: true, status: 200, json: async () => ({ username: 'ola.n', displayName: 'Ola Nowak' }) };
  };
  const result = await login(fetchImpl, '/api/login', ' ola.n ', ' 1234 ');

  assert.equal(result.ok, true);
  assert.deepEqual(result.account, ACCOUNT);
  assert.equal(calls.length, 1);
  assert.equal(calls[0].url, '/api/login');
  assert.equal(calls[0].options.method, 'POST');
  assert.deepEqual(JSON.parse(calls[0].options.body), { username: 'ola.n', pin: '1234' });
});

test('login reports wrong credentials without echoing them', async () => {
  const result = await login(stubFetch(401, { error: 'invalid username or pin' }), '/api/login', 'ola.n', '9999');
  assert.equal(result.ok, false);
  assert.equal(result.account, null);
  assert.equal(result.reason, 'bad-credentials');
  assert.match(result.message, /Nieprawidłowa nazwa użytkownika lub PIN/);
  assert.ok(!result.message.includes('9999'));
});

test('login never throws: unreachable, refused and malformed responses', async () => {
  const unreachable = async () => {
    throw new Error('connection refused');
  };
  const down = await login(unreachable, '/api/login', 'ola.n', '1234');
  assert.equal(down.ok, false);
  assert.equal(down.reason, 'unreachable');
  assert.match(down.message, /Nie udało się połączyć/);

  const rejected = await login(stubFetch(500, {}), '/api/login', 'ola.n', '1234');
  assert.equal(rejected.ok, false);
  assert.equal(rejected.reason, 'rejected');

  const broken = await login(stubFetch(200, { username: '' }), '/api/login', 'ola.n', '1234');
  assert.equal(broken.ok, false);
  assert.equal(broken.reason, 'rejected');
});

test('login refuses malformed credentials before any request', async () => {
  let called = false;
  const fetchImpl = async () => {
    called = true;
    return { ok: true, status: 200, json: async () => ({}) };
  };
  const result = await login(fetchImpl, '/api/login', 'ab', '1234');
  assert.equal(result.ok, false);
  assert.equal(result.reason, 'invalid');
  assert.equal(called, false);
});

test('normalizeAccount keeps only complete accounts', () => {
  assert.deepEqual(normalizeAccount({ username: 'ola.n', displayName: 'Ola' }, '1234'), {
    username: 'ola.n',
    pin: '1234',
    displayName: 'Ola',
  });
  // A missing display name falls back to the username.
  assert.deepEqual(normalizeAccount({ username: 'ola.n' }, '1234'), {
    username: 'ola.n',
    pin: '1234',
    displayName: 'ola.n',
  });
  assert.equal(normalizeAccount({ username: 'ola n' }, '1234'), null);
  assert.equal(normalizeAccount({ username: 'ola.n' }, '12'), null);
  assert.equal(normalizeAccount(null, '1234'), null);
});

test('the account survives a page load through sessionStorage', () => {
  const storage = fakeStorage();
  assert.equal(readAccount(storage), null);

  assert.equal(saveAccount(storage, ACCOUNT), true);
  assert.ok(ACCOUNT_STORAGE_KEY in storage.dump());
  assert.deepEqual(readAccount(storage), ACCOUNT);

  clearAccount(storage);
  assert.equal(readAccount(storage), null);
});

test('a blocked or corrupted storage means "not logged in", never a crash', () => {
  const blocked = {
    getItem: () => {
      throw new Error('blocked');
    },
    setItem: () => {
      throw new Error('blocked');
    },
    removeItem: () => {
      throw new Error('blocked');
    },
  };
  assert.equal(readAccount(blocked), null);
  assert.equal(saveAccount(blocked, ACCOUNT), false);
  assert.doesNotThrow(() => clearAccount(blocked));
  assert.equal(readAccount(null), null);
  assert.equal(saveAccount(null, ACCOUNT), false);
  assert.doesNotThrow(() => clearAccount(null));

  const corrupt = fakeStorage({ [ACCOUNT_STORAGE_KEY]: '{not json' });
  assert.equal(readAccount(corrupt), null);
  const incomplete = fakeStorage({ [ACCOUNT_STORAGE_KEY]: JSON.stringify({ username: 'ola.n' }) });
  assert.equal(readAccount(incomplete), null);
});

test('the greeting names the account', () => {
  assert.equal(accountGreeting(null), '');
  assert.equal(accountGreeting(ACCOUNT), 'Zalogowany jako Ola Nowak (ola.n).');
  assert.equal(
    accountGreeting({ username: 'ola.n', displayName: 'ola.n' }),
    'Zalogowany jako ola.n.',
  );
});

test('index.html ships the hidden login panel with its own form', async () => {
  const html = await readFile(new URL('../index.html', import.meta.url), 'utf8');
  const section = html.match(/<section id="account"[^>]*>/);
  assert.ok(section, 'the page has no #account section');
  assert.match(section[0], /\shidden/);
  assert.match(section[0], /aria-labelledby="account-title"/);
  assert.match(html, /<h2 id="account-title">Twoje konto<\/h2>/);
  assert.match(html, /<input\s+id="login-username"[^>]*autocomplete="username"/);
  assert.match(html, /<input\s+id="login-pin"[^>]*type="password"/);
  assert.match(html, /<button class="btn btn-primary" id="account-login-btn" type="submit">Zaloguj się<\/button>/);
  assert.match(html, /<p id="account-status"[^>]*role="status"[^>]*aria-live="polite"><\/p>/);
});

test('app.js logs in on the main page and votes with that account afterwards', async () => {
  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');
  // The account module drives both the panel and the dialog.
  assert.match(app, /import \{[\s\S]*?\blogin\b[\s\S]*?\} from '\.\/logic\/account\.js'/);
  // Read for every page, so an ?v= link opened in the same tab keeps it.
  assert.match(app, /ui\.account = readAccount\(safeSessionStorage\(\)\)/);
  assert.match(app, /async function submitLogin\(\)/);
  assert.match(app, /const result = await login\(fetch, loginUrl\(ui\.accountBase\), username, pin\)/);
  assert.match(app, /saveAccount\(safeSessionStorage\(\), result\.account\)/);
  assert.match(app, /clearAccount\(safeSessionStorage\(\)\)/);
  // The send dialog reuses the very same credentials without asking for them.
  assert.match(app, /sendEls\.accountUsername\.value = account \? account\.username : readUsername\(\)/);
  assert.match(app, /sendEls\.accountPin\.value = account \? account\.pin : ''/);
  // The panel is reachable from every view and starts folded on all of them,
  // so it never pushes the ranking around; the header's buttons open it.
  assert.match(app, /function renderAccountPanel\(\)/);
  assert.match(app, /const mode = hasBase \? ui\.accountMode : null/);
  assert.match(app, /if \(els\.account\) els\.account\.hidden = !shown\.panel/);
  assert.match(app, /const shown = accountControls\(account, \{ hasBase, mode \}\)/);
  assert.match(app, /function openAccountPanel\(mode, opener = null\)/);
});

test('the dashboard sits inside the account bubble, next to "Wyloguj"', async () => {
  const html = await readFile(new URL('../index.html', import.meta.url), 'utf8');
  // The link belongs to the logged-in block of the bubble: it appears exactly
  // while the session does, so it needs no hidden flag of its own.
  const session = html.match(/<div id="account-session" class="account-session" hidden>([\s\S]*?)<\/div>/);
  assert.ok(session, 'the bubble has no hidden #account-session block');
  const link = session[1].match(/<a class="btn btn-ghost" id="account-me-link"[^>]*>[^<]*<\/a\s*>/);
  assert.ok(link, 'the session block has no #account-me-link');
  assert.match(link[0], />Twoje głosowania</);
  assert.ok(!link[0].includes('hidden'), 'the link carries a second visibility flag');
  // Same tab as the other backend pages, so Back and /me's own header link
  // take the voter home again.
  assert.ok(!link[0].includes('target='), 'the dashboard link opens another tab');
  // Beside the session's own action, not somewhere else in the bubble.
  assert.match(session[1], /id="account-me-link"[\s\S]*id="account-logout-btn"/);

  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');
  assert.match(app, /accountMeLink: \$\('#account-me-link'\)/);
  // The href follows the ?api= base (same-origin when there is none), so the
  // dashboard cookie of that backend is sent.
  assert.match(app, /els\.accountMeLink\.href = dashboardUrl\(ui\.accountBase\)/);
  // The session block is what shows and hides it, with the greeting.
  assert.match(app, /els\.accountSession\.hidden = !account/);
});

test('the send dialog links to the dashboard instead of spelling out a login', async () => {
  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');
  const hint = app.match(/<p class="me-hint">([\s\S]*?)<\/p>/);
  assert.ok(hint, 'the send dialog has no .me-hint');
  assert.match(hint[1], /href="\$\{esc\(`\$\{ui\.apiBase\}\/me`\)\}"/);
  assert.match(hint[1], />Twoje głosowania</);
  // The dashboard asks for the credentials on its own page now, so the hint
  // does not instruct anyone to log in with them here.
  assert.ok(!hint[1].includes('nazwa użytkownika + PIN'), 'the hint still spells out the login');
  assert.ok(!app.includes('nazwa użytkownika + PIN'), 'app.js still spells out the login');
});

test('accountToggleLabel names the account behind the header toggle', () => {
  assert.equal(accountToggleLabel(null), 'Twoje konto');
  assert.equal(accountToggleLabel(ACCOUNT), 'Twoje konto: Ola Nowak');
});

test('the header carries the "Twoje konto" toggle in the logged-in state', async () => {
  const html = await readFile(new URL('../index.html', import.meta.url), 'utf8');
  const toggle = html.match(/<button[\s\S]*?id="account-toggle"[\s\S]*?<\/button>/);
  assert.ok(toggle, 'the header has no #account-toggle button');
  const tag = toggle[0];

  assert.match(tag, /type="button"/);
  // It controls the panel below, so assistive tech can announce its state.
  assert.match(tag, /aria-controls="account"/);
  assert.match(tag, /aria-expanded="false"/);
  assert.match(tag, />\s*Twoje konto\s*<\/button>/);
  // Hidden by default like the header's other backend links: only a page that
  // found a backend to log in to reveals it.
  assert.match(tag, /\shidden/);
  // In the header, next to the other backend links — the same header the voting
  // view shows, so login and logout are one click away there too.
  assert.match(html, /<div class="header-actions">[\s\S]*id="account-toggle"[\s\S]*<\/div>/);

  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');
  assert.match(app, /accountToggle: \$\('#account-toggle'\)/);
  assert.match(
    app,
    /els\.accountToggle\?\.addEventListener\('click', \(\) => toggleAccountPanel\(els\.accountToggle\)\)/,
  );
  // Only a logged-in tab shows it: an anonymous visitor has "Utwórz konto" and
  // "Zaloguj" instead, so the header never offers two ways to the same panel.
  assert.match(app, /els\.accountToggle\.hidden = !shown\.toggle/);
  assert.match(app, /els\.accountToggle\.setAttribute\('aria-expanded', String\(open\)\)/);
  // The label carries the session into the header, so it shows without opening.
  assert.match(app, /els\.accountToggle\.textContent = accountToggleLabel\(account\)/);
  // A click folds the bubble again, or opens it on the face a logged-in tab
  // needs; closing hands the focus back to the button that opened it.
  assert.match(app, /function closeAccountPanel\(\)/);
  assert.match(app, /ui\.accountMode = null/);
  assert.match(app, /openAccountPanel\('login', opener\)/);
  assert.match(app, /ui\.accountOpener\?\.focus\(\)/);
});

test('the panel offers both the login and the logout control', async () => {
  const html = await readFile(new URL('../index.html', import.meta.url), 'utf8');
  // Login: the username + PIN form and its submit button.
  assert.match(html, /<form id="account-form" class="account-form" novalidate>/);
  assert.match(html, /id="account-login-btn" type="submit">Zaloguj się<\/button>/);
  // Logout: inside the logged-in block, so it appears exactly while logged in.
  const session = html.match(/<div id="account-session"[\s\S]*?<\/div>/);
  assert.ok(session, 'the panel has no #account-session block');
  assert.match(session[0], /<button class="btn btn-ghost" id="account-logout-btn" type="button">Wyloguj<\/button>/);

  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');
  assert.match(app, /els\.accountLogout\?\.addEventListener\('click', logoutAccount\)/);

  // Logging out ends the tab's session and repaints the panel: the very
  // sessionStorage the send dialog reads, so the next vote is anonymous again.
  const logout = app.match(/function logoutAccount\(\) \{([\s\S]*?)\n\}/);
  assert.ok(logout, 'app.js has no logoutAccount');
  assert.match(logout[1], /clearAccount\(safeSessionStorage\(\)\)/);
  assert.match(logout[1], /ui\.account = null/);
  assert.match(logout[1], /renderAccount\(\)/);
  assert.match(logout[1], /showAccountStatus\('Wylogowano/);
});

test('logging out of the SPA also ends the browser-wide session', async () => {
  const { logout, logoutUrl } = await import('../js/logic/account.js');

  assert.equal(logoutUrl(null), '/api/logout');
  assert.equal(logoutUrl('http://localhost:8080'), 'http://localhost:8080/api/logout');
  assert.equal(logoutUrl('https://vote.example.com/'), 'https://vote.example.com/api/logout');

  const calls = [];
  const ok = async (url, options) => {
    calls.push({ url, options });
    return { ok: true, status: 204 };
  };
  assert.equal(await logout(ok, '/api/logout'), true);
  assert.equal(calls[0].url, '/api/logout');
  assert.equal(calls[0].options.method, 'POST');

  // A backend that refuses or is unreachable never blocks the local logout.
  assert.equal(await logout(async () => ({ ok: false, status: 500 }), '/api/logout'), false);
  assert.equal(
    await logout(async () => {
      throw new Error('connection refused');
    }, '/api/logout'),
    false,
  );

  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');
  // The tab forgets its copy of the credentials and the cookie goes with it, so
  // /me and the create wizard are logged out too — one session, one way out.
  const body = app.match(/function logoutAccount\(\) \{([\s\S]*?)\n\}/);
  assert.ok(body, 'app.js has no logoutAccount');
  assert.match(body[1], /clearAccount\(safeSessionStorage\(\)\)/);
  assert.match(body[1], /void logout\(fetch, logoutUrl\(ui\.accountBase\)\)/);
});
