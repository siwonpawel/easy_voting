import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';

import {
  DISPLAY_NAME_MAX,
  DUPLICATE_ACCOUNT_MESSAGE,
  displayNameValidation,
  registerAccount,
  registerUrl,
  registerValidation,
} from '../js/logic/account.js';

// "Utwórz konto": the account is created up front with a username, a PIN and an
// optional display name, instead of being invented by the first vote. The
// backend answers 409 for a taken name, and the SPA shows its Polish message.

/** A stub fetch answering one status/body. */
function stubFetch(status, body) {
  return async () => ({
    ok: status >= 200 && status < 300,
    status,
    json: async () => body,
  });
}

test('registerUrl targets the JSON register endpoint on the chosen base', () => {
  assert.equal(registerUrl(null), '/api/register');
  assert.equal(registerUrl(''), '/api/register');
  assert.equal(registerUrl('http://localhost:8080'), 'http://localhost:8080/api/register');
  // A trailing slash must not double up.
  assert.equal(registerUrl('https://vote.example.com/'), 'https://vote.example.com/api/register');
});

test('displayNameValidation accepts an empty or 2–64 character name', () => {
  assert.equal(displayNameValidation(''), '');
  assert.equal(displayNameValidation('   '), '');
  assert.equal(displayNameValidation('Ola'), '');
  assert.equal(displayNameValidation('  Ola Nowak  '), '');
  assert.equal(displayNameValidation('x'.repeat(DISPLAY_NAME_MAX)), '');
  assert.match(displayNameValidation('O'), /Imię\/pseudonim/);
  assert.match(displayNameValidation('x'.repeat(DISPLAY_NAME_MAX + 1)), /Imię\/pseudonim/);
  // Counted in characters, not UTF-16 units: an emoji is one character.
  assert.equal(displayNameValidation('🙂'.repeat(DISPLAY_NAME_MAX)), '');
});

test('registerValidation mirrors the backend rules of the form', () => {
  assert.equal(registerValidation('nowa.ola', '1234'), '');
  assert.equal(registerValidation('nowa.ola', '1234', 'Ola Nowak'), '');
  assert.match(registerValidation('ab', '1234'), /Nazwa użytkownika/);
  assert.match(registerValidation('nowa ola', '1234'), /Nazwa użytkownika/);
  assert.match(registerValidation('nowa.ola', '12'), /PIN/);
  assert.match(registerValidation('nowa.ola', 'abcd'), /PIN/);
  assert.match(registerValidation('nowa.ola', '1234', 'O'), /Imię\/pseudonim/);
});

test('registerAccount posts the form and returns the logged-in account', async () => {
  const calls = [];
  const fetchImpl = async (url, options) => {
    calls.push({ url, options });
    return {
      ok: true,
      status: 201,
      json: async () => ({ username: 'nowa.ola', displayName: 'Ola Nowak' }),
    };
  };

  const result = await registerAccount(fetchImpl, '/api/register', {
    username: ' nowa.ola ',
    pin: ' 1234 ',
    displayName: ' Ola Nowak ',
  });

  assert.equal(result.ok, true);
  assert.equal(result.reason, '');
  // The PIN the voter typed stays in the tab's session, so later votes carry it.
  assert.deepEqual(result.account, {
    username: 'nowa.ola',
    pin: '1234',
    displayName: 'Ola Nowak',
  });
  assert.equal(calls.length, 1);
  assert.equal(calls[0].url, '/api/register');
  assert.equal(calls[0].options.method, 'POST');
  assert.deepEqual(JSON.parse(calls[0].options.body), {
    username: 'nowa.ola',
    pin: '1234',
    displayName: 'Ola Nowak',
  });
});

test('an account registered without a display name greets with its username', async () => {
  const fetchImpl = stubFetch(201, { username: 'bez.imienia', displayName: '' });
  const result = await registerAccount(fetchImpl, '/api/register', {
    username: 'bez.imienia',
    pin: '4321',
  });

  assert.equal(result.ok, true);
  assert.equal(result.account.displayName, 'bez.imienia');
});

test('a taken username is reported as a duplicate with the backend message', async () => {
  const duplicate = await registerAccount(stubFetch(409, { error: DUPLICATE_ACCOUNT_MESSAGE }), '/api/register', {
    username: 'ola.n',
    pin: '1234',
  });
  assert.equal(duplicate.ok, false);
  assert.equal(duplicate.account, null);
  assert.equal(duplicate.reason, 'duplicate');
  assert.equal(duplicate.message, 'Konto o tej nazwie już istnieje.');

  // A 409 without a readable body still says what happened, in Polish.
  const bodyless = await registerAccount(stubFetch(409, {}), '/api/register', {
    username: 'ola.n',
    pin: '1234',
  });
  assert.equal(bodyless.reason, 'duplicate');
  assert.equal(bodyless.message, DUPLICATE_ACCOUNT_MESSAGE);
});

