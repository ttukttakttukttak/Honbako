import { LS_KEYS, state } from './state.js';
import {
  $,
  $$,
  api,
  applyTheme,
  hydrateFiltersFromSettings,
  setAuthFailHandler,
  setDownloadHandler,
  updateViewModeUI,
} from './api.js';
import { applyRouteFromUrl, isReaderPath, registerRouteHandlers, switchTab } from './router.js';
import {
  bindReaderEvents,
  closeReader,
  openLrrReader,
  openOnlineReader,
  readerStep,
  renderReaderPages,
  showReaderLoading,
} from './reader.js';
import { closeDetail, openDetail } from './cards.js';
import { bindHomeEvents, loadHome, refreshIndexStatus } from './home.js';
import { bindLibraryEvents, loadLibraryTab } from './library.js';
import { bindDownloadsEvents, enqueueDownload, loadDownloadsAndStaging, refreshBadge } from './downloads.js';
import { bindFavoritesEvents, loadFavorites, loadHistoryTab } from './favorites.js';
import { bindSettingsEvents, loadSettingsTab, loadStatsTab } from './settings.js';

function startPolls() {
  stopPolls();
  refreshBadge();
  state.dlPollTimer = setInterval(refreshBadge, 4000);
  state.indexPollTimer = setInterval(() => {
    if (state.tab === 'home' || state.tab === 'settings') refreshIndexStatus();
  }, 6000);
}

function stopPolls() {
  if (state.dlPollTimer) { clearInterval(state.dlPollTimer); state.dlPollTimer = null; }
  if (state.indexPollTimer) { clearInterval(state.indexPollTimer); state.indexPollTimer = null; }
}

function showLogin(needsSetup = false) {
  state.needsSetup = !!needsSetup;
  $('#reader-overlay').classList.add('hidden');
  document.body.style.overflow = '';
  $('#app-shell').classList.add('hidden');
  $('#login-view').classList.remove('hidden');
  $('#setup-notice').classList.toggle('hidden', !state.needsSetup);
  $('#login-submit-btn').textContent = state.needsSetup ? '관리자 계정 생성 및 시작' : '로그인';
  $('#login-password').autocomplete = state.needsSetup ? 'new-password' : 'current-password';
  stopPolls();
}

async function enterApp(username) {
  state.user = username;
  $('#current-user-label').textContent = `로그인: ${username}`;
  $('#login-view').classList.add('hidden');
  const readerBoot = isReaderPath();
  if (readerBoot) {
    showReaderLoading();
    state.routeReady = true;
    const routePromise = applyRouteFromUrl(true);
    try {
      const [settings, tagsKo] = await Promise.all([
        api('/api/settings'),
        api('/api/hitomi/tags/ko'),
      ]);
      state.settings = settings;
      state.tagsKo = tagsKo || {};
      hydrateFiltersFromSettings(settings);
      const prevMode = state.reader.mode;
      state.reader.mode = settings.reader_mode || state.reader.mode || 'webtoon';
      state.reader.webtoonScrollMode = settings.webtoon_scroll_mode || state.reader.webtoonScrollMode || 'smooth';
      localStorage.setItem(LS_KEYS.READER_MODE, state.reader.mode);
      localStorage.setItem(LS_KEYS.WEBTOON_SCROLL, state.reader.webtoonScrollMode);
      $('#reader-mode-select').value = state.reader.mode;
      if (state.reader.active && state.reader.mode !== prevMode) renderReaderPages();
    } catch (_) {}
    await routePromise;
    $('#app-shell').classList.remove('hidden');
    updateViewModeUI();
    refreshIndexStatus();
    startPolls();
    return;
  }

  $('#app-shell').classList.remove('hidden');
  try {
    const [settings, tagsKo] = await Promise.all([
      api('/api/settings'),
      api('/api/hitomi/tags/ko'),
    ]);
    state.settings = settings;
    state.tagsKo = tagsKo || {};
    hydrateFiltersFromSettings(settings);
    state.reader.mode = settings.reader_mode || 'webtoon';
    state.reader.webtoonScrollMode = settings.webtoon_scroll_mode || 'smooth';
    localStorage.setItem(LS_KEYS.READER_MODE, state.reader.mode);
    localStorage.setItem(LS_KEYS.WEBTOON_SCROLL, state.reader.webtoonScrollMode);
    $('#reader-mode-select').value = state.reader.mode;
  } catch (_) {}

  updateViewModeUI();
  state.routeReady = true;
  await applyRouteFromUrl(true);
  await refreshIndexStatus();
  startPolls();
}

