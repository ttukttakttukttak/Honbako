import { LS_KEYS, state } from './state.js';
import {
  $,
  $$,
  api,
  esc,
  fmtDate,
  fmtKoreanDotDate,
  persistLrrFilters,
  toast,
} from './api.js';
import { buildLrrUrl, pushUrl } from './router.js';
import { renderPagination } from './cards.js';
import { openLrrReader } from './reader.js';

const TAG_SVG_ICO = '<svg class="cat-ico-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M20.59 13.41l-7.17 7.17a2 2 0 0 1-2.83 0L2 12V2h10l8.59 8.59a2 2 0 0 1 0 2.82z"/><line x1="7" y1="7" x2="7.01" y2="7"/></svg>';

let hoverTagsHideTimer = null;
let hoverTagsBound = false;

function cancelHoverTagsHide() {
  if (hoverTagsHideTimer) {
    clearTimeout(hoverTagsHideTimer);
    hoverTagsHideTimer = null;
  }
}

function scheduleHoverTagsHide() {
  cancelHoverTagsHide();
  hoverTagsHideTimer = setTimeout(() => {
    const htb = $('#hover-tags-box');
    if (htb) htb.classList.add('hidden');
  }, 180);
}

function applyLrrTagFilter(tagQuery) {
  if (!tagQuery) return;
  const htb = $('#hover-tags-box');
  if (htb) htb.classList.add('hidden');
  cancelHoverTagsHide();
  state.lrr.filter = tagQuery;
  if ($('#lrr-search-input')) $('#lrr-search-input').value = state.lrr.filter;
  state.lrr.page = 1;
  persistLrrFilters();
  pushUrl(buildLrrUrl());
  loadLrrSearch();
}

function ensureHoverTagsBoxEvents() {
  if (hoverTagsBound) return;
  const htb = $('#hover-tags-box');
  if (!htb) return;
  hoverTagsBound = true;
  htb.addEventListener('mouseenter', cancelHoverTagsHide);
  htb.addEventListener('mouseleave', scheduleHoverTagsHide);
  htb.addEventListener('click', (e) => {
    const tagEl = e.target.closest('[data-ltag]');
    if (!tagEl) return;
    e.stopPropagation();
    applyLrrTagFilter(tagEl.dataset.ltag);
  });
}

function updateCarouselNavButtons() {
  const strip = $('#lrr-continue-strip');
  const prevBtn = $('#lrr-carousel-prev');
  const nextBtn = $('#lrr-carousel-next');
  if (!strip || !prevBtn || !nextBtn) return;
  const maxScroll = Math.max(0, strip.scrollWidth - strip.clientWidth);
  const canScroll = maxScroll > 4;
  prevBtn.classList.toggle('hidden', !canScroll);
  nextBtn.classList.toggle('hidden', !canScroll);
  prevBtn.disabled = strip.scrollLeft <= 2;
  nextBtn.disabled = strip.scrollLeft >= maxScroll - 2;
}

export async function loadLibraryTab() {
  try {
    const cats = await api('/api/categories');
    state.lrr.categories = cats || [];
    renderLrrCategories();
  } catch (_) {}
  await Promise.all([loadLrrContinue(), loadLrrSearch()]);
}

export function renderLrrCategories() {
  const bar = $('#lrr-cat-bar');
  const l = state.lrr;
  bar.innerHTML = [
    `<button class="lrr-cat-btn ${!l.category && !l.newonly && !l.untaggedonly ? 'active' : ''}" data-lcat="">전체</button>`,
    `<button class="lrr-cat-btn ${l.newonly ? 'active' : ''}" data-lnew="1">🆕 새로운 아카이브</button>`,
    `<button class="lrr-cat-btn ${l.untaggedonly ? 'active' : ''}" data-luntag="1">${TAG_SVG_ICO}<span>태그 없는 아카이브</span></button>`,
    ...l.categories.map(c => `<button class="lrr-cat-btn ${l.category === c.id ? 'active' : ''}" data-lcat="${esc(c.id)}">${esc(c.name)}</button>`),
  ].join('');
  $$('[data-lcat]', bar).forEach(b => {
    b.onclick = () => {
      l.category = b.dataset.lcat; l.newonly = false; l.untaggedonly = false; l.page = 1;
      renderLrrCategories(); persistLrrFilters(); pushUrl(buildLrrUrl()); loadLrrSearch();
    };
  });
  $$('[data-lnew]', bar).forEach(b => {
    b.onclick = () => {
      l.category = ''; l.newonly = !l.newonly; l.untaggedonly = false; l.page = 1;
      renderLrrCategories(); persistLrrFilters(); pushUrl(buildLrrUrl()); loadLrrSearch();
    };
  });
  $$('[data-luntag]', bar).forEach(b => {
    b.onclick = () => {
      l.category = ''; l.untaggedonly = !l.untaggedonly; l.newonly = false; l.page = 1;
      renderLrrCategories(); persistLrrFilters(); pushUrl(buildLrrUrl()); loadLrrSearch();
    };
  });
}

