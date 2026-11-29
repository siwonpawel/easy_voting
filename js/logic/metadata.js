/**
 * Song metadata resolution and YouTube oEmbed helpers. Pure and DOM-free.
 */

/**
 * Merge manually edited metadata over auto-fetched metadata. Manual edits win
 * field by field. When neither source has a value the video ID is used as the
 * placeholder described by FR7.
 *
 * @param {string} id
 * @param {{ artist?: string, title?: string } | null | undefined} manual
 * @param {{ artist?: string, title?: string } | null | undefined} fetched
 * @returns {{ artist: string, title: string }}
 */
export function resolveMetadata(id, manual, fetched) {
  return {
    artist: firstText(manual?.artist, fetched?.artist, id),
    title: firstText(manual?.title, fetched?.title, id),
  };
}

/**
 * The public, key-less YouTube oEmbed endpoint for a video.
 *
 * @param {string} id
 * @returns {string}
 */
export function oembedUrl(id) {
  const videoUrl = `https://www.youtube.com/watch?v=${id}`;
  return `https://www.youtube.com/oembed?url=${encodeURIComponent(videoUrl)}&format=json`;
}

/**
 * Normalise an oEmbed response. Returns `null` when it is unusable.
 *
 * @param {unknown} data
 * @returns {{ artist: string, title: string } | null}
 */
export function parseOembed(data) {
  if (!data || typeof data !== 'object') return null;
  const source = /** @type {Record<string, unknown>} */ (data);
  const artist = typeof source.author_name === 'string' ? source.author_name.trim() : '';
  const title = typeof source.title === 'string' ? source.title.trim() : '';
  if (!artist && !title) return null;
  return { artist, title };
}

/**
 * @param {...unknown} values
 * @returns {string}
 */
function firstText(...values) {
  for (const value of values) {
    if (typeof value === 'string' && value.trim()) return value.trim();
  }
  return '';
}
