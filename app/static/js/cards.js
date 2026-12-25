import { state } from './state.js';
import {
  $,
  $$,
  api,
  copyText,
  esc,
  persistSearchFilters,
  syncAdvInputsFromState,
  toast,
  triggerDownload,
} from './api.js';
import { buildHomeUrl, getRouteHandlers, pushUrl, switchTab } from './router.js';

export function renderTagChip(tagObj, translate = true) {
  const cls = tagObj.namespace === 'female' ? 'female' : (tagObj.namespace === 'male' ? 'male' : '');
  const prefix = tagObj.namespace === 'female' ? '♀ ' : (tagObj.namespace === 'male' ? '♂ ' : '');
  const label = (translate && tagObj.ko) ? `${prefix}${tagObj.ko}` : `${prefix}${tagObj.tag}`;
  return `<button class="tag-chip ${cls}" data-tag-q="${esc(tagObj.full)}" title="${esc(tagObj.full)}">${esc(label)}</button>`;
}

export function renderPagination(el, page, totalPages, onPage) {
  if (!el) return;
  if (totalPages <= 1) { el.innerHTML = ''; return; }
  const btns = [];
  const add = (label, p, disabled = false, active = false) => {
    btns.push(`<button class="page-btn ${active ? 'active' : ''}" data-p="${p}" ${disabled ? 'disabled' : ''}>${label}</button>`);
  };
  add('«', 1, page <= 1);
  add('‹', Math.max(1, page - 1), page <= 1);
  const windowSize = 5;
  let start = Math.max(1, page - 2);
  let end = Math.min(totalPages, start + windowSize - 1);
  if (end - start + 1 < windowSize) {
    start = Math.max(1, end - windowSize + 1);
  }
  for (let i = start; i <= end; i++) add(String(i), i, false, i === page);
  add('›', Math.min(totalPages, page + 1), page >= totalPages);
  add('»', totalPages, page >= totalPages);
  el.innerHTML = btns.join('');
  $$('.page-btn', el).forEach(b => { b.onclick = () => { const p = Number(b.dataset.p); if (p && p !== page) onPage(p); }; });
}