async function clearArchiveNewBadge(arcid, badgeEl) {
  try {
    await api(`/api/archives/${encodeURIComponent(arcid)}/isnew`, { method: 'DELETE' });
    if (badgeEl) badgeEl.remove();
    toast('NEW 태그를 제거했습니다.');
  } catch (err) { toast(err.message, 'err'); }
}

export async function loadLrrContinue() {
  const mode = state.lrr.carouselMode || 'continue';
  const sel = $('#lrr-carousel-mode');
  if (sel) sel.value = mode;
  const refreshBtn = $('#lrr-carousel-refresh');
  if (refreshBtn) refreshBtn.classList.toggle('hidden', mode !== 'random');

  const wrap = $('#lrr-continue-wrap');
  const strip = $('#lrr-continue-strip');
  const box = $('#lrr-continue-box');
  box.classList.remove('hidden');
  if (wrap) wrap.classList.toggle('hidden', !state.lrr.continueOpen);
  else strip.classList.toggle('hidden', !state.lrr.continueOpen);
  $('#lrr-continue-arrow').textContent = state.lrr.continueOpen ? '▼' : '▶';

  try {
    let url = '';
    const fetchCount = 24;
    if (mode === 'random') {
      const p = new URLSearchParams({ count: String(fetchCount) });
      if (state.lrr.filter) p.set('filter', state.lrr.filter);
      if (state.lrr.category) p.set('category', state.lrr.category);
      url = `/api/search/random?${p}`;
    } else if (mode === 'new') {
      url = `/api/search?newonly=true&sortby=date_added&order=desc&start=0&length=${fetchCount}`;
    } else {
      url = `/api/search?sortby=lastread&order=desc&start=0&length=${fetchCount}`;
    }
    const res = await api(url);
    let items = (res.data || []).slice(0, fetchCount);
    if (mode === 'continue') {
      items = items.filter(a => a.lastreadtime > 0 && a.progress > 0).slice(0, fetchCount);
    }
    if (!items.length) {
      strip.innerHTML = `<div class="muted small" style="padding:10px 4px;">표시할 항목이 없습니다. 위 메뉴에서 '랜덤으로 선택됨'으로 변경할 수 있습니다.</div>`;
      updateCarouselNavButtons();
      return;
    }
    strip.innerHTML = items.map(a => `
      <div class="continue-card" data-lrr-read="${esc(a.arcid)}" data-lrr-prog="${mode === 'continue' ? Math.max(0, (a.progress || 1) - 1) : 0}">
        <img loading="lazy" src="/api/archives/${esc(a.arcid)}/thumbnail" alt="" />
        <div title="${esc(a.title)}">${esc(a.title)}</div>
        <span class="muted small">${a.progress || 0}/${a.pagecount || 0}${a.isnew ? ` <span class="badge badge-new clickable" data-clear-new="${esc(a.arcid)}" title="클릭하여 NEW 해제">NEW</span>` : ''}</span>
      </div>
    `).join('');
    strip.scrollLeft = 0;
    requestAnimationFrame(updateCarouselNavButtons);

    $$('[data-clear-new]', strip).forEach(b => {
      b.onclick = (e) => { e.stopPropagation(); clearArchiveNewBadge(b.dataset.clearNew, b); };
    });
    $$('[data-lrr-read]', strip).forEach(el => {
      el.onclick = () => openLrrReader(el.dataset.lrrRead, Number(el.dataset.lrrProg || 0));
      el.onauxclick = (e) => {
        if (e.button === 1) {
          e.preventDefault();
          window.open(`/library/reader/${encodeURIComponent(el.dataset.lrrRead)}?page=${Number(el.dataset.lrrProg || 0)}`, '_blank');
        }
      };
    });
  } catch (_) {
    strip.innerHTML = `<div class="muted small" style="padding:10px 4px;">목록을 불러오지 못했습니다.</div>`;
    updateCarouselNavButtons();
  }
}

function renderLrrTagsCell(tagsStr) {
  const parts = (tagsStr || '').split(',').map(x => x.trim()).filter(Boolean);
  const filtered = parts.filter(p => !p.startsWith('date_added:') && !p.startsWith('pages:') && !p.startsWith('source:'));
  if (!filtered.length) return '';
  const fmt = (t) => {
    const l = t.toLowerCase();
    if (l.startsWith('artist:') || l.startsWith('group:')) {
      return `<span class="lrr-tag-artist" data-ltag="${esc(t)}">${esc(t.replace(/^(artist|group):/i, ''))}</span>`;
    }
    if (l.startsWith('parody:')) {
      return `<span class="lrr-tag-parody" data-ltag="${esc(t)}">${esc(t.replace(/^parody:/i, ''))}</span>`;
    }
    return `<span class="lrr-tag-normal" data-ltag="${esc(t)}">${esc(t)}</span>`;
  };
  let contentHtml = '';
  const hasExtra = filtered.length > 8;
  if (hasExtra) {
    const head = filtered.slice(0, 8).map(fmt).join(', ');
    const rest = filtered.slice(8).map(fmt).join(', ');
    contentHtml = `${head}<span class="extra-tags hidden">, ${rest}</span>`;
  } else {
    contentHtml = filtered.map(fmt).join(', ');
  }
  return `<div class="lrr-tags-cell-inner"><span class="lrr-tags-text">${contentHtml}</span><button type="button" class="lrr-tag-more${hasExtra ? '' : ' hidden'}" data-toggle-lrr-tags data-has-extra="${hasExtra ? '1' : '0'}" title="태그 전체 보기 (${filtered.length}개)">...</button></div>`;
}

