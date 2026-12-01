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
  const lines = ['Moje wyniki głosowania'];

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

/**
 * The label of one vote as the API serves it: "country year — artist – title"
 * when the voting's catalog knows all of it, "artist – title" otherwise, and
 * the video id when nothing is known. Mirrors the backend's
 * voting.FormatSongLabel. A resolved metadata placeholder (artist and title
 * both equal to the video id) counts as "nothing known".
 *
 * @param {{ id?: string, country?: string, year?: number | null, artist?: string, title?: string }} song
 * @returns {string}
 */
export function songLabel(song) {
  const id = typeof song?.id === 'string' ? song.id : '';
  const artist = typeof song?.artist === 'string' ? song.artist.trim() : '';
  const title = typeof song?.title === 'string' ? song.title.trim() : '';
  const country = typeof song?.country === 'string' ? song.country.trim() : '';
  const year = typeof song?.year === 'number' && song.year > 0 ? song.year : 0;

  const name =
    artist !== '' && title !== '' && !(artist === id && title === id)
      ? `${artist} – ${title}`
      : '';
  if (name === '') return id;
  if (country !== '' && year !== 0) return `${country} ${year} — ${name}`;
  return name;
}