test('registerAccount shows the backend validation message and never throws', async () => {
  const rejected = await registerAccount(stubFetch(400, { error: 'PIN: 4–8 cyfr.' }), '/api/register', {
    username: 'ola.n',
    pin: '1234',
  });
  assert.equal(rejected.ok, false);
  assert.equal(rejected.reason, 'rejected');
  assert.equal(rejected.message, 'PIN: 4–8 cyfr.');

  const serverError = await registerAccount(stubFetch(500, {}), '/api/register', {
    username: 'ola.n',
    pin: '1234',
  });
  assert.equal(serverError.ok, false);
  assert.equal(serverError.reason, 'rejected');
  assert.match(serverError.message, /Nie udało się utworzyć konta/);

  const unreachable = await registerAccount(
    async () => {
      throw new Error('connection refused');
    },
    '/api/register',
    { username: 'ola.n', pin: '1234' },
  );
  assert.equal(unreachable.ok, false);
  assert.equal(unreachable.reason, 'unreachable');
  assert.match(unreachable.message, /Nie udało się połączyć/);

  const broken = await registerAccount(stubFetch(201, { username: '' }), '/api/register', {
    username: 'ola.n',
    pin: '1234',
  });
  assert.equal(broken.ok, false);
  assert.equal(broken.reason, 'rejected');
});

test('registerAccount refuses a malformed form before any request', async () => {
  let called = false;
  const fetchImpl = async () => {
    called = true;
    return { ok: true, status: 201, json: async () => ({}) };
  };

  const badName = await registerAccount(fetchImpl, '/api/register', { username: 'ab', pin: '1234' });
  assert.equal(badName.reason, 'invalid');
  assert.match(badName.message, /Nazwa użytkownika/);

  const badPin = await registerAccount(fetchImpl, '/api/register', { username: 'ola.n', pin: '12' });
  assert.equal(badPin.reason, 'invalid');
  assert.match(badPin.message, /PIN/);

  const badDisplay = await registerAccount(fetchImpl, '/api/register', {
    username: 'ola.n',
    pin: '1234',
    displayName: 'O',
  });
  assert.equal(badDisplay.reason, 'invalid');
  assert.match(badDisplay.message, /Imię\/pseudonim/);

  assert.equal(called, false, 'a refused form must not reach the backend');
});

test('index.html ships the create-account form next to the login form', async () => {
  const html = await readFile(new URL('../index.html', import.meta.url), 'utf8');
  const form = html.match(/<form id="register-form"[^>]*>/);
  assert.ok(form, 'the panel has no #register-form');
  // It starts hidden: "Zaloguj" is the face the panel opens with.
  assert.match(form[0], /\shidden/);
  assert.match(html, /<input\s+id="register-username"[^>]*autocomplete="username"/);
  assert.match(html, /<input\s+id="register-pin"[^>]*type="password"/);
  assert.match(html, /<input\s+id="register-display-name"[^>]*type="text"/);
  // The optional display name says so, and the button names the action.
  assert.match(html, /<label for="register-display-name">\s*<span>Imię\/pseudonim \(opcjonalnie\)<\/span>/);
  assert.match(html, /<button class="btn btn-primary" id="register-submit-btn" type="submit">\s*Utwórz konto\s*<\/button>/);
  // Its own note, so the panel explains the mode it is in.
  assert.match(html, /<p class="account-note" id="account-register-note" hidden>/);
  assert.match(html, /<p class="account-note" id="account-login-note">/);
});

test('app.js submits the create-account form and logs the tab in', async () => {
  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');
  assert.match(app, /import \{[\s\S]*?\bregisterAccount\b[\s\S]*?\} from '\.\/logic\/account\.js'/);
  assert.match(app, /registerForm: \$\('#register-form'\)/);
  assert.match(app, /registerButton: \$\('#register-submit-btn'\)/);
  assert.match(app, /async function submitRegister\(\)/);
  assert.match(app, /const invalid = registerValidation\(username, pin, displayName\)/);
  assert.match(
    app,
    /await registerAccount\(fetch, registerUrl\(ui\.accountBase\), \{\s*username,\s*pin,\s*displayName,\s*\}\)/,
  );
  // A new account is a session at once: the same storage the login writes, and
  // the header repainted around it.
  assert.match(app, /ui\.account = result\.account/);
  assert.match(app, /saveAccount\(safeSessionStorage\(\), result\.account\)/);
  assert.match(app, /renderAccountPanel\(\)/);
  // The bubble's own switch opens the register face: creating an account sits
  // under the login form, so the header carries a single "Zaloguj" button.
  assert.match(
    app,
    /els\.switchRegister\?\.addEventListener\('click', \(\) => openAccountPanel\('register', els\.loginBtn\)\)/,
  );
  assert.match(
    app,
    /els\.switchLogin\?\.addEventListener\('click', \(\) => openAccountPanel\('login', els\.loginBtn\)\)/,
  );
  assert.match(app, /if \(mode === 'register'\) els\.registerUsername\?\.focus\(\)/);
  // One face at a time: the login form hides while the register form shows.
  assert.match(app, /if \(els\.registerForm\) els\.registerForm\.hidden = !anonymous \|\| mode !== 'register'/);
  assert.match(app, /if \(els\.accountForm\) els\.accountForm\.hidden = !anonymous \|\| mode !== 'login'/);
});