function updateLrrTagMoreButtons(root) {
  if (!root) return;
  $$('td.lrr-tags-cell', root).forEach(td => {
    const btn = $('[data-toggle-lrr-tags]', td);
    const textEl = $('.lrr-tags-text', td);
    if (!btn || !textEl) return;
    const expanded = td.classList.contains('tags-expanded');
    if (expanded) {
      btn.classList.remove('hidden');
      btn.textContent = '접기';
      btn.title = '태그 접기';
      return;
    }
    const hasExtra = btn.dataset.hasExtra === '1';
    const isOverflowing = textEl.scrollWidth > textEl.clientWidth + 1;
    btn.classList.toggle('hidden', !hasExtra && !isOverflowing);
    btn.textContent = '...';
  });
}

function renderLrrGridTags(tagsStr) {
  const parts = (tagsStr || '').split(',').map(x => x.trim()).filter(Boolean);
  const filtered = parts.filter(p => {
    const l = p.toLowerCase();
    return !l.startsWith('date_added:') && !l.startsWith('pages:') && !l.startsWith('source:') && !l.startsWith('artist:') && !l.startsWith('language:') && !l.startsWith('type:');
  });
  if (!filtered.length) return '';
  const fmt = (t) => {
    const l = t.toLowerCase();
    let cls = '';
    let label = t;
    if (l.startsWith('group:')) { cls = 'artist'; label = t.slice(6).trim(); }
    else if (l.startsWith('parody:')) { cls = 'parody'; label = t.slice(7).trim(); }
    else if (t.startsWith('♀') || l.startsWith('female:')) { cls = 'female'; label = t.replace(/^female:/i, '♀ '); }
    else if (t.startsWith('♂') || l.startsWith('male:')) { cls = 'male'; label = t.replace(/^male:/i, '♂ '); }
    return `<span class="lrr-grid-tag ${cls}" data-ltag="${esc(t)}" title="${esc(t)}">${esc(label)}</span>`;
  };
  if (filtered.length <= 5) {
    return `<div class="lrr-grid-tags">${filtered.map(fmt).join('')}</div>`;
  }
  const head = filtered.slice(0, 5).map(fmt).join('');
  const rest = filtered.slice(5).map(fmt).join('');
  return `<div class="lrr-grid-tags">${head}<span class="extra-tags hidden">${rest}</span><button type="button" class="lrr-tag-more" data-toggle-lrr-grid-tags title="태그 전체 보기 (${filtered.length}개)">...</button></div>`;
}

