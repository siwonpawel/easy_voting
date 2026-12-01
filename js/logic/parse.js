/**
 * Pure parsing helpers for Easy Voting.
 *
 * Everything in this module is DOM-free and side-effect free so it can be
 * exercised directly with `node --test`.
 */

/** A YouTube video ID is exactly 11 URL-safe base64 characters. */
export const YOUTUBE_ID_PATTERN = /^[A-Za-z0-9_-]{11}$/;

/** @param {unknown} value */
export function isValidId(value) {
  return typeof value === 'string' && YOUTUBE_ID_PATTERN.test(value);
}

/**
 * Parse the `v` query parameter: comma-separated YouTube video IDs.
 *
 * IDs are trimmed, validated, de-duplicated (first occurrence wins) and kept
 * in their original order. Empty and invalid entries are ignored.
 *
 * @param {string | null | undefined} raw
 * @returns {string[]}
 */
export function parseVParam(raw) {
  return parseVParamDetailed(raw).ids;
}

/**
 * Same as {@link parseVParam} but also reports what was dropped, so the UI can
 * explain a malformed link without blocking the valid songs.
 *
 * @param {string | null | undefined} raw
 * @returns {{ ids: string[], duplicates: string[], invalid: string[] }}
 */
export function parseVParamDetailed(raw) {
  const ids = [];
  const duplicates = [];
  const invalid = [];
  const seen = new Set();

  for (const part of String(raw ?? '').split(',')) {
    const token = part.trim();
    if (!token) continue;
    if (!isValidId(token)) {
      invalid.push(token);
      continue;
    }
    if (seen.has(token)) {
      duplicates.push(token);
      continue;
    }
    seen.add(token);
    ids.push(token);
  }

  return { ids, duplicates, invalid };
}

const YOUTUBE_HOSTS = new Set([
  'youtube.com',
  'm.youtube.com',
  'music.youtube.com',
  'youtube-nocookie.com',
  'm.youtube-nocookie.com',
]);

/**
 * Extract a video ID from one token. Supports the URL shapes listed in FR2 as
 * well as bare IDs. Returns `null` for anything else.
 *
 * @param {string} token
 * @returns {string | null}
 */
export function extractId(token) {
  const value = String(token ?? '').trim();
  if (!value) return null;
  if (isValidId(value)) return value;

  // Also accept the app's own `?v=<id>` / `v=<id>` token when pasting a query.
  const vToken = value.match(/^[?&]?v=([A-Za-z0-9_-]{11})$/);
  if (vToken) return vToken[1];

  const hasScheme = /^[a-z][a-z0-9+.-]*:\/\//i.test(value);
  const looksLikeDomain = /^[a-z0-9-]+(?:\.[a-z0-9-]+)+(?:[/:?#]|$)/i.test(value);
  if (!hasScheme && !looksLikeDomain) return null;

  let url;
  try {
    url = new URL(hasScheme ? value : `https://${value}`);
  } catch {
    return null;
  }

  const host = url.hostname.toLowerCase().replace(/^www\./, '');
  const segments = url.pathname.split('/').filter(Boolean);

  if (host === 'youtu.be') {
    return isValidId(segments[0]) ? segments[0] : null;
  }

  if (!YOUTUBE_HOSTS.has(host)) return null;

  if (segments[0] === 'watch') {
    const id = url.searchParams.get('v');
    return isValidId(id) ? id : null;
  }

  if (segments[0] === 'shorts' || segments[0] === 'embed' || segments[0] === 'live' || segments[0] === 'v') {
    return isValidId(segments[1]) ? segments[1] : null;
  }

  return null;
}

/**
 * Extract every valid ID from a free-form blob of links/IDs.
 *
 * Accepts whitespace- and comma-separated input. Duplicates are reported and
 * dropped (first occurrence wins) and unrecognised tokens are reported.
 *
 * @param {string | null | undefined} text
 * @returns {{ ids: string[], duplicates: string[], invalid: string[] }}
 */
export function extractVideoIds(text) {
  const ids = [];
  const duplicates = [];
  const invalid = [];
  const seen = new Set();

  for (const rawToken of tokenize(text)) {
    const token = cleanToken(rawToken);
    if (!token) continue;
    const id = extractId(token);
    if (!id) {
      invalid.push(token);
      continue;
    }
    if (seen.has(id)) {
      duplicates.push(id);
      continue;
    }
    seen.add(id);
    ids.push(id);
  }

  return { ids, duplicates, invalid };
}

/**
 * Split a pasted blob without destroying commas inside a valid URL query.
 *
 * @param {string | null | undefined} text
 * @returns {string[]}
 */
function tokenize(text) {
  const parts = String(text ?? '')
    .split(/\s+/)
    .filter(Boolean);
  const tokens = [];

  for (const part of parts) {
    const cleaned = cleanToken(part);
    // `id1,id2` should split, but a URL with `?list=a,b` must stay intact.
    if (part.includes(',') && !extractId(cleaned)) {
      tokens.push(...part.split(',').filter(Boolean));
    } else {
      tokens.push(part);
    }
  }

  return tokens;
}

/**
 * Strip common wrapping punctuation that people paste around links.
 *
 * @param {string} token
 */
function cleanToken(token) {
  return String(token ?? '')
    .trim()
    .replace(/^[<"'([{]+/, '')
    .replace(/[>"')\]}.,;]+$/, '');
}

/**
 * Href of the organizer stats panel (`/stats/{code}`) for a voting code.
 *
 * The panel is served by the voting backend, so the href is resolved against
 * `?api=` when it is valid and falls back to a root-relative path otherwise
 * (the standalone case, where the SPA and the backend share an origin).
 * Returns `null` when there is no code, so the caller can hide the link.
 *
 * @param {string | null | undefined} code
 * @param {string | null | undefined} apiBase
 * @returns {string | null}
 */
export function statsPanelHref(code, apiBase) {
  const trimmed = String(code ?? '').trim();
  if (!trimmed) return null;
  const path = `/stats/${encodeURIComponent(trimmed)}`;
  const base = String(apiBase ?? '').trim().replace(/\/+$/, '');
  return base ? base + path : path;
}
