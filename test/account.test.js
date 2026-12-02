import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';

import {
  ACCOUNT_STORAGE_KEY,
  accountGreeting,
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

test('app.js logs in on the main page and locks the dialog to that account', async () => {
  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');
  // The account module drives both the panel and the dialog.
  assert.match(app, /import \{[\s\S]*?\blogin\b[\s\S]*?\} from '\.\/logic\/account\.js'/);
  // Read for every page, so an ?v= link opened in the same tab keeps it.
  assert.match(app, /ui\.account = readAccount\(safeSessionStorage\(\)\)/);
  assert.match(app, /async function submitLogin\(\)/);
  assert.match(app, /const result = await login\(fetch, loginUrl\(ui\.accountBase\), username, pin\)/);
  assert.match(app, /saveAccount\(safeSessionStorage\(\), result\.account\)/);
  assert.match(app, /clearAccount\(safeSessionStorage\(\)\)/);
  // The send dialog reuses the very same credentials and locks them.
  assert.match(app, /sendEls\.accountUsername\.value = account \? account\.username : readUsername\(\)/);
  assert.match(app, /sendEls\.accountPin\.value = account \? account\.pin : ''/);
  assert.match(app, /sendEls\.accountUsername\.readOnly = !!account/);
  assert.match(app, /sendEls\.accountPin\.readOnly = !!account/);
  // The login panel belongs to the main page only.
  assert.match(app, /els\.account\.hidden = hasVoting \|\| ui\.accountBase === null/);
});

test('the main page offers the dashboard in the header, logged in or not', async () => {
  const html = await readFile(new URL('../index.html', import.meta.url), 'utf8');
  const link = html.match(/<a class="btn btn-ghost" id="account-me-link"[^>]*>[^<]*<\/a\s*>/);
  assert.ok(link, 'the header has no #account-me-link');
  const tag = link[0];
  // Hidden by default like the other backend links, revealed once the page
  // knows a backend — no login needed, /me asks for the credentials itself.
  assert.match(tag, /\shidden/);
  assert.match(link[0], />Twoje głosowania</);
  assert.match(html, /<div class="header-actions">[\s\S]*id="account-me-link"/);
  // Same tab as the other backend pages, so Back and /me's own header link
  // take the voter home again.
  assert.ok(!tag.includes('target='), 'the dashboard link opens another tab');

  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');
  assert.match(app, /accountMeLink: \$\('#account-me-link'\)/);
  // The href follows the ?api= base (same-origin when there is none), so the
  // dashboard cookie of that backend is sent.
  assert.match(app, /els\.accountMeLink\.href = `\$\{apiBase \?\? ''\}\/me`/);
  assert.match(app, /els\.accountMeLink\.hidden = false/);
  // The logged-in block keeps the greeting and "Wyloguj", not a second link.
  const session = html.match(/<div id="account-session" class="account-session" hidden>([\s\S]*?)<\/div>/);
  assert.ok(session, 'the panel has no hidden #account-session block');
  assert.ok(!session[1].includes('account-me-link'), 'the session block duplicates the header link');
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