export async function loadLrrSearch() {
  const l = state.lrr;
  const cont = $('#lrr-results');
  const start = (l.page - 1) * l.per_page;
  const p = new URLSearchParams({
    filter: l.filter,
    category: l.category,
    start: String(start),
    length: String(l.per_page),
    sortby: l.sortby,
    order: l.order,
    newonly: l.newonly ? 'true' : 'false',
    untaggedonly: l.untaggedonly ? 'true' : 'false',
  });
  try {
    const res = await api(`/api/search?${p}`);
    const items = res.data || [];
    const total = res.recordsFiltered ?? res.recordsTotal ?? 0;
    const totalPages = Math.max(1, Math.ceil(total / l.per_page));
    const endIdx = Math.min(total, start + items.length);
    $('#lrr-meta').textContent = `총 ${total.toLocaleString()}개의 아카이브 중 ${total ? start + 1 : 0}에서 ${endIdx}까지 표시`;

    const arrow = (col) => l.sortby === col ? (l.order === 'asc' ? ' ▲' : ' ▼') : '';
    const itemMap = new Map(items.map(a => [a.arcid, a]));
    const defaultColW = { title: 38, artist: 13, date_added: 10, pages: 7, tags: 32 };
    let colW = { ...defaultColW };
    try {
      const savedW = JSON.parse(localStorage.getItem(LS_KEYS.LRR_COL_WIDTHS) || '{}');
      if (savedW && typeof savedW === 'object') {
        for (const k of Object.keys(defaultColW)) {
          const v = Number(savedW[k]);
          if (v >= 4 && v <= 75) colW[k] = v;
        }
      }
    } catch (_) {}

    if (l.view === 'grid') {
      cont.innerHTML = `<div class="gallery-list grid-mode cols-${l.gridCols || 6}">${items.map(a => `
        <article class="gallery-grid-card">
          <div class="grid-cover-wrap" data-lrr-read="${esc(a.arcid)}">
            <img loading="lazy" src="/api/archives/${esc(a.arcid)}/thumbnail" alt="" />
            <div class="card-cover-badges">${a.isnew ? `<span class="badge badge-new clickable" data-clear-new="${esc(a.arcid)}" title="클릭하여 NEW 해제">NEW</span>` : ''}</div>
          </div>
          <div class="grid-body">
            <div class="grid-title" data-lrr-read="${esc(a.arcid)}" title="${esc(a.title)}">${esc(a.title)}</div>
            <div class="card-artist">${a.artist ? `<span style="cursor:pointer;" data-ltag="artist:${esc(a.artist)}">${esc(a.artist)}</span>` : '-'}</div>
            ${renderLrrGridTags(a.tags)}
            <div class="grid-actions">
              <span class="muted small">${a.progress || 0}/${a.pagecount || 0}</span>
              <button class="lrr-edit-btn" data-lrr-edit="${esc(a.arcid)}" title="수정">✎</button>
            </div>
          </div>
        </article>
      `).join('')}</div>`;
    } else {
      cont.innerHTML = `
      <div class="lrr-table-wrap">
        <table class="lrr-table">
          <thead>
            <tr>
              <th style="width:${colW.title}%;" data-lsort="title" data-col-key="title">제목${arrow('title')}<span class="col-resizer" data-resize-col="title"></span></th>
              <th style="width:${colW.artist}%;" data-lsort="artist" data-col-key="artist">Artist${arrow('artist')}<span class="col-resizer" data-resize-col="artist"></span></th>
              <th style="width:${colW.date_added}%;" data-lsort="date_added" data-col-key="date_added">Date_added${arrow('date_added')}<span class="col-resizer" data-resize-col="date_added"></span></th>
              <th style="width:${colW.pages}%;" data-lsort="pages" data-col-key="pages">Pages${arrow('pages')}<span class="col-resizer" data-resize-col="pages"></span></th>
              <th style="width:${colW.tags}%;" data-col-key="tags">태그<span class="col-resizer" data-resize-col="tags"></span></th>
            </tr>
          </thead>
          <tbody>
            ${items.map(a => `
              <tr>
                <td>
                  <div class="lrr-title-cell">
                    <span class="lrr-title-link" data-lrr-read="${esc(a.arcid)}" data-hover-arcid="${esc(a.arcid)}" title="${esc(a.title)}">${esc(a.title)}</span>
                    <span class="lrr-prog">${a.progress || 0}/${a.pagecount || 0}${a.isnew ? ` <span class="badge badge-new clickable" data-clear-new="${esc(a.arcid)}" title="클릭하여 NEW 해제">NEW</span>` : ''}</span>
                    <button class="lrr-edit-btn" data-lrr-edit="${esc(a.arcid)}" title="메타데이터 수정">✎</button>
                  </div>
                </td>
                <td class="muted">${esc(a.artist || '')}</td>
                <td class="muted">${fmtDate(a.date_added)}</td>
                <td class="muted">${a.pagecount || 0}p</td>
                <td class="lrr-tags-cell" data-hover-tags-arcid="${esc(a.arcid)}">${renderLrrTagsCell(a.tags)}</td>
              </tr>
            `).join('') || `<tr><td colspan="5" style="text-align:center;padding:30px;" class="muted">아카이브가 없습니다.</td></tr>`}
          </tbody>
        </table>
      </div>`;
      initLrrTableResizers($('.lrr-table', cont), colW, cont);
      requestAnimationFrame(() => updateLrrTagMoreButtons(cont));
    }

    $$('[data-clear-new]', cont).forEach(b => {
      b.onclick = (e) => { e.stopPropagation(); clearArchiveNewBadge(b.dataset.clearNew, b); };
    });
    $$('[data-lsort]', cont).forEach(th => {
      th.onclick = (e) => {
        if (e.target.closest('.col-resizer') || th.dataset.justResized === '1') return;
        const col = th.dataset.lsort;
        if (l.sortby === col) l.order = l.order === 'asc' ? 'desc' : 'asc';
        else { l.sortby = col; l.order = (col === 'date_added' || col === 'pages') ? 'desc' : 'asc'; }
        l.page = 1; persistLrrFilters(); pushUrl(buildLrrUrl()); loadLrrSearch();
      };
    });
    $$('[data-lrr-read]', cont).forEach(el => {
      el.onclick = () => openLrrReader(el.dataset.lrrRead, 0);
      el.onauxclick = (e) => {
        if (e.button === 1) {
          e.preventDefault();
          window.open(`/library/reader/${encodeURIComponent(el.dataset.lrrRead)}?page=0`, '_blank');
        }
      };
    });
    $$('[data-toggle-lrr-tags]', cont).forEach(btn => {
      btn.onclick = (e) => {
        e.stopPropagation();
        const td = btn.closest('td');
        if (!td) return;
        const extra = td.querySelector('.extra-tags');
        const expanded = !td.classList.contains('tags-expanded');
        td.classList.toggle('tags-expanded', expanded);
        if (extra) extra.classList.toggle('hidden', !expanded);
        btn.textContent = expanded ? '접기' : '...';
        btn.title = expanded ? '태그 접기' : '태그 전체 보기';
        if (expanded) {
          const htb = $('#hover-tags-box');
          if (htb) htb.classList.add('hidden');
        }
      };
    });
    $$('[data-toggle-lrr-grid-tags]', cont).forEach(btn => {
      btn.onclick = (e) => {
        e.stopPropagation();
        const wrap = btn.closest('.lrr-grid-tags');
        const extra = wrap?.querySelector('.extra-tags');
        if (!extra) return;
        const expanded = extra.classList.toggle('hidden') === false;
        btn.textContent = expanded ? '접기' : '...';
      };
    });
    $$('[data-ltag]', cont).forEach(el => {
      el.onclick = () => applyLrrTagFilter(el.dataset.ltag);
    });
    $$('[data-lrr-edit]', cont).forEach(el => {
      el.onclick = (e) => { e.stopPropagation(); openLrrEditModal(el.dataset.lrrEdit); };
    });

    const ht = $('#hover-thumb');
    const htImg = $('img', ht);
    $$('[data-hover-arcid]', cont).forEach(el => {
      el.onmouseenter = (e) => {
        htImg.src = `/api/archives/${encodeURIComponent(el.dataset.hoverArcid)}/thumbnail`;
        ht.classList.remove('hidden');
        positionHoverThumb(e, ht);
      };
      el.onmousemove = (e) => positionHoverThumb(e, ht);
      el.onmouseleave = () => ht.classList.add('hidden');
    });

    // Fixed interactive structured tags box on desktop hover
    ensureHoverTagsBoxEvents();
    const htb = $('#hover-tags-box');
    $$('[data-hover-tags-arcid]', cont).forEach(el => {
      el.onmouseenter = () => {
        cancelHoverTagsHide();
        const arc = itemMap.get(el.dataset.hoverTagsArcid);
        if (!arc) return;
        const html = buildLrrTagsTooltipHtml(arc);
        if (!html) return;
        htb.innerHTML = html;
        htb.classList.remove('hidden');
        positionHoverBoxForCell(el, htb);
      };
      el.onmouseleave = () => scheduleHoverTagsHide();
    });

    const onPage = (p) => { l.page = p; pushUrl(buildLrrUrl()); loadLrrSearch(); window.scrollTo({ top: 0, behavior: 'smooth' }); };
    renderPagination($('#lrr-pagination-top'), l.page, totalPages, onPage);
    renderPagination($('#lrr-pagination-bottom'), l.page, totalPages, onPage);
  } catch (err) {
    cont.innerHTML = `<div class="section-card form-error">${esc(err.message)}</div>`;
  }
}

