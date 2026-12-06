/**
 * Easy Voting — UI layer.
 *
 * All parsing, points, draft and result formatting lives in ./logic/*.js and is
 * DOM-free. This file wires that logic to the page, localStorage, the YouTube
 * oEmbed endpoint and the voting backend.
 */

import { parseVParamDetailed, statsPanelHref } from './logic/parse.js';
import { pointsForPosition } from './logic/points.js';
import {
  createDraft,
  deserializeDraft,
  draftKey,
  serializeDraft,
} from './logic/draft.js';
import {
  DRAG_HINT_LIMIT,
  dragHintCount,
  dragHintSongId,
  markDragHintSeen,
  recordCompletedDrag,
} from './logic/draghint.js';
import { oembedUrl, parseOembed, resolveMetadata } from './logic/metadata.js';
import { formatResults, songLabel } from './logic/results.js';
import {
  DRAG_HANDLE_FIRST_HINT,
  DRAG_HANDLE_HINT,
  DRAG_HANDLE_LABEL,
  NOW_PLAYING_CAPTION,
  nowPlayingLabel,
} from './logic/songcard.js';
import {
  closedVotingsMarkup,
  fetchVoterHistory,
  fetchVotingMeta,
  fetchVotingList,
  formatRemainingTime,
  localVotedCodes,
  openVotingsMarkup,
  openVotingsUrl,
  pullOwnTotals,
  recentVotingsUrl,
  rememberVoted,
  voterHistoryUrl,
  votingMetaUrl,
} from './logic/votings.js';
import {
  accountControls,
  accountGreeting,
  accountToggleLabel,
  accountValidation,
  clearAccount,
  dashboardLogin,
  dashboardUrl,
  login,
  loginUrl,
  logout,
  logoutUrl,
  readAccount,
  registerAccount,
  registerUrl,
  registerValidation,
  saveAccount,
} from './logic/account.js';
import { accountFieldsState, buildSubmission as buildSubmissionPayload } from './logic/submission.js';
import { fetchVersion, healthUrl, versionLabel } from './logic/version.js';
import {
  chartAvailable,
  totalRows,
  totalsBarLabel,
  totalsCatalog,
  totalsChartData,
  totalsSectionMarkup,
  totalsUrl,
} from './logic/totals.js';

const $ = (selector, root = document) => root.querySelector(selector);

const els = {
  notice: $('#notice'),
  resetBtn: $('#reset-btn'),
  votingStatsLink: $('#voting-stats-link'),
  escResultsLink: $('#esc-results-link'),
  escStatsLink: $('#esc-stats-link'),
  account: $('#account'),
  accountForm: $('#account-form'),
  accountUsername: $('#login-username'),
  accountPin: $('#login-pin'),
  accountButton: $('#account-login-btn'),
  accountLoginNote: $('#account-login-note'),
  registerForm: $('#register-form'),
  registerUsername: $('#register-username'),
  registerPin: $('#register-pin'),
  registerDisplayName: $('#register-display-name'),
  registerButton: $('#register-submit-btn'),
  accountRegisterNote: $('#account-register-note'),
  accountStatus: $('#account-status'),
  accountSession: $('#account-session'),
  accountGreeting: $('#account-greeting'),
  accountMeLink: $('#account-me-link'),
  accountLogout: $('#account-logout-btn'),
  accountToggle: $('#account-toggle'),
  accountClose: $('#account-close-btn'),
  loginBtn: $('#login-btn'),
  switchRegister: $('#account-switch-register'),
  switchLogin: $('#account-switch-login'),
  openVotings: $('#open-votings'),
  openVotingsList: $('#open-votings-list'),
  openVotingsEmpty: $('#open-votings-empty'),
  closedVotings: $('#closed-votings'),
  closedVotingsList: $('#closed-votings-list'),
  closedVotingsEmpty: $('#closed-votings-empty'),
  createVotingLink: $('#create-voting-link'),
  voting: $('#voting'),
  rankingActions: $('#ranking-actions'),
  rankingList: $('#ranking-list'),
  rankingSummary: $('#ranking-summary'),
  sandboxPanel: $('#sandbox-panel'),
  sandboxList: $('#sandbox-list'),
  sandboxSummary: $('#sandbox-summary'),
  toast: $('#toast'),
  footerVersion: $('#footer-version'),
};

const state = {
  allIds: [],
  ranked: [],
  sandbox: [],
  /** Manual artist/title overrides, persisted in the draft. */
  metadata: {},
  /** Auto-fetched metadata, in-memory only. */
  fetched: {},
  /**
   * The voting's catalog — country and year per song — as the totals endpoint
   * carries it. Filled in on the first preview playback; a song the catalog
   * does not know simply stays absent.
   * @type {Record<string, { country: string, year: number }>}
   */
  catalog: {},
  dragging: null,
};

const ui = {
  storageWarned: false,
  /** Base URL of the voting backend (`?api=…`); null when absent or unparseable. */
  apiBase: null,
  /** Opaque voting code from short links (`?c=…`); null when absent or empty. */
  votingCode: null,
  /**
   * The account logged in on the main page, kept in sessionStorage for this
   * tab (PIN included, never localStorage). Null = voting anonymously.
   * @type {{ username: string, pin: string, displayName: string } | null}
   */
  account: null,
  /** Backend base the account panel talks to ('' = same origin); null = none. */
  accountBase: null,
  /**
   * Which face of the "Twoje konto" panel is showing: 'login', 'register', or
   * null for folded. It starts folded on every view — the header's "Zaloguj"
   * and "Utwórz konto" buttons are what open it.
   * @type {'login' | 'register' | null}
   */
  accountMode: null,
  /**
   * The header control that opened the bubble, so closing it can hand the focus
   * back instead of dropping the keyboard user at the top of the page.
   * @type {HTMLElement | null}
   */
  accountOpener: null,
  /** Whether the voting's country/year catalog was already asked for. */
  catalogLoaded: false,
  /**
   * How many drags this browser has completed. Read once, when the page loads,
   * and counted up on every completed drag; below DRAG_HINT_LIMIT the first
   * card keeps showing its grip bubble without hover.
   */
  dragHintCount: 0,
};

const oembedCache = new Map();
let toastTimer = 0;
let touchDrag = null;
let suppressClickUntil = 0;
/** Elements of the optional "Wyślij wyniki" feature; built only when ?api= is valid. */
let sendEls = null;

/* ------------------------------------------------------------------ Init */

function init() {
  const params = new URLSearchParams(window.location.search);
  const rawV = params.getAll('v').join(',');
  const parsed = parseVParamDetailed(rawV);
  state.allIds = parsed.ids;

  ui.apiBase = parseApiParam(params.get('api'));
  ui.votingCode = parseVotingCode(params.get('c'));
  // The account logged in on the main page, still valid in this tab: the
  // voting dialog reuses it (and a voting link opened in the same tab keeps
  // voting on that account).
  ui.account = readAccount(safeSessionStorage());
  // The drag invitation above the first grip: it survives the first two drags,
  // and a browser that already completed both never sees the bubble again.
  ui.dragHintCount = dragHintCount(safeLocalStorage());

  // Voting only works together with a backend (?v=…&api=…). Without a valid
  // api the app renders the server-required empty state, whatever ?v= says.
  const hasVoting = state.allIds.length > 0 && !!ui.apiBase;
  if (hasVoting) {
    const draft = readDraft(state.allIds) ?? createDraft(state.allIds);
    state.ranked = draft.ranked;
    state.sandbox = draft.sandbox;
    state.metadata = draft.metadata;
    setupSendFeature();
    // The account panel follows the voter onto the voting page: logging in or
    // out is one click away in the same header (the panel starts folded there).
    setupAccount(ui.apiBase);
  } else {
    setupCreateVotingLink();
  }

  bindEvents();
  render();
  loadFooterVersion();

  if (hasVoting) {
    if (parsed.invalid.length > 0) {
      announce(
        `Pominięto ${parsed.invalid.length} ${polishPlural(parsed.invalid.length, [
          'nieprawidłową pozycję',
          'nieprawidłowe pozycje',
          'nieprawidłowych pozycji',
        ])} w linku do głosowania.`,
      );
    } else if (parsed.duplicates.length > 0) {
      announce(
        `Pominięto ${parsed.duplicates.length} ${polishPlural(parsed.duplicates.length, [
          'duplikat',
          'duplikaty',
          'duplikatów',
        ])} w linku do głosowania.`,
      );
    }
    loadMetadata(state.allIds);
  }
}

/**
 * Fill the footer's version line from the backend that serves this page — the
 * ?api= one when the link named it, the same origin otherwise. The pipeline
 * stamps the repository's VERSION file into the image, so this is the release
 * that is actually running. A backend that does not answer leaves the line out:
 * a copy of the SPA with no server still shows the GitHub link alone.
 */
async function loadFooterVersion() {
  if (!els.footerVersion) return;
  const version = await fetchVersion(fetch, healthUrl(ui.apiBase));
  const label = versionLabel(version);
  if (label === '') return;
  els.footerVersion.textContent = label;
  els.footerVersion.hidden = false;
}

/* ---------------------------------------------------------------- Render */

function render() {
  const hasVoting = state.allIds.length > 0 && !!ui.apiBase;

  els.voting.hidden = !hasVoting;
  renderAccountPanel();
  // "Wyczyść / zacznij od nowa" lives in the ranking panel, which only a voting
  // page shows (els.voting.hidden above), so the main page never offers it.
  if (sendEls) sendEls.button.disabled = !hasVoting;
  showVotingStatsLink(hasVoting);

  if (hasVoting) {
    renderRanking();
    renderSandbox();
    applyDragHint();
  }
}

/**
 * Reveal the header's "Wyniki organizatora" link — the organizer stats panel of
 * the current voting — only when the short link carried the voting code (`?c=`).
 * Like showEscResultsLinks it stays hidden otherwise, so a plain `?v=` link
 * never offers a panel it cannot name.
 */
function showVotingStatsLink(hasVoting) {
  const link = els.votingStatsLink;
  if (!link) return;

  const href = hasVoting ? statsPanelHref(ui.votingCode, ui.apiBase) : null;
  if (!href) {
    link.hidden = true;
    return;
  }
  link.href = href;
  link.hidden = false;
}

