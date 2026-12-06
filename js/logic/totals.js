/**
 * The live standings of a voting (`GET /api/votings/{key}/totals`), as the send
 * dialog shows them once a vote was saved: the endpoint's URL, the
 * normalization of its payload, the chart data of the standings and the markup
 * of the "Aktualne wyniki" section. Pure and DOM-free, so the tests can drive
 * it without a page.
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
 * vote count when the payload carries one, then by the song's best single
 * score — the same tie-break the organizer panel's standings use — and finally
 * by label. A song with a non-numeric score counts as 0 points, so it still
 * appears in the standings.
 *
 * @param {{ totals?: Array<{ id?: string, artist?: string, title?: string, country?: string, year?: number | null, points?: number, votes?: number, best?: number }> } | null} data
 * @returns {{ id: string, label: string, points: number, votes: number | null, best: number | null }[]}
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
      best: Number.isFinite(entry?.best) && entry.best > 0 ? Math.round(entry.best) : null,
    });
  }
  return rows.sort(compareRows);
}

/**
 * The voting's catalog (country and year per song) as the totals payload
 * carries it — the one place the SPA can read those fields for a whole voting.
 * A song the catalog does not know (a custom voting, an edition without country
 * data) is left out instead of stored as an empty "— " label, so a caller can
 * render it as plain artist – title.
 *
 * @param {{ totals?: Array<{ id?: string, country?: string, year?: number | null }> } | null} data
 * @returns {Record<string, { country: string, year: number }>}
 */