export function renderGalleryList(container, items, opts = {}) {
  const showPreview = opts.showPreview !== false;
  const showTags = opts.showTags !== false;
  const translateTags = opts.translateTags !== false;
  if (!items.length) {
    container.innerHTML = `<div class="section-card muted" style="text-align:center;padding:34px;">표시할 작품이 없습니다.</div>`;
    return;
  }
  if (state.viewMode === 'grid') {
    container.innerHTML = items.map(g => {
      const isActiveDl = g.download_status === 'downloading' || g.download_status === 'queued';
      const isDimmed = !!(g.is_owned || g.is_staged || isActiveDl || g.download_status === 'completed');
      const readHref = (g.is_owned && g.owned_arcid) ? `/library/reader/${encodeURIComponent(g.owned_arcid)}?page=0` : `/reader/${g.id}?page=0`;
      const badges = [];
      if (g.is_owned) badges.push(`<span class="badge badge-owned">보유중</span>`);
      if (g.is_staged) badges.push(`<span class="badge badge-staged">대기중</span>`);
      else if (isActiveDl) badges.push(`<span class="badge badge-dl">다운중</span>`);
      return `
      <article class="gallery-grid-card ${isDimmed ? 'is-dimmed' : ''}" data-gid="${g.id}" data-owned-arcid="${esc(g.owned_arcid || '')}">
        ${showPreview ? `<a class="grid-cover-wrap" href="/gallery/${g.id}" target="_blank" rel="noopener"><img loading="lazy" src="${esc(g.cover_url)}" alt="" /><div class="card-cover-badges">${badges.join('')}</div></a>` : ''}
        <div class="grid-body">
          <a class="grid-title" href="/gallery/${g.id}" target="_blank" rel="noopener">${esc(g.title)}</a>
          <div class="card-artist">${esc((g.artists || []).join(', ') || (g.groups || []).join(', ') || '-')}</div>
          <div class="muted small">${esc(g.type)} · ${g.page_count}p</div>
          <div class="grid-actions">
            <a class="btn btn-primary btn-xs" href="${readHref}" target="_blank" rel="noopener" title="${g.owned_arcid ? '로컬 라이브러리에서 읽기' : '온라인 읽기'}">읽기</a>
            <button class="btn btn-outline btn-xs" data-quick-preview="${g.id}" title="가로 미리보기">미리보기</button>
            <button class="btn btn-tonal btn-xs" data-dl="${g.id}">${g.is_owned ? '재다운' : '다운'}</button>
            <button class="icon-btn sm" data-fav="${g.id}" data-fav-on="${g.is_favorite ? 1 : 0}">${g.is_favorite ? '★' : '☆'}</button>
          </div>
        </div>
      </article>`;
    }).join('');
  } else {
    container.innerHTML = items.map(g => {
      const isActiveDl = g.download_status === 'downloading' || g.download_status === 'queued';
      const isDimmed = !!(g.is_owned || g.is_staged || isActiveDl || g.download_status === 'completed');
      const readHref = (g.is_owned && g.owned_arcid) ? `/library/reader/${encodeURIComponent(g.owned_arcid)}?page=0` : `/reader/${g.id}?page=0`;
      const badges = [];
      if (g.is_owned) badges.push(`<span class="badge badge-owned">보유중</span>`);
      if (g.is_staged) badges.push(`<span class="badge badge-staged">스테이징</span>`);
      else if (isActiveDl) badges.push(`<span class="badge badge-dl">다운중</span>`);
      const allTags = g.tags || [];
      let tagsHtml = '';
      if (showTags) {
        if (allTags.length > 8) {
          const visibleHtml = allTags.slice(0, 8).map(t => renderTagChip(t, translateTags)).join('');
          const extraHtml = allTags.slice(8).map(t => renderTagChip(t, translateTags)).join('');
          tagsHtml = `${visibleHtml}<span class="extra-tags hidden">${extraHtml}</span><button type="button" class="tag-chip tag-more-btn" data-toggle-tags title="태그 전체 보기 (${allTags.length}개)">...</button>`;
        } else {
          tagsHtml = allTags.map(t => renderTagChip(t, translateTags)).join('');
        }
      }
      return `
      <article class="gallery-card ${isDimmed ? 'is-dimmed' : ''}" data-gid="${g.id}" data-owned-arcid="${esc(g.owned_arcid || '')}">
        ${showPreview ? `<a class="card-cover-wrap" href="/gallery/${g.id}" target="_blank" rel="noopener"><img loading="lazy" src="${esc(g.cover_url)}" alt="" /><div class="card-cover-badges">${badges.join('')}</div></a>` : ''}
        <div class="card-body">
          <h3 class="card-title"><a href="/gallery/${g.id}" target="_blank" rel="noopener">${esc(g.title)}</a></h3>
          <div class="card-artist">
            ${(g.artists || []).length ? g.artists.map(a => `<span style="cursor:pointer;text-decoration:underline dotted;" data-artist-q="${esc(a)}">${esc(a)}</span>`).join(', ') : ((g.groups || []).join(', ') || '작가 정보 없음')}
          </div>
          <div class="card-meta">
            <span class="badge badge-type">${esc(g.type)}</span>
            ${g.language ? `<span class="badge badge-lang">${esc(g.language)}</span>` : ''}
            <span class="badge badge-lang">${g.page_count}p</span>
            ${!showPreview ? badges.join('') : ''}
            <span class="muted small">#${g.id}</span>
          </div>
          ${showTags ? `<div class="card-tags">${tagsHtml}</div>` : ''}
          <div class="card-actions">
            <a class="btn btn-primary btn-sm" href="${readHref}" target="_blank" rel="noopener" title="${g.owned_arcid ? '로컬 라이브러리에서 읽기' : '온라인 읽기'}">${g.owned_arcid ? '로컬 읽기' : '바로 읽기'}</a>
            <button class="btn btn-outline btn-sm" data-quick-preview="${g.id}">미리보기</button>
            <button class="btn btn-tonal btn-sm" data-dl="${g.id}">${g.is_owned ? '강제 다운' : 'NAS 다운'}</button>
            <button class="btn btn-outline btn-sm" data-fav="${g.id}" data-fav-on="${g.is_favorite ? 1 : 0}">${g.is_favorite ? '★ 즐겨찾기' : '☆ 즐겨찾기'}</button>
            <button class="btn btn-outline btn-sm" data-rl="${g.id}" data-rl-on="${g.is_read_later ? 1 : 0}">${g.is_read_later ? '보관됨' : '나중에'}</button>
          </div>
        </div>
      </article>`;
    }).join('');
  }
  bindGalleryCardEvents(container);
}