function renderRanking() {
  const total = state.allIds.length;
  const count = state.ranked.length;
  els.rankingSummary.textContent = `Oceniono ${count} z ${total}`;

  if (count === 0) {
    els.rankingList.innerHTML = `
      <li class="ranking-empty" data-drop-end>
        <span class="empty-drop-icon" aria-hidden="true">↓</span>
        <p><strong>Ranking jest pusty.</strong> Przeciągnij piosenkę tutaj albo kliknij „Dodaj do rankingu” w piaskownicy.</p>
      </li>`;
    return;
  }

  const rows = state.ranked
    .map((id, index) => rankingRowHtml(id, index, total))
    .join('');

  els.rankingList.innerHTML = `${rows}
    <li class="rank-drop-end" data-drop-end>${
      count === total
        ? 'Upuść piosenkę tutaj, aby przenieść ją na koniec'
        : 'Upuść piosenkę tutaj, aby dodać ją na koniec'
    }</li>`;
}

function rankingRowHtml(id, index, total) {
  const meta = resolveMetadata(id, state.metadata[id], state.fetched[id]);
  const points = pointsForPosition(index + 1, total);
  const pointsLabel = `${points} pkt`;
  const pointsUnit = 'pkt';
  const disabledUp = index === 0 ? ' disabled' : '';
  const disabledDown = index === state.ranked.length - 1 ? ' disabled' : '';
  const title = esc(meta.title);

  return `
    <li class="rank-row" data-song-id="${id}" data-rank-index="${index}" tabindex="-1">
      <div class="rank-pos"><span class="sr-only">Pozycja </span>${index + 1}</div>
      <div class="rank-body">
        ${dragHandleHtml()}
        <img
          class="thumb"
          src="https://i.ytimg.com/vi/${id}/hqdefault.jpg"
          alt="${esc(`Miniatura: ${meta.artist} – ${meta.title}`)}"
          width="96"
          height="54"
          loading="lazy"
          decoding="async"
        />
        <div class="song-copy">
          ${songTextHtml(meta)}
            <div class="song-actions">
              <button type="button" class="btn btn-small btn-ghost" data-action="up"${disabledUp} aria-label="Przenieś ${title} wyżej">
                <span aria-hidden="true">↑</span><span class="btn-label">Wyżej</span>
              </button>
              <button type="button" class="btn btn-small btn-ghost" data-action="down"${disabledDown} aria-label="Przenieś ${title} niżej">
                <span aria-hidden="true">↓</span><span class="btn-label">Niżej</span>
              </button>
              <button type="button" class="btn btn-small btn-ghost btn-danger" data-action="remove" aria-label="Usuń ${title} z rankingu">
                Usuń
              </button>
              <a
                class="yt-link"
                href="https://www.youtube.com/watch?v=${id}"
                target="_blank"
                rel="noopener noreferrer"
                aria-label="Otwórz ${title} na YouTube (nowa karta)"
              >YouTube <span aria-hidden="true">↗</span></a>
            </div>
        </div>
      </div>
      <div class="rank-points${points === 0 ? ' is-zero' : ''}" aria-label="${pointsLabel}">
        <strong aria-hidden="true">${points}</strong><span aria-hidden="true">${pointsUnit}</span>
      </div>
    </li>`;
}

function sandboxCardHtml(id, index = 0) {
  const meta = resolveMetadata(id, state.metadata[id], state.fetched[id]);
  const title = esc(meta.title);
  const featured = index === 0;

  return `
    <article class="song-card${featured ? ' is-featured' : ''}" data-song-id="${id}" tabindex="-1">
      ${dragHandleHtml()}
      <img
        class="thumb"
        src="https://i.ytimg.com/vi/${id}/hqdefault.jpg"
        alt="${esc(`Miniatura: ${meta.artist} – ${meta.title}`)}"
        width="80"
        height="45"
        loading="lazy"
        decoding="async"
      />
      <div class="song-copy">
        ${songTextHtml(meta)}
          <div class="song-actions">
            <button type="button" class="btn btn-small btn-primary" data-action="add" aria-label="Dodaj ${title} do rankingu">
              Dodaj do rankingu
            </button>
            <a
              class="yt-link"
              href="https://www.youtube.com/watch?v=${id}"
              target="_blank"
              rel="noopener noreferrer"
              aria-label="Otwórz ${title} na YouTube (nowa karta)"
            >YouTube <span aria-hidden="true">↗</span></a>
          </div>
      </div>
      ${
        featured
          ? `
      <div class="embed-wrap" data-embed>
        <button
          type="button"
          class="embed-toggle"
          data-action="play"
          aria-label="Odtwórz podgląd: ${title}"
        >
          <img
            class="embed-poster"
            src="https://i.ytimg.com/vi/${id}/hqdefault.jpg"
            alt=""
            width="480"
            height="270"
            loading="lazy"
            decoding="async"
          />
          <span class="embed-play" aria-hidden="true">▶</span>
          <span class="embed-hint">Odtwórz podgląd</span>
        </button>
      </div>`
          : ''
      }
    </article>`;
}

/**
 * A card's drag grip. The bubble above it is pure CSS (`data-tip` →
 * `.drag-handle::after`), so it costs no markup of its own; `aria-label` is
 * what a screen reader hears, since the visual "⋮⋮" says nothing. `data-tip-first`
 * is the bubble's other text, used while the grip invites the first drag.
 */
function dragHandleHtml() {
  return `<span class="drag-handle" draggable="true" role="img" aria-label="${esc(
    DRAG_HANDLE_LABEL,
  )}" data-tip="${esc(DRAG_HANDLE_HINT)}" data-tip-first="${esc(DRAG_HANDLE_FIRST_HINT)}">⋮⋮</span>`;
}

/**
 * The now-playing line under a playing preview: "Teraz odtwarzane" and the
 * song's label, which grows the catalog's country and year once they are known
 * (`refreshNowPlaying`). Under the iframe, so a narrow card wraps instead of
 * overflowing.
 */
function nowPlayingHtml(id, meta) {
  return `
      <p class="now-playing" data-now-playing aria-live="polite">
        <span class="now-playing-caption">${esc(NOW_PLAYING_CAPTION)}</span>
        <span class="now-playing-label" data-now-playing-label>${esc(
          nowPlayingLabel({ id, ...meta }, state.catalog[id]),
        )}</span>
      </p>`;
}

function songTextHtml(meta) {
  return `
    <div class="song-text">
      <span class="song-artist" data-song-artist>${esc(meta.artist)}</span>
      <span class="song-title" data-song-title>${esc(meta.title)}</span>
    </div>`;
}

function renderSandbox() {
  const count = state.sandbox.length;
  els.sandboxSummary.textContent = `${count} ${polishPlural(count, [
    'piosenka',
    'piosenki',
    'piosenek',
  ])} w kolejce`;

  if (count === 0) {
    els.sandboxList.innerHTML =
      '<p class="sandbox-empty">Wszystkie piosenki są w Twoim rankingu. Upuść którąś tutaj, aby ją wycofać.</p>';
    return;
  }

  els.sandboxList.innerHTML = state.sandbox.map((id, index) => sandboxCardHtml(id, index)).join('');
}

/**
 * Show the drag invitation without hover: the bubble of the first queue card —
 * or of the first ranking row when the queue is empty (see dragHintSongId) —
 * gets `is-hinted`, which is the CSS-only bubble and its bob, minus the hover.
 * From DRAG_HINT_LIMIT completed drags it shows no more.
 *
 * Runs after every render, because both lists are rebuilt from HTML and would
 * otherwise lose the class.
 */
function applyDragHint() {
  document
    .querySelectorAll('.drag-handle.is-hinted')
    .forEach((handle) => handle.classList.remove('is-hinted'));
  els.rankingList.classList.remove('is-hinted');
  if (ui.dragHintCount >= DRAG_HINT_LIMIT) return;

  const id = dragHintSongId(state.sandbox, state.ranked);
  if (!id) return;
  const host =
    els.sandboxList.querySelector(`[data-song-id="${id}"]`) ??
    els.rankingList.querySelector(`[data-song-id="${id}"]`);
  host?.querySelector('.drag-handle')?.classList.add('is-hinted');
  // The queue list already reserves room for the bubble; the ranking list only
  // needs it while an empty queue hands the invitation to its first row.
  if (host && els.rankingList.contains(host)) els.rankingList.classList.add('is-hinted');
}

/**
 * The voter completed a drag between the lists — the move the invitation asks
 * for — so count it and remember it in localStorage.
 *
 * The invitation outlives the first drag: below the threshold the bubble is
 * re-attached to the first card of the lists as they are now (applyDragHint),
 * so it follows the voter; the second completed drag ends it for good.
 */
function recordDragHint() {
  if (ui.dragHintCount >= DRAG_HINT_LIMIT) return;
  ui.dragHintCount = recordCompletedDrag(safeLocalStorage(), ui.dragHintCount);
  // Clears or re-attaches the mark in place instead of re-rendering: the
  // ranking keeps its focus, and the count is current, so nothing stale is
  // re-added.
  applyDragHint();
}

/**
 * The invitation was answered outright — the voter clicked or tapped a grip
 * itself, which teaches the handle as surely as a drag does — so remember it at
 * the threshold in localStorage and drop the class in place: no re-render, and
 * the ranking keeps its focus.
 */
function dismissDragHint() {
  if (ui.dragHintCount >= DRAG_HINT_LIMIT) return;
  ui.dragHintCount = DRAG_HINT_LIMIT;
  markDragHintSeen(safeLocalStorage());
  applyDragHint();
}

/* ---------------------------------------------------------------- Events */

function bindEvents() {
  els.resetBtn.addEventListener('click', resetVoting);

  els.rankingList.addEventListener('click', onRankingClick);
  els.sandboxList.addEventListener('click', onSandboxClick);

  els.notice.addEventListener('click', (event) => {
    if (event.target.closest('.banner-close')) els.notice.hidden = true;
  });

  document.addEventListener('dragstart', onDragStart);
  document.addEventListener('dragend', onDragEnd);
  els.rankingList.addEventListener('dragover', onRankingDragOver);
  els.rankingList.addEventListener('dragleave', onRankingDragLeave);
  els.rankingList.addEventListener('drop', onRankingDrop);
  els.sandboxPanel.addEventListener('dragover', onSandboxDragOver);
  els.sandboxPanel.addEventListener('dragleave', onSandboxDragLeave);
  els.sandboxPanel.addEventListener('drop', onSandboxDrop);

  document.addEventListener('pointerdown', onPointerDown);
  document.addEventListener('pointermove', onPointerMove);
  document.addEventListener('pointerup', onPointerUp);
  document.addEventListener('pointercancel', onPointerCancel);
}

/* --------------------------------------------------------------- Actions */

