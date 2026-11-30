/**
 * Eurovision Easy Voting — UI layer.
 *
 * All parsing, points, draft and result formatting lives in ./logic/*.js and is
 * DOM-free. This file wires that logic to the page, localStorage, the YouTube
 * oEmbed endpoint and the clipboard.
 */

import { extractVideoIds, parseVParamDetailed } from './logic/parse.js';
import { pointsForPosition } from './logic/points.js';
import {
  createDraft,
  deserializeDraft,
  draftKey,
  serializeDraft,
} from './logic/draft.js';
import { oembedUrl, parseOembed, resolveMetadata } from './logic/metadata.js';
import { formatResults } from './logic/results.js';

const $ = (selector, root = document) => root.querySelector(selector);

const els = {
  notice: $('#notice'),
  builderPanel: $('#builder-panel'),
  buildLinkBtn: $('#build-link-btn'),
  builderClose: $('#builder-close'),
  copyResultsBtn: $('#copy-results-btn'),
  resetBtn: $('#reset-btn'),
  emptyState: $('#empty-state'),
  voting: $('#voting'),
  rankingList: $('#ranking-list'),
  rankingSummary: $('#ranking-summary'),
  sandboxPanel: $('#sandbox-panel'),
  sandboxList: $('#sandbox-list'),
  sandboxSummary: $('#sandbox-summary'),
  builderInput: $('#builder-input'),
  builderCount: $('#builder-count'),
  builderNotes: $('#builder-notes'),
  builderChips: $('#builder-chips'),
  builderClear: $('#builder-clear'),
  votingUrl: $('#voting-url'),
  copyLinkBtn: $('#copy-link-btn'),
  openVotingBtn: $('#open-voting-btn'),
  resultsDialog: $('#results-dialog'),
  resultsText: $('#results-text'),
  resultsNote: $('#results-note'),
  copyResultsAgain: $('#copy-results-again'),
  closeResults: $('#close-results'),
  closeResultsX: $('#close-results-x'),
  copyStatus: $('#copy-status'),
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
  builderOpen: false,
  builderIds: [],
  storageWarned: false,
  /** Base URL of the optional results API (`?api=…`); null when absent or unparseable. */
  apiBase: null,
  /** Opaque voting code from short links (`?c=…`); null when absent or empty. */
  votingCode: null,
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
  const hasV = params.has('v');
  const rawV = params.getAll('v').join(',');
  const parsed = parseVParamDetailed(rawV);
  state.allIds = parsed.ids;

  if (state.allIds.length > 0) {
    const draft = readDraft(state.allIds) ?? createDraft(state.allIds);
    state.ranked = draft.ranked;
    state.sandbox = draft.sandbox;
    state.metadata = draft.metadata;
  }

  // The builder starts folded, also on the empty state (home page).
  ui.builderOpen = false;
  ui.apiBase = parseApiParam(params.get('api'));
  ui.votingCode = parseVotingCode(params.get('c'));
  if (ui.apiBase) setupSendFeature();
  if (state.allIds.length === 0) setupCreateVotingLink();

  bindEvents();
  render();
  updateBuilder();

  if (state.allIds.length > 0) {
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
  } else if (hasV) {
    announce(
      'Ten link nie zawiera żadnych poprawnych 11-znakowych identyfikatorów YouTube. Zbuduj nowy link poniżej.',
    );
  }
}

/* ---------------------------------------------------------------- Render */

