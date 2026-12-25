import { LS_KEYS, state } from './state.js';
import { $, $$, api, esc, toast, triggerDownload } from './api.js';
import { buildHomeUrl, buildLrrUrl, getRouteHandlers, pushUrl } from './router.js';

export function showReaderLoading() {
  $('#reader-overlay').classList.remove('hidden');
  document.body.style.overflow = 'hidden';
  $('#reader-title').textContent = '불러오는 중...';
  $('#reader-subtitle').textContent = '';
  $('#reader-page-label').textContent = '- / -';
  $('#reader-download-btn').classList.add('hidden');
  const canvas = $('#reader-canvas');
  canvas.className = 'reader-canvas';
  canvas.innerHTML = '<div class="reader-loading">작품을 불러오는 중...</div>';
}

export async function openOnlineReader(gid, startPage = 0, preloaded = null, fromRouter = false) {
  showReaderLoading();
  try {
    const g = preloaded || await api(`/api/hitomi/gallery/${gid}`);
    state.reader = {
      ...state.reader, active: true, kind: 'online', galleryId: g.id, arcid: null, folderName: null,
      title: g.title, pages: (g.pages || []).map(p => ({ url: p.page_url, name: p.name })),
      page: Math.max(0, Math.min(startPage, Math.max(0, (g.pages || []).length - 1))), uiVisible: true,
    };
    if (!fromRouter) pushUrl(`/reader/${g.id}?page=${state.reader.page}`);
    $('#reader-download-btn').classList.remove('hidden');
    $('#reader-download-btn').onclick = () => triggerDownload(g.id, false);
    showReader();
    api('/api/history', { method: 'POST', body: { gallery_id: g.id, last_page: state.reader.page, total_pages: state.reader.pages.length } }).catch(() => {});
  } catch (err) {
    if (!state.reader.active) closeReader(true);
    toast(err.message, 'err');
  }
}

export async function openLrrReader(arcid, startPage = 0, fromRouter = false) {
  showReaderLoading();
  try {
    const [meta, files] = await Promise.all([
      api(`/api/archives/${encodeURIComponent(arcid)}/metadata`),
      api(`/api/archives/${encodeURIComponent(arcid)}/files`),
    ]);
    const pages = (files.pages || []).map((u, i) => ({ url: u, name: `p${i + 1}` }));
    if (!pages.length) {
      if (!state.reader.active) closeReader(true);
      toast('이미지 페이지가 없습니다.', 'err');
      return;
    }
    const initPg = startPage > 0 ? startPage : Math.max(0, (meta.progress || 1) - 1);
    state.reader = {
      ...state.reader, active: true, kind: 'lrr', galleryId: null, arcid, folderName: null,
      title: meta.title, pages, page: Math.min(initPg, pages.length - 1), uiVisible: true,
    };
    if (!fromRouter) pushUrl(`/library/reader/${encodeURIComponent(arcid)}?page=${state.reader.page}`);
    $('#reader-download-btn').classList.add('hidden');
    showReader();
    api(`/api/archives/${encodeURIComponent(arcid)}/progress/${state.reader.page + 1}`, { method: 'PUT' }).catch(() => {});
  } catch (err) {
    if (!state.reader.active) closeReader(true);
    toast(err.message, 'err');
  }
}

export async function openStagingReader(folderName, startPage = 0) {
  try {
    const data = await api(`/api/staging/${encodeURIComponent(folderName)}/files`);
    const imgs = (data.files || []).filter(f => f.is_image);
    if (!imgs.length) { toast('이미지가 없습니다.', 'err'); return; }
    state.reader = {
      ...state.reader, active: true, kind: 'staging', galleryId: null, arcid: null, folderName,
      title: folderName,
      pages: imgs.map(f => ({ url: `/api/staging/${encodeURIComponent(folderName)}/image/${encodeURIComponent(f.filename)}`, name: f.filename })),
      page: Math.min(startPage, imgs.length - 1), uiVisible: true,
    };
    $('#reader-download-btn').classList.add('hidden');
    showReader();
  } catch (err) { toast(err.message, 'err'); }
}