function addToRanking(id) {
  const index = state.sandbox.indexOf(id);
  if (index === -1) return;

  state.sandbox.splice(index, 1);
  state.ranked.push(id);
  saveDraft();
  render();
  focusSongControl(id, ['up', 'down']);

  const meta = resolveMetadata(id, state.metadata[id], state.fetched[id]);
  announce(`„${meta.title}” dodano na pozycji ${state.ranked.length}.`);
}

function removeFromRanking(id) {
  const index = state.ranked.indexOf(id);
  if (index === -1) return;

  state.ranked.splice(index, 1);
  if (!state.sandbox.includes(id)) state.sandbox.push(id);
  saveDraft();
  render();
  focusSandboxAdd(id);
  announce('Usunięto z rankingu.');
}

function moveRanked(id, delta) {
  const index = state.ranked.indexOf(id);
  const target = index + delta;
  if (index === -1 || target < 0 || target >= state.ranked.length) return;

  state.ranked.splice(index, 1);
  state.ranked.splice(target, 0, id);
  saveDraft();
  render();
  focusSongControl(id, delta < 0 ? ['up', 'down'] : ['down', 'up']);
  announce(`Przeniesiono na pozycję ${target + 1}.`);
}

function moveToPosition(id, index) {
  const fromRanked = state.ranked.indexOf(id);
  const fromSandbox = state.sandbox.indexOf(id);
  if (fromRanked === -1 && fromSandbox === -1) return;
  if (fromRanked === index) return;

  if (fromRanked !== -1) state.ranked.splice(fromRanked, 1);
  if (fromSandbox !== -1) state.sandbox.splice(fromSandbox, 1);

  const target = Math.max(0, Math.min(index, state.ranked.length));
  state.ranked.splice(target, 0, id);
  saveDraft();
  render();
  focusSongControl(id, ['up', 'down']);
  announce(`Umieszczono na pozycję ${target + 1}.`);
}

function onRankingClick(event) {
  if (Date.now() < suppressClickUntil) return;
  // A tap on the grip answers the invitation even though it moves nothing: the
  // voter has found the handle, and the bubble has done its job.
  if (event.target.closest('.drag-handle')) {
    dismissDragHint();
    return;
  }
  const button = event.target.closest('button[data-action]');
  if (!button) return;
  const row = button.closest('[data-song-id]');
  const id = row?.dataset.songId;
  if (!id) return;

  switch (button.dataset.action) {
    case 'up':
      moveRanked(id, -1);
      break;
    case 'down':
      moveRanked(id, 1);
      break;
    case 'remove':
      removeFromRanking(id);
      break;
    default:
      break;
  }
}

function onSandboxClick(event) {
  if (Date.now() < suppressClickUntil) return;
  // A tap on the grip answers the invitation even though it moves nothing.
  if (event.target.closest('.drag-handle')) {
    dismissDragHint();
    return;
  }
  const button = event.target.closest('button[data-action]');
  if (!button) return;
  const card = button.closest('[data-song-id]');
  const id = card?.dataset.songId;
  if (!id) return;

  switch (button.dataset.action) {
    case 'add':
      addToRanking(id);
      break;
    case 'play':
      playEmbed(card, id);
      break;
    default:
      break;
  }
}

function playEmbed(card, id) {
  const wrap = card.querySelector('[data-embed]');
  if (!wrap || wrap.dataset.loaded === '1') return;
  wrap.dataset.loaded = '1';
  const meta = resolveMetadata(id, state.metadata[id], state.fetched[id]);
  const title = esc(`Podgląd: ${meta.artist} – ${meta.title}`);
  wrap.innerHTML = `
    <iframe
      class="embed-frame"
      src="https://www.youtube-nocookie.com/embed/${id}?autoplay=1&rel=0"
      title="${title}"
      allow="accelerometer; autoplay; clipboard-write; encrypted-media; gyroscope; picture-in-picture; web-share"
      allowfullscreen
      loading="lazy"
    ></iframe>${nowPlayingHtml(id, meta)}`;
  ensureCatalog();
}

/* --------------------------------------------------------------- Storage */

function readDraft(ids) {
  try {
    const key = draftKey(ids);
    const raw = localStorage.getItem(key);
    if (!raw) return null;

    const draft = deserializeDraft(raw, ids);
    if (!draft) {
      try {
        localStorage.removeItem(key);
      } catch {
        /* ignore */
      }
      return null;
    }
    return draft;
  } catch {
    showStorageWarning();
    return null;
  }
}

function saveDraft() {
  if (state.allIds.length === 0) return;
  try {
    localStorage.setItem(draftKey(state.allIds), serializeDraft(state));
  } catch {
    showStorageWarning();
  }
}

function deleteDraft() {
  if (state.allIds.length === 0) return;
  try {
    localStorage.removeItem(draftKey(state.allIds));
  } catch {
    showStorageWarning();
  }
}

function showStorageWarning() {
  if (ui.storageWarned) return;
  ui.storageWarned = true;
  els.notice.hidden = false;
  els.notice.innerHTML = `
    <p><strong>Zapisywanie wersji roboczej jest niedostępne.</strong> Ta przeglądarka zablokowała pamięć lokalną lub jest pełna. Możesz dalej głosować, ale odświeżenie strony nie przywróci tej wersji roboczej.</p>
    <button type="button" class="banner-close" aria-label="Zamknij ostrzeżenie">×</button>`;
}

function resetVoting() {
  if (state.allIds.length === 0) return;

  const confirmed = window.confirm(
    'Wyczyścić to głosowanie? Twój ranking, edytowane nazwy i zapisana wersja robocza zostaną usunięte.',
  );
  if (!confirmed) return;

  deleteDraft();
  state.ranked = [];
  state.sandbox = [...state.allIds];
  state.metadata = {};
  render();
  announce('Głosowanie wyczyszczone. Wszystkie piosenki wróciły do piaskownicy.');
}

/* ---------------------------------------------------------------- Account */

/**
 * Wire the account bubble and the header control that opens it: an anonymous
 * visitor gets "Utwórz konto" and "Zaloguj", a logged-in tab trades them for the
 * "Twoje konto" toggle, whose bubble holds the greeting, the "Twoje głosowania"
 * dashboard link and "Wyloguj". Logging in (or registering) makes the voting
 * dialog send those very credentials, so the vote lands on that account, never
 * on a new one.
 *
 * Everything here is reachable from every view: the controls sit in the header
 * of the main page and of a voting page alike, while the bubble itself starts
 * folded and floats over the page, so it never pushes the ranking around.
 */
function setupAccount(apiBase) {
  ui.accountBase = apiBase;
  renderAccountPanel();
  renderAccount();

  els.loginBtn?.addEventListener('click', () => openAccountPanel('login', els.loginBtn));
  // The bubble's own two faces swap in place: its login form carries the way
  // into creating an account and back, so the header keeps one button.
  els.switchRegister?.addEventListener('click', () => openAccountPanel('register', els.loginBtn));
  els.switchLogin?.addEventListener('click', () => openAccountPanel('login', els.loginBtn));
  els.accountToggle?.addEventListener('click', () => toggleAccountPanel(els.accountToggle));
  els.accountClose?.addEventListener('click', () => closeAccountPanel());
  els.accountLogout?.addEventListener('click', logoutAccount);
  // "Twoje głosowania" hands this tab's session to the dashboard instead of
  // making the voter type the same username + PIN again (see openDashboard).
  els.accountMeLink?.addEventListener('click', (event) => {
    if (openDashboard(els.accountMeLink.href)) event.preventDefault();
  });
  // A bubble goes away the way a popover does: Escape, or a press anywhere that
  // is neither the bubble nor one of the buttons that own it.
  document.addEventListener('keydown', (event) => {
    if (event.key !== 'Escape' || ui.accountMode === null) return;
    closeAccountPanel();
  });
  document.addEventListener('pointerdown', (event) => {
    if (ui.accountMode === null) return;
    const target = event.target;
    if (els.account && els.account.contains(target)) return;
    if (target instanceof Element && target.closest('#login-btn, #account-toggle')) {
      return;
    }
    closeAccountPanel();
  });
  if (els.accountForm) {
    els.accountForm.addEventListener('submit', (event) => {
      event.preventDefault();
      submitLogin();
    });
  }
  if (els.registerForm) {
    els.registerForm.addEventListener('submit', (event) => {
      event.preventDefault();
      submitRegister();
    });
  }
}

/**
 * Paint the header's account controls and the bubble they open. An anonymous
 * visitor sees the single "Zaloguj" button, and the bubble it opens carries the
 * way into creating an account; a logged-in tab sees the "Twoje konto" toggle
 * instead, because the dashboard link and "Wyloguj" live inside the bubble that
 * toggle opens (see renderAccount).
 *
 * Without a backend there is nothing to log in to, so every control stays
 * hidden.
 */
function renderAccountPanel() {
  const hasBase = ui.accountBase !== null;
  const account = ui.account;
  const mode = hasBase ? ui.accountMode : null;
  const open = mode !== null;
  // Which controls this state shows is the pure helper's rule; the bubble is
  // open only while a mode is set.
  const shown = accountControls(account, { hasBase, mode });

  if (els.account) els.account.hidden = !shown.panel;
  // aria-expanded is what tells a keyboard or screen-reader user whether the
  // bubble a button controls is showing.
  if (els.loginBtn) {
    els.loginBtn.hidden = !shown.login;
    els.loginBtn.setAttribute('aria-expanded', String(mode === 'login'));
  }
  if (els.accountToggle) {
    els.accountToggle.hidden = !shown.toggle;
    els.accountToggle.setAttribute('aria-expanded', String(open));
  }
}

/**
 * Open the bubble on one of its faces: the login form, or the create-account
 * form. A logged-in tab has no form to show, so this only runs for an anonymous
 * visitor — from the header's "Zaloguj" button or the bubble's own switch.
 *
 * @param {'login' | 'register'} mode
 * @param {HTMLElement | null} [opener] the header control that asked for it
 */
function openAccountPanel(mode, opener = null) {
  if (ui.accountBase === null) return;
  ui.accountMode = mode;
  ui.accountOpener = opener;
  renderAccountPanel();
  renderAccount();
  if (mode === 'register') els.registerUsername?.focus();
  else if (ui.account) els.accountLogout?.focus();
  else els.accountUsername?.focus();
}

/**
 * Put the bubble away and hand the focus back to the button that opened it, so
 * nobody is dropped at the top of the page.
 */
