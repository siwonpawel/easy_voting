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
import { oembedUrl, parseOembed, resolveMetadata } from './logic/metadata.js';
import { formatResults, songLabel } from './logic/results.js';
import {
  closedVotingsMarkup,
  fetchVoterHistory,
  fetchVotingMeta,
  fetchVotingList,
  formatRemainingTime,
  openVotingsMarkup,
  openVotingsUrl,
  pullOwnTotals,
  recentVotingsUrl,
  voterHistoryUrl,
  votingMetaUrl,
} from './logic/votings.js';
import {
  accountGreeting,
  accountToggleLabel,
  accountValidation,
  clearAccount,
  login,
  loginUrl,
  readAccount,
  saveAccount,
} from './logic/account.js';
import { accountFieldsState, buildSubmission as buildSubmissionPayload } from './logic/submission.js';
import {
  chartAvailable,
  totalRows,
  totalsBarLabel,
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
  accountStatus: $('#account-status'),
  accountSession: $('#account-session'),
  accountGreeting: $('#account-greeting'),
  accountMeLink: $('#account-me-link'),
  accountLogout: $('#account-logout-btn'),
  accountToggle: $('#account-toggle'),
  openVotings: $('#open-votings'),
  openVotingsList: $('#open-votings-list'),
  openVotingsEmpty: $('#open-votings-empty'),
  closedVotings: $('#closed-votings'),
  closedVotingsList: $('#closed-votings-list'),
  closedVotingsEmpty: $('#closed-votings-empty'),
  emptyState: $('#empty-state'),
  voting: $('#voting'),
  rankingList: $('#ranking-list'),
  rankingSummary: $('#ranking-summary'),
  sandboxPanel: $('#sandbox-panel'),
  sandboxList: $('#sandbox-list'),
  sandboxSummary: $('#sandbox-summary'),
  toast: $('#toast'),
};

