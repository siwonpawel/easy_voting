/**
 * The invitation on a drag handle: the tooltip bubble that shows without hover
 * on the first card until the voter has completed two drags (or tapped the
 * grip) once. Pure and DOM-free — callers pass the storage and the two lists,
 * so the tests drive it without a browser.
 */

/**
 * localStorage key: how many drags this browser has completed, as a decimal
 * string. Kept as a count rather than a flag because the invitation survives
 * the first drag and only goes away after the second one.
 */
export const DRAG_HINT_STORAGE_KEY = 'easy-voting:drags';

/**
 * The old boolean key ('1' = answered). Read, never written, so a browser that
 * answered the invitation before the counter existed stays answered instead of
 * seeing the invitation all over again.
 */
export const LEGACY_DRAG_HINT_STORAGE_KEY = 'easy-voting:seen-drag';

/** Completed drags after which the invitation never shows again. */
export const DRAG_HINT_LIMIT = 2;

/** A readable storage, or null; anything odd reads as "nothing remembered". */
function usable(storage) {
  return !!storage && typeof storage.getItem === 'function';
}

/**
 * Whether this browser answered the invitation under the old boolean flag.
 * Any value other than '1' (and a blocked storage) reads as "not seen".
 *
 * @param {Storage | null} storage
 * @returns {boolean}
 */
function legacySeen(storage) {
  try {
    return storage.getItem(LEGACY_DRAG_HINT_STORAGE_KEY) === '1';
  } catch {
    return false;
  }
}

/**
 * How many drags this browser has completed, capped at {@link DRAG_HINT_LIMIT}
 * (above it every value means the same thing, so nothing is lost).
 *
 * Migration read: a browser carrying the old boolean '1' flag counts as
 * dismissed, whatever the counter says — it answered the invitation under the
 * old model and must not be taught again. A blocked or high-and-dry
 * localStorage reads as 0, so the invitation shows again next load — the
 * harmless side of the trade-off.
 *
 * @param {Storage | null} storage
 * @returns {number}
 */
export function dragHintCount(storage) {
  if (!usable(storage)) return 0;
  // The old flag wins: it is the stronger statement of the two.
  if (legacySeen(storage)) return DRAG_HINT_LIMIT;
  try {
    const raw = storage.getItem(DRAG_HINT_STORAGE_KEY) ?? '';
    // Only whole numbers written by this module count; anything else (a stray
    // '1.5', 'true', an empty string) reads as "nothing dragged yet".
    if (!/^\d+$/.test(raw)) return 0;
    const count = Number.parseInt(raw, 10);
    if (!Number.isFinite(count) || count <= 0) return 0;
    return Math.min(count, DRAG_HINT_LIMIT);
  } catch {
    return 0;
  }
}

/**
 * Whether the invitation is over: from {@link DRAG_HINT_LIMIT} completed drags
 * it never shows again in this browser.
 *
 * @param {Storage | null} storage
 * @returns {boolean}
 */
export function dragHintSeen(storage) {
  return dragHintCount(storage) >= DRAG_HINT_LIMIT;
}

/**
 * Count one completed drag (queue → ranking or ranking → queue, mouse or
 * touch) and remember it. Returns the resulting count, capped at
 * {@link DRAG_HINT_LIMIT}: the caller keeps it in memory, so a browser that
 * refuses storage still sees the invitation end for this page.
 *
 * @param {Storage | null} storage
 * @param {number} count the count the page is holding right now
 * @returns {number}
 */
export function recordCompletedDrag(storage, count) {
  const current = Number.isFinite(count) && count > 0 ? count : 0;
  const next = Math.min(current + 1, DRAG_HINT_LIMIT);
  if (!storage || typeof storage.setItem !== 'function') return next;
  try {
    storage.setItem(DRAG_HINT_STORAGE_KEY, String(next));
  } catch {
    // Blocked storage: the bubble is gone for this page anyway.
  }
  return next;
}

/**
 * Answer the invitation outright — a click or tap on the grip answers it at
 * once, whatever the count — by jumping the counter to the threshold. Returns
 * false when storage refuses the write: the bubble is gone for this page
 * anyway.
 *
 * @param {Storage | null} storage
 * @returns {boolean}
 */
export function markDragHintSeen(storage) {
  if (!storage || typeof storage.setItem !== 'function') return false;
  try {
    storage.setItem(DRAG_HINT_STORAGE_KEY, String(DRAG_HINT_LIMIT));
    return true;
  } catch {
    return false;
  }
}

/**
 * The song whose grip carries the invitation.
 *
 * The first card of the queue, because queue → ranking is the move the
 * invitation asks for and the grip of the first card is where a voter starts.
 * With an empty queue (every song already ranked) the first ranking row takes
 * over, so the invitation still teaches that the ranking can be reordered.
 * Null when there is nothing to drag at all.
 *
 * @param {string[]} sandbox the queue, in display order
 * @param {string[]} ranked the ranking, in display order
 * @returns {string | null}
 */
export function dragHintSongId(sandbox, ranked) {
  const first = (list) =>
    Array.isArray(list)
      ? (list.find((id) => typeof id === 'string' && id.trim() !== '') ?? null)
      : null;

  return first(sandbox) ?? first(ranked);
}
