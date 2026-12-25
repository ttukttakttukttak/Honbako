import { ALL_TYPES, LS_KEYS, state } from './state.js';

export const $ = (sel, root = document) => root.querySelector(sel);
export const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

let _onAuthFail = () => {};
let _onDownloadEnqueue = async () => {};

export function setAuthFailHandler(fn) {
  _onAuthFail = typeof fn === 'function' ? fn : () => {};
}

export function setDownloadHandler(fn) {
  _onDownloadEnqueue = typeof fn === 'function' ? fn : async () => {};
}

export function triggerDownload(gid, force = false) {
  return _onDownloadEnqueue(gid, force);
}

export function esc(str) {
  return String(str ?? '')
    .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
}

export function fmtBytes(b) {
  if (!b) return '0 B';
  const u = ['B', 'KB', 'MB', 'GB'];
  let v = b, i = 0;
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
  return `${v.toFixed(i === 0 ? 0 : 1)} ${u[i]}`;
}

export function fmtDate(ts) {
  if (!ts) return '-';
  const d = new Date(ts * 1000);
  return `${d.getFullYear()}. ${d.getMonth() + 1}. ${d.getDate()}.`;
}

export function fmtKoreanDotDate(ts) {
  if (!ts) return '';
  const d = new Date(Number(ts) * 1000);
  if (Number.isNaN(d.getTime())) return '';
  return `${d.getFullYear()}. ${d.getMonth() + 1}. ${d.getDate()}.`;
}

export function toast(msg, type = 'ok') {
  const el = document.createElement('div');
  el.className = `toast ${type}`;
  el.textContent = msg;
  $('#toast-container').appendChild(el);
  setTimeout(() => el.remove(), 3400);
}

export async function copyText(text, okMsg = '클립보드에 복사되었습니다.') {
  const str = String(text ?? '');
  if (!str) return false;
  try {
    if (window.isSecureContext && navigator.clipboard && navigator.clipboard.writeText) {
      await navigator.clipboard.writeText(str);
      toast(okMsg);
      return true;
    }
  } catch (_) {}
  const ta = document.createElement('textarea');
  ta.value = str;
  ta.setAttribute('readonly', '');
  ta.style.position = 'fixed';
  ta.style.top = '-9999px';
  ta.style.left = '-9999px';
  ta.style.opacity = '0';
  document.body.appendChild(ta);
  ta.focus();
  ta.select();
  ta.setSelectionRange(0, str.length);
  let ok = false;
  try { ok = document.execCommand('copy'); } catch (_) { ok = false; }
  document.body.removeChild(ta);
  if (ok) toast(okMsg);
  else toast('복사에 실패했습니다. 텍스트를 직접 선택해 복사하세요.', 'err');
  return ok;
}

export async function api(url, opts = {}) {
  const init = { credentials: 'same-origin', ...opts };
  if (init.body && typeof init.body === 'object' && !(init.body instanceof FormData)) {
    init.headers = { 'Content-Type': 'application/json', ...(init.headers || {}) };
    init.body = JSON.stringify(init.body);
  }
  const resp = await fetch(url, init);
  if (resp.status === 401 && !url.startsWith('/api/auth/')) {
    _onAuthFail();
    throw new Error('로그인이 필요합니다.');
  }
  const ct = resp.headers.get('content-type') || '';
  const data = ct.includes('application/json') ? await resp.json() : await resp.text();
  if (!resp.ok) {
    let msg = `오류 (${resp.status})`;
    if (data && data.detail !== undefined) {
      if (typeof data.detail === 'string') msg = data.detail;
      else if (Array.isArray(data.detail)) msg = data.detail.map(e => (e && e.msg) || JSON.stringify(e)).join(', ');
      else msg = JSON.stringify(data.detail);
    }
    throw new Error(msg);
  }
  return data;
}

export function applyTheme(t) {
  state.theme = t;
  document.documentElement.setAttribute('data-theme', t);
  localStorage.setItem(LS_KEYS.THEME, t);
}

export function syncLrrInputsFromState() {
  const l = state.lrr;
  if ($('#lrr-search-input')) $('#lrr-search-input').value = l.filter || '';
  if ($('#lrr-per-page')) $('#lrr-per-page').value = String(l.per_page || 100);
  if ($('#lrr-view-select')) $('#lrr-view-select').value = l.view || 'table';
  if ($('#lrr-cols-select')) {
    $('#lrr-cols-select').value = String(l.gridCols || 6);
    $('#lrr-cols-select').classList.toggle('hidden', l.view !== 'grid');
  }
  if ($('#lrr-carousel-mode')) $('#lrr-carousel-mode').value = l.carouselMode || 'continue';
}

