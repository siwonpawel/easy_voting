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