function closeAccountPanel() {
  if (ui.accountMode === null) return;
  ui.accountMode = null;
  renderAccountPanel();
  renderAccount();
  ui.accountOpener?.focus();
  ui.accountOpener = null;
}

/**
 * Open the personal dashboard as the account this tab is logged in with. /me
 * keeps its own cookie rather than reading the SPA's session, so the link posts
 * the very username + PIN the tab holds to the dashboard's own login form: one
 * hidden form, the server's 303, and the dashboard lists the votes instead of
 * asking who the voter is. Nothing carries the PIN in the URL or the history.
 *
 * Returns false when there is no session to hand over, so the caller can let the
 * plain link run and /me asks for the credentials itself.
 *
 * @param {string} action the dashboard's address
 * @param {{ newTab?: boolean }} [options] open it in a new tab, like target=_blank
 * @returns {boolean} whether a request was started
 */
function openDashboard(action, { newTab = false } = {}) {
  const login = dashboardLogin(ui.account);
  if (!login || !action) return false;

  const form = document.createElement('form');
  form.method = 'post';
  form.action = action;
  form.hidden = true;
  if (newTab) {
    form.target = '_blank';
    form.rel = 'noopener';
  }
  for (const [name, value] of Object.entries(login)) {
    const field = document.createElement('input');
    field.type = 'hidden';
    field.name = name;
    field.value = value;
    form.append(field);
  }
  document.body.append(form);
  form.submit();
  form.remove();
  return true;
}

/** Fold or unfold the bubble from the header's "Twoje konto" toggle. */
function toggleAccountPanel(opener = null) {
  if (ui.accountBase === null) return;
  if (ui.accountMode !== null) {
    closeAccountPanel();
    return;
  }
  // Expanding a logged-in tab puts the cursor where the next step is.
  openAccountPanel('login', opener);
}

/**
 * Paint the bubble: the login form, the create-account form, or — logged in —
 * the greeting and "Wyloguj". One face at a time, so the two forms never share
 * the bubble, and the status line under them belongs to whichever ran last.
 */
function renderAccount() {
  const account = ui.account;
  const mode = ui.accountMode;
  const anonymous = !account;
  if (els.accountToggle) els.accountToggle.textContent = accountToggleLabel(account);
  if (els.accountSession) els.accountSession.hidden = !account;
  // The dashboard link lives in the session block, next to "Wyloguj": it points
  // at the backend's own page (the same-origin form when there is no ?api=), so
  // the dashboard cookie of that backend is sent.
  if (els.accountMeLink) els.accountMeLink.href = dashboardUrl(ui.accountBase);
  if (els.accountForm) els.accountForm.hidden = !anonymous || mode !== 'login';
  if (els.registerForm) els.registerForm.hidden = !anonymous || mode !== 'register';
  if (els.accountLoginNote) els.accountLoginNote.hidden = !anonymous || mode !== 'login';
  if (els.accountRegisterNote) els.accountRegisterNote.hidden = !anonymous || mode !== 'register';
  if (!anonymous) els.accountGreeting.textContent = accountGreeting(account);
  els.accountStatus.textContent = '';
  els.accountStatus.classList.remove('ok');
}

async function submitLogin() {
  if (!els.accountForm || els.accountButton.disabled) return;

  const username = els.accountUsername.value;
  const pin = els.accountPin.value;

  const invalid = accountValidation(username, pin);
  if (invalid !== '') {
    showAccountStatus(invalid);
    return;
  }

  els.accountButton.disabled = true;
  showAccountStatus('Sprawdzam…');
  const result = await login(fetch, loginUrl(ui.accountBase), username, pin);
  els.accountButton.disabled = false;

  if (!result.ok) {
    showAccountStatus(result.message);
    return;
  }

  ui.account = result.account;
  const remembered = saveAccount(safeSessionStorage(), result.account);
  // The username is also remembered in localStorage (without the PIN) so the
  // dialog can pre-fill it even after the tab's session ends.
  saveUsername(result.account.username);
  els.accountPin.value = '';
  // The bubble now shows the greeting, the dashboard link and "Wyloguj"; the
  // header has traded its two buttons for the account toggle.
  renderAccount();
  renderAccountPanel();
  els.accountStatus.textContent = remembered
    ? 'Zalogowano. Głosy wysłane w tej karcie trafią na Twoje konto.'
    : 'Zalogowano, ale przeglądarka nie zapamiętała sesji — po przejściu do głosowania zaloguj się ponownie.';
  els.accountStatus.classList.add('ok');
}

/**
 * Create the account right here, without waiting for a vote to invent it. The
 * backend answers a taken name with 409 and a Polish message, which lands in
 * the status line; a success logs the tab in exactly like submitLogin does.
 */
async function submitRegister() {
  if (!els.registerForm || els.registerButton.disabled) return;

  const username = els.registerUsername.value;
  const pin = els.registerPin.value;
  const displayName = els.registerDisplayName.value;

  const invalid = registerValidation(username, pin, displayName);
  if (invalid !== '') {
    showAccountStatus(invalid);
    return;
  }

  els.registerButton.disabled = true;
  showAccountStatus('Tworzę konto…');
  const result = await registerAccount(fetch, registerUrl(ui.accountBase), {
    username,
    pin,
    displayName,
  });
  els.registerButton.disabled = false;

  if (!result.ok) {
    showAccountStatus(result.message);
    return;
  }

  ui.account = result.account;
  const remembered = saveAccount(safeSessionStorage(), result.account);
  saveUsername(result.account.username);
  els.registerPin.value = '';
  els.registerDisplayName.value = '';
  renderAccount();
  renderAccountPanel();
  els.accountStatus.textContent = remembered
    ? 'Konto utworzone. Głosy wysłane w tej karcie trafią na Twoje konto.'
    : 'Konto utworzone, ale przeglądarka nie zapamiętała sesji — po przejściu do głosowania zaloguj się ponownie.';
  els.accountStatus.classList.add('ok');
}

function logoutAccount() {
  clearAccount(safeSessionStorage());
  ui.account = null;
  els.accountPin.value = '';
  // The session is the whole browser's, not just this tab's: the backend drops
  // the cookie /me and the create wizard read. Fire-and-forget — a backend that
  // does not answer must not stop the local logout.
  void logout(fetch, logoutUrl(ui.accountBase));
  // Back to the anonymous header, with the login form already showing.
  if (ui.accountMode !== null) ui.accountMode = 'login';
  renderAccount();
  renderAccountPanel();
  showAccountStatus('Wylogowano. Możesz dalej głosować bez konta.');
}

/** One line of feedback under the login form. */
function showAccountStatus(message) {
  if (!els.accountStatus) return;
  els.accountStatus.classList.remove('ok');
  els.accountStatus.textContent = message;
}

/* --------------------------------------------------------- Server voting */

/**
 * Reveal the "Utwórz głosowanie" button in the open list's head. With a valid
 * ?api= it points at that backend right away; without it, the same-origin
 * backend (if any) is probed once, non-blocking, and the button appears only
 * when /healthz answers OK. Nothing is probed on voting pages, and a copy of the
 * SPA with no backend at all gets one line saying where votings come from.
 */
function setupCreateVotingLink() {
  if (ui.apiBase) {
    // parseApiParam already validated ?api= as an http(s) URL, so the href
    // cannot smuggle in a javascript: or other dangerous scheme.
    showCreateVotingLink(`${ui.apiBase}/create`);
    showEscResultsLinks(`${ui.apiBase}/esc`);
    showVotingLists(ui.apiBase);
    setupAccount(ui.apiBase);
    return;
  }
  probeSameOriginBackend().then((healthy) => {
    if (!healthy) {
      showNoServerNotice();
      return;
    }
    showCreateVotingLink(`${window.location.origin}/create`);
    showEscResultsLinks(`${window.location.origin}/esc`);
    showVotingLists(null);
    // An empty base is the same origin: the account controls then talk to the
    // backend that just answered, which is how the app is deployed.
    setupAccount('');
  });
}

/**
 * Fill the home page's voting lists from the backend: "Otwarte głosowania"
 * (still accepting votes) and "Zakończone głosowania" (deadline passed, with a
 * public "Wyniki" link). A section stays hidden while its request is in flight
 * and when the backend is unreachable or rejects the call — a standalone copy
 * of the SPA shows no dead section, and a public page never shows an error
 * screen. An empty list renders its short note instead.
 */
async function showVotingLists(apiBase) {
  const [open, closed] = await Promise.all([
    fetchVotingList(fetch, openVotingsUrl(apiBase)),
    fetchVotingList(fetch, recentVotingsUrl(apiBase)),
  ]);
  // What this browser voted in, for the rows the backend cannot answer for: a
  // logged-in tab gets `voted` with the list itself, an anonymous voter only
  // has this record.
  const localVoted = localVotedCodes(safeLocalStorage());
  showVotingSection(
    open,
    els.openVotings,
    els.openVotingsList,
    els.openVotingsEmpty,
    (items) => openVotingsMarkup(items, apiBase, localVoted),
  );
  showVotingSection(
    closed,
    els.closedVotings,
    els.closedVotingsList,
    els.closedVotingsEmpty,
    (items) => closedVotingsMarkup(items, apiBase, localVoted),
  );
}

/** Paint one list section from a fetchVotingList result (silent on failure). */
function showVotingSection(result, section, list, empty, markup) {
  if (!result.ok || !section || !list) return;
  list.innerHTML = markup(result.items);
  if (empty) empty.hidden = result.items.length > 0;
  section.hidden = false;
}

/** One non-blocking /healthz probe of the same origin, ~1500 ms timeout. */
async function probeSameOriginBackend() {
  const controller = new AbortController();
  const timer = window.setTimeout(() => controller.abort(), 1500);
  try {
    const response = await fetch(`${window.location.origin}/healthz`, {
      signal: controller.signal,
    });
    return response.ok;
  } catch {
    return false;
  } finally {
    window.clearTimeout(timer);
  }
}

function showCreateVotingLink(href) {
  if (!els.createVotingLink) return;
  els.createVotingLink.href = href;
  els.createVotingLink.hidden = false;
}

/**
 * A copy of the SPA with no backend on its own origin has nothing to list and
 * nothing to create on: one banner line says where votings come from, so the
 * page never reads as broken. It reuses the notice banner (and its close
 * button), the same one storage warnings use.
 */