function initLrrTableResizers(table, colW, cont) {
  if (!table) return;
  const ths = $$('thead th', table);
  ths.forEach((th, idx) => {
    const handle = $('.col-resizer', th);
    if (!handle) return;
    handle.onmousedown = (e) => {
      e.preventDefault();
      e.stopPropagation();
      const nextTh = ths[idx + 1];
      if (!nextTh) return;
      const tableW = table.getBoundingClientRect().width || 1000;
      const startX = e.clientX;
      const startW = th.getBoundingClientRect().width;
      const nextStartW = nextTh.getBoundingClientRect().width;
      const curKey = th.dataset.colKey;
      const nextKey = nextTh.dataset.colKey;
      handle.classList.add('resizing');
      const onMove = (me) => {
        const dx = me.clientX - startX;
        const minPx = 56;
        const clampedDx = Math.max(minPx - startW, Math.min(nextStartW - minPx, dx));
        const newCurPct = ((startW + clampedDx) / tableW) * 100;
        const newNextPct = ((nextStartW - clampedDx) / tableW) * 100;
        th.style.width = `${newCurPct.toFixed(2)}%`;
        nextTh.style.width = `${newNextPct.toFixed(2)}%`;
        if (curKey) colW[curKey] = Number(newCurPct.toFixed(2));
        if (nextKey) colW[nextKey] = Number(newNextPct.toFixed(2));
      };
      const onUp = () => {
        handle.classList.remove('resizing');
        document.removeEventListener('mousemove', onMove);
        document.removeEventListener('mouseup', onUp);
        th.dataset.justResized = '1';
        setTimeout(() => { delete th.dataset.justResized; }, 120);
        localStorage.setItem(LS_KEYS.LRR_COL_WIDTHS, JSON.stringify(colW));
        updateLrrTagMoreButtons(cont);
      };
      document.addEventListener('mousemove', onMove);
      document.addEventListener('mouseup', onUp);
    };
  });
}

