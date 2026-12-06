import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';

import { accountControls } from '../js/logic/account.js';
import { accountFieldsState, buildSubmission } from '../js/logic/submission.js';

// The screen's account controls and the send dialog's logged-in state: an
// anonymous visitor is offered one "Zaloguj" button, whose bubble carries the
// create-account face — a logged-in tab trades it for the "Twoje konto" toggle,
// which opens the bubble holding the greeting, "Twoje głosowania" and
// "Wyloguj" — and the "Wyczyść / zacznij od nowa" button belongs to a voting
// page only.

const ANONYMOUS = null;
const LOGGED_IN = { username: 'ola.n', pin: '1234', displayName: 'Ola Nowak' };

test('an anonymous visitor gets one "Zaloguj" button, not the toggle', () => {
  const shown = accountControls(ANONYMOUS, { hasBase: true, mode: null });
  assert.deepEqual(shown, { login: true, toggle: false, panel: false });
  // Creating an account is not a header control: the bubble's login face
  // carries it.
  assert.ok(!('register' in shown), 'the header still has a register control');
});

test('a logged-in tab trades the button for the single account toggle', () => {
  const shown = accountControls(LOGGED_IN, { hasBase: true, mode: null });
  assert.deepEqual(shown, { login: false, toggle: true, panel: false });
});

test('the panel opens on the face the clicked control asked for', () => {
  // "Zaloguj" opens the login form; the bubble's own switch the register one.
  assert.equal(accountControls(ANONYMOUS, { hasBase: true, mode: 'login' }).panel, true);
  assert.equal(accountControls(ANONYMOUS, { hasBase: true, mode: 'register' }).panel, true);
  // The toggle only folds and unfolds a session's panel.
  assert.equal(accountControls(LOGGED_IN, { hasBase: true, mode: 'login' }).panel, true);
  // No mode means folded.
  assert.equal(accountControls(LOGGED_IN, { hasBase: true, mode: null }).panel, false);
});

test('without a backend every account control stays hidden', () => {
  for (const account of [ANONYMOUS, LOGGED_IN]) {
    for (const mode of [null, 'login', 'register']) {
      const shown = accountControls(account, { hasBase: false, mode });
      assert.deepEqual(
        shown,
        { login: false, toggle: false, panel: false },
        `account=${account === null ? 'anonymous' : 'logged in'}, mode=${mode}`,
      );
    }
  }
});

test('index.html ships the single "Zaloguj" button hidden, next to the account toggle', async () => {
  const html = await readFile(new URL('../index.html', import.meta.url), 'utf8');

  // One header invitation, not two: "Utwórz konto" moved inside the bubble.
  assert.ok(!html.includes('id="register-btn"'), 'the header still has an #register-btn');

  const login = html.match(/<button[\s\S]*?id="login-btn"[\s\S]*?<\/button>/);
  assert.ok(login, 'the header has no #login-btn');
  assert.match(login[0], /type="button"/);
  assert.match(login[0], /aria-controls="account"/);
  assert.match(login[0], /aria-expanded="false"/);
  assert.match(login[0], />\s*Zaloguj\s*<\/button>/);
  assert.match(login[0], /\shidden/);

  // Both states' controls in the header's action row, in the order they swap.
  assert.match(
    html,
    /<div class="header-actions">[\s\S]*id="login-btn"[\s\S]*id="account-toggle"/,
  );
  // The dashboard link is not a header button: the bubble's session block is its
  // only home, so the header row stays three controls wide.
  const actions = html.match(/<div class="header-actions">([\s\S]*?)\n        <\/div>/);
  assert.ok(actions, 'the header has no .header-actions row');
  assert.ok(
    !actions[1].includes('account-me-link'),
    'the dashboard link is still a header button',
  );
});

