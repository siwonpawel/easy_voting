/**
 * Eurovision points scale. Pure and DOM-free.
 *
 * Position 1 → 12, 2 → 10, 3 → 8, then 7, 6, 5, 4, 3, 2, 1.
 * With more than ten songs every position from 11 onwards receives 0.
 * With ten or fewer songs the scale simply stops at the last position, so
 * there are no zero-point rows.
 */

export const EUROVISION_POINTS = Object.freeze([12, 10, 8, 7, 6, 5, 4, 3, 2, 1]);

/**
 * Full points scale for a voting of `totalSongs` songs.
 *
 * @param {number} totalSongs
 * @returns {number[]}
 */
export function pointsScale(totalSongs) {
  const total = Math.max(0, Math.floor(Number(totalSongs) || 0));
  if (total === 0) return [];

  return Array.from({ length: total }, (_, index) => {
    if (total <= 10) return EUROVISION_POINTS[index] ?? 0;
    return index < EUROVISION_POINTS.length ? EUROVISION_POINTS[index] : 0;
  });
}

/**
 * Points awarded at a 1-based position for a voting of `totalSongs` songs.
 *
 * @param {number} position 1-based row position.
 * @param {number} totalSongs Number of songs in the voting.
 * @returns {number}
 */
export function pointsForPosition(position, totalSongs) {
  const index = Math.floor(Number(position));
  if (!Number.isFinite(index) || index < 1) return 0;
  return pointsScale(totalSongs)[index - 1] ?? 0;
}
