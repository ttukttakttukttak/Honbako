import { DEFAULT_TYPES, state } from './state.js';
import { $$, syncAdvInputsFromState, syncLrrInputsFromState } from './api.js';

const handlers = {
  loadHome: () => {},
  loadLibraryTab: () => {},
  loadDownloadsAndStaging: () => {},
  loadFavorites: () => {},
  loadHistoryTab: () => {},
  loadStatsTab: () => {},
  loadSettingsTab: () => {},
  openDetail: () => {},
  closeDetail: () => {},
  openOnlineReader: async () => {},
  openLrrReader: async () => {},
  closeReader: () => {},
};

export function registerRouteHandlers(map) {
  Object.assign(handlers, map);
}

export function getRouteHandlers() {
  return handlers;
}

export function pushUrl(path, replace = false) {
  if (!state.routeReady) return;
  if (window.location.pathname + window.location.search === path) return;
  if (replace) history.replaceState(null, '', path);
  else history.pushState(null, '', path);
}

export function buildHomeUrl() {
  const a = state.adv;
  const p = new URLSearchParams();
  if (a.source !== 'normal') p.set('source', a.source);
  if (a.min_id) p.set('min_id', a.min_id);
  if (a.max_id) p.set('max_id', a.max_id);
  const tStr = Array.from(a.types).sort().join(',');
  if (tStr !== [...DEFAULT_TYPES].sort().join(',')) p.set('types', tStr);
  for (const k of ['title', 'artist', 'group', 'series', 'character', 'tags']) {
    if (a[k]) p.set(k, a[k]);
  }
  if (a.lang !== 'korean') p.set('lang', a.lang);
  if (a.sort !== 'date_added') p.set('sort', a.sort);
  if (a.owned !== 'all') p.set('owned', a.owned);
  if (a.exclude_webtoon) p.set('exclude_webtoon', '1');
  if (a.page > 1) p.set('page', String(a.page));
  const qs = p.toString();
  return qs ? `/home?${qs}` : '/home';
}

export function buildLrrUrl() {
  const l = state.lrr;
  const p = new URLSearchParams();
  if (l.filter) p.set('filter', l.filter);
  if (l.category) p.set('category', l.category);
  if (l.newonly) p.set('newonly', '1');
  if (l.untaggedonly) p.set('untaggedonly', '1');
  if (l.sortby !== 'date_added') p.set('sortby', l.sortby);
  if (l.order !== 'desc') p.set('order', l.order);
  if (l.page > 1) p.set('page', String(l.page));
  const qs = p.toString();
  return qs ? `/library?${qs}` : '/library';
}

export function isReaderPath(p = window.location.pathname) {
  return p.startsWith('/reader/') || p.startsWith('/library/reader/');
}

export function switchTab(tab, fromRouter = false) {
  state.tab = tab;
  $$('.nav-tab').forEach(b => b.classList.toggle('active', b.dataset.tab === tab));
  $$('.tab-panel').forEach(p => p.classList.toggle('active', p.id === `tab-${tab}`));
  if (!fromRouter) {
    if (tab === 'home') pushUrl(buildHomeUrl());
    else if (tab === 'library') pushUrl(buildLrrUrl());
    else pushUrl(`/${tab}`);
  }
  if (tab === 'home') handlers.loadHome(state.adv.page);
  if (tab === 'library') handlers.loadLibraryTab();
  if (tab === 'downloads') handlers.loadDownloadsAndStaging();
  if (tab === 'favorites') handlers.loadFavorites(state.favPage);
  if (tab === 'history') handlers.loadHistoryTab(1);
  if (tab === 'stats') handlers.loadStatsTab();
  if (tab === 'settings') handlers.loadSettingsTab();
}

export async function applyRouteFromUrl(isPop = false) {
  const path = window.location.pathname;
  const qs = new URLSearchParams(window.location.search);
  if (!isReaderPath(path)) handlers.closeReader(true);
  handlers.closeDetail(true);

  if (path.startsWith('/gallery/')) {
    const gid = Number(path.split('/')[2]);
    switchTab('home', true);
    if (gid) handlers.openDetail(gid, true);
    return;
  }
  if (path.startsWith('/reader/')) {
    const gid = Number(path.split('/')[2]);
    const pg = Math.max(0, Number(qs.get('page') || 0));
    state.tab = 'home';
    $$('.nav-tab').forEach(b => b.classList.toggle('active', b.dataset.tab === 'home'));
    $$('.tab-panel').forEach(p => p.classList.toggle('active', p.id === 'tab-home'));
    if (gid) await handlers.openOnlineReader(gid, pg, null, true);
    return;
  }
  if (path.startsWith('/library/reader/')) {
    const arcid = decodeURIComponent(path.split('/')[3] || '');
    const pg = Math.max(0, Number(qs.get('page') || 0));
    state.tab = 'library';
    $$('.nav-tab').forEach(b => b.classList.toggle('active', b.dataset.tab === 'library'));
    $$('.tab-panel').forEach(p => p.classList.toggle('active', p.id === 'tab-library'));
    if (arcid) await handlers.openLrrReader(arcid, pg, true);
    return;
  }
  if (path.startsWith('/library')) {
    if (qs.has('filter')) state.lrr.filter = qs.get('filter') || '';
    if (qs.has('category')) state.lrr.category = qs.get('category') || '';
    if (qs.has('newonly')) state.lrr.newonly = qs.get('newonly') === '1';
    if (qs.has('untaggedonly')) state.lrr.untaggedonly = qs.get('untaggedonly') === '1';
    if (qs.has('sortby')) state.lrr.sortby = qs.get('sortby') || 'date_added';
    if (qs.has('order')) state.lrr.order = qs.get('order') || 'desc';
    state.lrr.page = Math.max(1, Number(qs.get('page') || 1));
    syncLrrInputsFromState();
    switchTab('library', true);
    return;
  }
  if (path.startsWith('/downloads')) { switchTab('downloads', true); return; }
  if (path.startsWith('/favorites')) { switchTab('favorites', true); return; }
  if (path.startsWith('/history')) { switchTab('history', true); return; }
  if (path.startsWith('/stats')) { switchTab('stats', true); return; }
  if (path.startsWith('/settings')) { switchTab('settings', true); return; }

  const a = state.adv;
  if (qs.has('source')) a.source = qs.get('source') || 'normal';
  if (qs.has('min_id')) a.min_id = qs.get('min_id') || '';
  if (qs.has('max_id')) a.max_id = qs.get('max_id') || '';
  if (qs.has('types')) {
    const ts = qs.get('types').split(',').filter(Boolean);
    a.types = new Set(ts);
  }
  for (const k of ['title', 'artist', 'group', 'series', 'character', 'tags']) {
    if (qs.has(k)) a[k] = qs.get(k) || '';
  }
  if (qs.has('lang')) a.lang = qs.get('lang') || (state.settings?.default_language || 'korean');
  if (qs.has('sort')) a.sort = qs.get('sort') || 'date_added';
  if (qs.has('owned')) a.owned = qs.get('owned') || 'all';
  if (qs.has('exclude_webtoon')) a.exclude_webtoon = qs.get('exclude_webtoon') === '1';
  a.page = Math.max(1, Number(qs.get('page') || 1));
  syncAdvInputsFromState();
  switchTab('home', true);
}
