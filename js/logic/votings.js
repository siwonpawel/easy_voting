/**
 * The home page's "Otwarte głosowania" list: the public endpoint's URL, the
 * normalization of its payload and the list markup. Pure and DOM-free, so the
 * tests can drive it with a stubbed fetch.
 */

/**
 * The public list of votings that still accept votes. A null/empty apiBase
 * means "same origin", like the other backend links in the app.
 *
 * @param {string | null} [apiBase]
 * @returns {string}
 */
export function openVotingsUrl(apiBase = null) {
  return `${apiBaseFrom(apiBase)}/api/votings/open`;
}

/**
 * The closed half of the public list: votings whose deadline has passed, most
 * recently closed first. Same payload shape as openVotingsUrl.
 *
 * @param {string | null} [apiBase]
 * @returns {string}
 */
export function recentVotingsUrl(apiBase = null) {
  return `${apiBaseFrom(apiBase)}/api/votings/recent`;
}

/**
 * The public short link of a voting: its join/vote page on the backend.
 *
 * @param {string} code
 * @param {string | null} [apiBase]
 * @returns {string}
 */
export function votingHref(code, apiBase = null) {
  return `${apiBaseFrom(apiBase)}/v/${encodeURIComponent(String(code))}`;
}

/**
 * A voting's organizer panel. It needs no PIN once the deadline passed, which
 * is why the closed list links to it as "Wyniki".
 *
 * @param {string} code
 * @param {string | null} [apiBase]
 * @returns {string}
 */
export function statsHref(code, apiBase = null) {
  return `${apiBaseFrom(apiBase)}/stats/${encodeURIComponent(String(code))}`;
}

/**
 * Format a voting deadline as "do 31.12.2026, 21:00" (Polish locale). An
 * absent or unparseable deadline renders as an empty string, so callers can
 * simply omit it.
 *
 * @param {string | null | undefined} deadline RFC3339 string or null
 * @returns {string}
 */
export function formatVotingDeadline(deadline) {
  if (typeof deadline !== 'string' || deadline.trim() === '') return '';
  const date = new Date(deadline);
  if (Number.isNaN(date.getTime())) return '';

  const formatted = new Intl.DateTimeFormat('pl-PL', {
    day: '2-digit',
    month: '2-digit',
    year: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  }).format(date);
  return `do ${formatted}`;
}

/**
 * The timing of one voting (`GET /api/votings/{key}`): whether it accepts votes
 * yet and its deadline. The send dialog polls it while it is open, to show how
 * much time is left.
 *
 * @param {string} votingKey comma-joined sorted song ids
 * @param {string | null} [apiBase]
 * @returns {string}
 */
export function votingMetaUrl(votingKey, apiBase = null) {
  return `${apiBaseFrom(apiBase)}/api/votings/${encodeURIComponent(String(votingKey ?? ''))}`;
}

/**
 * How long a voting still accepts votes, as "Głosowanie kończy się za 3 d 04
 * godz. 12 min" — days and hours only when there are any, minutes and seconds
 * once less than an hour is left, seconds alone in the last minute. An absent,
 * unparseable or already passed deadline renders as an empty string: the caller
 * then shows no countdown line at all.
 *
 * The deadline is parsed as the RFC3339 instant it is, so the countdown is
 * against the visitor's own clock whatever timezone the server runs in.
 *
 * @param {string | null | undefined} deadline RFC3339 string or null
 * @param {Date | number} [now] current moment (defaults to now)
 * @returns {string}
 */