function buildLrrTagsTooltipHtml(arc) {
  const groups = {
    Artist: [],
    Character: [],
    'Date Added': [],
    Group: [],
    Language: [],
    Other: [],
    Pages: [],
    Parody: [],
    Source: [],
    Type: [],
  };
  const parts = (arc.tags || '').split(',').map(x => x.trim()).filter(Boolean);
  for (const p of parts) {
    const idx = p.indexOf(':');
    if (idx > 0 && !p.startsWith('http://') && !p.startsWith('https://')) {
      const ns = p.slice(0, idx).trim().toLowerCase();
      const val = p.slice(idx + 1).trim();
      if (!val) continue;
      if (ns === 'artist') groups.Artist.push({ label: val, query: `artist:${val}`, cls: 'artist' });
      else if (ns === 'character') groups.Character.push({ label: val, query: `character:${val}`, cls: '' });
      else if (ns === 'date_added') groups['Date Added'].push({ label: fmtKoreanDotDate(val) || val, query: '' });
      else if (ns === 'group') groups.Group.push({ label: val, query: `group:${val}`, cls: 'artist' });
      else if (ns === 'language') groups.Language.push({ label: val, query: `language:${val}`, cls: '' });
      else if (ns === 'pages') groups.Pages.push({ label: val, query: '' });
      else if (ns === 'parody') groups.Parody.push({ label: val, query: `parody:${val}`, cls: 'parody' });
      else if (ns === 'source') groups.Source.push({ label: val, query: '', isLink: true });
      else if (ns === 'type') groups.Type.push({ label: val, query: `type:${val}`, cls: '' });
      else groups.Other.push({ label: p, query: p, cls: '' });
    } else {
      const l = p.toLowerCase();
      let cls = '';
      if (p.startsWith('♀') || l.startsWith('female:')) cls = 'female';
      else if (p.startsWith('♂') || l.startsWith('male:')) cls = 'male';
      groups.Other.push({ label: p, query: p, cls });
    }
  }
  if (!groups['Date Added'].length && arc.date_added) {
    groups['Date Added'].push({ label: fmtKoreanDotDate(arc.date_added), query: '' });
  }
  if (!groups.Pages.length && arc.pagecount) {
    groups.Pages.push({ label: String(arc.pagecount).padStart(4, '0'), query: '' });
  }
  if (!groups.Source.length && arc.gallery_id) {
    groups.Source.push({ label: `https://hitomi.la/galleries/${arc.gallery_id}.html`, query: '', isLink: true });
  }
  const renderVal = (item) => {
    if (item.query) {
      return `<button type="button" class="hover-tag-chip ${item.cls || ''}" data-ltag="${esc(item.query)}" title="클릭하여 '${esc(item.query)}' 검색">${esc(item.label)}</button>`;
    }
    if (item.isLink) {
      const href = /^https?:\/\//i.test(item.label) ? item.label : `https://${item.label}`;
      return `<a class="hover-tag-link" href="${esc(href)}" target="_blank" rel="noopener">${esc(item.label)}</a>`;
    }
    return `<span>${esc(item.label)}</span>`;
  };
  const rows = Object.entries(groups)
    .filter(([, vals]) => vals.length > 0)
    .map(([k, vals]) => `<div class="hover-tags-k">${esc(k)}:</div><div class="hover-tags-v">${vals.map(renderVal).join(' ')}</div>`);
  if (!rows.length) return '';
  return `<div class="hover-tags-grid">${rows.join('')}</div>`;
}

function positionHoverThumb(e, el) {
  const x = Math.min(window.innerWidth - 240, e.clientX + 18);
  const y = Math.min(window.innerHeight - 320, Math.max(10, e.clientY - 40));
  el.style.left = `${x}px`;
  el.style.top = `${y}px`;
}

function positionHoverBoxForCell(cellEl, boxEl) {
  const cellRect = cellEl.getBoundingClientRect();
  const boxRect = boxEl.getBoundingClientRect();
  const w = boxRect.width || 410;
  const h = boxRect.height || 240;

  let x = cellRect.left;
  if (x + w + 12 > window.innerWidth) {
    x = Math.max(12, window.innerWidth - w - 12);
  }
  let y = cellRect.bottom + 2;
  if (y + h + 12 > window.innerHeight) {
    const aboveY = cellRect.top - h - 2;
    if (aboveY >= 12) y = aboveY;
    else y = Math.max(12, window.innerHeight - h - 12);
  }
  boxEl.style.left = `${Math.round(x)}px`;
  boxEl.style.top = `${Math.round(y)}px`;
}