export function showReader() {
  $('#reader-overlay').classList.remove('hidden');
  document.body.style.overflow = 'hidden';
  $('#reader-title').textContent = state.reader.title;
  $('#reader-subtitle').textContent = state.reader.kind === 'online'
    ? `Hitomi #${state.reader.galleryId}`
    : state.reader.kind === 'lrr' ? '내 라이브러리 (ZIP)' : '스테이징 폴더';
  $('#reader-mode-select').value = state.reader.mode;
  $('#reader-slider').max = String(Math.max(1, state.reader.pages.length));
  renderReaderPages();
}

export function closeReader(fromRouter = false) {
  if (!state.reader.active && $('#reader-overlay').classList.contains('hidden')) return;
  const prevKind = state.reader.kind;
  if (state.reader.progressTimer) { clearTimeout(state.reader.progressTimer); state.reader.progressTimer = null; }
  state.reader.sliderDragging = false;
  state.reader.scrollLockUntil = 0;
  state.reader.active = false;
  $('#reader-overlay').classList.add('hidden');
  $('#reader-canvas').innerHTML = '';
  if ($('#detail-overlay').classList.contains('hidden')) document.body.style.overflow = '';
  if (!fromRouter) {
    const handlers = getRouteHandlers();
    if (prevKind === 'lrr') { pushUrl(buildLrrUrl()); handlers.loadLibraryTab(); }
    else if (window.location.pathname.startsWith('/reader/')) { pushUrl(buildHomeUrl()); handlers.loadHome(state.adv.page); }
  }
}

export function scheduleReaderProgressSync() {
  if (state.reader.progressTimer) clearTimeout(state.reader.progressTimer);
  state.reader.progressTimer = setTimeout(() => {
    state.reader.progressTimer = null;
    syncReaderProgress();
  }, 450);
}

export function scrollToReaderPage(idx, behavior = 'auto') {
  const pages = state.reader.pages;
  if (!pages.length) return;
  const clamped = Math.max(0, Math.min(pages.length - 1, idx));
  state.reader.page = clamped;
  state.reader.scrollLockUntil = Date.now() + 450;
  const canvas = $('#reader-canvas');
  for (let i = Math.max(0, clamped - 1); i <= Math.min(pages.length - 1, clamped + 2); i++) {
    const im = canvas.querySelector(`[data-rpage="${i}"]`);
    if (im) im.loading = 'eager';
  }
  const tgt = canvas.querySelector(`[data-rpage="${clamped}"]`);
  if (tgt) {
    canvas.scrollTo({ top: Math.max(0, tgt.offsetTop - 56), behavior });
  }
  $('#reader-slider').value = String(clamped + 1);
  $('#reader-page-label').textContent = `${clamped + 1} / ${pages.length}`;
}

export function updateReaderUI() {
  const total = state.reader.pages.length;
  if (!state.reader.sliderDragging) {
    $('#reader-slider').value = String(state.reader.page + 1);
  }
  $('#reader-page-label').textContent = `${state.reader.page + 1} / ${total}`;
  $('#reader-topbar').classList.toggle('hidden-ui', !state.reader.uiVisible);
  $('#reader-bottombar').classList.toggle('hidden-ui', !state.reader.uiVisible);
}