function showNoServerNotice() {
  if (!els.notice) return;
  els.notice.hidden = false;
  els.notice.innerHTML = `
    <p><strong>Głosowania są tworzone na serwerze organizatora.</strong> Otwórz link do głosowania, który otrzymałeś, albo uruchom serwer, aby utworzyć nowe.</p>
    <button type="button" class="banner-close" aria-label="Zamknij informację">×</button>`;
}

/**
 * The ESC dashboard ("Statystyki Eurowizji") is hidden for now: the backend keeps
 * /esc/stats and everything behind it but links nothing to it (escStatsVisible in
 * backend/internal/api/esc.go). This flag mirrors that decision for the header
 * button, which stays in index.html so the feature is one word away from coming
 * back — see docs/BACKEND.md, "Hidden for now".
 */
const ESC_STATS_VISIBLE = false;

/**
 * Reveal the header's "Wyniki Eurowizji" link once the same backend that serves
 * /create is known to be reachable (it serves the /esc browse pages from the same
 * origin). Hidden by default so a standalone, backend-less copy of the SPA never
 * offers a dead link. The "Statystyki Eurowizji" button next to it keeps its
 * address up to date but stays hidden while ESC_STATS_VISIBLE is false.
 */
function showEscResultsLinks(escHref) {
  const link = els.escResultsLink;
  if (link) {
    link.href = escHref;
    link.hidden = false;
  }

  const stats = els.escStatsLink;
  if (!stats) return;
  stats.href = `${escHref.replace(/\/+$/, '')}/stats`;
  stats.hidden = !ESC_STATS_VISIBLE;
}

/* --------------------------------------------------------------- Results */

function buildResultsText() {
  const total = state.allIds.length;
  const ranked = state.ranked.map((id, index) => {
    const meta = resolveMetadata(id, state.metadata[id], state.fetched[id]);
    return {
      id,
      artist: meta.artist,
      title: meta.title,
      points: pointsForPosition(index + 1, total),
    };
  });
  const unranked = state.sandbox.map((id) => {
    const meta = resolveMetadata(id, state.metadata[id], state.fetched[id]);
    return { id, artist: meta.artist, title: meta.title };
  });
  return formatResults(ranked, unranked);
}

/**
 * Render the review of what "Wyślij wyniki" will submit as the same slim
 * per-song list the history shows: the points each ranked song earns and a
 * label. Nothing is echoed as a wall of text; the plain-text form stays one
 * fold away (see buildResultsText).
 */
function renderSendReview() {
  const total = state.allIds.length;
  const ranked = state.ranked
    .map((id, index) => {
      const meta = resolveMetadata(id, state.metadata[id], state.fetched[id]);
      const label = esc(songLabel({ id, artist: meta.artist, title: meta.title }));
      return `<li><span class="send-review-points">${
        pointsForPosition(index + 1, total)
      } pkt</span> — ${label}</li>`;
    })
    .join('');
  const unranked = state.sandbox.length;
  const rest =
    unranked > 0
      ? `<li class="send-review-unranked">Poza rankingiem: ${unranked} — 0 pkt</li>`
      : '';
  sendEls.review.innerHTML = ranked + rest;
  // The fold's text form is filled here, so it never goes stale.
  sendEls.text.value = buildResultsText();
}

function openModal(dialog) {
  if (typeof dialog.showModal === 'function') {
    dialog.showModal();
  } else {
    dialog.setAttribute('open', '');
  }
}

function closeModal(dialog) {
  if (typeof dialog.close === 'function') {
    dialog.close();
  } else {
    dialog.removeAttribute('open');
  }
}

/* ---------------------------------------------------------- Send results */

/**
 * Parse the optional `api` query parameter into a base URL for the results
 * API. Anything that is not a parseable http(s) URL yields null, and the app
 * behaves exactly as before.
 *
 * @param {string | null} value
 * @returns {string | null}
 */
function parseApiParam(value) {
  if (!value) return null;
  try {
    const url = new URL(value);
    if (url.protocol !== 'http:' && url.protocol !== 'https:') return null;
    return `${url.origin}${url.pathname}`.replace(/\/+$/, '');
  } catch {
    return null;
  }
}

/**
 * Parse the optional `c` query parameter — the voting code from the backend's
 * short links — into an opaque string: trimmed, capped at 64 characters, and
 * null when absent or empty.
 *
 * @param {string | null} value
 * @returns {string | null}
 */
function parseVotingCode(value) {
  if (!value) return null;
  const code = value.trim().slice(0, 64);
  return code || null;
}

/** Voting key: unique ids, sorted lexicographically, joined by commas. */
function votingKey() {
  return [...new Set(state.allIds)].sort().join(',');
}

/**
 * What the voter gains from assigning the vote to an account, and the rule
 * that an existing username keeps its PIN. Shown while the box is off.
 */
const ACCOUNT_HINT =
  'Nowa nazwa zakłada konto, a istniejąca wymaga jej dotychczasowego PIN-u. Z kontem zobaczysz historię wszystkich swoich głosowań (panel „Twoje głosowania”).';

/**
 * The standings chart's palette, taken from the ESC year pages
 * (backend/internal/api/esc.go) so both kinds of chart look alike: purple
 * bars, gold for the leader(s), the panel's grid and tick colors.
 */
const TOTALS_CHART_COLORS = {
  bar: 'rgba(90,90,140,.85)',
  leader: '#ffd76e',
  grid: '#2c2c44',
  ticks: '#a6a6c3',
};

/**
 * Build the ranking panel's "Wyślij wyniki" button and the dialog behind it;
 * both exist only with ?api=. The button sits in the ranking's own head, where
 * the ranking being sent is, instead of in the page header.
 */
function setupSendFeature() {
  const button = document.createElement('button');
  button.type = 'button';
  button.className = 'btn btn-primary';
  button.id = 'send-results-btn';
  button.textContent = 'Wyślij wyniki';
  els.rankingActions?.append(button);
  button.addEventListener('click', openSendDialog);

  const dialog = document.createElement('dialog');
  dialog.id = 'send-dialog';
  dialog.className = 'send-dialog';
  dialog.setAttribute('aria-labelledby', 'send-title');
  dialog.innerHTML = `
    <div class="dialog-head">
      <h2 id="send-title">Wyślij wyniki</h2>
      <button class="icon-btn" id="close-send-x" type="button" aria-label="Zamknij wysyłanie wyników">×</button>
    </div>
    <p id="send-note" class="muted"></p>
    <p id="send-countdown" class="send-countdown hint" role="status" aria-live="polite" hidden></p>
    <div class="send-review">
      <p class="send-review-title">Do wysłania</p>
      <ul id="send-review" class="send-history-list"></ul>
    </div>
    <details class="send-raw">
      <summary>Pokaż jako tekst</summary>
      <label class="sr-only" for="send-text">Podgląd wyników do wysłania</label>
      <textarea id="send-text" readonly rows="10" spellcheck="false"></textarea>
    </details>
    <label class="send-field" for="voter-name">
      <span>Imię/pseudonim</span>
      <input id="voter-name" type="text" placeholder="Twoje imię" autocomplete="off" spellcheck="false" minlength="4" />
    </label>
    <p id="send-validation" class="send-validation" role="status" aria-live="polite" hidden></p>
    <p id="send-account-note" class="send-account-note" role="status" aria-live="polite" hidden></p>
    <div class="send-account" id="send-account">
      <p class="send-account-title">Konto (opcjonalnie)</p>
      <label class="account-toggle" for="account-enabled">
        <input id="account-enabled" type="checkbox" />
        <span>Przypisz do konta</span>
      </label>
      <p class="send-account-hint" id="account-hint">${ACCOUNT_HINT}</p>
      <div class="account-fields" id="account-fields" hidden>
        <label for="account-username">
          <span>Nazwa użytkownika</span>
          <input id="account-username" type="text" placeholder="np. jan123" autocomplete="username" spellcheck="false" />
        </label>
        <label for="account-pin">
          <span>PIN</span>
          <input id="account-pin" type="password" inputmode="numeric" placeholder="4-8 cyfr" autocomplete="off" />
        </label>
      </div>
    </div>
    <p id="account-validation" class="account-validation" role="status" aria-live="polite" hidden></p>
    <p class="me-hint">Wszystkie swoje głosowania znajdziesz w panelu <a href="${esc(`${ui.apiBase}/me`)}" target="_blank" rel="noopener noreferrer">Twoje głosowania</a>.</p>
    <div class="dialog-actions">
      <button class="btn btn-primary" id="send-submit-btn" type="button" disabled>Wyślij</button>
      <button class="btn btn-ghost" id="show-history-btn" type="button" disabled>Pokaż historię</button>
      <button class="btn btn-ghost" id="close-send" type="button">Zamknij</button>
      <span id="send-status" class="copy-status" role="status" aria-live="polite"></span>
    </div>
    <div id="send-totals" class="send-totals" role="status" aria-live="polite" hidden></div>
    <div id="send-history" class="send-history" role="status" aria-live="polite" hidden></div>`;
  document.body.appendChild(dialog);

  sendEls = {
    button,
    dialog,
    review: $('#send-review'),
    text: $('#send-text'),
    note: $('#send-note'),
    name: $('#voter-name'),
    validation: $('#send-validation'),
    accountSection: $('#send-account'),
    accountNote: $('#send-account-note'),
    accountEnabled: $('#account-enabled'),
    accountFields: $('#account-fields'),
    accountUsername: $('#account-username'),
    accountPin: $('#account-pin'),
    accountHint: $('#account-hint'),
    accountValidation: $('#account-validation'),
    submit: $('#send-submit-btn'),
    historyBtn: $('#show-history-btn'),
    totals: $('#send-totals'),
    history: $('#send-history'),
    status: $('#send-status'),
    countdown: $('#send-countdown'),
    /** Interval id of the "Głosowanie kończy się za …" line (0 = not running). */
    countdownTimer: 0,
    /** The deadline the line counts down to (RFC3339), null when it has none. */
    countdownDeadline: null,
    /** Number of the metadata request whose answer is still wanted. */
    countdownRequest: 0,
    inFlight: false,
    /** Number of the totals request whose answer is still wanted. */
    totalsRequest: 0,
    /** Number of the "did this account already vote here?" request still wanted. */
    ownVotesRequest: 0,
    /** The live standings chart, so a refresh reuses it and closing frees it. */
    totalsChart: null,
  };

  $('#close-send').addEventListener('click', closeSendDialog);
  $('#close-send-x').addEventListener('click', closeSendDialog);
  dialog.addEventListener('click', (event) => {
    if (event.target === dialog) closeSendDialog();
  });
  sendEls.name.addEventListener('input', syncSendValidity);
  sendEls.accountEnabled.addEventListener('change', () => {
    toggleAccountFields();
    syncSendValidity();
    if (!sendEls.accountFields.hidden) sendEls.accountUsername.focus();
  });
  sendEls.accountUsername.addEventListener('input', syncSendValidity);
  sendEls.accountPin.addEventListener('input', syncSendValidity);
  sendEls.submit.addEventListener('click', submitResults);
  // The dialog's dashboard hint is the same shortcut: it opens /me as this
  // tab's account, in a new tab, when there is a session to hand over.
  const hintLink = $('.me-hint a', dialog);
  hintLink?.addEventListener('click', (event) => {
    if (openDashboard(hintLink.href, { newTab: true })) event.preventDefault();
  });
  sendEls.historyBtn.addEventListener('click', loadHistory);
  // The standings' "Odśwież" button is re-rendered with the section, so the
  // listener sits on the container instead of on the button.
  sendEls.totals.addEventListener('click', (event) => {
    if (event.target.closest('[data-totals-refresh]')) loadTotals();
  });
}

