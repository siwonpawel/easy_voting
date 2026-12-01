/**
 * The live standings of a voting (`GET /api/votings/{key}/totals`), as the send
 * dialog shows them once a vote was saved: the endpoint's URL, the
 * normalization of its payload and the markup of the "Aktualne wyniki"
 * section. Pure and DOM-free, so the tests can drive it without a page.
 */

import { songLabel } from './results.js';

/** Shown when nobody has voted yet (or every song is still at 0). */
export const TOTALS_EMPTY_MESSAGE = 'Brak oddanych głosów — wyniki pojawią się po pierwszym głosie.';

/** The muted second line: the vote was saved, only the standings are missing. */
export const TOTALS_ERROR_MESSAGE = 'Nie udało się pobrać aktualnych wyników.';

/**
 * The public endpoint of a voting's standings. A null/empty apiBase means
 * "same origin", like the app's other backend links.
 *
 * @param {string} votingKey comma-joined sorted song ids
 * @param {string | null} [apiBase]
 * @returns {string}
 */
export function totalsUrl(votingKey, apiBase = null) {
  const base = typeof apiBase === 'string' ? apiBase.replace(/\/+$/, '') : '';
  return `${base}/api/votings/${encodeURIComponent(String(votingKey ?? ''))}/totals`;
}

/**
 * Normalize the totals payload into rows, ordered by points (desc), then by
 * vote count when the payload carries one, then by label. A song with a
 * non-numeric score counts as 0 points, so it still appears in the standings.
 *
 * @param {{ totals?: Array<{ id?: string, artist?: string, title?: string, country?: string, year?: number | null, points?: number, votes?: number }> } | null} data
 * @returns {{ id: string, label: string, points: number, votes: number | null }[]}
 */
export function totalRows(data) {
  const raw = Array.isArray(data?.totals) ? data.totals : [];
  const rows = [];
  const seen = new Set();
  for (const entry of raw) {
    const id = typeof entry?.id === 'string' ? entry.id.trim() : '';
    if (id === '' || seen.has(id)) continue;
    seen.add(id);
    rows.push({
      id,
      label: songLabel({ id, ...entry }),
      points: Number.isFinite(entry?.points) && entry.points > 0 ? Math.round(entry.points) : 0,
      votes: Number.isFinite(entry?.votes) && entry.votes >= 0 ? Math.round(entry.votes) : null,
    });
  }
  return rows.sort(compareRows);
}

/**
 * The list of the standings: one row per song with its points, plus the vote
 * count when the payload carries one. An empty list says so instead of
 * rendering nothing.
 *
 * @param {{ id: string, label: string, points: number, votes: number | null }[]} rows
 * @returns {string}
 */
export function totalsMarkup(rows) {
  if (!Array.isArray(rows) || rows.length === 0) {
    return `<p class="totals-empty">${esc(TOTALS_EMPTY_MESSAGE)}</p>`;
  }
  const items = rows
    .map((row) => {
      const votes =
        row?.votes === null || row?.votes === undefined
          ? ''
          : ` <span class="totals-votes">${esc(row.votes)} gł.</span>`;
      return `<li><span class="send-review-points">${esc(row?.points ?? 0)} pkt</span> — ${esc(
        row?.label ?? '',
      )}${votes}</li>`;
    })
    .join('');
  return `<ol class="send-history-list totals-list">${items}</ol>`;
}

/**
 * The whole inner markup of the "Aktualne wyniki" section: the title with its
 * "Odśwież" button, the standings, and — only when the fetch failed — the
 * muted note that the results could not be loaded. A load in progress says so
 * and never shows stale rows.
 *
 * @param {{ rows?: { id: string, label: string, points: number, votes: number | null }[], error?: boolean, loading?: boolean }} [state]
 * @returns {string}
 */
export function totalsSectionMarkup({ rows = [], error = false, loading = false } = {}) {
  // A failed fetch shows the failure note alone: no stale list, and the note
  // stays inside this section so the saved-vote status keeps reading as saved.
  let body = '';
  if (loading) body = '<p class="totals-empty">Pobieram aktualne wyniki…</p>';
  else if (error) body = `<p class="totals-error">${esc(TOTALS_ERROR_MESSAGE)}</p>`;
  else body = totalsMarkup(rows);

  return `<p class="send-history-title">Aktualne wyniki <button class="totals-refresh" type="button" data-totals-refresh${
    loading ? ' disabled' : ''
  }>Odśwież</button></p>${body}`;
}

/** Points first, then the vote count (when known), then the label. */
function compareRows(a, b) {
  if (a.points !== b.points) return b.points - a.points;
  const votesA = a.votes ?? -1;
  const votesB = b.votes ?? -1;
  if (votesA !== votesB) return votesB - votesA;
  const byLabel = a.label.localeCompare(b.label, 'pl');
  return byLabel !== 0 ? byLabel : a.id.localeCompare(b.id);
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