export async function openLrrEditModal(arcid) {
  const body = $('#lrr-edit-body');
  $('#lrr-edit-modal').classList.remove('hidden');
  body.innerHTML = `<div class="muted">불러오는 중...</div>`;
  try {
    const m = await api(`/api/archives/${encodeURIComponent(arcid)}/metadata`);
    body.innerHTML = `
      <form id="lrr-edit-form" class="form-stack">
        <div class="muted small">ID: <code>${esc(m.arcid)}</code> · 파일: ${esc(m.filename)}</div>
        <label class="field"><span>제목</span><input type="text" id="le-title" value="${esc(m.title)}" /></label>
        <label class="field"><span>태그 (쉼표 구분)</span><textarea id="le-tags" rows="4">${esc(m.tags)}</textarea></label>
        <label class="field"><span>요약</span><textarea id="le-summary" rows="2">${esc(m.summary)}</textarea></label>
        <div class="btn-group">
          <button type="submit" class="btn btn-primary">저장</button>
          ${m.isnew ? '<button type="button" class="btn btn-tonal" id="le-clear-new">NEW 태그 해제</button>' : ''}
          <button type="button" class="btn btn-outline" id="le-download">ZIP 다운로드</button>
          <button type="button" class="btn btn-danger" id="le-delete">아카이브 삭제</button>
        </div>
      </form>
    `;
    const clearNewBtn = $('#le-clear-new', body);
    if (clearNewBtn) {
      clearNewBtn.onclick = async () => {
        await api(`/api/archives/${encodeURIComponent(arcid)}/isnew`, { method: 'DELETE' });
        clearNewBtn.remove();
        toast('NEW 태그를 해제했습니다.');
        loadLrrSearch();
      };
    }
    $('#lrr-edit-form', body).onsubmit = async (e) => {
      e.preventDefault();
      await api(`/api/archives/${encodeURIComponent(arcid)}/metadata`, {
        method: 'PUT',
        body: {
          title: $('#le-title', body).value,
          tags: $('#le-tags', body).value,
          summary: $('#le-summary', body).value,
        },
      });
      toast('메타데이터를 저장했습니다.');
      $('#lrr-edit-modal').classList.add('hidden');
      loadLrrSearch();
    };
    $('#le-download', body).onclick = () => { window.location.href = `/api/archives/${encodeURIComponent(arcid)}/download`; };
    $('#le-delete', body).onclick = async () => {
      if (!confirm('DB와 디스크의 ZIP 파일을 함께 삭제할까요?')) return;
      await api(`/api/archives/${encodeURIComponent(arcid)}?delete_file=1`, { method: 'DELETE' });
      toast('삭제되었습니다.');
      $('#lrr-edit-modal').classList.add('hidden');
      loadLrrSearch();
    };
  } catch (err) { body.innerHTML = `<div class="form-error">${esc(err.message)}</div>`; }
}

export async function openLrrCategoryModal() {
  const body = $('#lrr-cat-body');
  $('#lrr-cat-modal').classList.remove('hidden');
  async function render() {
    const cats = await api('/api/categories');
    state.lrr.categories = cats || [];
    body.innerHTML = `
      <form id="lc-add-form" class="form-stack mb-2">
        <input type="text" id="lc-name" placeholder="카테고리 이름 (예: 순애)" required />
        <input type="text" id="lc-search" placeholder="동적 검색어 (예: ♀ 순애, 교복)" />
        <button type="submit" class="btn btn-primary btn-sm">카테고리 추가</button>
      </form>
      <hr class="divider" />
      <div class="logs-list">${(cats || []).filter(c => c.id !== 'SET_0000000000' && c.id !== 'CAT_FAVORITES').map(c => `
        <div class="log-item">
          <div><strong>${esc(c.name)}</strong><div class="muted small">검색식: ${esc(c.search || '(수동)')}</div></div>
          <button class="btn btn-danger btn-sm" data-lc-del="${esc(c.id)}">삭제</button>
        </div>
      `).join('') || `<div class="muted small">등록된 카테고리가 없습니다.</div>`}</div>
    `;
    $('#lc-add-form', body).onsubmit = async (e) => {
      e.preventDefault();
      await api('/api/categories', {
        method: 'POST',
        body: { name: $('#lc-name', body).value.trim(), search: $('#lc-search', body).value.trim() },
      });
      toast('카테고리를 추가했습니다.');
      renderLrrCategories();
      render();
    };
    $$('[data-lc-del]', body).forEach(b => {
      b.onclick = async () => {
        await api(`/api/categories/${encodeURIComponent(b.dataset.lcDel)}`, { method: 'DELETE' });
        renderLrrCategories();
        render();
      };
    });
  }
  render();
}

export async function runCollectUntagged(btn) {
  if (btn) btn.disabled = true;
  toast('태그 없는 아카이브 태그 수집을 시작합니다...');
  try {
    const r = await api('/api/lrr/collect-untagged', { method: 'POST' });
    toast(`태그 수집 완료: 대상 ${r.total_untagged}건 중 ${r.updated}건 업데이트 (건너뜀 ${r.skipped}, 실패 ${r.failed})`);
    if (state.tab === 'library') loadLrrSearch();
  } catch (err) {
    toast(err.message, 'err');
  } finally {
    if (btn) btn.disabled = false;
  }
}