const VOTER_STORAGE_KEY = 'easy-voting:voter';
const USERNAME_STORAGE_KEY = 'easy-voting:username';

/**
 * sessionStorage, or null when the browser blocks it (private mode, disabled
 * storage). The account helpers treat null as "no session".
 *
 * @returns {Storage | null}
 */
function safeSessionStorage() {
  try {
    return window.sessionStorage;
  } catch {
    return null;
  }
}

/**
 * localStorage, or null when the browser blocks it (private mode, disabled
 * storage). The per-browser flags treat null as "nothing remembered".
 *
 * @returns {Storage | null}
 */
function safeLocalStorage() {
  try {
    return window.localStorage;
  } catch {
    return null;
  }
}

/** The remembered voter name; storage failures never break the app. */
function readVoterName() {
  try {
    return localStorage.getItem(VOTER_STORAGE_KEY) ?? '';
  } catch {
    return '';
  }
}

function saveVoterName(name) {
  try {
    localStorage.setItem(VOTER_STORAGE_KEY, name);
  } catch {
    /* A blocked or full localStorage must never break the send feature. */
  }
}

/** The remembered account username. The PIN is never stored anywhere. */
function readUsername() {
  try {
    return localStorage.getItem(USERNAME_STORAGE_KEY) ?? '';
  } catch {
    return '';
  }
}

function saveUsername(username) {
  try {
    localStorage.setItem(USERNAME_STORAGE_KEY, username);
  } catch {
    /* A blocked or full localStorage must never break the send feature. */
  }
}

function openSendDialog() {
  if (!ui.apiBase || state.allIds.length === 0) return;

  renderSendReview();
  sendEls.note.textContent = `Ocenione: ${state.ranked.length} z ${
    state.allIds.length
  } · Nieocenione: ${state.sandbox.length} · Wysyłając ponownie pod tym samym imieniem, zastąpisz swój poprzedni głos.`;
  sendEls.status.textContent = '';
  // How long the voting still accepts votes: asked again on every open, so a
  // deadline the organizer moved meanwhile shows up here.
  loadDeadlineCountdown();
  sendEls.history.hidden = true;
  sendEls.history.innerHTML = '';
  sendEls.totals.hidden = true;
  destroyTotalsChart();
  sendEls.totals.innerHTML = '';
  sendEls.totalsRequest += 1; // an answer still in flight is no longer wanted
  sendEls.ownVotesRequest += 1; // same for the "already voted here?" check
  // A logged-in tab votes with that account: the dialog carries the same
  // username + PIN (the submission payload is unchanged) and pre-fills the
  // voter name with the account's display name — still editable, since a voter
  // may want a different public name. Nothing about the account is asked. An
  // anonymous tab starts with the account section switched off, so the only
  // mandatory answer there is the name.
  const account = ui.account;
  sendEls.accountEnabled.checked = !!account;
  sendEls.accountEnabled.disabled = !!account;
  sendEls.accountUsername.value = account ? account.username : readUsername();
  sendEls.accountPin.value = account ? account.pin : '';
  toggleAccountFields();
  // The whole "Konto (opcjonalnie)" block disappears for a logged-in tab: one
  // line says where the vote lands instead.
  if (sendEls.accountSection) sendEls.accountSection.hidden = !!account;
  if (sendEls.accountNote) {
    sendEls.accountNote.hidden = !account;
    sendEls.accountNote.textContent = account
      ? `Głos zostanie przypisany do konta ${account.displayName}.`
      : '';
  }
  if (sendEls.accountHint) sendEls.accountHint.textContent = ACCOUNT_HINT;
  const voter = account ? account.displayName : readVoterName();
  if (voter) sendEls.name.value = voter;
  syncSendValidity();

  // A logged-in tab opens the dialog on its own vote: when this name already
  // voted here, the standings are pulled right away, exactly as after a send.
  // Anonymous tabs never ask, and the answer is dropped when the dialog closes.
  loadOwnTotals();

  openModal(sendEls.dialog);
  sendEls.name.focus();
}

function closeSendDialog() {
  // The section's markup is dropped on the next open, so the chart drawn into
  // it goes with it here instead of leaking its listeners.
  destroyTotalsChart();
  // A "did this account already vote here?" answer still in flight must not
  // pull the standings into a dialog nobody is looking at.
  sendEls.ownVotesRequest += 1;
  // Same for the countdown's interval: a closed dialog must not keep ticking.
  stopDeadlineCountdown();
  closeModal(sendEls.dialog);
  sendEls.button.focus();
}

/**
 * Ask the backend how long the voting still runs and start the countdown line.
 * `GET /api/votings/{key}` answers `{started, deadline}` and nothing else; a
 * voting without a deadline, a failed fetch (an old `?v=` link's key is a 404)
 * and a deadline that already passed all leave the line hidden.
 */
async function loadDeadlineCountdown() {
  // A reopen replaces whatever the previous open was counting down to.
  stopDeadlineCountdown();
  const request = sendEls.countdownRequest;
  const meta = await fetchVotingMeta(fetch, votingMetaUrl(votingKey(), ui.apiBase));
  // A newer open (or a close) owns the line by now.
  if (request !== sendEls.countdownRequest) return;
  if (!meta.ok || !meta.deadline) return;

  sendEls.countdownDeadline = meta.deadline;
  renderDeadlineCountdown();
  if (!sendEls.countdownDeadline) return; // already closed: nothing to tick
  sendEls.countdownTimer = window.setInterval(renderDeadlineCountdown, 1000);
}

/** Write the current "Głosowanie kończy się za …" text into the dialog line. */
function renderDeadlineCountdown() {
  const text = formatRemainingTime(sendEls.countdownDeadline);
  if (text === '') {
    // The deadline passed while the dialog was open: stop ticking and go quiet.
    stopDeadlineCountdown();
    return;
  }
  sendEls.countdown.textContent = text;
  sendEls.countdown.hidden = false;
}

/** Drop the countdown line, its interval and any answer still in flight. */
function stopDeadlineCountdown() {
  sendEls.countdownRequest += 1;
  if (sendEls.countdownTimer) {
    window.clearInterval(sendEls.countdownTimer);
    sendEls.countdownTimer = 0;
  }
  sendEls.countdownDeadline = null;
  if (!sendEls.countdown) return;
  sendEls.countdown.hidden = true;
  sendEls.countdown.textContent = '';
}

/**
 * Whether the vote goes to an account: the box is checked, or the tab is
 * logged in (then the hidden box stays checked, since that vote always belongs
 * to the account of the tab).
 *
 * @returns {boolean}
 */
function accountEnabled() {
  return !!ui.account || sendEls.accountEnabled.checked;
}

/** Show the username + PIN inputs only while the vote is assigned to an account. */
function toggleAccountFields() {
  sendEls.accountFields.hidden = !accountEnabled();
}

/**
 * Read the optional account fields through the pure helper: switched off means
 * the vote is anonymous, switched on means both fields must be valid.
 *
 * @returns {{ enabled: boolean, username: string, pin: string, valid: boolean, message: string }}
 */
function accountState() {
  return accountFieldsState({
    enabled: accountEnabled(),
    username: sendEls.accountUsername.value,
    pin: sendEls.accountPin.value,
  });
}

/**
 * Keep the submit and history buttons in sync with the voter name (min. 4
 * characters after trimming) and the optional account fields, and show the
 * inline Polish validation notes whenever something is invalid. Buttons stay
 * disabled while a request is in flight.
 *
 * @returns {boolean}
 */
function syncSendValidity() {
  const nameValid = sendEls.name.value.trim().length >= 4;
  const account = accountState();
  const ok = nameValid && account.valid;

  sendEls.submit.disabled = !ok || sendEls.inFlight;
  sendEls.historyBtn.disabled = !nameValid || sendEls.inFlight;

  sendEls.validation.hidden = nameValid;
  sendEls.validation.textContent = nameValid
    ? ''
    : 'Podaj imię/pseudonim (min. 4 znaki).';

  sendEls.accountValidation.hidden = account.valid;
  sendEls.accountValidation.textContent = account.message;

  return ok;
}

/**
 * The JSON submission body in the current order; manual metadata edits win.
 * The payload itself (only the name is mandatory, the account is optional and
 * goes as a pair) is built by the pure logic helper.
 */
function buildSubmission() {
  const song = (id) => {
    const meta = resolveMetadata(id, state.metadata[id], state.fetched[id]);
    return { id, artist: meta.artist, title: meta.title };
  };
  return buildSubmissionPayload({
    voter: sendEls.name.value,
    ranked: state.ranked.map(song),
    unranked: state.sandbox.map(song),
    // The voting code is included only when the link carried ?c=….
    code: ui.votingCode,
    account: accountState(),
  });
}