const state = {
  allIds: [],
  ranked: [],
  sandbox: [],
  /** Manual artist/title overrides, persisted in the draft. */
  metadata: {},
  /** Auto-fetched metadata, in-memory only. */
  fetched: {},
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
   * Whether the "Twoje konto" panel is expanded. null = not touched yet, so the
   * first render decides: folded on a voting page, open on the main page.
   * @type {boolean | null}
   */
  accountOpen: null,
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

/* ---------------------------------------------------------------- Render */

function render() {
  const hasVoting = state.allIds.length > 0 && !!ui.apiBase;

  els.voting.hidden = !hasVoting;
  els.emptyState.hidden = hasVoting;
  renderAccountPanel();
  els.resetBtn.disabled = !hasVoting;
  if (sendEls) sendEls.button.disabled = !hasVoting;
  showVotingStatsLink(hasVoting);

  if (hasVoting) {
    renderRanking();
    renderSandbox();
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
        <span class="drag-handle" draggable="true" title="Przeciągnij, aby zmienić kolejność" aria-hidden="true">⋮⋮</span>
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
      <span class="drag-handle" draggable="true" title="Przeciągnij, aby ocenić" aria-hidden="true">⋮⋮</span>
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
    ></iframe>`;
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
 * Wire the "Twoje konto" panel and its header toggle: log in with the username
 * + PIN used when voting, and the voting dialog then sends those same
 * credentials (so the vote lands on that account, never on a new one), or log
 * out again.
 *
 * Both actions are reachable from every view — the toggle sits in the header of
 * the main page and of a voting page — while the panel itself starts folded on a
 * voting page, so it never pushes the ranking around.
 */
function setupAccount(apiBase) {
  ui.accountBase = apiBase;
  renderAccountPanel();
  renderAccount();

  if (!els.accountForm) return;
  els.accountForm.addEventListener('submit', (event) => {
    event.preventDefault();
    submitLogin();
  });
  els.accountLogout?.addEventListener('click', logoutAccount);
  els.accountToggle?.addEventListener('click', toggleAccountPanel);
}

/**
 * Reveal the header's "Twoje głosowania" link — the personal dashboard on the
 * backend's origin (the same-origin form when no ?api= was given). It is offered
 * whether or not this tab is logged in: /me carries its own in-page login form.
 * No target="_blank", so Back and the page's own header link behave exactly as
 * on the other backend pages.
 */
function showAccountMeLink(apiBase) {
  if (!els.accountMeLink) return;
  els.accountMeLink.href = `${apiBase ?? ''}/me`;
  els.accountMeLink.hidden = false;
}

/**
 * Show the header's "Twoje konto" toggle and, when it is expanded, the panel
 * behind it. The panel starts folded on a voting page (the ranking and the send
 * dialog are what matters there) and open on the main page, where logging in is
 * the point; a click on the toggle decides from then on.
 *
 * Without a backend there is nothing to log in to, so both stay hidden.
 */
function renderAccountPanel() {
  const hasBase = ui.accountBase !== null;
  if (!hasBase) {
    if (els.account) els.account.hidden = true;
    if (els.accountToggle) els.accountToggle.hidden = true;
    return;
  }

  const hasVoting = state.allIds.length > 0 && !!ui.apiBase;
  if (ui.accountOpen === null) ui.accountOpen = !hasVoting;
  const open = ui.accountOpen === true;

  if (els.account) els.account.hidden = !open;
  if (els.accountToggle) {
    els.accountToggle.hidden = false;
    // aria-expanded is what tells a keyboard or screen-reader user whether the
    // panel the button controls is showing.
    els.accountToggle.setAttribute('aria-expanded', String(open));
  }
}

/** Fold or unfold the "Twoje konto" panel from the header's toggle. */
function toggleAccountPanel() {
  if (ui.accountBase === null) return;
  ui.accountOpen = ui.accountOpen !== true;
  renderAccountPanel();
  if (!ui.accountOpen) {
    els.accountToggle?.focus();
    return;
  }
  // Expanding puts the cursor where the next step is: the logout button of an
  // already logged-in tab, the username field otherwise.
  if (ui.account) els.accountLogout?.focus();
  else els.accountUsername?.focus();
}

/** Paint the panel: login form, or the greeting of the logged-in account. */
function renderAccount() {
  const account = ui.account;
  if (els.accountToggle) els.accountToggle.textContent = accountToggleLabel(account);
  if (els.accountSession) els.accountSession.hidden = !account;
  if (els.accountForm) els.accountForm.hidden = !!account;
  if (!account) {
    els.accountStatus.textContent = '';
    els.accountStatus.classList.remove('ok');
    return;
  }
  els.accountStatus.textContent = '';
  els.accountStatus.classList.remove('ok');
  els.accountGreeting.textContent = accountGreeting(account);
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
  renderAccount();
  els.accountStatus.textContent = remembered
    ? 'Zalogowano. Głosy wysłane w tej karcie trafią na Twoje konto.'
    : 'Zalogowano, ale przeglądarka nie zapamiętała sesji — po przejściu do głosowania zaloguj się ponownie.';
  els.accountStatus.classList.add('ok');
}

function logoutAccount() {
  clearAccount(safeSessionStorage());
  ui.account = null;
  els.accountPin.value = '';
  renderAccount();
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
 * Show the "Utwórz głosowanie na serwerze" link in the empty state. With a
 * valid ?api= it points at that backend right away; without it, the
 * same-origin backend (if any) is probed once, non-blocking, and the link
 * appears only when /healthz answers OK. Nothing is probed on voting pages.
 */
function setupCreateVotingLink() {
  if (ui.apiBase) {
    // parseApiParam already validated ?api= as an http(s) URL, so the href
    // cannot smuggle in a javascript: or other dangerous scheme.
    showCreateVotingLink(`${ui.apiBase}/create`);
    showEscResultsLinks(`${ui.apiBase}/esc`);
    showVotingLists(ui.apiBase);
    showAccountMeLink(ui.apiBase);
    setupAccount(ui.apiBase);
    return;
  }
  probeSameOriginBackend().then((healthy) => {
    if (!healthy) return;
    showCreateVotingLink(`${window.location.origin}/create`);
    showEscResultsLinks(`${window.location.origin}/esc`);
    showVotingLists(null);
    showAccountMeLink(null);
    setupAccount(null);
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
  showVotingSection(
    open,
    els.openVotings,
    els.openVotingsList,
    els.openVotingsEmpty,
    (items) => openVotingsMarkup(items, apiBase),
  );
  showVotingSection(
    closed,
    els.closedVotings,
    els.closedVotingsList,
    els.closedVotingsEmpty,
    (items) => closedVotingsMarkup(items, apiBase),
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
  const description = els.emptyState.querySelector('p');
  if (!description) return;

  const link = document.createElement('a');
  link.className = 'btn btn-primary';
  link.id = 'create-server-voting-btn';
  link.href = href;
  link.textContent = 'Utwórz głosowanie na serwerze';

  description.after(link);
}

/**
 * Reveal the header's "Wyniki Eurowizji" and "Statystyki Eurowizji" links once
 * the same backend that serves /create is known to be reachable (it serves the
 * /esc browse pages and the /esc/stats dashboard from the same origin). Hidden
 * by default so a standalone, backend-less copy of the SPA never offers a dead
 * link.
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
  stats.hidden = false;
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

/** Build the header button and the send dialog; both exist only with ?api=. */
function setupSendFeature() {
  const button = document.createElement('button');
  button.type = 'button';
  button.className = 'btn btn-ghost';
  button.id = 'send-results-btn';
  button.textContent = 'Wyślij wyniki';
  els.resetBtn.before(button);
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
    <div class="send-account">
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
  // A logged-in tab votes with that account: the dialog reuses the same
  // username + PIN (locked, so a typo cannot create a second account) and
  // greets the voter with the account's display name. Otherwise the account
  // section starts switched off, so the only mandatory answer is the name.
  const account = ui.account;
  sendEls.accountEnabled.checked = !!account;
  sendEls.accountEnabled.disabled = !!account;
  sendEls.accountUsername.value = account ? account.username : readUsername();
  sendEls.accountPin.value = account ? account.pin : '';
  sendEls.accountUsername.readOnly = !!account;
  sendEls.accountPin.readOnly = !!account;
  toggleAccountFields();
  if (sendEls.accountHint) {
    sendEls.accountHint.textContent = account
      ? `Głos trafi na Twoje konto: ${account.username}. Wyloguj się („Twoje konto” w nagłówku), aby oddać głos anonimowo.`
      : ACCOUNT_HINT;
  }
  const remembered = readVoterName();
  const voter = remembered || (account ? account.displayName : '');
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
 * logged in (then the box is locked on, since that vote always belongs to the
 * account of the tab).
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
    const rows = totalRows(await response.json());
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
  } else if (event.target.closest('[data-drop-end]')) {
    moveToPosition(id, state.ranked.length);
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

  if (state.ranked.includes(id)) removeFromRanking(id);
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
  if (!drag.active) return;

  const target = document
    .elementFromPoint(event.clientX, event.clientY)
    ?.closest('[data-rank-index], [data-drop-end], #sandbox-panel');

  suppressClickUntil = Date.now() + 400;
  cleanupTouchDrag(drag);

  if (!target) return;

  if (target.id === 'sandbox-panel') {
    if (state.ranked.includes(drag.id)) removeFromRanking(drag.id);
    return;
  }

  const row = target.closest('[data-rank-index]');
  if (row) {
    moveToPosition(drag.id, Number(row.dataset.rankIndex));
  } else {
    moveToPosition(drag.id, state.ranked.length);
  }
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
