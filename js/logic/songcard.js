/**
 * The song card's own copy: the drag handle's tooltip and accessible name, and
 * the now-playing line under a playing preview. Pure and DOM-free.
 */

import { songLabel } from './results.js';

/**
 * The bubble above a card's drag handle. Short, imperative, and the same for
 * both directions (queue → ranking and within the ranking), because one handle
 * does both.
 */
export const DRAG_HANDLE_HINT = 'Przeciągnij, aby zmienić kolejność';

/**
 * The bubble's text while it invites the first drag, above the first queue card
 * (or the first ranking row, with an empty queue). It names the move it wants —
 * queue → ranking — rather than the general promise of the hover tooltip, which
 * takes over as soon as the voter has dragged once.
 */
export const DRAG_HANDLE_FIRST_HINT = 'Przeciągnij i upuść w rankingu';

/**
 * The handle's accessible name. A screen reader reads this instead of the
 * visual "⋮⋮", which says nothing; the visible bubble above is decoration on
 * top of it.
 */
export const DRAG_HANDLE_LABEL = 'Przeciągnij piosenkę, aby zmienić kolejność';

/** The muted caption above the now-playing label. */
export const NOW_PLAYING_CAPTION = 'Teraz odtwarzane';

/**
 * The now-playing line: the song's country and year from the voting's catalog,
 * then the artist and title the card resolved — "Polska 2025 — Justyna
 * Steczkowska – Gaja". A song the catalog does not know (a custom voting, a
 * song nobody voted on yet) keeps the bare "artist – title", never an empty
 * "— " prefix; with nothing known at all the video id stands in.
 *
 * Formatting is the shared `songLabel`, so this line and the vote lists can
 * never drift apart.
 *
 * @param {{ id?: string, artist?: string, title?: string } | null | undefined} song
 *   the card's resolved metadata
 * @param {{ country?: string, year?: number | null } | null | undefined} catalog
 *   the voting's catalog entry for that song, when there is one
 * @returns {string}
 */
export function nowPlayingLabel(song, catalog = null) {
  return songLabel({
    id: song?.id,
    artist: song?.artist,
    title: song?.title,
    country: catalog?.country,
    year: catalog?.year,
  });
}