export function updateRangeVisual() {
  const minEl = $('#range-min');
  const maxEl = $('#range-max');
  const fill = $('#dual-range-fill');
  if (!minEl || !maxEl || !fill) return;
  const min = Number(minEl.min), max = Number(minEl.max);
  let v1 = Number(minEl.value), v2 = Number(maxEl.value);
  if (v1 > v2) { const t = v1; v1 = v2; v2 = t; }
  const p1 = ((v1 - min) / Math.max(1, max - min)) * 100;
  const p2 = ((v2 - min) / Math.max(1, max - min)) * 100;
  fill.style.left = `${p1}%`;
  fill.style.width = `${Math.max(0, p2 - p1)}%`;
}

export function syncAdvInputsFromState() {
  const a = state.adv;
  $('#flt-title').value = a.title;
  $('#flt-artist').value = a.artist;
  $('#flt-group').value = a.group;
  $('#flt-series').value = a.series;
  $('#flt-character').value = a.character;
  $('#flt-tags').value = a.tags;
  $('#filter-lang').value = a.lang;
  $('#filter-sort').value = a.sort;
  $('#filter-owned').value = a.owned;
  $('#opt-preview').checked = a.show_preview;
  $('#opt-tags').checked = a.show_tags;
  $('#opt-translate').checked = a.translate_tags;
  $('#opt-exclude-webtoon').checked = a.exclude_webtoon;
  if ($('#opt-default-exclude')) $('#opt-default-exclude').checked = a.apply_default_exclude !== false;
  $$('input[name="data-source"]').forEach(r => { r.checked = r.value === a.source; });
  $$('.type-pill').forEach(b => b.classList.toggle('active', a.types.has(b.dataset.type)));
  $('#input-min-id').value = a.min_id;
  $('#input-max-id').value = a.max_id;
  $('#range-min').value = a.min_id ? Number(a.min_id) : a.min_bound;
  $('#range-max').value = a.max_id ? Number(a.max_id) : a.max_bound;
  updateRangeVisual();
}

export function hydrateFiltersFromSettings(settings) {
  const sf = settings?.saved_search_filters || {};
  const a = state.adv;
  if (Object.keys(sf).length > 0) {
    a.source = sf.source === 'forbidden' ? 'forbidden' : 'normal';
    a.min_id = sf.min_id ? String(sf.min_id) : '';
    a.max_id = sf.max_id ? String(sf.max_id) : '';
    if (Array.isArray(sf.types)) a.types = new Set(sf.types.filter(t => ALL_TYPES.includes(t)));
    for (const k of ['title', 'artist', 'group', 'series', 'character', 'tags']) {
      if (typeof sf[k] === 'string') a[k] = sf[k];
    }
    if (typeof sf.lang === 'string' && sf.lang) a.lang = sf.lang;
    if (typeof sf.sort === 'string' && sf.sort) a.sort = sf.sort;
    if (typeof sf.owned === 'string' && sf.owned) a.owned = sf.owned;
    if (typeof sf.exclude_webtoon === 'boolean') a.exclude_webtoon = sf.exclude_webtoon;
    if (typeof sf.apply_default_exclude === 'boolean') a.apply_default_exclude = sf.apply_default_exclude;
    if (typeof sf.show_preview === 'boolean') a.show_preview = sf.show_preview;
    if (typeof sf.show_tags === 'boolean') a.show_tags = sf.show_tags;
    if (typeof sf.translate_tags === 'boolean') a.translate_tags = sf.translate_tags;
    if (sf.viewMode === 'card' || sf.viewMode === 'grid') {
      state.viewMode = sf.viewMode;
      localStorage.setItem(LS_KEYS.VIEW_MODE, state.viewMode);
    }
    if ([1, 2, 3].includes(Number(sf.cardCols))) {
      state.cardCols = Number(sf.cardCols);
      localStorage.setItem(LS_KEYS.CARD_COLS, String(state.cardCols));
    }
    if ([1, 2, 3, 4, 5, 6, 8].includes(Number(sf.gridCols))) {
      state.gridCols = Number(sf.gridCols);
      localStorage.setItem(LS_KEYS.GRID_COLS, String(state.gridCols));
    }
    if (['sm', 'md', 'lg'].includes(sf.thumbSize)) {
      state.thumbSize = sf.thumbSize;
      localStorage.setItem(LS_KEYS.THUMB_SIZE, state.thumbSize);
    }
  } else {
    a.lang = settings.default_language || 'korean';
    a.show_preview = settings.show_preview !== false;
    a.show_tags = settings.show_tags !== false;
    a.translate_tags = settings.translate_tags !== false;
    a.exclude_webtoon = !!settings.exclude_webtoon;
    a.apply_default_exclude = true;
  }

  const lf = settings?.saved_lrr_filters || {};
  const l = state.lrr;
  if (Object.keys(lf).length > 0) {
    if (typeof lf.filter === 'string') l.filter = lf.filter;
    if (typeof lf.category === 'string') l.category = lf.category;
    if (typeof lf.newonly === 'boolean') l.newonly = lf.newonly;
    if (typeof lf.untaggedonly === 'boolean') l.untaggedonly = lf.untaggedonly;
    if (typeof lf.sortby === 'string' && lf.sortby) l.sortby = lf.sortby;
    if (typeof lf.order === 'string' && lf.order) l.order = lf.order;
    if (Number(lf.per_page) > 0) l.per_page = Number(lf.per_page);
    if (lf.view === 'table' || lf.view === 'grid') l.view = lf.view;
    if ([1, 2, 3, 4, 5, 6, 8].includes(Number(lf.gridCols))) {
      l.gridCols = Number(lf.gridCols);
      localStorage.setItem(LS_KEYS.LRR_GRID_COLS, String(l.gridCols));
    }
    if (['continue', 'random', 'new'].includes(lf.carouselMode)) {
      l.carouselMode = lf.carouselMode;
      localStorage.setItem(LS_KEYS.LRR_CAROUSEL_MODE, l.carouselMode);
    }
  } else if (settings.lrr_view_mode) {
    l.view = settings.lrr_view_mode;
  }
  syncLrrInputsFromState();
}