export function bindGalleryCardEvents(container) {
  const handlers = getRouteHandlers();
  $$('[data-toggle-tags]', container).forEach(btn => {
    btn.onclick = (e) => {
      e.stopPropagation();
      const extra = btn.previousElementSibling;
      if (!extra || !extra.classList.contains('extra-tags')) return;
      const expanded = extra.classList.toggle('hidden') === false;
      btn.textContent = expanded ? '접기' : '...';
      btn.title = expanded ? '태그 접기' : '태그 전체 보기';
    };
  });
  $$('[data-open-detail]', container).forEach(el => { el.onclick = () => openDetail(Number(el.dataset.openDetail)); });
  $$('[data-tag-q]', container).forEach(el => {
    el.onclick = (e) => {
      e.stopPropagation();
      const t = el.dataset.tagQ;
      const cur = state.adv.tags ? state.adv.tags.split(',').map(x => x.trim()).filter(Boolean) : [];
      if (!cur.includes(t)) cur.push(t);
      state.adv.tags = cur.join(', ');
      syncAdvInputsFromState();
      persistSearchFilters();
      closeDetail(true);
      switchTab('home', true);
      handlers.loadHome(1, true);
    };
  });
  $$('[data-artist-q]', container).forEach(el => {
    el.onclick = (e) => {
      e.stopPropagation();
      state.adv.artist = el.dataset.artistQ;
      syncAdvInputsFromState();
      persistSearchFilters();
      closeDetail(true);
      switchTab('home', true);
      handlers.loadHome(1, true);
    };
  });
  $$('[data-read]', container).forEach(el => {
    el.onclick = (e) => {
      e.stopPropagation();
      window.open(`/reader/${Number(el.dataset.read)}?page=0`, '_blank');
    };
  });
  $$('[data-dl]', container).forEach(el => {
    el.onclick = async (e) => { e.stopPropagation(); await triggerDownload(Number(el.dataset.dl), el.textContent.includes('강제')); };
  });
  $$('[data-fav]', container).forEach(el => {
    el.onclick = async (e) => {
      e.stopPropagation();
      const gid = Number(el.dataset.fav);
      const on = el.dataset.favOn === '1';
      try {
        if (on) await api(`/api/favorites/${gid}`, { method: 'DELETE' });
        else await api('/api/favorites', { method: 'POST', body: { gallery_id: gid } });
        el.dataset.favOn = on ? '0' : '1';
        el.textContent = el.classList.contains('icon-btn') ? (on ? '☆' : '★') : (on ? '☆ 즐겨찾기' : '★ 즐겨찾기');
        toast(on ? '즐겨찾기에서 제거했습니다.' : '즐겨찾기에 추가했습니다.');
        if (on && container.id === 'favorites-results') {
          const card = el.closest('[data-gid]');
          if (card) card.remove();
          const prevRow = container.querySelector(`.quick-preview-row[data-preview-gid="${gid}"]`);
          if (prevRow) prevRow.remove();
          handlers.loadFavorites(state.favPage);
        }
      } catch (err) { toast(err.message, 'err'); }
    };
  });
  $$('[data-rl]', container).forEach(el => {
    el.onclick = async (e) => {
      e.stopPropagation();
      const gid = Number(el.dataset.rl);
      const on = el.dataset.rlOn === '1';
      try {
        if (on) await api(`/api/read-later/${gid}`, { method: 'DELETE' });
        else await api('/api/read-later', { method: 'POST', body: { gallery_id: gid } });
        el.dataset.rlOn = on ? '0' : '1';
        el.textContent = on ? '나중에' : '보관됨';
      } catch (err) { toast(err.message, 'err'); }
    };
  });
  $$('[data-quick-preview]', container).forEach(el => {
    el.onclick = (e) => {
      e.stopPropagation();
      const gid = Number(el.dataset.quickPreview);
      const card = el.closest('[data-gid]');
      if (card) toggleInlinePreview(container, card, gid);
    };
  });
}

