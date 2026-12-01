/**
 * What the send dialog submits: the voter name, the ranked songs and the
 * optional account the vote is assigned to. Pure and DOM-free, so the tests
 * can check the payload (and the account gating) without a page.
 */

import { PIN_PATTERN, USERNAME_PATTERN } from './account.js';

/**
 * Shown when "Przypisz do konta" is checked but the pair is incomplete: the
 * anonymous vote stays one click away instead of silently dropping the account.
 */
export const ACCOUNT_INCOMPLETE_MESSAGE =
  'Podaj nazwę użytkownika i PIN (4-8 cyfr) albo odznacz „Przypisz do konta”.';

/**
 * The state of the account section: only a checked box (or a logged-in tab)
 * makes the username + PIN matter, and then both must be well formed.
 *
 * @param {{ enabled?: boolean, username?: string, pin?: string }} [fields]
 * @returns {{ enabled: boolean, username: string, pin: string, valid: boolean, message: string }}
 */
export function accountFieldsState({ enabled = false, username = '', pin = '' } = {}) {
  const name = typeof username === 'string' ? username.trim() : '';
  const code = typeof pin === 'string' ? pin.trim() : '';
  const on = enabled === true;
  const valid = !on || (USERNAME_PATTERN.test(name) && PIN_PATTERN.test(code));
  return {
    enabled: on,
    username: name,
    pin: code,
    valid,
    message: valid ? '' : ACCOUNT_INCOMPLETE_MESSAGE,
  };
}

/**
 * The JSON body of a submission. The voter name is the only mandatory answer;
 * the account fields are appended only when the box is checked (or the tab is
 * logged in) and both are filled — otherwise the vote is anonymous and carries
 * no username/pin at all. The voting code appears only when the link had ?c=…
 *
 * @param {{
 *   voter?: string,
 *   ranked?: Array<{ id: string, artist: string, title: string }>,
 *   unranked?: Array<{ id: string, artist: string, title: string }>,
 *   code?: string | null,
 *   account?: { enabled?: boolean, username?: string, pin?: string },
 * }} [submission]
 * @returns {{ voter: string, ranked: unknown[], unranked: unknown[], code?: string, username?: string, pin?: string }}
 */
export function buildSubmission({
  voter = '',
  ranked = [],
  unranked = [],
  code = null,
  account = { enabled: false },
} = {}) {
  const submission = {
    voter: typeof voter === 'string' ? voter.trim() : '',
    ranked: Array.isArray(ranked) ? ranked : [],
    unranked: Array.isArray(unranked) ? unranked : [],
  };
  if (typeof code === 'string' && code !== '') submission.code = code;

  const fields = accountFieldsState(account);
  if (fields.enabled && fields.username !== '' && fields.pin !== '') {
    submission.username = fields.username;
    submission.pin = fields.pin;
  }
  return submission;
}