async function submitResults() {
  if (!ui.apiBase || state.allIds.length === 0 || sendEls.inFlight) return;
  if (!syncSendValidity()) return;

  sendEls.inFlight = true;
  sendEls.submit.disabled = true;
  sendEls.status.textContent = '';

  const key = encodeURIComponent(votingKey());
  try {
    const response = await fetch(
      `${ui.apiBase}/api/votings/${key}/submissions`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(buildSubmission()),
      },
    );
    if (response.status === 410) {
      sendEls.status.textContent =
        'Głosowanie zostało zakończone — wyniki nie zostały wysłane.';
      return;
    }
    if (response.status === 403) {
      sendEls.status.textContent =
        'Głosowanie jeszcze się nie rozpoczęło — wyniki nie zostały wysłane.';
      return;
    }
    if (response.status === 401) {
      sendEls.status.textContent =
        'Nieprawidłowy PIN dla tej nazwy użytkownika.';
      return;
    }
    if (!response.ok) throw new Error('Submission rejected');

    let id = null;
    let updated = false;
    try {
      const data = await response.json();
      if (data && typeof data === 'object' && data.id != null) {
        id = String(data.id);
        updated = data.updated === true;
      }
    } catch {
      /* The response body is optional. */
    }
    const account = accountState();
    const usedAccount = account.enabled;
    // Only the newest vote of a voter counts, so a repeated send replaces the
    // earlier one instead of adding to it.
    let note = updated
      ? 'Głos zaktualizowany — poprzednie głosy z tym imieniem zostały zastąpione.'
      : 'Głos zapisany. Dziękujemy za głos!';
    if (id) note += ` (id: ${id})`;
    if (usedAccount) note += ' (zapisano na koncie)';
    sendEls.status.textContent = note;
    // This browser now has a vote in this voting: the home page says so, even
    // for a voter without an account (the backend answers it for a session).
    rememberVoted(
      safeLocalStorage(),
      {
        code: ui.votingCode ?? '',
        key: votingKey(),
        voter: sendEls.name.value.trim(),
      },
    );
    saveVoterName(sendEls.name.value.trim());
    // The username is remembered only when the vote really went to an account.
    if (usedAccount) saveUsername(account.username);
    // A saved vote carries no standings yet: show the current ones, without
    // letting a failed fetch touch the note above.
    loadTotals();
  } catch {
    sendEls.status.textContent =
      'Nie udało się wysłać wyników — sprawdź adres serwera i spróbuj ponownie.';
  } finally {
    sendEls.inFlight = false;
    syncSendValidity();
  }
}

/**
 * Fetch the voting's live standings and render them in the send dialog. Never
 * touches the status note: a failed fetch only adds a muted line inside the
 * "Aktualne wyniki" section, so a saved vote still reads as saved.
 */
async function loadTotals() {
  if (!ui.apiBase || state.allIds.length === 0) return;

  const request = (sendEls.totalsRequest += 1);
  sendEls.totals.hidden = false;
  renderTotals({ loading: true });

  try {
    const response = await fetch(totalsUrl(votingKey(), ui.apiBase), {
      headers: { Accept: 'application/json' },
    });
    if (!response.ok) throw new Error('Totals request failed');
    const data = await response.json();
    // The same payload names every song's country and year: the now-playing
    // line gets them without a second request.
    applyCatalog(data);
    const rows = totalRows(data);
    // A newer request (or a reopened dialog) owns the section by now.
    if (request !== sendEls.totalsRequest) return;
    renderTotals({ rows });
  } catch {
    if (request !== sendEls.totalsRequest) return;
    renderTotals({ error: true });
  }
}

/**
 * A logged-in tab that opens the dialog on a vote it already sent gets the
 * standings by itself: the dialog's voter name is looked up in this voting's
 * history, and a hit pulls the totals through the very same flow a send uses.
 * A name with no submission, an anonymous tab and a failed fetch all leave the
 * dialog exactly as it was — no request, no empty section, no error line.
 */
async function loadOwnTotals() {
  if (!ui.apiBase) return;

  const request = sendEls.ownVotesRequest;
  // The name is read once, here: it is the one the dialog was opened with, not
  // whatever the voter has typed since.
  const voter = sendEls.name.value;
  await pullOwnTotals({
    account: ui.account,
    voter,
    fetchImpl: fetch,
    url: voterHistoryUrl(votingKey(), voter.trim(), ui.apiBase),
    // A closed (or reopened) dialog no longer wants this answer.
    isCurrent: () => request === sendEls.ownVotesRequest,
    loadTotals,
  });
}

/**
 * Fill the "Aktualne wyniki" section: the markup from the pure helpers, then —
 * when Chart.js is loaded and there are rows to draw — the chart inside the
 * canvas that markup just created. Without Chart.js the section keeps the
 * plain list, so a blocked vendor script only costs the chart.
 *
 * @param {{ rows?: { id: string, label: string, points: number, votes: number | null }[], error?: boolean, loading?: boolean }} [state]
 */
function renderTotals({ rows = [], error = false, loading = false } = {}) {
  destroyTotalsChart();
  const chart = chartAvailable(window);
  sendEls.totals.innerHTML = totalsSectionMarkup({ rows, error, loading, chart });
  if (chart && !loading && !error) drawTotalsChart(rows);
}

/**
 * Draw the standings chart into the canvas the section rendered. The instance
 * is kept on sendEls so a refresh replaces it instead of stacking a second one
 * on the same canvas.
 *
 * @param {{ id: string, label: string, points: number, votes: number | null }[]} rows
 */
function drawTotalsChart(rows) {
  const canvas = $('#send-totals-chart', sendEls.totals);
  const data = totalsChartData(rows);
  // No canvas means no rows: the empty note took the chart's place.
  if (!canvas || data.labels.length === 0) return;

  const colors = TOTALS_CHART_COLORS;
  sendEls.totalsChart = new window.Chart(canvas, {
    type: 'bar',
    data: {
      labels: data.labels,
      datasets: [
        {
          label: 'Punkty',
          data: data.points,
          // Every song tied for the top score leads, so ties all turn gold.
          backgroundColor: data.leaders.map((leader) => (leader ? colors.leader : colors.bar)),
          borderRadius: 3,
        },
      ],
    },
    options: {
      indexAxis: 'y', // horizontal bars: the song labels stay readable
      responsive: true,
      maintainAspectRatio: false,
      scales: {
        x: {
          beginAtZero: true,
          grid: { color: colors.grid },
          ticks: { color: colors.ticks, precision: 0 },
        },
        y: { grid: { display: false }, ticks: { color: colors.ticks, autoSkip: false } },
      },
      plugins: {
        legend: { display: false },
        tooltip: {
          // One bar per song, so the box of the dataset's color adds nothing.
          displayColors: false,
          callbacks: {
            label: (item) =>
              totalsBarLabel({ points: data.points[item.dataIndex], votes: data.votes[item.dataIndex] }),
          },
        },
      },
    },
  });
}

/** Drop the chart and its listeners; the canvas it drew on is about to go. */
function destroyTotalsChart() {
  if (!sendEls.totalsChart) return;
  sendEls.totalsChart.destroy();
  sendEls.totalsChart = null;
}

/** Fetch and render the voter's previous submissions for this voting. */
async function loadHistory() {
  if (!ui.apiBase || state.allIds.length === 0 || sendEls.inFlight) return;
  const voter = sendEls.name.value.trim();
  if (voter.length < 4) return;

  sendEls.inFlight = true;
  syncSendValidity();
  sendEls.history.hidden = false;
  sendEls.history.textContent = 'Pobieram historię…';

  const result = await fetchVoterHistory(fetch, voterHistoryUrl(votingKey(), voter, ui.apiBase));
  if (result.ok) {
    renderHistory(result.data);
  } else {
    sendEls.history.textContent =
      'Nie udało się pobrać historii — sprawdź adres serwera.';
  }
  sendEls.inFlight = false;
  syncSendValidity();
}

/**
 * Render the history payload: a compact list of the latest submissions with
 * their dates and ranked songs, labelled from the voting's catalog (the API
 * no longer echoes the submitter's own artist/title). Unexpected shapes
 * degrade gracefully.
 *
 * @param {{ count?: number, submissions?: Array<{ createdAt?: string, ranked?: Array<{ id?: string, country?: string, year?: number | null, artist?: string, title?: string, points?: number }> }> } | null} data
 */
function renderHistory(data) {
  const submissions = Array.isArray(data?.submissions) ? data.submissions : [];
  if (submissions.length === 0) {
    sendEls.history.textContent =
      'Nie znaleziono poprzednich głosów dla tego imienia.';
    return;
  }

  const count =
    typeof data?.count === 'number' && data.count >= submissions.length
      ? data.count
      : submissions.length;
  const latest = submissions.slice(0, 5);
  const older = Math.max(0, count - latest.length);

  const items = latest
    .map((submission) => {
      const date = esc(formatHistoryDate(submission?.createdAt));
      const lines = (Array.isArray(submission?.ranked) ? submission.ranked : [])
        .map((song, index) => {
          const points = typeof song?.points === 'number' ? song.points : 0;
          return `${index + 1}. ${points} pkt — ${esc(songLabel(song ?? {}))}`;
        })
        .map((line) => `<li>${line}</li>`)
        .join('');
      return `
    <div class="send-history-item">
      <p class="send-history-date">${date}</p>
      <ul class="send-history-list">${lines}</ul>
    </div>`;
    })
    .join('');

  sendEls.history.innerHTML = `
    <p class="send-history-title">Twoje wcześniejsze głosy: ${count}</p>
    ${items}
    ${older > 0 ? `<p>…oraz ${older} wcześniejszych</p>` : ''}`;
}

