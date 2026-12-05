import test from 'node:test';
import assert from 'node:assert/strict';

import {
  ACCOUNT_INCOMPLETE_MESSAGE,
  accountFieldsState,
  buildSubmission,
} from '../js/logic/submission.js';

// The friend's rule: the only mandatory answer in the send form is the name.
// "Przypisz do konta" is a checkbox, so an unchecked box means an anonymous
// vote that carries no username/pin at all — and a checked box means both
// fields must be valid before the submit button opens.

const RANKED = [
  { id: 'abc', artist: 'Justyna Steczkowska', title: 'Gaja' },
  { id: 'def', artist: 'Bambie Thug', title: 'Doomsday Blue' },
];
const UNRANKED = [{ id: 'ghi', artist: '', title: '' }];

test('an unchecked box keeps the vote anonymous: no username, no pin', () => {
  const payload = buildSubmission({
    voter: '  Ola  ',
    ranked: RANKED,
    unranked: UNRANKED,
    account: { enabled: false, username: 'ola.n', pin: '1234' },
  });
  assert.deepEqual(payload, {
    voter: 'Ola',
    ranked: RANKED,
    unranked: UNRANKED,
  });
  assert.ok(!('username' in payload));
  assert.ok(!('pin' in payload));
});

test('a checked box sends the trimmed pair with the vote', () => {
  const payload = buildSubmission({
    voter: 'Ola',
    ranked: RANKED,
    account: { enabled: true, username: '  ola.n  ', pin: ' 1234 ' },
  });
  assert.equal(payload.username, 'ola.n');
  assert.equal(payload.pin, '1234');
  // Nothing else sneaked in: unranked defaults to an empty list.
  assert.deepEqual(payload.unranked, []);
});

test('the logged-in tab always votes with its account (box pre-checked, locked)', () => {
  // The dialog locks the box on and copies the tab's credentials, so the
  // payload of a logged-in vote is exactly the account pair.
  const account = { enabled: true, username: 'ola.n', pin: '1234' };
  const payload = buildSubmission({ voter: 'Ola', ranked: RANKED, account });
  assert.equal(payload.username, 'ola.n');
  assert.equal(payload.pin, '1234');
  // Even an empty box value cannot make it anonymous while logged in: the
  // caller passes enabled from the locked checkbox / ui.account.
  assert.equal(accountFieldsState({ ...account, enabled: true }).enabled, true);
});

test('a checked box with a half-filled pair sends no credentials', () => {
  for (const account of [
    { enabled: true, username: 'ola.n', pin: '' },
    { enabled: true, username: '', pin: '1234' },
    { enabled: true, username: '   ', pin: '   ' },
  ]) {
    const payload = buildSubmission({ voter: 'Ola', ranked: RANKED, account });
    assert.ok(!('username' in payload), JSON.stringify(account));
    assert.ok(!('pin' in payload), JSON.stringify(account));
    // …and the submit stays blocked, see accountFieldsState below.
    assert.equal(accountFieldsState(account).valid, false);
  }
});

test('the voting code travels only when the link carried ?c=', () => {
  assert.ok(!('code' in buildSubmission({ voter: 'Ola', ranked: RANKED })));
  assert.ok(!('code' in buildSubmission({ voter: 'Ola', ranked: RANKED, code: '' })));
  assert.ok(!('code' in buildSubmission({ voter: 'Ola', ranked: RANKED, code: null })));
  assert.equal(buildSubmission({ voter: 'Ola', ranked: RANKED, code: 'giF2ztga' }).code, 'giF2ztga');
});

test('buildSubmission tolerates an empty call', () => {
  assert.deepEqual(buildSubmission(), { voter: '', ranked: [], unranked: [] });
});

test('accountFieldsState: off means the pair does not matter', () => {
  for (const fields of [
    { enabled: false },
    { enabled: false, username: 'ola.n', pin: '1234' },
    { enabled: false, username: 'ab', pin: 'x' },
    { enabled: undefined, username: 'ab', pin: 'x' },
  ]) {
    const state = accountFieldsState(fields);
    assert.equal(state.enabled, false, JSON.stringify(fields));
    assert.equal(state.valid, true, JSON.stringify(fields));
    assert.equal(state.message, '');
  }
});

test('accountFieldsState: on requires the backend rules for both fields', () => {
  assert.deepEqual(accountFieldsState({ enabled: true, username: ' ola.n ', pin: ' 1234 ' }), {
    enabled: true,
    username: 'ola.n',
    pin: '1234',
    valid: true,
    message: '',
  });

  const short = accountFieldsState({ enabled: true, username: 'ab', pin: '1234' });
  assert.equal(short.valid, false);
  assert.equal(short.message, ACCOUNT_INCOMPLETE_MESSAGE);

  const spaces = accountFieldsState({ enabled: true, username: 'ola n', pin: '1234' });
  assert.equal(spaces.valid, false);

  const pin = accountFieldsState({ enabled: true, username: 'ola.n', pin: '12' });
  assert.equal(pin.valid, false);
  assert.equal(pin.message, ACCOUNT_INCOMPLETE_MESSAGE);

  const empty = accountFieldsState({ enabled: true });
  assert.equal(empty.valid, false);
  assert.equal(empty.message, ACCOUNT_INCOMPLETE_MESSAGE);
  // The message points at the checkbox, so the anonymous way out is obvious.
  assert.match(empty.message, /Przypisz do konta/);
});

// The send dialog answers the two backend refusals of a managed voting with a
// Polish status line instead of the generic failure: 410 (voting closed) and
// 403 (voting scheduled for later, not started yet).

test('app.js explains a closed and a not-started voting in Polish', async () => {
  const { readFile } = await import('node:fs/promises');
  const app = await readFile(new URL('../js/app.js', import.meta.url), 'utf8');

  assert.match(app, /if \(response\.status === 410\) \{/);
  assert.match(app, /Głosowanie zostało zakończone — wyniki nie zostały wysłane\./);
  assert.match(app, /if \(response\.status === 403\) \{/);
  assert.match(app, /Głosowanie jeszcze się nie rozpoczęło — wyniki nie zostały wysłane\./);
  // Both branches return, so neither falls through to the generic error.
  const forbidden = app.slice(app.indexOf('response.status === 403'));
  assert.match(forbidden, /return;/, 'the 403 branch must return');
});