export function renderReaderPages() {
  const canvas = $('#reader-canvas');
  const mode = state.reader.mode, pages = state.reader.pages;
  canvas.className = `reader-canvas ${mode}`;
  if (!pages.length) { canvas.innerHTML = ''; return; }
  if (mode === 'webtoon') {
    const cur = state.reader.page;
    canvas.innerHTML = pages.map((p, i) => `<img loading="${Math.abs(i - cur) <= 2 ? 'eager' : 'lazy'}" data-rpage="${i}" src="${esc(p.url)}" alt="" />`).join('');
    $$('[data-rpage]', canvas).forEach(img => {
      if (img.complete && img.naturalWidth > 0) img.classList.add('loaded');
      else {
        img.addEventListener('load', () => img.classList.add('loaded'), { once: true });
        img.addEventListener('error', () => img.classList.add('loaded'), { once: true });
      }
    });
    if (cur > 0) requestAnimationFrame(() => scrollToReaderPage(cur, 'auto'));
    else canvas.scrollTop = 0;
  } else if (mode === 'single') {
    canvas.innerHTML = `<img src="${esc(pages[state.reader.page].url)}" alt="" />`;
    canvas.scrollTop = 0;
  } else {
    const p1 = pages[state.reader.page], p2 = pages[state.reader.page + 1];
    canvas.innerHTML = `<img src="${esc(p1.url)}" alt="" />` + (p2 ? `<img src="${esc(p2.url)}" alt="" />` : '');
    canvas.scrollTop = 0;
  }
  for (let i = 1; i <= 3; i++) {
    const idx = state.reader.page + i;
    if (idx < pages.length) { const im = new Image(); im.src = pages[idx].url; }
  }
  updateReaderUI();
}

export function syncReaderProgress() {
  if (state.reader.kind === 'online') {
    api('/api/history', { method: 'POST', body: { gallery_id: state.reader.galleryId, last_page: state.reader.page, total_pages: state.reader.pages.length } }).catch(() => {});
  } else if (state.reader.kind === 'lrr') {
    api(`/api/archives/${encodeURIComponent(state.reader.arcid)}/progress/${state.reader.page + 1}`, { method: 'PUT' }).catch(() => {});
  }
}

export function readerStep(delta) {
  const step = state.reader.mode === 'double' ? 2 : 1;
  const next = Math.max(0, Math.min(state.reader.pages.length - 1, state.reader.page + delta * step));
  if (next === state.reader.page) return;
  if (state.reader.mode === 'webtoon') {
    const beh = state.reader.webtoonScrollMode === 'instant' ? 'auto' : 'smooth';
    scrollToReaderPage(next, beh);
    scheduleReaderProgressSync();
    return;
  }
  state.reader.page = next;
  renderReaderPages();
  syncReaderProgress();
}

