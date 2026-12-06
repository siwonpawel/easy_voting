/**
 * The voter's account, as the SPA handles it: the login endpoint, the
 * credential shape and the tab-scoped session the voting dialog reuses.
 *
 * There is no token or cookie: the PIN the voter typed is kept in
 * sessionStorage for this tab only (never localStorage), and every submission
 * resends username + PIN, where the backend verifies them again. Closing the
 * tab ends the session.
 *
 * Pure and DOM-free: callers pass the storage and fetch they want, so the
 * tests drive it without a browser.
 */

/** Account username: the backend's rule, 3–64 of [A-Za-z0-9._-]. */
export const USERNAME_PATTERN = /^[A-Za-z0-9._-]{3,64}$/;

/** Account PIN: 4–8 digits (the backend's rule). */
export const PIN_PATTERN = /^\d{4,8}$/;

/** sessionStorage key of the logged-in account (tab-scoped, PIN included). */
export const ACCOUNT_STORAGE_KEY = 'easy-voting:account';

/** The login endpoint on the chosen base; a null base means same origin. */
export function loginUrl(apiBase = null) {
  const base = typeof apiBase === 'string' ? apiBase.replace(/\/+$/, '') : '';
  return `${base}/api/login`;
}

/** The registration endpoint on the chosen base; null means same origin. */
export function registerUrl(apiBase = null) {
  const base = typeof apiBase === 'string' ? apiBase.replace(/\/+$/, '') : '';
  return `${base}/api/register`;
}

/** Optional account display name ("Imię/pseudonim"): 2–64 characters. */
export const DISPLAY_NAME_MIN = 2;
export const DISPLAY_NAME_MAX = 64;

/** The Polish message of a duplicate registration (the backend's own answer). */
export const DUPLICATE_ACCOUNT_MESSAGE = 'Konto o tej nazwie już istnieje.';

/**
 * Validate the optional display name of a new account: empty is fine (the
 * username stands in for it), otherwise 2–64 characters.
 *
 * @param {string} displayName
 * @returns {string} Polish error message, or '' when valid
 */
export function displayNameValidation(displayName) {
  const name = typeof displayName === 'string' ? displayName.trim() : '';
  if (name === '') return '';
  const length = [...name].length;
  if (length < DISPLAY_NAME_MIN || length > DISPLAY_NAME_MAX) {
    return 'Imię/pseudonim: 2–64 znaki (albo zostaw puste).';
  }
  return '';
}

/**
 * Validate a registration form before any request: the same username + PIN
 * rules as the login, plus the optional display name.
 *
 * @param {string} username
 * @param {string} pin
 * @param {string} [displayName]
 * @returns {string} Polish error message, or '' when valid
 */
export function registerValidation(username, pin, displayName = '') {
  const invalid = accountValidation(username, pin);
  if (invalid !== '') return invalid;
  return displayNameValidation(displayName);
}

/**
 * Create an account up front, without waiting for a vote to invent it. Never
 * throws: a duplicate name, a rejected form and an unreachable backend all come
 * back as `{ ok: false }` with a Polish message and a machine-readable
 * `reason`.
 *
 * @param {typeof fetch} fetchImpl
 * @param {string} url
 * @param {{ username?: string, pin?: string, displayName?: string }} [form]
 * @returns {Promise<{ ok: boolean, account: { username: string, pin: string, displayName: string } | null, reason: string, message: string }>}
 */
export async function registerAccount(fetchImpl, url, { username = '', pin = '', displayName = '' } = {}) {
  const name = typeof username === 'string' ? username.trim() : '';
  const code = typeof pin === 'string' ? pin.trim() : '';
  const display = typeof displayName === 'string' ? displayName.trim() : '';

  const invalid = registerValidation(name, code, display);
  if (invalid !== '') {
    return { ok: false, account: null, reason: 'invalid', message: invalid };
  }

  try {
    const response = await fetchImpl(url, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: name, pin: code, displayName: display }),
    });
    // The backend answers "already taken" with 409 and its own Polish message;
    // keep that wording and fall back to ours when the body carries none.
    const body = response && !response.ok ? await readError(response) : '';
    if (response && response.status === 409) {
      return {
        ok: false,
        account: null,
        reason: 'duplicate',
        message: body || DUPLICATE_ACCOUNT_MESSAGE,
      };
    }
    if (!response || !response.ok) {
      return {
        ok: false,
        account: null,
        reason: 'rejected',
        message: body || 'Nie udało się utworzyć konta — sprawdź adres serwera i spróbuj ponownie.',
      };
    }
    const data = await response.json();
    const account = normalizeAccount(data, code);
    if (!account) {
      return {
        ok: false,
        account: null,
        reason: 'rejected',
        message: 'Serwer zwrócił nieoczekiwaną odpowiedź — spróbuj ponownie.',
      };
    }
    return { ok: true, account, reason: '', message: '' };
  } catch {
    return {
      ok: false,
      account: null,
      reason: 'unreachable',
      message: 'Nie udało się połączyć z serwerem — sprawdź adres serwera i spróbuj ponownie.',
    };
  }
}