test('creating an account lives inside the login face of the bubble', async () => {
  const html = await readFile(new URL('../index.html', import.meta.url), 'utf8');

  // Under the login form's own submit button, so "Zaloguj" in the header is the
  // only way in and the register face is one press away.
  const loginForm = html.match(/<form id="account-form"[\s\S]*?<\/form>/);
  assert.ok(loginForm, 'the bubble has no login form');
  assert.match(loginForm[0], /id="account-login-btn"[\s\S]*id="account-switch-register"/);
  const toRegister = loginForm[0].match(/<button[^>]*id="account-switch-register"[^>]*>([\s\S]*?)<\/button>/);
  assert.ok(toRegister, 'the login form has no way into creating an account');
  assert.match(toRegister[0], /type="button"/);
  assert.match(toRegister[1], /Nie masz konta\?\s*Utwórz konto/);

  // And back again from the register face.
  const registerForm = html.match(/<form id="register-form"[\s\S]*?<\/form>/);
  assert.ok(registerForm, 'the bubble has no register form');
  assert.match(registerForm[0], /id="register-submit-btn"[\s\S]*id="account-switch-login"/);
  const toLogin = registerForm[0].match(/<button[^>]*id="account-switch-login"[^>]*>([\s\S]*?)<\/button>/);
  assert.ok(toLogin, 'the register form has no way back to logging in');
  assert.match(toLogin[1], /Masz już konto\?\s*Zaloguj się/);

  const css = await readFile(new URL('../css/styles.css', import.meta.url), 'utf8');
  assert.match(css, /\.account-switch \{/);
});

test('"Wyczyść / zacznij od nowa" belongs to the ranking panel of a voting page', async () => {
  const html = await readFile(new URL('../index.html', import.meta.url), 'utf8');
  const reset = html.match(/<button[^>]*id="reset-btn"[^>]*>[^<]*<\/button>/);
  assert.ok(reset, 'the page has no #reset-btn');
  assert.match(reset[0], /btn-danger/);
  // It clears the ranking it sits in, so it lives in that panel's action row,
  // not in the header.
  assert.match(
    html,
    /<div class="ranking-actions" id="ranking-actions">[\s\S]*id="reset-btn"[\s\S]*<\/div>/,
  );
  const actions = html.match(/<div class="header-actions">([\s\S]*?)\n        <\/div>/);
  assert.ok(actions, 'the header has no .header-actions row');
  assert.ok(!actions[1].includes('reset-btn'), 'the reset button is still a header control');

  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');
  // The ranking panel belongs to a voting page, so the button needs no state of
  // its own any more: the view it sits in is what shows or hides it.
  assert.ok(!app.includes('els.resetBtn.hidden'), 'app.js still toggles the reset button itself');
  assert.ok(!app.includes('els.resetBtn.disabled'), 'app.js still disables the reset button');
  assert.match(app, /els\.voting\.hidden = !hasVoting;/);
  assert.match(app, /els\.resetBtn\.addEventListener\('click', resetVoting\)/);
});

test('the header state follows the session in app.js', async () => {
  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');
  assert.match(app, /loginBtn: \$\('#login-btn'\)/);
  assert.ok(!app.includes("registerBtn: $('#register-btn')"), 'app.js still reads #register-btn');
  assert.match(app, /const shown = accountControls\(account, \{ hasBase, mode \}\)/);
  assert.match(app, /els\.loginBtn\.hidden = !shown\.login/);
  assert.match(app, /els\.accountToggle\.hidden = !shown\.toggle/);
  assert.match(app, /els\.account\.hidden = !shown\.panel/);
  // The header's one button opens the login face; the bubble's own switches
  // move between it and the create-account face.
  assert.match(
    app,
    /els\.loginBtn\?\.addEventListener\('click', \(\) => openAccountPanel\('login', els\.loginBtn\)\)/,
  );
  assert.match(
    app,
    /els\.switchRegister\?\.addEventListener\('click', \(\) => openAccountPanel\('register', els\.loginBtn\)\)/,
  );
  assert.match(
    app,
    /els\.switchLogin\?\.addEventListener\('click', \(\) => openAccountPanel\('login', els\.loginBtn\)\)/,
  );
  // A same-origin deployment (the usual one) has a backend with no ?api=, and
  // its header must offer the account controls too.
  assert.match(app, /setupAccount\(''\)/);
});

test('a logged-in send goes to the account with nothing left to fill in', () => {
  // What the dialog does for a logged-in tab: the hidden block keeps the
  // session's credentials checked, so the payload carries them.
  const fields = accountFieldsState({
    enabled: true,
    username: LOGGED_IN.username,
    pin: LOGGED_IN.pin,
  });
  assert.equal(fields.valid, true);

  const body = buildSubmission({
    voter: LOGGED_IN.displayName,
    ranked: [{ id: 'aaaaaaaaaaa', artist: 'A', title: 'T' }],
    unranked: [],
    code: 'giF2ztga',
    account: fields,
  });
  assert.equal(body.username, 'ola.n');
  assert.equal(body.pin, '1234');
  // The name stays the voter's own answer: it is prefilled, still editable.
  assert.equal(body.voter, 'Ola Nowak');
  assert.equal(body.code, 'giF2ztga');
});

test('an anonymous send keeps asking for the optional account', () => {
  const off = accountFieldsState({ enabled: false, username: '', pin: '' });
  const body = buildSubmission({
    voter: 'Ktos Inny',
    ranked: [{ id: 'aaaaaaaaaaa', artist: 'A', title: 'T' }],
    unranked: [],
    account: off,
  });
  assert.equal('username' in body, false);
  assert.equal('pin' in body, false);
});

test('the dialog hides the account block and says where the vote lands', async () => {
  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');

  // The block and its one-line replacement exist in the markup the dialog is
  // built from.
  assert.match(app, /<div class="send-account" id="send-account">/);
  assert.match(app, /<p id="send-account-note" class="send-account-note" role="status" aria-live="polite" hidden><\/p>/);
  assert.match(app, /accountSection: \$\('#send-account'\)/);
  assert.match(app, /accountNote: \$\('#send-account-note'\)/);

  // Logged in: the whole "Konto (opcjonalnie)" block goes away, the note names
  // the account, and the voter name starts from the account's display name.
  assert.match(app, /if \(sendEls\.accountSection\) sendEls\.accountSection\.hidden = !!account;/);
  assert.match(app, /sendEls\.accountNote\.textContent = account/);
  assert.match(app, /`Głos zostanie przypisany do konta \$\{account\.displayName\}\.`/);
  assert.match(app, /const voter = account \? account\.displayName : readVoterName\(\);/);
  assert.match(app, /if \(voter\) sendEls\.name\.value = voter;/);

  const css = await readFile(new URL('../css/styles.css', import.meta.url), 'utf8');
  assert.match(css, /\.send-account-note \{/);
});

test('the account forms live in a floating bubble, not in the page flow', async () => {
  const html = await readFile(new URL('../index.html', import.meta.url), 'utf8');

  // The bubble belongs to the header: it hangs under the account buttons
  // instead of pushing the voting lists and the ranking down the page.
  assert.match(html, /<header class="site-header">[\s\S]*id="account"/);
  const bubble = html.match(/<section id="account"[^>]*>/);
  assert.ok(bubble, 'the page has no #account bubble');
  assert.match(bubble[0], /class="account-bubble"/);
  assert.match(bubble[0], /\shidden/);
  assert.match(bubble[0], /aria-labelledby="account-title"/);
  // It is no longer one of the page's panels.
  assert.ok(!bubble[0].includes('panel'), 'the bubble is still styled as a page panel');
  assert.match(html, /<h2 id="account-title">Twoje konto<\/h2>/);
  // A bubble carries its own way out.
  const close = html.match(/<button[\s\S]*?id="account-close-btn"[\s\S]*?<\/button>/);
  assert.ok(close, 'the bubble has no close button');
  assert.match(close[0], /type="button"/);
  assert.match(close[0], /aria-label="Zamknij panel konta"/);

  // <main> keeps the voting content only.
  const main = html.match(/<main id="main"[\s\S]*<\/main>/);
  assert.ok(main, 'the page has no <main>');
  assert.ok(!main[0].includes('id="account"'), 'the bubble still sits inside <main>');

  const css = await readFile(new URL('../css/styles.css', import.meta.url), 'utf8');
  // Anchored to the header box and floating above the page.
  assert.match(css, /\.header-inner \{[^}]*position: relative;/);
  assert.match(css, /\.account-bubble \{[^}]*position: absolute;/);
  assert.match(css, /\.account-bubble \{[^}]*z-index: 60;/);
  assert.match(css, /\.account-bubble::before \{/);
});

test('Esc, the close button or a click elsewhere puts the bubble away', async () => {
  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');

  assert.match(app, /accountClose: \$\('#account-close-btn'\)/);
  assert.match(app, /els\.accountClose\?\.addEventListener\('click', \(\) => closeAccountPanel\(\)\)/);
  // Escape closes it while it is open; the send dialog keeps its own Escape.
  assert.match(app, /event\.key !== 'Escape' \|\| ui\.accountMode === null/);
  // A press outside the bubble closes it — except on the three buttons that
  // own it, whose own clicks open or switch it.
  assert.match(
    app,
    /if \(target instanceof Element && target\.closest\('#login-btn, #account-toggle'\)\) \{/,
  );
  assert.match(app, /if \(els\.account && els\.account\.contains\(target\)\) return;/);
  // Closing repaints the header, so aria-expanded and the buttons agree again.
  const close = app.match(/function closeAccountPanel\(\) \{([\s\S]*?)\n\}/);
  assert.ok(close, 'app.js has no closeAccountPanel');
  assert.match(close[1], /ui\.accountMode = null/);
  assert.match(close[1], /renderAccountPanel\(\)/);
  assert.match(close[1], /ui\.accountOpener\?\.focus\(\)/);
});