export function totalsCatalog(data) {
  const raw = Array.isArray(data?.totals) ? data.totals : [];
  /** @type {Record<string, { country: string, year: number }>} */
  const catalog = {};
  for (const entry of raw) {
    const id = typeof entry?.id === 'string' ? entry.id.trim() : '';
    const country = typeof entry?.country === 'string' ? entry.country.trim() : '';
    const year = Number.isFinite(entry?.year) && entry.year > 0 ? Math.round(entry.year) : 0;
    if (id === '' || country === '' || year === 0) continue;
    catalog[id] = { country, year };
  }
  return catalog;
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

/** The canvas' accessible name, since a chart says nothing to a screen reader. */
export const TOTALS_CHART_LABEL = 'Aktualne wyniki głosowania';

/** Under the canvas, like the note the ESC year pages put next to theirs. */
export const TOTALS_CHART_HINT = 'Wykresy wymagają JavaScriptu.';

/** Room for one bar with its song label, and the frame's minimum. */
const CHART_ROW_HEIGHT = 26;
const CHART_MIN_HEIGHT = 120;

/**
 * Whether the chart can be drawn: Chart.js is loaded from a vendored script,
 * which a blocked or failed download can leave out. Without it the section
 * falls back to the plain list.
 *
 * @param {{ Chart?: unknown } | null | undefined} scope the global object
 * @returns {boolean}
 */
export function chartAvailable(scope) {
  return typeof scope?.Chart === 'function';
}

/**
 * The chart's data, from the same rows the list shows: the labels in the rows'
 * order (points desc, as the endpoint and `totalRows` sort them), their points,
 * their vote counts when the payload carries any, and which bars lead (every
 * bar tied for the top score — none while every score is 0).
 *
 * Chart.js paints onto a canvas, so these labels never reach the DOM and need
 * no HTML escaping; the markup around the canvas is static.
 *
 * @param {{ label: string, points: number, votes: number | null }[]} rows
 * @returns {{ labels: string[], points: number[], votes: (number | null)[], leaders: boolean[] }}
 */
export function totalsChartData(rows) {
  const list = Array.isArray(rows) ? rows.filter((row) => row && typeof row === 'object') : [];
  const labels = list.map((row) => String(row.label ?? ''));
  const points = list.map((row) => (Number.isFinite(row.points) && row.points > 0 ? Math.round(row.points) : 0));
  const votes = list.map((row) =>
    Number.isFinite(row.votes) && row.votes >= 0 ? Math.round(row.votes) : null,
  );
  const best = points.length === 0 ? 0 : Math.max(...points);
  const leaders = points.map((value) => best > 0 && value === best);
  return { labels, points, votes, leaders };
}

/**
 * One bar's tooltip: its points, plus the vote count when the payload carries
 * one ("10 pkt · 2 gł."), in the wording of the list's own `totals-votes`.
 *
 * @param {{ points?: number, votes?: number | null }} [entry]
 * @returns {string}
 */
export function totalsBarLabel({ points = 0, votes = null } = {}) {
  const score = `${Number.isFinite(points) ? Math.round(points) : 0} pkt`;
  return Number.isFinite(votes) && votes >= 0 ? `${score} · ${Math.round(votes)} gł.` : score;
}

/**
 * The standings as a horizontal bar chart: one bar per song with its label and
 * its points (the caller fills the canvas through Chart.js). Nobody having
 * voted yet reads as the same empty note the list shows, instead of a blank
 * chart frame.
 *
 * @param {{ id: string, label: string, points: number, votes: number | null }[]} rows
 * @returns {string}
 */
export function totalsChartMarkup(rows) {
  if (!Array.isArray(rows) || rows.length === 0) {
    return `<p class="totals-empty">${esc(TOTALS_EMPTY_MESSAGE)}</p>`;
  }
  const height = Math.max(CHART_MIN_HEIGHT, rows.length * CHART_ROW_HEIGHT + 24);
  return (
    `<div class="totals-chart"><div class="totals-chart-frame" style="height: ${height}px">` +
    `<canvas id="send-totals-chart" role="img" aria-label="${esc(TOTALS_CHART_LABEL)}"></canvas>` +
    `</div></div><p class="hint">${esc(TOTALS_CHART_HINT)}</p>`
  );
}

/**
 * The standings body: the chart when Chart.js is there, the list otherwise, so
 * a blocked vendor script degrades to the plain rows.
 *
 * @param {{ id: string, label: string, points: number, votes: number | null }[]} rows
 * @param {{ chart?: boolean }} [options]
 * @returns {string}
 */
export function totalsResultsMarkup(rows, { chart = false } = {}) {
  return chart ? totalsChartMarkup(rows) : totalsMarkup(rows);
}

/**
 * The whole inner markup of the "Aktualne wyniki" section: the title with its
 * "Odśwież" button, the standings (chart or list), and — only when the fetch
 * failed — the muted note that the results could not be loaded. A load in
 * progress says so and never shows stale rows.
 *
 * @param {{ rows?: { id: string, label: string, points: number, votes: number | null }[], error?: boolean, loading?: boolean, chart?: boolean }} [state]
 * @returns {string}
 */
export function totalsSectionMarkup({ rows = [], error = false, loading = false, chart = false } = {}) {
  // A failed fetch shows the failure note alone: no stale list, and the note
  // stays inside this section so the saved-vote status keeps reading as saved.
  let body = '';
  if (loading) body = '<p class="totals-empty">Pobieram aktualne wyniki…</p>';
  else if (error) body = `<p class="totals-error">${esc(TOTALS_ERROR_MESSAGE)}</p>`;
  else body = totalsResultsMarkup(rows, { chart });

  return `<p class="send-history-title">Aktualne wyniki <button class="totals-refresh" type="button" data-totals-refresh${
    loading ? ' disabled' : ''
  }>Odśwież</button></p>${body}`;
}

/**
 * Points first, then the vote count (when known), then the best single score
 * (when known), then the label: the organizer panel's standings order.
 */
function compareRows(a, b) {
  if (a.points !== b.points) return b.points - a.points;
  const votesA = a.votes ?? -1;
  const votesB = b.votes ?? -1;
  if (votesA !== votesB) return votesB - votesA;
  const bestA = a.best ?? -1;
  const bestB = b.best ?? -1;
  if (bestA !== bestB) return bestB - bestA;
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
