/**
 * Draft (localStorage payload) serialization. Pure and DOM-free.
 *
 * A draft stores the ranked song IDs in order, the sandbox IDs in order and
 * any manually edited artist/title overrides. The storage key is derived from
 * the sorted set of song IDs so permutations of the same voting share a draft
 * while different votings stay independent.
 */

export const DRAFT_PREFIX = 'eurovision-easy-voting:draft:v1:';
export const DRAFT_VERSION = 1;

/**
 * Storage key for a voting. Order and duplicates do not matter.
 *
 * @param {string[]} ids
 * @returns {string}
 */
export function draftKey(ids) {
  const uniqueSorted = [...new Set(ids)].sort();
  return `${DRAFT_PREFIX}${uniqueSorted.join(',')}`;
}

/**
 * A fresh draft: everything waits in the sandbox, nothing is ranked.
 *
 * @param {string[]} ids
 * @returns {{ ranked: string[], sandbox: string[], metadata: Record<string, { artist?: string, title?: string }> }}
 */
export function createDraft(ids) {
  return {
    ranked: [],
    sandbox: [...new Set(ids)],
    metadata: {},
  };
}

/**
 * Serialize a draft to a JSON string.
 *
 * @param {{ ranked?: string[], sandbox?: string[], metadata?: Record<string, { artist?: string, title?: string }> }} draft
 * @returns {string}
 */
export function serializeDraft(draft) {
  return JSON.stringify({
    version: DRAFT_VERSION,
    ranked: Array.isArray(draft?.ranked) ? draft.ranked.filter((id) => typeof id === 'string') : [],
    sandbox: Array.isArray(draft?.sandbox) ? draft.sandbox.filter((id) => typeof id === 'string') : [],
    metadata: sanitizeMetadata(draft?.metadata),
  });
}

/**
 * Parse and reconcile a stored draft against the current voting.
 *
 * Unknown IDs are dropped, duplicates are dropped (first wins), and IDs that
 * are missing from the stored payload are appended to the sandbox so a draft
 * can never hide a song. Returns `null` for unreadable payloads.
 *
 * @param {string} text
 * @param {string[]} allIds
 * @returns {{ ranked: string[], sandbox: string[], metadata: Record<string, { artist?: string, title?: string }> } | null}
 */
export function deserializeDraft(text, allIds) {
  if (typeof text !== 'string' || text.trim() === '') return null;

  let parsed;
  try {
    parsed = JSON.parse(text);
  } catch {
    return null;
  }

  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return null;

  const all = [...new Set(allIds)];
  const known = new Set(all);
  const seen = new Set();
  const ranked = [];
  const sandbox = [];

  for (const id of asStringArray(parsed.ranked)) {
    if (!known.has(id) || seen.has(id)) continue;
    seen.add(id);
    ranked.push(id);
  }

  for (const id of asStringArray(parsed.sandbox)) {
    if (!known.has(id) || seen.has(id)) continue;
    seen.add(id);
    sandbox.push(id);
  }

  // Songs added to the URL after the draft was written are never lost.
  for (const id of all) {
    if (seen.has(id)) continue;
    seen.add(id);
    sandbox.push(id);
  }

  const metadata = sanitizeMetadata(parsed.metadata, known);
  return { ranked, sandbox, metadata };
}

/**
 * @param {unknown} value
 * @param {Set<string> | null} [known]
 */
function sanitizeMetadata(value, known = null) {
  const result = {};
  if (!value || typeof value !== 'object' || Array.isArray(value)) return result;

  for (const [id, entry] of Object.entries(value)) {
    if (known && !known.has(id)) continue;
    if (!entry || typeof entry !== 'object' || Array.isArray(entry)) continue;

    const clean = {};
    if (typeof entry.artist === 'string' && entry.artist.trim()) {
      clean.artist = entry.artist.trim();
    }
    if (typeof entry.title === 'string' && entry.title.trim()) {
      clean.title = entry.title.trim();
    }
    if (Object.keys(clean).length > 0) result[id] = clean;
  }

  return result;
}

/** @param {unknown} value */
function asStringArray(value) {
  return Array.isArray(value) ? value.filter((item) => typeof item === 'string') : [];
}