function bindEvents() {
  window.onpopstate = () => applyRouteFromUrl(true);
  $('#theme-toggle-btn').onclick = () => applyTheme(state.theme === 'dark' ? 'light' : 'dark');
  const isPlainLeftClick = (e) => !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey && e.button === 0;
  $('#brand-home-btn').onclick = (e) => { if (!isPlainLeftClick(e)) return; e.preventDefault(); switchTab('home'); };
  $$('.nav-tab').forEach(b => { b.onclick = (e) => { if (!isPlainLeftClick(e)) return; e.preventDefault(); switchTab(b.dataset.tab); }; });

  // Login / First-run setup
  $('#login-form').onsubmit = async (e) => {
    e.preventDefault();
    $('#login-error').classList.add('hidden');
    const endpoint = state.needsSetup ? '/api/auth/setup' : '/api/auth/login';
    try {
      const res = await api(endpoint, { method: 'POST', body: { username: $('#login-username').value.trim(), password: $('#login-password').value } });
      $('#login-password').value = '';
      state.needsSetup = false;
      await enterApp(res.username);
    } catch (err) {
      $('#login-error').textContent = err.message;
      $('#login-error').classList.remove('hidden');
    }
  };

  bindHomeEvents();
  bindLibraryEvents();
  bindDownloadsEvents();
  bindFavoritesEvents();
  bindSettingsEvents(() => showLogin(false));
  bindReaderEvents();

  // Modals & Overlays
  $('#detail-close-btn').onclick = () => closeDetail();
  $('#preset-modal-close').onclick = () => $('#preset-modal').classList.add('hidden');
  $('#lrr-edit-close').onclick = () => $('#lrr-edit-modal').classList.add('hidden');
  $('#lrr-cat-close').onclick = () => $('#lrr-cat-modal').classList.add('hidden');
  $('#staging-modal-close').onclick = () => $('#staging-modal').classList.add('hidden');
  $('#move-modal-close').onclick = () => $('#move-modal').classList.add('hidden');
  if ($('#backup-import-close')) $('#backup-import-close').onclick = () => $('#backup-import-modal').classList.add('hidden');

  document.addEventListener('keydown', (e) => {
    if (state.reader.active) {
      if (e.key === 'Escape') closeReader();
      else if (e.key === 'ArrowRight' || e.key === ' ') { e.preventDefault(); readerStep(1); }
      else if (e.key === 'ArrowLeft') { e.preventDefault(); readerStep(-1); }
      return;
    }
    if (e.key === 'Escape') {
      ['#preset-modal', '#lrr-edit-modal', '#lrr-cat-modal', '#staging-modal', '#move-modal', '#backup-import-modal'].forEach(sel => {
        const el = $(sel);
        if (el) el.classList.add('hidden');
      });
      if (!$('#detail-overlay').classList.contains('hidden')) closeDetail();
    }
  });
}

async function init() {
  setAuthFailHandler(() => showLogin(false));
  setDownloadHandler(enqueueDownload);
  registerRouteHandlers({
    loadHome,
    loadLibraryTab,
    loadDownloadsAndStaging,
    loadFavorites,
    loadHistoryTab,
    loadStatsTab,
    loadSettingsTab,
    openDetail,
    closeDetail,
    openOnlineReader,
    openLrrReader,
    closeReader,
  });

  applyTheme(state.theme);
  bindEvents();
  if (isReaderPath()) showReaderLoading();
  try {
    const me = await api('/api/auth/me');
    if (me.authenticated) await enterApp(me.username);
    else showLogin(!!me.needs_setup);
  } catch (_) { showLogin(false); }
}

init();