function render() {
  const hasVoting = state.allIds.length > 0;

  els.voting.hidden = !hasVoting;
  els.emptyState.hidden = hasVoting;
  els.copyResultsBtn.disabled = !hasVoting;
  els.resetBtn.disabled = !hasVoting;
  if (sendEls) sendEls.button.disabled = !hasVoting;

  syncBuilderVisibility();

  if (hasVoting) {
    renderRanking();
    renderSandbox();
  }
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
    'piosnek',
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
  els.buildLinkBtn.addEventListener('click', toggleBuilder);
  els.builderClose.addEventListener('click', closeBuilder);
  els.emptyState.addEventListener('click', (event) => {
    if (event.target.closest('[data-open-builder]')) toggleBuilder();
  });
  els.copyResultsBtn.addEventListener('click', openResults);
  els.resetBtn.addEventListener('click', resetVoting);

  els.builderInput.addEventListener('input', updateBuilder);
  els.builderClear.addEventListener('click', () => {
    els.builderInput.value = '';
    updateBuilder();
    els.builderInput.focus();
  });
  els.builderChips.addEventListener('click', onChipClick);
  els.copyLinkBtn.addEventListener('click', copyLink);
  els.openVotingBtn.addEventListener('click', openVoting);

  els.rankingList.addEventListener('click', onRankingClick);
  els.sandboxList.addEventListener('click', onSandboxClick);

  els.notice.addEventListener('click', (event) => {
    if (event.target.closest('.banner-close')) els.notice.hidden = true;
  });

  els.copyResultsAgain.addEventListener('click', onCopyAgain);
  els.closeResults.addEventListener('click', () => closeModal(els.resultsDialog));
  els.closeResultsX.addEventListener('click', () => closeModal(els.resultsDialog));
  els.resultsDialog.addEventListener('click', (event) => {
    if (event.target === els.resultsDialog) closeModal(els.resultsDialog);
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

/* --------------------------------------------------------------- Builder */

function syncBuilderVisibility() {
  els.builderPanel.hidden = !ui.builderOpen;
  els.buildLinkBtn.setAttribute('aria-expanded', String(ui.builderOpen));
}

function toggleBuilder() {
  if (ui.builderOpen) closeBuilder();
  else openBuilder();
}

function openBuilder() {
  ui.builderOpen = true;
  if (!els.builderInput.value.trim() && state.allIds.length > 0) {
    els.builderInput.value = state.allIds.join('\n');
    updateBuilder();
  }
  syncBuilderVisibility();
  els.builderInput.focus();
}

function closeBuilder() {
  ui.builderOpen = false;
  syncBuilderVisibility();
  els.buildLinkBtn.focus();
}

function updateBuilder() {
  const result = extractVideoIds(els.builderInput.value);
  ui.builderIds = result.ids;

  const count = result.ids.length;
  els.builderCount.textContent = count
    ? `Gotowe piosenki: ${count}`
    : 'Brak piosenek';

  const notes = [];
  if (result.duplicates.length > 0) {
    notes.push(
      `Pominięte duplikaty: ${result.duplicates.join(', ')}`,
    );
  }
  if (result.invalid.length > 0) {
    const shown = result.invalid.slice(0, 5).join(', ');
    const more =
      result.invalid.length > 5 ? ` …oraz ${result.invalid.length - 5} kolejnych` : '';
    notes.push(`Nierozpoznane: ${shown}${more}`);
  }
  els.builderNotes.innerHTML = notes.map((note) => `<p>${esc(note)}</p>`).join('');

  renderChips();
  updateBuilderUrl();
}

function renderChips() {
  els.builderChips.innerHTML = ui.builderIds
    .map(
      (id, index) => `
      <li class="chip">
        <span class="chip-index">${index + 1}</span>
        <span class="chip-id">${id}</span>
        <button type="button" class="chip-remove" data-remove-chip="${id}" aria-label="Usuń ${id} z linku do głosowania">×</button>
      </li>`,
    )
    .join('');
}

function updateBuilderUrl() {
  const url = ui.builderIds.length > 0 ? buildVotingUrl(ui.builderIds) : '';
  els.votingUrl.value = url;
  els.copyLinkBtn.disabled = !url;
  els.openVotingBtn.disabled = !url;
}

function buildVotingUrl(ids) {
  const base = window.location.href.split(/[?#]/)[0];
  return `${base}?v=${ids.join(',')}`;
}

function onChipClick(event) {
  const button = event.target.closest('[data-remove-chip]');
  if (!button) return;

  const id = button.dataset.removeChip;
  ui.builderIds = ui.builderIds.filter((value) => value !== id);
  els.builderInput.value = ui.builderIds.join('\n');
  updateBuilder();
  els.builderInput.focus();
}

async function copyLink() {
  const url = els.votingUrl.value;
  if (!url) return;

  const ok = await copyText(url);
  announce(
    ok
      ? 'Link do głosowania skopiowany do schowka.'
      : 'Nie udało się skopiować automatycznie — zaznacz link i skopiuj go ręcznie.',
  );
  if (ok) flashButton(els.copyLinkBtn, 'Skopiowano!');
}

function openVoting() {
  const url = els.votingUrl.value;
  if (url) window.location.assign(url);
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
    return;
  }
  probeSameOriginBackend().then((healthy) => {
    if (healthy) showCreateVotingLink(`${window.location.origin}/create`);
  });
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
  const openBuilderBtn = els.emptyState.querySelector('[data-open-builder]');
  if (!description || !openBuilderBtn) return;

  const hint = document.createElement('p');
  hint.className = 'hint';
  hint.textContent =
    'Z linków lokalnych albo z głosowaniem zbierającym wyniki na serwerze.';

  const link = document.createElement('a');
  link.className = 'btn btn-primary';
  link.id = 'create-server-voting-btn';
  link.href = href;
  link.textContent = 'Utwórz głosowanie na serwerze';

  description.after(hint);
  openBuilderBtn.after(link);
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

function openResults() {
  if (state.allIds.length === 0) return;

  const text = buildResultsText();
  els.resultsText.value = text;

  const unranked = state.sandbox.length;
  els.resultsNote.textContent = unranked
    ? `Nie oceniono ${unranked} ${
        unranked === 1 ? 'piosenki' : 'piosenek'
      } — dołączono je na końcu z 0 pkt.`
    : 'Wszystkie piosenki są w rankingu.';
  els.copyStatus.textContent = '';

  openModal(els.resultsDialog);
  els.resultsText.focus();
  els.resultsText.select();

  copyText(text).then((ok) => {
    els.copyStatus.textContent = ok
      ? 'Skopiowano do schowka.'
      : 'Automatyczna kopia nie powiodła się — naciśnij Ctrl/Cmd+C, aby skopiować zaznaczony tekst.';
    if (!ok) {
      els.resultsText.focus();
      els.resultsText.select();
    }
  });
}

function onCopyAgain() {
  const text = els.resultsText.value;
  if (!text) return;

  copyText(text).then((ok) => {
    els.copyStatus.textContent = ok
      ? 'Skopiowano do schowka.'
      : 'Automatyczna kopia nie powiodła się — naciśnij Ctrl/Cmd+C, aby skopiować zaznaczony tekst.';
    if (!ok) {
      els.resultsText.focus();
      els.resultsText.select();
    }
  });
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

/** Build the header button and the send dialog; both exist only with ?api=. */
function setupSendFeature() {
  const button = document.createElement('button');
  button.type = 'button';
  button.className = 'btn btn-ghost';
  button.id = 'send-results-btn';
  button.textContent = 'Wyślij wyniki';
  els.copyResultsBtn.after(button);
  button.addEventListener('click', openSendDialog);

  // ui.apiBase is a validated http(s) URL, so its origin always parses.
  const meOrigin = new URL(ui.apiBase).origin;
  const dialog = document.createElement('dialog');
  dialog.id = 'send-dialog';
  dialog.className = 'results-dialog';
  dialog.setAttribute('aria-labelledby', 'send-title');
  dialog.innerHTML = `
    <div class="dialog-head">
      <h2 id="send-title">Wyślij wyniki</h2>
      <button class="icon-btn" id="close-send-x" type="button" aria-label="Zamknij wysyłanie wyników">×</button>
    </div>
    <p id="send-note" class="muted"></p>
    <label class="sr-only" for="send-text">Podgląd wyników do wysłania</label>
    <textarea id="send-text" readonly rows="10" spellcheck="false"></textarea>
    <label class="send-field" for="voter-name">
      <span>Imię/pseudonim</span>
      <input id="voter-name" type="text" placeholder="Twoje imię" autocomplete="off" spellcheck="false" minlength="4" />
    </label>
    <p id="send-validation" class="send-validation" role="status" aria-live="polite" hidden></p>
    <div class="send-account">
      <p class="send-account-title">Konto (opcjonalnie)</p>
      <p class="send-account-hint">Załóż konto loginem i PIN-em, aby mieć dostęp do historii wszystkich swoich głosowań.</p>
      <div class="account-fields">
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
    <p class="me-hint">Zaloguj się na <a href="${esc(`${ui.apiBase}/me`)}" target="_blank" rel="noopener noreferrer">${esc(meOrigin)}</a> (nazwa użytkownika + PIN), aby zobaczyć wszystkie swoje głosowania.</p>
    <div class="dialog-actions">
      <button class="btn btn-primary" id="send-submit-btn" type="button" disabled>Wyślij</button>
      <button class="btn btn-ghost" id="show-history-btn" type="button" disabled>Pokaż historię</button>
      <button class="btn btn-ghost" id="close-send" type="button">Zamknij</button>
      <span id="send-status" class="copy-status" role="status" aria-live="polite"></span>
    </div>
    <div id="send-history" class="send-history" role="status" aria-live="polite" hidden></div>`;
  document.body.appendChild(dialog);

  sendEls = {
    button,
    dialog,
    text: $('#send-text'),
    note: $('#send-note'),
    name: $('#voter-name'),
    validation: $('#send-validation'),
    accountUsername: $('#account-username'),
    accountPin: $('#account-pin'),
    accountValidation: $('#account-validation'),
    submit: $('#send-submit-btn'),
    historyBtn: $('#show-history-btn'),
    history: $('#send-history'),
    status: $('#send-status'),
    inFlight: false,
  };

  $('#close-send').addEventListener('click', closeSendDialog);
  $('#close-send-x').addEventListener('click', closeSendDialog);
  dialog.addEventListener('click', (event) => {
    if (event.target === dialog) closeSendDialog();
  });
  sendEls.name.addEventListener('input', syncSendValidity);
  sendEls.accountUsername.addEventListener('input', syncSendValidity);
  sendEls.accountPin.addEventListener('input', syncSendValidity);
  sendEls.submit.addEventListener('click', submitResults);
  sendEls.historyBtn.addEventListener('click', loadHistory);
}

const VOTER_STORAGE_KEY = 'eurovision-easy-voting:voter';
const USERNAME_STORAGE_KEY = 'eurovision-easy-voting:username';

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

  sendEls.text.value = buildResultsText();
  sendEls.note.textContent = `Ocenione: ${state.ranked.length} z ${
    state.allIds.length
  } · Nieocenione: ${state.sandbox.length}`;
  sendEls.status.textContent = '';
  sendEls.history.hidden = true;
  sendEls.history.innerHTML = '';
  const remembered = readVoterName();
  if (remembered) sendEls.name.value = remembered;
  sendEls.accountUsername.value = readUsername();
  sendEls.accountPin.value = '';
  syncSendValidity();

  openModal(sendEls.dialog);
  sendEls.name.focus();
}

function closeSendDialog() {
  closeModal(sendEls.dialog);
  sendEls.button.focus();
}

const USERNAME_PATTERN = /^[A-Za-z0-9._-]{3,64}$/;
const PIN_PATTERN = /^\d{4,8}$/;

/**
 * Read the optional account fields: both empty (anonymous) or both valid.
 * Anything partial or invalid blocks the submit until fixed.
 *
 * @returns {{ username: string, pin: string, filled: boolean, valid: boolean }}
 */
function accountState() {
  const username = sendEls.accountUsername.value.trim();
  const pin = sendEls.accountPin.value.trim();
  const filled = username !== '' || pin !== '';
  const valid = USERNAME_PATTERN.test(username) && PIN_PATTERN.test(pin);
  return { username, pin, filled, valid: !filled || valid };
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
  sendEls.accountValidation.textContent = account.valid
    ? ''
    : 'Podaj nazwę użytkownika i PIN (4-8 cyfr), albo zostaw oba pola puste.';

  return ok;
}

/** The JSON submission body in the current order; manual metadata edits win. */
function buildSubmission() {
  const song = (id) => {
    const meta = resolveMetadata(id, state.metadata[id], state.fetched[id]);
    return { id, artist: meta.artist, title: meta.title };
  };
  const submission = {
    voter: sendEls.name.value.trim(),
    ranked: state.ranked.map(song),
    unranked: state.sandbox.map(song),
  };
  // The voting code is included only when the link carried ?c=….
  if (ui.votingCode) submission.code = ui.votingCode;
  // Account fields go together or not at all.
  const account = accountState();
  if (account.username !== '' && account.pin !== '') {
    submission.username = account.username;
    submission.pin = account.pin;
  }
  return submission;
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
    if (response.status === 401) {
      sendEls.status.textContent =
        'Nieprawidłowy PIN dla tej nazwy użytkownika.';
      return;
    }
    if (!response.ok) throw new Error('Submission rejected');

    let id = null;
    try {
      const data = await response.json();
      if (data && typeof data === 'object' && data.id != null) {
        id = String(data.id);
      }
    } catch {
      /* The response body is optional. */
    }
    const usedAccount = accountState().filled;
    let note = 'Wyniki wysłane. Dziękujemy za głos!';
    if (id) note += ` (id: ${id})`;
    if (usedAccount) note += ' (zapisano na koncie)';
    sendEls.status.textContent = note;
    saveVoterName(sendEls.name.value.trim());
    if (usedAccount) saveUsername(accountState().username);
  } catch {
    sendEls.status.textContent =
      'Nie udało się wysłać wyników — sprawdź adres serwera i spróbuj ponownie.';
  } finally {
    sendEls.inFlight = false;
    syncSendValidity();
  }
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

  const key = encodeURIComponent(votingKey());
  try {
    const response = await fetch(
      `${ui.apiBase}/api/votings/${key}/voters/${encodeURIComponent(voter)}`,
    );
    if (!response.ok) throw new Error('History request failed');
    renderHistory(await response.json());
  } catch {
    sendEls.history.textContent =
      'Nie udało się pobrać historii — sprawdź adres serwera.';
  } finally {
    sendEls.inFlight = false;
    syncSendValidity();
  }
}

/**
 * Render the history payload: a compact list of the latest submissions with
 * their dates and ranked songs. Unexpected shapes degrade gracefully.
 *
 * @param {{ count?: number, submissions?: Array<{ createdAt?: string, ranked?: Array<{ artist?: string, title?: string, points?: number }> }> } | null} data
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
          return `${index + 1}. ${points} pkt — ${esc(song?.artist ?? '')} – ${esc(song?.title ?? '')}`;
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

/* ------------------------------------------------------------- Clipboard */

async function copyText(text) {
  if (navigator.clipboard?.writeText && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      /* fall through to the manual fallback */
    }
  }
  return legacyCopy(text);
}

function legacyCopy(text) {
  const textarea = document.createElement('textarea');
  textarea.value = text;
  textarea.setAttribute('readonly', '');
  textarea.style.position = 'fixed';
  textarea.style.top = '-1000px';
  textarea.style.opacity = '0';
  document.body.appendChild(textarea);
  textarea.select();
  textarea.setSelectionRange(0, text.length);

  let ok = false;
  try {
    ok = document.execCommand('copy');
  } catch {
    ok = false;
  }
  textarea.remove();
  return ok;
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

function flashButton(button, text) {
  const original = button.textContent;
  button.textContent = text;
  window.setTimeout(() => {
    button.textContent = original;
  }, 1600);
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