/** The logout endpoint on the chosen base; null means same origin. */
export function logoutUrl(apiBase = null) {
  const base = typeof apiBase === 'string' ? apiBase.replace(/\/+$/, '') : '';
  return `${base}/api/logout`;
}

/**
 * End the browser's session, not just this tab's: the backend drops the account
 * cookie that /me and the create wizard read, while the SPA clears its own copy
 * of the credentials separately. Never throws — logging out locally has to work
 * even when the backend is unreachable.
 *
 * @param {typeof fetch} fetchImpl
 * @param {string} url
 * @returns {Promise<boolean>} whether the backend confirmed it
 */
export async function logout(fetchImpl, url) {
  try {
    const response = await fetchImpl(url, { method: 'POST' });
    return !!(response && response.ok);
  } catch {
    return false;
  }
}

/**
 * The `error` string of a refused response, or '' when the body carries none
 * (a failed request may answer with nothing readable at all).
 *
 * @param {{ json?: () => Promise<unknown> } | null | undefined} response
 * @returns {Promise<string>}
 */
async function readError(response) {
  if (!response || typeof response.json !== 'function') return '';
  try {
    const data = await response.json();
    const message = typeof data?.error === 'string' ? data.error.trim() : '';
    return message;
  } catch {
    return '';
  }
}

/**
 * Validate a username + PIN pair the way the backend does before a request is
 * made. Returns an empty message when both are well formed.
 *
 * @param {string} username
 * @param {string} pin
 * @returns {string} Polish error message, or '' when valid
 */
export function accountValidation(username, pin) {
  const name = typeof username === 'string' ? username.trim() : '';
  const code = typeof pin === 'string' ? pin.trim() : '';
  if (!USERNAME_PATTERN.test(name)) {
    return 'Nazwa użytkownika: 3–64 znaki (litery, cyfry, kropka, kreska, podkreślenie).';
  }
  if (!PIN_PATTERN.test(code)) {
    return 'PIN: 4–8 cyfr.';
  }
  return '';
}

/**
 * Log in with a username + PIN. Never throws: an unreachable backend, a wrong
 * PIN and an unknown account all come back as `{ ok: false }` with a Polish
 * message and a machine-readable `reason`.
 *
 * @param {typeof fetch} fetchImpl
 * @param {string} url
 * @param {string} username
 * @param {string} pin
 * @returns {Promise<{ ok: boolean, account: { username: string, displayName: string } | null, reason: string, message: string }>}
 */
export async function login(fetchImpl, url, username, pin) {
  const name = typeof username === 'string' ? username.trim() : '';
  const code = typeof pin === 'string' ? pin.trim() : '';

  const invalid = accountValidation(name, code);
  if (invalid !== '') {
    return { ok: false, account: null, reason: 'invalid', message: invalid };
  }

  try {
    const response = await fetchImpl(url, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: name, pin: code }),
    });
    if (response && response.status === 401) {
      return {
        ok: false,
        account: null,
        reason: 'bad-credentials',
        message: 'Nieprawidłowa nazwa użytkownika lub PIN.',
      };
    }
    if (!response || !response.ok) {
      return {
        ok: false,
        account: null,
        reason: 'rejected',
        message: 'Nie udało się zalogować — sprawdź adres serwera i spróbuj ponownie.',
      };
    }
    const data = await response.json();
    const account = normalizeAccount(data, code);
    if (!account) {
      return {
        ok: false,
        account: null,
        reason: 'rejected',
        message: 'Serwer zwrócił nieoczekiwaną odpowiedź — spróbuj ponownie.',
      };
    }
    return { ok: true, account, reason: '', message: '' };
  } catch {
    return {
      ok: false,
      account: null,
      reason: 'unreachable',
      message: 'Nie udało się połączyć z serwerem — sprawdź adres serwera i spróbuj ponownie.',
    };
  }
}

/**
 * The session account as the voting dialog needs it: the username, the PIN
 * that goes back with every submission, and the display name to greet with.
 * Returns null for anything unusable.
 *
 * @param {unknown} data
 * @param {string} pin
 * @returns {{ username: string, pin: string, displayName: string } | null}
 */