export function bindReaderEvents() {
  $('#reader-close-btn').onclick = () => closeReader();
  let zoneGuideTimer = null;
  const hideZoneGuide = () => {
    $('#reader-zone-guide').classList.add('hidden');
    if (zoneGuideTimer) { clearTimeout(zoneGuideTimer); zoneGuideTimer = null; }
  };
  $('#reader-zones-btn').onclick = () => {
    const g = $('#reader-zone-guide');
    if (!g.classList.contains('hidden')) { hideZoneGuide(); return; }
    g.classList.remove('hidden');
    if (zoneGuideTimer) clearTimeout(zoneGuideTimer);
    zoneGuideTimer = setTimeout(hideZoneGuide, 1800);
  };
  $('#reader-zone-guide').onclick = hideZoneGuide;
  $('#reader-mode-select').onchange = (e) => {
    const m = ['webtoon', 'single', 'double'].includes(e.target.value) ? e.target.value : 'webtoon';
    state.reader.mode = m;
    localStorage.setItem(LS_KEYS.READER_MODE, m);
    if (state.settings) state.settings.reader_mode = m;
    if ($('#set-reader-mode')) $('#set-reader-mode').value = m;
    api('/api/settings', { method: 'PUT', body: { reader_mode: m } }).catch(() => {});
    renderReaderPages();
  };
  $('#reader-prev-btn').onclick = () => readerStep(-1);
  $('#reader-next-btn').onclick = () => readerStep(1);

  const rSlider = $('#reader-slider');
  rSlider.addEventListener('pointerdown', () => { state.reader.sliderDragging = true; });
  rSlider.addEventListener('touchstart', () => { state.reader.sliderDragging = true; }, { passive: true });
  rSlider.addEventListener('pointerup', () => { state.reader.sliderDragging = false; });
  rSlider.addEventListener('touchend', () => { state.reader.sliderDragging = false; });
  rSlider.addEventListener('pointercancel', () => { state.reader.sliderDragging = false; });
  rSlider.oninput = (e) => {
    const idx = Math.max(0, Math.min(Math.max(0, state.reader.pages.length - 1), Number(e.target.value) - 1));
    state.reader.page = idx;
    $('#reader-page-label').textContent = `${idx + 1} / ${state.reader.pages.length}`;
    if (state.reader.mode === 'webtoon') scrollToReaderPage(idx, 'auto');
    else renderReaderPages();
  };
  rSlider.onchange = (e) => {
    state.reader.sliderDragging = false;
    const idx = Math.max(0, Math.min(Math.max(0, state.reader.pages.length - 1), Number(e.target.value) - 1));
    if (state.reader.mode === 'webtoon') scrollToReaderPage(idx, 'auto');
    else { state.reader.page = idx; renderReaderPages(); }
    syncReaderProgress();
  };

  let tapStart = null;
  const readerCanvas = $('#reader-canvas');
  readerCanvas.addEventListener('wheel', (e) => {
    if (!state.reader.active || state.reader.mode === 'webtoon') return;
    if (e.ctrlKey || e.metaKey) return;
    const dy = Math.abs(e.deltaY) >= Math.abs(e.deltaX) ? e.deltaY : e.deltaX;
    if (Math.abs(dy) < 4) return;
    e.preventDefault();
    const now = Date.now();
    if (now - state.reader.lastWheelAt < 170) return;
    state.reader.lastWheelAt = now;
    readerStep(dy > 0 ? 1 : -1);
  }, { passive: false });
  readerCanvas.addEventListener('pointerdown', (e) => {
    tapStart = { x: e.clientX, y: e.clientY };
  }, { passive: true });
  readerCanvas.addEventListener('touchstart', (e) => {
    const t = e.touches && e.touches[0];
    if (t) tapStart = { x: t.clientX, y: t.clientY };
  }, { passive: true });
  readerCanvas.onclick = (e) => {
    if (tapStart) {
      const dx = Math.abs(e.clientX - tapStart.x);
      const dy = Math.abs(e.clientY - tapStart.y);
      tapStart = null;
      if (dx > 12 || dy > 12) return;
    }
    const x = e.clientX / window.innerWidth;
    const y = e.clientY / window.innerHeight;
    if (x < 0.33 || x > 0.67) {
      if (state.reader.mode === 'webtoon') {
        const beh = state.reader.webtoonScrollMode === 'instant' ? 'auto' : 'smooth';
        readerCanvas.scrollBy({ top: Math.round(readerCanvas.clientHeight * 0.78), behavior: beh });
      } else {
        readerStep(1);
      }
    } else if (y >= 0.65) {
      if (state.reader.mode === 'webtoon') {
        const beh = state.reader.webtoonScrollMode === 'instant' ? 'auto' : 'smooth';
        readerCanvas.scrollBy({ top: -Math.round(readerCanvas.clientHeight * 0.78), behavior: beh });
      } else {
        readerStep(-1);
      }
    } else {
      state.reader.uiVisible = !state.reader.uiVisible;
      updateReaderUI();
    }
  };
  readerCanvas.onscroll = () => {
    if (state.reader.mode !== 'webtoon' || state.reader.sliderDragging || Date.now() < state.reader.scrollLockUntil) return;
    const imgs = $$('[data-rpage]', readerCanvas);
    if (!imgs.length) return;
    let chosen = state.reader.page;
    if (readerCanvas.scrollTop + readerCanvas.clientHeight >= readerCanvas.scrollHeight - 24) {
      chosen = imgs.length - 1;
    } else {
      const probeY = readerCanvas.getBoundingClientRect().top + readerCanvas.clientHeight * 0.35;
      let found = false;
      let bestBelow = -1;
      for (const img of imgs) {
        const r = img.getBoundingClientRect();
        if (r.top <= probeY && r.bottom >= probeY) {
          chosen = Number(img.dataset.rpage);
          found = true;
          break;
        }
        if (r.top <= probeY) bestBelow = Number(img.dataset.rpage);
      }
      if (!found && bestBelow >= 0) chosen = bestBelow;
    }
    if (chosen !== state.reader.page) {
      state.reader.page = chosen;
      updateReaderUI();
      scheduleReaderProgressSync();
    }
  };
}