export function bindLibraryEvents() {
  $('#lrr-search-btn').onclick = () => {
    state.lrr.filter = $('#lrr-search-input').value.trim();
    state.lrr.page = 1;
    persistLrrFilters();
    pushUrl(buildLrrUrl());
    loadLrrSearch();
  };
  $('#lrr-search-input').onkeydown = (e) => { if (e.key === 'Enter') $('#lrr-search-btn').click(); };
  $('#lrr-reset-btn').onclick = () => {
    state.lrr.filter = ''; state.lrr.category = ''; state.lrr.newonly = false; state.lrr.untaggedonly = false; state.lrr.page = 1;
    $('#lrr-search-input').value = '';
    renderLrrCategories();
    persistLrrFilters();
    pushUrl(buildLrrUrl());
    loadLrrSearch();
  };
  $('#lrr-cat-manage-btn').onclick = openLrrCategoryModal;
  $('#lrr-continue-toggle').onclick = (e) => {
    if (e.target.closest('#lrr-carousel-mode') || e.target.closest('#lrr-carousel-refresh')) return;
    state.lrr.continueOpen = !state.lrr.continueOpen;
    localStorage.setItem(LS_KEYS.LRR_CONTINUE_OPEN, state.lrr.continueOpen ? '1' : '0');
    const wrap = $('#lrr-continue-wrap');
    if (wrap) wrap.classList.toggle('hidden', !state.lrr.continueOpen);
    else $('#lrr-continue-strip').classList.toggle('hidden', !state.lrr.continueOpen);
    $('#lrr-continue-arrow').textContent = state.lrr.continueOpen ? '▼' : '▶';
    if (state.lrr.continueOpen) requestAnimationFrame(updateCarouselNavButtons);
  };
  $('#lrr-carousel-mode').onchange = (e) => {
    state.lrr.carouselMode = e.target.value;
    localStorage.setItem(LS_KEYS.LRR_CAROUSEL_MODE, state.lrr.carouselMode);
    state.lrr.continueOpen = true;
    localStorage.setItem(LS_KEYS.LRR_CONTINUE_OPEN, '1');
    persistLrrFilters();
    loadLrrContinue();
  };
  $('#lrr-carousel-refresh').onclick = (e) => {
    e.stopPropagation();
    loadLrrContinue();
  };

  const strip = $('#lrr-continue-strip');
  const prevBtn = $('#lrr-carousel-prev');
  const nextBtn = $('#lrr-carousel-next');
  if (strip && prevBtn && nextBtn) {
    const scrollStep = (dir) => {
      const amt = Math.max(260, Math.round(strip.clientWidth * 0.8));
      strip.scrollBy({ left: dir * amt, behavior: 'smooth' });
    };
    prevBtn.onclick = () => scrollStep(-1);
    nextBtn.onclick = () => scrollStep(1);
    strip.addEventListener('scroll', updateCarouselNavButtons, { passive: true });
    strip.addEventListener('wheel', (we) => {
      if (Math.abs(we.deltaY) > Math.abs(we.deltaX) && strip.scrollWidth > strip.clientWidth) {
        we.preventDefault();
        strip.scrollLeft += we.deltaY;
      }
    }, { passive: false });
    window.addEventListener('resize', () => {
      if (state.tab === 'library') {
        updateCarouselNavButtons();
        updateLrrTagMoreButtons($('#lrr-results'));
      }
    });
  }

  $('#lrr-per-page').onchange = (e) => { state.lrr.per_page = Number(e.target.value); state.lrr.page = 1; persistLrrFilters(); loadLrrSearch(); };
  $('#lrr-view-select').onchange = (e) => {
    state.lrr.view = e.target.value;
    localStorage.setItem(LS_KEYS.LRR_VIEW, state.lrr.view);
    if ($('#lrr-cols-select')) $('#lrr-cols-select').classList.toggle('hidden', state.lrr.view !== 'grid');
    persistLrrFilters();
    loadLrrSearch();
  };
  $('#lrr-cols-select').onchange = (e) => {
    const v = Number(e.target.value);
    state.lrr.gridCols = [1, 2, 3, 4, 5, 6, 8].includes(v) ? v : 6;
    localStorage.setItem(LS_KEYS.LRR_GRID_COLS, String(state.lrr.gridCols));
    persistLrrFilters();
    const g = $('#lrr-results .gallery-list.grid-mode');
    if (g) {
      g.classList.remove('cols-1', 'cols-2', 'cols-3', 'cols-4', 'cols-5', 'cols-6', 'cols-8');
      g.classList.add(`cols-${state.lrr.gridCols}`);
    }
  };
  if ($('#lrr-collect-untagged-btn')) $('#lrr-collect-untagged-btn').onclick = () => runCollectUntagged($('#lrr-collect-untagged-btn'));
  if ($('#lrr-clear-new-btn')) {
    $('#lrr-clear-new-btn').onclick = async () => {
      if (!confirm('모든 아카이브의 NEW 표시를 해제할까요?')) return;
      try {
        const r = await api('/api/lrr/clear-all-new', { method: 'DELETE' });
        toast(r.cleared ? `NEW 표시 ${r.cleared}건을 해제했습니다.` : '해제할 NEW 항목이 없습니다.');
        loadLrrSearch();
        loadLrrContinue();
      } catch (err) { toast(err.message, 'err'); }
    };
  }
  $('#lrr-rescan-btn').onclick = async () => {
    toast('라이브러리 스캔 중...');
    const r = await api('/api/lrr/rescan', { method: 'POST' });
    toast(`완료 (+${r.lrr.added}, -${r.lrr.removed}, 총 ${r.lrr.total})`);
    loadLrrSearch();
  };
}