export function persistSearchFilters() {
  if (!state.user) return;
  clearTimeout(state.saveSearchTimer);
  state.saveSearchTimer = setTimeout(() => {
    const a = state.adv;
    const payload = {
      source: a.source,
      min_id: a.min_id,
      max_id: a.max_id,
      types: Array.from(a.types),
      title: a.title,
      artist: a.artist,
      group: a.group,
      series: a.series,
      character: a.character,
      tags: a.tags,
      lang: a.lang,
      sort: a.sort,
      owned: a.owned,
      exclude_webtoon: !!a.exclude_webtoon,
      apply_default_exclude: a.apply_default_exclude !== false,
      show_preview: !!a.show_preview,
      show_tags: !!a.show_tags,
      translate_tags: !!a.translate_tags,
      viewMode: state.viewMode,
      thumbSize: state.thumbSize,
      cardCols: state.cardCols,
      gridCols: state.gridCols,
    };
    api('/api/settings', { method: 'PUT', body: { saved_search_filters: payload } }).catch(() => {});
  }, 250);
}

export function persistLrrFilters() {
  if (!state.user) return;
  clearTimeout(state.saveLrrTimer);
  state.saveLrrTimer = setTimeout(() => {
    const l = state.lrr;
    const payload = {
      filter: l.filter,
      category: l.category,
      newonly: !!l.newonly,
      untaggedonly: !!l.untaggedonly,
      sortby: l.sortby,
      order: l.order,
      per_page: l.per_page,
      view: l.view,
      gridCols: l.gridCols,
      carouselMode: l.carouselMode,
    };
    api('/api/settings', { method: 'PUT', body: { saved_lrr_filters: payload } }).catch(() => {});
  }, 250);
}

export function updateViewModeUI() {
  $('#view-mode-btn').textContent = state.viewMode === 'card' ? '그리드뷰' : '카드뷰';
  const sel = $('#view-cols-select');
  if (sel) {
    if (state.viewMode === 'card') {
      sel.innerHTML = [
        '<option value="1">1열 (한 줄에 1개)</option>',
        '<option value="2">2열</option>',
        '<option value="3">3열 (기본)</option>',
      ].join('');
      sel.value = String(state.cardCols || 3);
    } else {
      sel.innerHTML = [
        '<option value="1">1열</option>',
        '<option value="2">2열</option>',
        '<option value="3">3열</option>',
        '<option value="4">4열</option>',
        '<option value="5">5열</option>',
        '<option value="6">6열 (기본)</option>',
        '<option value="8">8열</option>',
      ].join('');
      sel.value = String(state.gridCols || 6);
    }
  }
  const sizeSel = $('#thumb-size-select');
  if (sizeSel) sizeSel.value = state.thumbSize || 'md';
  const activeCols = state.viewMode === 'card' ? (state.cardCols || 3) : (state.gridCols || 6);
  ['#home-results', '#favorites-results', '#history-results'].forEach(s => {
    const el = $(s);
    if (!el) return;
    el.classList.toggle('card-mode', state.viewMode === 'card');
    el.classList.toggle('grid-mode', state.viewMode === 'grid');
    el.classList.remove('cols-1', 'cols-2', 'cols-3', 'cols-4', 'cols-5', 'cols-6', 'cols-8');
    el.classList.add(`cols-${activeCols}`);
    el.classList.remove('thumb-sm', 'thumb-md', 'thumb-lg');
    el.classList.add(`thumb-${state.thumbSize || 'md'}`);
  });
}