export async function toggleInlinePreview(container, cardEl, gid) {
  const existing = container.querySelector('.quick-preview-row');
  const wasSame = existing && Number(existing.dataset.previewGid) === gid;
  if (existing) existing.remove();
  if (wasSame) {
    state.openPreviewGid = null;
    return;
  }
  state.openPreviewGid = gid;
  const row = document.createElement('div');
  row.className = 'quick-preview-row';
  row.dataset.previewGid = String(gid);
  row.innerHTML = `<div class="muted small" style="padding:14px;text-align:center;">#${gid} 미리보기 불러오는 중...</div>`;

  const cards = Array.from(container.children).filter(el => el.matches('[data-gid]'));
  const cardTop = cardEl.getBoundingClientRect().top;
  let anchor = cardEl;
  const idx = cards.indexOf(cardEl);
  if (idx >= 0) {
    for (let i = idx + 1; i < cards.length; i++) {
      if (Math.abs(cards[i].getBoundingClientRect().top - cardTop) < 12) anchor = cards[i];
      else break;
    }
  }
  anchor.insertAdjacentElement('afterend', row);

  const ownedArcid = cardEl.dataset.ownedArcid || '';

  const renderPreviewContent = (g, showAll = false) => {
    const pages = g.pages || [];
    const visible = showAll ? pages : pages.slice(0, 30);
    const remain = pages.length - visible.length;
    const arcid = g.owned_arcid || ownedArcid;
    const readerBase = arcid ? `/library/reader/${encodeURIComponent(arcid)}` : `/reader/${g.id}`;
    row.innerHTML = `
      <div class="quick-preview-head">
        <div class="quick-preview-title" title="${esc(g.title)}">${esc(g.title)} <span class="muted small">(${pages.length}p${arcid ? ' · 로컬 ZIP' : ''})</span></div>
        <div class="btn-group">
          <a class="btn btn-primary btn-xs" href="${readerBase}?page=0" target="_blank" rel="noopener">${arcid ? '로컬 읽기' : '바로 읽기'}</a>
          <a class="btn btn-outline btn-xs" href="/gallery/${g.id}" target="_blank" rel="noopener">상세 보기</a>
          <button type="button" class="btn btn-outline btn-xs" data-qp-close>✕ 닫기</button>
        </div>
      </div>
      <div class="quick-preview-strip">
        ${visible.map(p => `<a class="quick-preview-item" href="${readerBase}?page=${p.index}" target="_blank" rel="noopener"><img loading="lazy" src="${esc(p.thumb_url)}" alt="" /><span>${p.index + 1}</span></a>`).join('')}
        ${remain > 0 ? `<button type="button" class="quick-preview-more" data-qp-all>+${remain}장<br/>전체 보기</button>` : ''}
      </div>
    `;
    const strip = $('.quick-preview-strip', row);
    if (strip) {
      strip.addEventListener('wheel', (we) => {
        if (Math.abs(we.deltaY) > Math.abs(we.deltaX) && strip.scrollWidth > strip.clientWidth) {
          we.preventDefault();
          strip.scrollLeft += we.deltaY;
        }
      }, { passive: false });
    }
    const closeBtn = $('[data-qp-close]', row);
    if (closeBtn) closeBtn.onclick = () => { row.remove(); state.openPreviewGid = null; };
    const moreBtn = $('[data-qp-all]', row);
    if (moreBtn) moreBtn.onclick = () => renderPreviewContent(g, true);
  };

  try {
    let g = state.previewCache.get(gid);
    if (!g) {
      g = await api(`/api/hitomi/gallery/${gid}`);
      if (state.previewCache.size > 40) {
        const firstKey = state.previewCache.keys().next().value;
        state.previewCache.delete(firstKey);
      }
      state.previewCache.set(gid, g);
    }
    if (!row.isConnected) return;
    renderPreviewContent(g, false);
  } catch (err) {
    if (row.isConnected) {
      row.innerHTML = `<div class="row-between"><span class="form-error">${esc(err.message)}</span><button type="button" class="btn btn-outline btn-xs" data-qp-close>닫기</button></div>`;
      const closeBtn = $('[data-qp-close]', row);
      if (closeBtn) closeBtn.onclick = () => { row.remove(); state.openPreviewGid = null; };
    }
  }
}