export function formatRemainingTime(deadline, now = new Date()) {
  if (typeof deadline !== 'string' || deadline.trim() === '') return '';
  const due = new Date(deadline);
  if (Number.isNaN(due.getTime())) return '';
  const current = now instanceof Date ? now.getTime() : Number(now);
  if (!Number.isFinite(current)) return '';

  // Round up, so a second is never lost: the last second before the deadline
  // reads "1 s", never "0 s".
  const total = Math.ceil((due.getTime() - current) / 1000);
  if (total <= 0) return '';

  const days = Math.floor(total / 86400);
  const hours = Math.floor((total % 86400) / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const seconds = total % 60;
  const pad = (value) => String(value).padStart(2, '0');

  const parts = [];
  if (days > 0) parts.push(`${days} d`);
  if (days > 0 || hours > 0) parts.push(`${pad(hours)} godz.`);
  if (days > 0 || hours > 0 || minutes > 0) parts.push(`${pad(minutes)} min`);
  parts.push(`${pad(seconds)} s`);
  return `Głosowanie kończy się za ${parts.join(' ')}`;
}

/**
 * Fetch one voting's timing. Never throws: an unreachable backend, a non-2xx
 * answer (an old `?v=` link's key is a 404) or a malformed payload all yield
 * `{ ok: false }`, so the dialog can quietly show no countdown.
 *
 * @param {typeof fetch} fetchImpl
 * @param {string} url
 * @returns {Promise<{ ok: boolean, started: boolean, deadline: string | null }>}
 */
export async function fetchVotingMeta(fetchImpl, url) {
  try {
    const response = await fetchImpl(url, { headers: { Accept: 'application/json' } });
    if (!response || !response.ok) return { ok: false, started: false, deadline: null };
    const data = await response.json();
    const deadline =
      typeof data?.deadline === 'string' && data.deadline.trim() !== '' ? data.deadline : null;
    return { ok: true, started: data?.started === true, deadline };
  } catch {
    return { ok: false, started: false, deadline: null };
  }
}

/**
 * One voter's submissions in one voting (`GET /api/votings/{key}/voters/{name}`):
 * what "Pokaż historię" reads, and what a logged-in tab asks before showing the
 * standings of a vote it already sent.
 *
 * @param {string} votingKey comma-joined sorted song ids
 * @param {string} voter
 * @param {string | null} [apiBase]
 * @returns {string}
 */
export function voterHistoryUrl(votingKey, voter, apiBase = null) {
  const key = encodeURIComponent(String(votingKey ?? ''));
  return `${apiBaseFrom(apiBase)}/api/votings/${key}/voters/${encodeURIComponent(String(voter ?? ''))}`;
}

/**
 * Fetch one voter's history. Never throws: an unreachable backend, a non-2xx
 * answer or a malformed body all yield `{ ok: false }`, so each caller decides
 * between a Polish error line and silence.
 *
 * @param {typeof fetch} fetchImpl
 * @param {string} url
 * @returns {Promise<{ ok: boolean, data: object | null }>}
 */
export async function fetchVoterHistory(fetchImpl, url) {
  try {
    const response = await fetchImpl(url, { headers: { Accept: 'application/json' } });
    if (!response || !response.ok) return { ok: false, data: null };
    return { ok: true, data: await response.json() };
  } catch {
    return { ok: false, data: null };
  }
}

/**
 * Whether a history payload holds at least one submission. The endpoint answers
 * `{ voter, count, submissions }`, so either half proves the vote exists.
 *
 * @param {unknown} data
 * @returns {boolean}
 */
export function historyHasSubmission(data) {
  if (Array.isArray(data?.submissions) && data.submissions.length > 0) return true;
  return Number.isFinite(data?.count) && data.count > 0;
}

/**
 * The send dialog's open-time check: a tab logged into an account that opens the
 * dialog on a name which already has a submission in this voting gets the
 * standings pulled by itself, through the very same `loadTotals` a send uses.
 *
 * Anonymous tabs never ask (no request at all), a name without a submission and
 * a failed lookup leave the dialog exactly as it was, and `isCurrent` is the
 * caller's staleness check: the answer for a dialog that was closed (or
 * reopened) meanwhile must not trigger anything.
 *
 * @param {{
 *   account?: object | null,
 *   voter?: string,
 *   fetchImpl: typeof fetch,
 *   url: string,
 *   isCurrent?: () => boolean,
 *   loadTotals: () => void,
 * }} options
 * @returns {Promise<boolean>} whether the standings were asked for
 */
export async function pullOwnTotals({
  account = null,
  voter = '',
  fetchImpl,
  url,
  isCurrent = () => true,
  loadTotals = () => {},
} = {}) {
  if (!account) return false;
  if (typeof voter !== 'string' || voter.trim() === '') return false;

  const result = await fetchVoterHistory(fetchImpl, url);
  // A closed or reopened dialog no longer wants this answer.
  if (!isCurrent()) return false;
  if (!result.ok || !historyHasSubmission(result.data)) return false;

  loadTotals();
  return true;
}

/**
 * Normalize either list endpoint's payload into list items. Anything without a
 * usable code is dropped; a missing title falls back to the code so a link is
 * always labelled.
 *
 * @param {unknown} data
 * @returns {{ code: string, title: string, deadline: string | null }[]}
 */
export function votingItems(data) {
  const raw = Array.isArray(data?.votings) ? data.votings : [];
  const items = [];
  const seen = new Set();
  for (const entry of raw) {
    const code = typeof entry?.code === 'string' ? entry.code.trim() : '';
    if (code === '' || seen.has(code)) continue;
    seen.add(code);
    const title = typeof entry?.title === 'string' ? entry.title.trim() : '';
    const deadline = typeof entry?.deadline === 'string' && entry.deadline !== '' ? entry.deadline : null;
    items.push({ code, title: title === '' ? code : title, deadline });
  }
  return items;
}

/**
 * The list markup of the "Otwarte głosowania" section: one link per voting,
 * the deadline appended when the voting has one. Empty when there is nothing
 * to show.
 *
 * @param {{ code: string, title: string, deadline: string | null }[]} items
 * @param {string | null} [apiBase]
 * @returns {string}
 */
export function openVotingsMarkup(items, apiBase = null) {
  return votingListMarkup(items, apiBase, false);
}

/**
 * The list markup of the "Zakończone głosowania" section: the same row as the
 * open list plus a "Wyniki" link to the voting's stats panel, which is public
 * once the deadline passed.
 *
 * @param {{ code: string, title: string, deadline: string | null }[]} items
 * @param {string | null} [apiBase]
 * @returns {string}
 */
export function closedVotingsMarkup(items, apiBase = null) {
  return votingListMarkup(items, apiBase, true);
}

/** Shared row builder of both lists. */
function votingListMarkup(items, apiBase, withResults) {
  if (!Array.isArray(items)) return '';
  return items
    .map((item) => {
      const deadline = formatVotingDeadline(item?.deadline);
      const when = deadline === '' ? '' : ` <span class="voting-list-deadline">${esc(deadline)}</span>`;
      const results = withResults
        ? `<a class="voting-list-results" href="${esc(statsHref(item.code, apiBase))}">Wyniki</a>`
        : '';
      return `<li class="voting-list-item"><a class="voting-list-link" href="${esc(
        votingHref(item.code, apiBase),
      )}">${esc(item.title)}</a>${when}${results}</li>`;
    })
    .join('');
}

/**
 * Fetch one voting list (open or recent). Never throws: an unreachable
 * backend, a non-2xx answer or a malformed payload all yield `{ ok: false }`,
 * so the page can stay quiet instead of showing an error.
 *
 * @param {typeof fetch} fetchImpl
 * @param {string} url
 * @returns {Promise<{ ok: boolean, items: { code: string, title: string, deadline: string | null }[] }>}
 */
export async function fetchVotingList(fetchImpl, url) {
  try {
    const response = await fetchImpl(url, { headers: { Accept: 'application/json' } });
    if (!response || !response.ok) return { ok: false, items: [] };
    return { ok: true, items: votingItems(await response.json()) };
  } catch {
    return { ok: false, items: [] };
  }
}

/** Trim a trailing slash so hrefs never double up; null means same origin. */
function apiBaseFrom(apiBase) {
  return typeof apiBase === 'string' ? apiBase.replace(/\/+$/, '') : '';
}

/** Minimal HTML escaping for the markup above. */
function esc(value) {
  return String(value).replace(/[&<>"']/g, (character) => {
    switch (character) {
      case '&':
        return '&amp;';
      case '<':
        return '&lt;';
      case '>':
        return '&gt;';
      case '"':
        return '&quot;';
      default:
        return '&#39;';
    }
  });
}