export function normalizeAccount(data, pin) {
  const username = typeof data?.username === 'string' ? data.username.trim() : '';
  if (!USERNAME_PATTERN.test(username) || !PIN_PATTERN.test(pin)) return null;
  const displayName = typeof data?.displayName === 'string' ? data.displayName.trim() : '';
  return { username, pin, displayName: displayName === '' ? username : displayName };
}

/**
 * Read the tab's account. Storage failures (blocked or full sessionStorage)
 * simply mean "not logged in", never an exception.
 *
 * @param {Storage | null} storage
 * @returns {{ username: string, pin: string, displayName: string } | null}
 */
export function readAccount(storage) {
  if (!storage || typeof storage.getItem !== 'function') return null;
  let raw;
  try {
    raw = storage.getItem(ACCOUNT_STORAGE_KEY);
  } catch {
    return null;
  }
  if (typeof raw !== 'string' || raw === '') return null;
  try {
    const parsed = JSON.parse(raw);
    return normalizeAccount(parsed, parsed?.pin);
  } catch {
    return null;
  }
}

/**
 * Remember the account for this tab. Returns false when storage refuses it
 * (the login still works for the current page, it just will not survive the
 * navigation to a voting page).
 *
 * @param {Storage | null} storage
 * @param {{ username: string, pin: string, displayName: string }} account
 * @returns {boolean}
 */
export function saveAccount(storage, account) {
  if (!storage || typeof storage.setItem !== 'function') return false;
  try {
    storage.setItem(
      ACCOUNT_STORAGE_KEY,
      JSON.stringify({
        username: account.username,
        pin: account.pin,
        displayName: account.displayName,
      }),
    );
    return true;
  } catch {
    return false;
  }
}

/**
 * End the tab's session, so the next vote can be anonymous again.
 *
 * @param {Storage | null} storage
 * @returns {void}
 */
export function clearAccount(storage) {
  if (!storage || typeof storage.removeItem !== 'function') return;
  try {
    storage.removeItem(ACCOUNT_STORAGE_KEY);
  } catch {
    /* A blocked sessionStorage cannot hold a session anyway. */
  }
}

/**
 * The Polish greeting of the logged-in state.
 *
 * @param {{ username: string, displayName: string } | null} account
 * @returns {string}
 */
export function accountGreeting(account) {
  if (!account) return '';
  return account.displayName === account.username
    ? `Zalogowany jako ${account.username}.`
    : `Zalogowany jako ${account.displayName} (${account.username}).`;
}

/**
 * The header's "Twoje konto" toggle: a plain invitation when the tab votes
 * anonymously, and the account's name once it is logged in — so the header
 * shows the session without opening the panel.
 *
 * @param {{ username: string, displayName: string } | null} account
 * @returns {string}
 */
export function accountToggleLabel(account) {
  if (!account) return 'Twoje konto';
  return `Twoje konto: ${account.displayName}`;
}

/**
 * Which account controls a header shows. The anonymous state is the single
 * "Zaloguj" button, whose bubble carries the create-account face inside it
 * (both start a session); the logged-in state trades it for the one toggle
 * that opens the account bubble, which then holds the greeting, the personal
 * dashboard link and "Wyloguj". Without a backend there is nothing to log in
 * to, so every control stays hidden.
 *
 * @param {{ username: string, displayName: string } | null} account
 * @param {{ hasBase?: boolean, mode?: 'login' | 'register' | null }} [opts]
 * @returns {{ login: boolean, toggle: boolean, panel: boolean }}
 */
export function accountControls(account, { hasBase = false, mode = null } = {}) {
  const loggedIn = !!account;
  const base = hasBase === true;
  return {
    login: base && !loggedIn,
    toggle: base && loggedIn,
    panel: base && (mode === 'login' || mode === 'register'),
  };
}

/**
 * The personal dashboard's address on the chosen base (a null base means the
 * same origin, which is how the app is deployed).
 *
 * @param {string | null} [apiBase]
 * @returns {string}
 */
export function dashboardUrl(apiBase = null) {
  const base = typeof apiBase === 'string' ? apiBase.replace(/\/+$/, '') : '';
  return `${base}/me`;
}

/**
 * The form fields that hand the tab's session to the dashboard. /me does not
 * read the SPA's session — it logs in through its own POST form and keeps a
 * cookie — so the dashboard link posts exactly what the voter typed once, and
 * the page never asks again. Null without a session: /me then shows its form.
 *
 * @param {{ username: string, pin: string } | null} account
 * @returns {{ username: string, pin: string } | null}
 */
export function dashboardLogin(account) {
  if (!account || typeof account.username !== 'string' || typeof account.pin !== 'string') {
    return null;
  }
  return { username: account.username, pin: account.pin };
}