export async function openDetail(gid, fromRouter = false) {
  const handlers = getRouteHandlers();
  if (!fromRouter) pushUrl(`/gallery/${gid}`);
  const ov = $('#detail-overlay'), body = $('#detail-body');
  ov.classList.remove('hidden');
  document.body.style.overflow = 'hidden';
  $('#detail-id-label').textContent = `#${gid}`;
  $('#detail-copy-id-btn').onclick = () => copyText(String(gid), `품번 ${gid} 복사됨`);
  body.innerHTML = `<div class="muted" style="padding:40px;text-align:center;">불러오는 중...</div>`;

  try {
    const g = await api(`/api/hitomi/gallery/${gid}`);
    const rows = [];
    if (g.artists?.length) rows.push(['작가', g.artists.map(a => `<button class="tag-chip artist" data-d-artist="${esc(a)}">${esc(a)}</button>`).join('')]);
    if (g.groups?.length) rows.push(['그룹', g.groups.map(x => `<button class="tag-chip group" data-d-group="${esc(x)}">${esc(x)}</button>`).join('')]);
    if (g.series?.length) rows.push(['패러디', g.series.map(x => `<button class="tag-chip series" data-d-series="${esc(x)}">${esc(x)}</button>`).join('')]);
    if (g.characters?.length) rows.push(['캐릭터', g.characters.map(x => `<button class="tag-chip" data-d-char="${esc(x)}">${esc(x)}</button>`).join('')]);
    if (g.tags?.length) rows.push(['태그', g.tags.map(t => renderTagChip(t, state.adv.translate_tags)).join('')]);
    if (g.languages?.length) rows.push(['언어', g.languages.map(l => `<button class="tag-chip ${l.galleryid === g.id ? 'artist' : ''}" data-detail-gid="${l.galleryid}">${esc(l.localname || l.name)}</button>`).join('')]);

    body.innerHTML = `
      <div class="detail-hero">
        <img class="detail-cover" src="${esc(g.cover_url)}" alt="" data-open-page="0" />
        <div class="detail-info">
          <h1>${esc(g.title)}</h1>
          <div class="card-meta mb-2">
            <span class="badge badge-type">${esc(g.type)}</span>
            ${g.language ? `<span class="badge badge-lang">${esc(g.language)}</span>` : ''}
            <span class="badge badge-lang">${g.page_count}p</span>
            ${g.date ? `<span class="muted small">${esc(g.date)}</span>` : ''}
            ${g.is_owned ? `<span class="badge badge-owned">보유중${g.owned_arcid ? ' (로컬 ZIP)' : ''}</span>` : ''}
          </div>
          <div class="btn-group mb-2">
            <button class="btn btn-primary" data-open-page="0">${g.owned_arcid ? '로컬에서 읽기' : '바로 읽기'}</button>
            <button class="btn btn-tonal" id="detail-dl-btn">${g.is_owned ? '강제 다시 다운' : 'NAS 다운로드'}</button>
            <button class="btn btn-outline" id="detail-fav-btn">${g.is_favorite ? '★ 즐겨찾기 해제' : '☆ 즐겨찾기'}</button>
            <button class="btn btn-outline" id="detail-rl-btn">${g.is_read_later ? '보관 해제' : '나중에 보기'}</button>
          </div>
          <div class="detail-meta-table">${rows.map(([l, v]) => `<div class="detail-meta-row"><span class="detail-meta-label">${l}</span><div class="detail-meta-vals">${v}</div></div>`).join('')}</div>
        </div>
      </div>
      <h3 class="mt-2">미리보기 (${Math.min(60, (g.pages || []).length)} / ${(g.pages || []).length})</h3>
      <div class="detail-thumbs">${(g.pages || []).slice(0, 60).map(p => `<a class="detail-thumb-item" href="${g.owned_arcid ? `/library/reader/${encodeURIComponent(g.owned_arcid)}` : `/reader/${g.id}`}?page=${p.index}" target="_blank" rel="noopener"><img loading="lazy" src="${esc(p.thumb_url)}" alt="" /><span>${p.index + 1}</span></a>`).join('')}</div>
      ${(g.related_items || []).length ? `<h3 class="mt-2">관련 작품</h3><div class="detail-thumbs">${g.related_items.map(r => `<a class="detail-thumb-item" href="/gallery/${r.id}" target="_blank" rel="noopener" title="${esc(r.title)}"><img loading="lazy" src="${esc(r.cover_url)}" alt="" /><span>#${r.id}</span></a>`).join('')}</div>` : ''}
    `;
    const jump = (k, v) => { state.adv[k] = v; syncAdvInputsFromState(); closeDetail(true); switchTab('home', true); handlers.loadHome(1, true); };
    $$('[data-d-artist]', body).forEach(el => { el.onclick = () => jump('artist', el.dataset.dArtist); });
    $$('[data-d-group]', body).forEach(el => { el.onclick = () => jump('group', el.dataset.dGroup); });
    $$('[data-d-series]', body).forEach(el => { el.onclick = () => jump('series', el.dataset.dSeries); });
    $$('[data-d-char]', body).forEach(el => { el.onclick = () => jump('character', el.dataset.dChar); });
    $$('[data-tag-q]', body).forEach(el => {
      el.onclick = () => {
        const cur = state.adv.tags ? state.adv.tags.split(',').map(x => x.trim()).filter(Boolean) : [];
        if (!cur.includes(el.dataset.tagQ)) cur.push(el.dataset.tagQ);
        jump('tags', cur.join(', '));
      };
    });
    $$('[data-detail-gid]', body).forEach(el => { el.onclick = () => openDetail(Number(el.dataset.detailGid)); });
    $$('[data-open-page]', body).forEach(el => {
      const base = g.owned_arcid ? `/library/reader/${encodeURIComponent(g.owned_arcid)}` : `/reader/${g.id}`;
      el.onclick = () => window.open(`${base}?page=${Number(el.dataset.openPage)}`, '_blank');
    });
    $('#detail-dl-btn', body).onclick = () => triggerDownload(g.id, g.is_owned);
    $('#detail-fav-btn', body).onclick = async (e) => {
      if (g.is_favorite) await api(`/api/favorites/${g.id}`, { method: 'DELETE' });
      else await api('/api/favorites', { method: 'POST', body: { gallery_id: g.id } });
      g.is_favorite = !g.is_favorite; e.target.textContent = g.is_favorite ? '★ 즐겨찾기 해제' : '☆ 즐겨찾기';
    };
    $('#detail-rl-btn', body).onclick = async (e) => {
      if (g.is_read_later) await api(`/api/read-later/${g.id}`, { method: 'DELETE' });
      else await api('/api/read-later', { method: 'POST', body: { gallery_id: g.id } });
      g.is_read_later = !g.is_read_later; e.target.textContent = g.is_read_later ? '보관 해제' : '나중에 보기';
    };
  } catch (err) { body.innerHTML = `<div class="form-error mt-2">${esc(err.message)}</div>`; }
}

export function closeDetail(fromRouter = false) {
  $('#detail-overlay').classList.add('hidden');
  if (!state.reader.active) document.body.style.overflow = '';
  if (!fromRouter && window.location.pathname.startsWith('/gallery/')) pushUrl(buildHomeUrl());
}
