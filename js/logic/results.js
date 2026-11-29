/**
 * Plain-text result formatting for the "Copy results" action (FR9).
 * Pure and DOM-free.
 */

/**
 * @typedef {{ id: string, artist: string, title: string, points?: number }} ResultSong
 */

/**
 * Format a finished ranking as plain text.
 *
 * Ranked songs are numbered and include their points and a short YouTube link.
 * Songs still in the sandbox are appended under an "Unranked" heading with
 * 0 pts so no vote is silently lost.
 *
 * @param {ResultSong[]} ranked
 * @param {ResultSong[]} [unranked]
 * @returns {string}
 */
export function formatResults(ranked, unranked = []) {
  const lines = ['Moje wyniki głosowania na Eurowizję'];

  ranked.forEach((song, index) => {
    const points = Number.isFinite(song.points) ? song.points : 0;
    lines.push(`${index + 1}. ${points} pkt — ${song.artist} – ${song.title} (https://youtu.be/${song.id})`);
  });

  if (unranked.length > 0) {
    lines.push('', 'Nierankingowane');
    for (const song of unranked) {
      lines.push(`- 0 pkt — ${song.artist} – ${song.title} (https://youtu.be/${song.id})`);
    }
  }

  return lines.join('\n');
}