/** Format an RFC3339 timestamp like "2026-11-29 21:15"; fall back to the raw value. */
function formatHistoryDate(iso) {
  if (typeof iso !== 'string' || iso === '') return '—';
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return iso;
  const pad = (value) => String(value).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

/* ------------------------------------------------------------ Metadata */

function loadMetadata(ids) {
  const queue = [...new Set(ids)].filter((id) => !oembedCache.has(id));
  if (queue.length === 0) {
    applyCachedMetadata(ids);
    return;
  }

  let cursor = 0;
  const worker = async () => {
    while (cursor < queue.length) {
      const id = queue[cursor];
      cursor += 1;
      await fetchMetadata(id);
    }
  };

  const workers = Array.from({ length: Math.min(4, queue.length) }, () => worker());
  Promise.allSettled(workers);
}

async function fetchMetadata(id) {
  try {
    const response = await fetch(oembedUrl(id), {
      mode: 'cors',
      credentials: 'omit',
      referrerPolicy: 'no-referrer',
    });
    if (!response.ok) throw new Error('oEmbed request failed');

    const meta = parseOembed(await response.json());
    oembedCache.set(id, meta);
    if (meta) {
      state.fetched[id] = meta;
      updateSongLabels(id);
    }
  } catch {
    // Offline, CORS or a removed video: keep the video ID placeholder and let
    // the user edit the names manually. Interaction is never blocked.
    oembedCache.set(id, null);
  }
}

function applyCachedMetadata(ids) {
  for (const id of new Set(ids)) {
    const meta = oembedCache.get(id);
    if (meta) {
      state.fetched[id] = meta;
      updateSongLabels(id);
    }
  }
}

function updateSongLabels(id) {
  const meta = resolveMetadata(id, state.metadata[id], state.fetched[id]);

  document.querySelectorAll(`[data-song-id="${id}"]`).forEach((card) => {
    const artistEl = card.querySelector('[data-song-artist]');
    const titleEl = card.querySelector('[data-song-title]');
    if (artistEl) artistEl.textContent = meta.artist;
    if (titleEl) titleEl.textContent = meta.title;

    const image = card.querySelector('img.thumb');
    if (image) image.alt = `Miniatura: ${meta.artist} – ${meta.title}`;

    card.querySelectorAll('[data-action="up"], [data-action="down"]').forEach((button) => {
      const direction = button.dataset.action === 'up' ? 'up' : 'down';
      button.setAttribute(
        'aria-label',
        `Przenieś ${meta.title} ${direction === 'up' ? 'wyżej' : 'niżej'}`,
      );
    });
    const remove = card.querySelector('[data-action="remove"]');
    if (remove) remove.setAttribute('aria-label', `Usuń ${meta.title} z rankingu`);
    const link = card.querySelector('a.yt-link');
    if (link) link.setAttribute('aria-label', `Otwórz ${meta.title} na YouTube (nowa karta)`);
  });

  refreshNowPlaying();
}

/**
 * Rewrite the now-playing line of every card that plays a preview, from the
 * song's current metadata and catalog entry. Playing a song is what fills the
 * catalog, so the line first appears as artist – title and gains its country
 * and year the moment they are known.
 */
function refreshNowPlaying() {
  document.querySelectorAll('[data-now-playing]').forEach((line) => {
    const id = line.closest('[data-song-id]')?.dataset.songId;
    if (!id) return;
    const meta = resolveMetadata(id, state.metadata[id], state.fetched[id]);
    const label = line.querySelector('[data-now-playing-label]');
    if (label) label.textContent = nowPlayingLabel({ id, ...meta }, state.catalog[id]);
  });
}

/* --------------------------------------------------------------- Catalog */

/**
 * The voting's country and year per song, which only the totals payload
 * carries: fetched once, on the first preview playback, because that is when
 * the now-playing line needs it. A closed voting, a server without votes yet or
 * an unreachable backend all leave the line at artist – title.
 */
async function ensureCatalog() {
  if (ui.catalogLoaded || !ui.apiBase || state.allIds.length === 0) return;
  ui.catalogLoaded = true;

  try {
    const response = await fetch(totalsUrl(votingKey(), ui.apiBase), {
      headers: { Accept: 'application/json' },
    });
    if (!response.ok) return;
    applyCatalog(await response.json());
  } catch {
    /* Keep the artist – title labels: the catalog is a nicety, never a blocker. */
  }
}

/** Merge the catalog a totals payload carries into the state, and relabel. */
function applyCatalog(data) {
  const catalog = totalsCatalog(data);
  if (Object.keys(catalog).length === 0) return;
  Object.assign(state.catalog, catalog);
  ui.catalogLoaded = true;
  refreshNowPlaying();
}

/* --------------------------------------------------------------- Focus */

function focusSongControl(id, actions) {
  const card = document.querySelector(`[data-song-id="${id}"]`);
  if (!card) return;

  for (const action of actions) {
    const button = card.querySelector(`[data-action="${action}"]:not(:disabled)`);
    if (button) {
      button.focus();
      return;
    }
  }

  card.focus();
}

function focusSandboxAdd(id) {
  const card = document.querySelector(`#sandbox-list [data-song-id="${id}"]`);
  const button = card?.querySelector('[data-action="add"]');
  if (button) button.focus();
}

/* ---------------------------------------------------- Drag and drop (mouse) */

function onDragStart(event) {
  const handle = event.target.closest('.drag-handle');
  if (!handle) return;
  const host = handle.closest('[data-song-id]');
  if (!host) return;

  state.dragging = host.dataset.songId;
  host.classList.add('is-dragging');

  if (event.dataTransfer) {
    event.dataTransfer.effectAllowed = 'move';
    event.dataTransfer.setData('text/plain', state.dragging);
  }
}

function onDragEnd() {
  cleanupDrag();
}

function onRankingDragOver(event) {
  if (!state.dragging) return;
  event.preventDefault();
  if (event.dataTransfer) event.dataTransfer.dropEffect = 'move';

  clearDropTargets();
  const target = event.target.closest('[data-rank-index], [data-drop-end]');
  if (target) target.classList.add('is-drop-target');
}

function onRankingDragLeave(event) {
  if (!els.rankingList.contains(event.relatedTarget)) clearDropTargets();
}

function onRankingDrop(event) {
  const id = state.dragging || event.dataTransfer?.getData('text/plain');
  if (!id) return;
  event.preventDefault();

  const row = event.target.closest('[data-rank-index]');
  if (row) {
    moveToPosition(id, Number(row.dataset.rankIndex));
    // The invitation asked for exactly this move: it counts one drag closer to
    // being over.
    recordDragHint();
  } else if (event.target.closest('[data-drop-end]')) {
    moveToPosition(id, state.ranked.length);
    recordDragHint();
  }

  cleanupDrag();
}

function onSandboxDragOver(event) {
  if (!state.dragging) return;
  event.preventDefault();
  if (event.dataTransfer) event.dataTransfer.dropEffect = 'move';
  clearDropTargets();
  els.sandboxPanel.classList.add('is-drop-target');
}

function onSandboxDragLeave(event) {
  if (!els.sandboxPanel.contains(event.relatedTarget)) {
    els.sandboxPanel.classList.remove('is-drop-target');
  }
}

function onSandboxDrop(event) {
  const id = state.dragging || event.dataTransfer?.getData('text/plain');
  if (!id) return;
  event.preventDefault();

  if (state.ranked.includes(id)) {
    removeFromRanking(id);
    // A song really left the ranking: this drag counts as one the bubble asked
    // for, though the invitation survives the first of them.
    recordDragHint();
  }
  cleanupDrag();
}

function clearDropTargets() {
  document.querySelectorAll('.is-drop-target').forEach((element) => {
    element.classList.remove('is-drop-target');
  });
}

function cleanupDrag() {
  state.dragging = null;
  document.querySelectorAll('.is-dragging').forEach((element) => {
    element.classList.remove('is-dragging');
  });
  clearDropTargets();
  document.body.classList.remove('touch-dragging');
}

/* ----------------------------------------------------- Touch drag support */

function onPointerDown(event) {
  if (event.pointerType === 'mouse' || event.button !== 0) return;
  const handle = event.target.closest('.drag-handle');
  if (!handle) return;
  const host = handle.closest('[data-song-id]');
  if (!host) return;

  touchDrag = {
    id: host.dataset.songId,
    source: host,
    startX: event.clientX,
    startY: event.clientY,
    active: false,
    ghost: null,
  };
  event.preventDefault();
}

function onPointerMove(event) {
  if (!touchDrag) return;

  const dx = event.clientX - touchDrag.startX;
  const dy = event.clientY - touchDrag.startY;

  if (!touchDrag.active) {
    if (Math.hypot(dx, dy) < 8) return;
    touchDrag.active = true;
    state.dragging = touchDrag.id;
    touchDrag.source.classList.add('is-dragging');
    document.body.classList.add('touch-dragging');

    const ghost = touchDrag.source.cloneNode(true);
    ghost.classList.add('touch-ghost');
    ghost.classList.remove('is-dragging');
    ghost.removeAttribute('data-song-id');
    ghost.removeAttribute('data-rank-index');
    ghost.setAttribute('aria-hidden', 'true');
    ghost.querySelectorAll('[id]').forEach((element) => element.removeAttribute('id'));
    ghost.querySelectorAll('[tabindex]').forEach((element) => element.removeAttribute('tabindex'));
    ghost.style.width = `${touchDrag.source.getBoundingClientRect().width}px`;
    document.body.appendChild(ghost);
    touchDrag.ghost = ghost;
  }

  event.preventDefault();
  if (touchDrag.ghost) {
    touchDrag.ghost.style.transform = `translate(${event.clientX}px, ${event.clientY}px) translate(-50%, -50%)`;
  }
  highlightTouchTarget(event.clientX, event.clientY);
}

function highlightTouchTarget(x, y) {
  clearDropTargets();
  const target = document
    .elementFromPoint(x, y)
    ?.closest('[data-rank-index], [data-drop-end], #sandbox-panel');
  if (target) target.classList.add('is-drop-target');
}

function onPointerUp(event) {
  if (!touchDrag) return;

  const drag = touchDrag;
  touchDrag = null;
  if (!drag.active) {
    // A tap that never became a drag: the grip was pressed, which is all the
    // invitation asked for. (pointerdown's preventDefault keeps the click from
    // reaching onSandboxClick/onRankingClick, so this is the only tap path.)
    dismissDragHint();
    return;
  }

  const target = document
    .elementFromPoint(event.clientX, event.clientY)
    ?.closest('[data-rank-index], [data-drop-end], #sandbox-panel');

  suppressClickUntil = Date.now() + 400;
  cleanupTouchDrag(drag);

  if (!target) return;

  if (target.id === 'sandbox-panel') {
    if (state.ranked.includes(drag.id)) {
      removeFromRanking(drag.id);
      // A touch drag back to the queue counts like the mouse one.
      recordDragHint();
    }
    return;
  }

  const row = target.closest('[data-rank-index]');
  if (row) {
    moveToPosition(drag.id, Number(row.dataset.rankIndex));
  } else {
    moveToPosition(drag.id, state.ranked.length);
  }
  recordDragHint();
}

function onPointerCancel() {
  if (!touchDrag) return;
  const drag = touchDrag;
  touchDrag = null;
  cleanupTouchDrag(drag);
}

function cleanupTouchDrag(drag) {
  drag.ghost?.remove();
  drag.source.classList.remove('is-dragging');
  document.body.classList.remove('touch-dragging');
  clearDropTargets();
  state.dragging = null;
}

/* --------------------------------------------------------------- Helpers */

function polishPlural(count, forms) {
  if (count === 1) return forms[0];
  const units = count % 10;
  const tens = count % 100;
  if (units >= 2 && units <= 4 && (tens < 12 || tens > 14)) return forms[1];
  return forms[2];
}

function announce(message) {
  els.toast.textContent = message;
  els.toast.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = window.setTimeout(() => {
    els.toast.hidden = true;
  }, 4200);
}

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

init();
