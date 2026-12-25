import { ALL_TYPES, DEFAULT_TYPES, LS_KEYS, state } from './state.js';
import {
  $,
  $$,
  api,
  esc,
  persistSearchFilters,
  syncAdvInputsFromState,
  toast,
  updateRangeVisual,
  updateViewModeUI,
} from './api.js';
import { buildHomeUrl, getRouteHandlers, pushUrl } from './router.js';
import { renderGalleryList, renderPagination } from './cards.js';

export function readAdvStateFromInputs() {
  const a = state.adv;
  a.title = $('#flt-title').value.trim();
  a.artist = $('#flt-artist').value.trim();
  a.group = $('#flt-group').value.trim();
  a.series = $('#flt-series').value.trim();
  a.character = $('#flt-character').value.trim();
  a.tags = $('#flt-tags').value.trim();
  a.lang = $('#filter-lang').value;
  a.sort = $('#filter-sort').value;
  a.owned = $('#filter-owned').value;
  a.min_id = $('#input-min-id').value.trim();
  a.max_id = $('#input-max-id').value.trim();
  a.show_preview = $('#opt-preview').checked;
  a.show_tags = $('#opt-tags').checked;
  a.translate_tags = $('#opt-translate').checked;
  a.exclude_webtoon = $('#opt-exclude-webtoon').checked;
  a.apply_default_exclude = $('#opt-default-exclude') ? $('#opt-default-exclude').checked : true;
  const src = $('input[name="data-source"]:checked');
  a.source = src ? src.value : 'normal';
}

export async function refreshIndexStatus() {
  try {
    const st = await api('/api/hitomi/index/status');
    const dot = $('#index-status-dot');
    const txt = $('#index-status-text');
    dot.className = 'status-dot ' + (st.running ? 'syncing' : st.ready ? 'ok' : '');
    if (st.running) {
      if (st.phase === 'bootstrapping') {
        txt.textContent = `기본 데이터 구축 중... ${st.done_files}/${st.total_files} 파일 (${st.imported_rows.toLocaleString()}건)`;
      } else {
        txt.textContent = `신규 작품 동기화 중... ${st.new_fetched}/${st.new_total}`;
      }
    } else if (st.ready) {
      const last = st.last_sync_at ? new Date(st.last_sync_at * 1000).toLocaleString('ko-KR') : '초기 데이터';
      txt.textContent = `로컬 인덱스 준비됨 · 기본 ${st.normal_count.toLocaleString()}건 / 삭제됨 ${st.forbidden_count.toLocaleString()}건 · 갱신: ${last}`;
    } else {
      txt.textContent = `로컬 인덱스 미구축 (원격 검색으로 동작 중)`;
    }
    if (st.max_id > 0 && st.max_id !== state.adv.max_bound) {
      state.adv.min_bound = st.min_id || 1;
      state.adv.max_bound = st.max_id;
      $('#range-min').min = String(state.adv.min_bound);
      $('#range-min').max = String(state.adv.max_bound);
      $('#range-max').min = String(state.adv.min_bound);
      $('#range-max').max = String(state.adv.max_bound);
      if (!state.adv.min_id) $('#range-min').value = String(state.adv.min_bound);
      if (!state.adv.max_id) $('#range-max').value = String(state.adv.max_bound);
      updateRangeVisual();
    }
    if (state.tab === 'settings') {
      $('#set-index-status-box').innerHTML = `
        <div>상태: <strong>${st.running ? st.phase : (st.ready ? '정상 (로컬 검색)' : '미구축')}</strong></div>
        <div>기본 데이터: <strong>${st.normal_count.toLocaleString()}</strong>건 / 삭제된 데이터: <strong>${st.forbidden_count.toLocaleString()}</strong>건</div>
        <div>품번 범위: ${st.min_id.toLocaleString()} ~ ${st.max_id.toLocaleString()}</div>
        <div>마지막 자동 갱신: ${st.last_sync_at ? new Date(st.last_sync_at * 1000).toLocaleString('ko-KR') : '-'}</div>
        ${st.error ? `<div class="badge badge-danger">${esc(st.error)}</div>` : ''}
      `;
    }
  } catch (_) {}
}

export async function loadHome(page = 1, updateUrl = false) {
  state.adv.page = page;
  if (updateUrl) pushUrl(buildHomeUrl());
  const cont = $('#home-results');
  cont.innerHTML = `<div class="section-card muted" style="text-align:center;padding:34px;">불러오는 중...</div>`;

  const a = state.adv;
  const params = new URLSearchParams({
    source: a.source,
    lang: a.lang,
    sort: a.sort,
    owned: a.owned,
    page: String(page),
    per_page: '24',
    exclude_webtoon: a.exclude_webtoon ? '1' : '0',
    apply_default_exclude: a.apply_default_exclude !== false ? '1' : '0',
  });
  if (a.min_id) params.set('min_id', a.min_id);
  if (a.max_id) params.set('max_id', a.max_id);
  if (a.types.size > 0 && a.types.size < ALL_TYPES.length) params.set('types', Array.from(a.types).join(','));
  for (const k of ['title', 'artist', 'group', 'series', 'character', 'tags']) {
    if (a[k]) params.set(k, a[k]);
  }
  try {
    const data = await api(`/api/hitomi/search?${params}`);
    const badgeTxt = data.index_ready ? '로컬DB' : '원격';
    const exclTxt = data.applied_default_excludes > 0 ? ` · 기본 제외 ${data.applied_default_excludes}개 적용` : '';
    $('#search-meta').textContent = `[${badgeTxt}] 총 ${data.total.toLocaleString()}건 · ${data.page} / ${data.total_pages || 1} 페이지${exclTxt}`;
    state.openPreviewGid = null;
    renderGalleryList(cont, data.items || [], {
      showPreview: a.show_preview,
      showTags: a.show_tags,
      translateTags: a.translate_tags,
    });
    renderPagination($('#pagination-top'), data.page, data.total_pages, p => loadHome(p, true));
    renderPagination($('#pagination-bottom'), data.page, data.total_pages, p => {
      loadHome(p, true);
      window.scrollTo({ top: 0, behavior: 'smooth' });
    });
  } catch (err) {
    cont.innerHTML = `<div class="section-card form-error">${esc(err.message)}</div>`;
  }
}

function getLastCommaToken(input) {
  const val = input.value;
  const idx = val.lastIndexOf(',');
  const tok = (idx >= 0 ? val.slice(idx + 1) : val).trim();
  return { token: tok, prefix: idx >= 0 ? val.slice(0, idx + 1) + ' ' : '' };
}

export function hideSuggest() {
  $('#suggest-dropdown').classList.add('hidden');
  state.suggestItems = [];
  state.suggestIdx = -1;
}

export function applySuggestion(item) {
  const input = $('#flt-tags');
  const { token, prefix } = getLastCommaToken(input);
  const neg = token.startsWith('-') ? '-' : '';
  const q = item.query.replace(/^-/, '').replace(/_/g, ' ');
  input.value = `${prefix}${neg}${q}, `;
  state.adv.tags = input.value.trim();
  hideSuggest();
  input.focus();
}

export async function fetchSuggest() {
  const input = $('#flt-tags');
  const { token } = getLastCommaToken(input);
  const clean = token.replace(/^-/, '');
  if (!clean) { hideSuggest(); return; }
  try {
    const data = await api(`/api/hitomi/suggest?q=${encodeURIComponent(clean)}`);
    state.suggestItems = data.items || [];
    state.suggestIdx = -1;
    const dd = $('#suggest-dropdown');
    if (!state.suggestItems.length) { hideSuggest(); return; }
    dd.innerHTML = state.suggestItems.map((it, i) => `
      <div class="suggest-item" data-sidx="${i}">
        <span class="suggest-ns">${esc(it.namespace)}</span>
        <span>${esc(it.tag)}</span>
        ${it.ko ? `<span class="suggest-ko">${esc(it.ko)}</span>` : ''}
        ${it.count ? `<span class="suggest-count">${it.count.toLocaleString()}</span>` : ''}
      </div>
    `).join('');
    dd.classList.remove('hidden');
    $$('.suggest-item', dd).forEach(el => {
      el.onmousedown = (e) => { e.preventDefault(); applySuggestion(state.suggestItems[Number(el.dataset.sidx)]); };
    });
  } catch (_) { hideSuggest(); }
}

export async function openPresetModal(field) {
  const labelMap = { artist: '작가', group: '그룹', series: '시리즈', character: '캐릭터', tag: '태그' };
  const inputMap = { artist: '#flt-artist', group: '#flt-group', series: '#flt-series', character: '#flt-character', tag: '#flt-tags' };
  $('#preset-modal-title').textContent = `${labelMap[field] || field} 즐겨찾기 프리셋`;
  const body = $('#preset-modal-body');
  $('#preset-modal').classList.remove('hidden');
  const curVal = $(inputMap[field]).value.trim();

  async function render() {
    const data = await api(`/api/presets?field=${encodeURIComponent(field)}`);
    const items = data.items || [];
    body.innerHTML = `
      <form id="preset-add-form" class="form-stack mb-2">
        <input type="text" id="preset-name" placeholder="프리셋 이름 (예: 내 기본 제외 태그)" required />
        <input type="text" id="preset-val" value="${esc(curVal)}" placeholder="저장할 값" required />
        <div class="btn-group">
          <button type="submit" class="btn btn-primary btn-sm">현재 값 저장</button>
          ${field === 'tag' ? `<button type="button" id="save-default-exclude-btn" class="btn btn-tonal btn-sm">기본 제외 태그로 설정</button>` : ''}
        </div>
      </form>
      <hr class="divider" />
      <div class="logs-list">${items.map(it => `
        <div class="log-item">
          <div style="flex:1;min-width:0;">
            <strong>${esc(it.name)}</strong>
            <div class="muted small" style="word-break:break-all;">${esc(it.value)}</div>
          </div>
          <div class="btn-group">
            <button class="btn btn-tonal btn-sm" data-apply-preset="${esc(it.value)}">적용</button>
            <button class="btn btn-danger btn-sm" data-del-preset="${it.id}">삭제</button>
          </div>
        </div>
      `).join('') || `<div class="muted small">저장된 프리셋이 없습니다.</div>`}</div>
    `;
    $('#preset-add-form', body).onsubmit = async (e) => {
      e.preventDefault();
      await api('/api/presets', {
        method: 'POST',
        body: { field, name: $('#preset-name', body).value.trim(), value: $('#preset-val', body).value.trim() },
      });
      toast('프리셋이 저장되었습니다.');
      render();
    };
    const defBtn = $('#save-default-exclude-btn', body);
    if (defBtn) {
      defBtn.onclick = async () => {
        const val = $('#preset-val', body).value.trim();
        await api('/api/settings', { method: 'PUT', body: { default_exclude_tags: val } });
        if (state.settings) state.settings.default_exclude_tags = val;
        toast('기본 제외 태그로 저장했습니다.');
      };
    }
    $$('[data-apply-preset]', body).forEach(b => {
      b.onclick = () => {
        $(inputMap[field]).value = b.dataset.applyPreset;
        readAdvStateFromInputs();
        persistSearchFilters();
        $('#preset-modal').classList.add('hidden');
        loadHome(1, true);
      };
    });
    $$('[data-del-preset]', body).forEach(b => {
      b.onclick = async () => {
        await api(`/api/presets/${b.dataset.delPreset}`, { method: 'DELETE' });
        render();
      };
    });
  }
  render();
}

export function bindHomeEvents() {
  const handlers = getRouteHandlers();
  const rMin = $('#range-min'), rMax = $('#range-max');
  rMin.oninput = () => {
    if (Number(rMin.value) > Number(rMax.value)) rMin.value = rMax.value;
    $('#input-min-id').value = Number(rMin.value) <= state.adv.min_bound ? '' : rMin.value;
    updateRangeVisual();
  };
  rMax.oninput = () => {
    if (Number(rMax.value) < Number(rMin.value)) rMax.value = rMin.value;
    $('#input-max-id').value = Number(rMax.value) >= state.adv.max_bound ? '' : rMax.value;
    updateRangeVisual();
  };
  rMin.onchange = () => { readAdvStateFromInputs(); persistSearchFilters(); };
  rMax.onchange = () => { readAdvStateFromInputs(); persistSearchFilters(); };
  $('#input-min-id').onchange = (e) => { rMin.value = e.target.value || state.adv.min_bound; updateRangeVisual(); readAdvStateFromInputs(); persistSearchFilters(); };
  $('#input-max-id').onchange = (e) => { rMax.value = e.target.value || state.adv.max_bound; updateRangeVisual(); readAdvStateFromInputs(); persistSearchFilters(); };
  $('#range-reset-btn').onclick = () => {
    state.adv.min_id = ''; state.adv.max_id = '';
    $('#input-min-id').value = ''; $('#input-max-id').value = '';
    rMin.value = String(state.adv.min_bound); rMax.value = String(state.adv.max_bound);
    updateRangeVisual();
    persistSearchFilters();
  };

  $$('.type-pill').forEach(b => {
    b.onclick = () => {
      const t = b.dataset.type;
      if (state.adv.types.has(t)) state.adv.types.delete(t);
      else state.adv.types.add(t);
      b.classList.toggle('active', state.adv.types.has(t));
      persistSearchFilters();
    };
  });

  $$('[data-preset-field]').forEach(b => { b.onclick = () => openPresetModal(b.dataset.presetField); });

  $('#flt-toggle-btn').onclick = (e) => {
    const hidden = $('#flt-search-body').classList.toggle('hidden');
    e.target.textContent = hidden ? '검색기 펼치기' : '검색기 접기';
  };

  $('#index-sync-now-btn').onclick = async () => {
    await api('/api/hitomi/index/sync', { method: 'POST' });
    toast('신규 작품 동기화를 시작했습니다.');
    refreshIndexStatus();
  };

  const runSearch = () => { readAdvStateFromInputs(); persistSearchFilters(); hideSuggest(); loadHome(1, true); };
  $('#search-submit-btn').onclick = runSearch;
  ['#flt-title', '#flt-artist', '#flt-group', '#flt-series', '#flt-character'].forEach(sel => {
    $(sel).onkeydown = (e) => { if (e.key === 'Enter') runSearch(); };
  });
  const tInput = $('#flt-tags');
  tInput.oninput = () => { clearTimeout(state.suggestTimer); state.suggestTimer = setTimeout(fetchSuggest, 180); };
  tInput.onkeydown = (e) => {
    const dd = $('#suggest-dropdown');
    const open = !dd.classList.contains('hidden') && state.suggestItems.length > 0;
    if (open && e.key === 'ArrowDown') {
      e.preventDefault();
      state.suggestIdx = (state.suggestIdx + 1) % state.suggestItems.length;
      $$('.suggest-item', dd).forEach((el, i) => el.classList.toggle('active', i === state.suggestIdx));
    } else if (open && e.key === 'ArrowUp') {
      e.preventDefault();
      state.suggestIdx = (state.suggestIdx - 1 + state.suggestItems.length) % state.suggestItems.length;
      $$('.suggest-item', dd).forEach((el, i) => el.classList.toggle('active', i === state.suggestIdx));
    } else if (e.key === 'Enter') {
      if (open && state.suggestIdx >= 0) { e.preventDefault(); applySuggestion(state.suggestItems[state.suggestIdx]); }
      else runSearch();
    } else if (e.key === 'Escape') {
      hideSuggest();
    }
  };
  tInput.onblur = () => setTimeout(hideSuggest, 150);
  $('#flt-tags-clear').onclick = () => { tInput.value = ''; state.adv.tags = ''; };

  ['#filter-lang', '#filter-sort', '#filter-owned', '#opt-preview', '#opt-tags', '#opt-translate', '#opt-exclude-webtoon', '#opt-default-exclude'].forEach(sel => {
    if (!$(sel)) return;
    $(sel).onchange = () => {
      readAdvStateFromInputs();
      persistSearchFilters();
      if (sel === '#opt-preview' || sel === '#opt-tags' || sel === '#opt-translate') loadHome(state.adv.page, false);
      else loadHome(1, true);
    };
  });
  $$('input[name="data-source"]').forEach(r => { r.onchange = () => { readAdvStateFromInputs(); persistSearchFilters(); loadHome(1, true); }; });
  $('#fav-artists-btn').onclick = async () => {
    const ft = await api('/api/favorite-tags');
    const list = (ft.items || []).filter(t => t.tag.startsWith('artist:')).map(t => t.tag.slice(7));
    if (!list.length) { toast('즐겨찾기 탭에서 artist:xxx 태그를 먼저 추가하세요.', 'err'); return; }
    state.adv.artist = list.join(' | ');
    syncAdvInputsFromState();
    persistSearchFilters();
    loadHome(1, true);
  };
  $('#flt-reset-all-btn').onclick = () => {
    state.adv.min_id = ''; state.adv.max_id = ''; state.adv.types = new Set(DEFAULT_TYPES);
    state.adv.title = ''; state.adv.artist = ''; state.adv.group = ''; state.adv.series = '';
    state.adv.character = ''; state.adv.tags = '';
    state.adv.source = 'normal'; state.adv.exclude_webtoon = false; state.adv.apply_default_exclude = true; state.adv.owned = 'all';
    syncAdvInputsFromState();
    persistSearchFilters();
    loadHome(1, true);
  };
  $('#thumb-size-select').onchange = (e) => {
    const v = e.target.value;
    state.thumbSize = ['sm', 'md', 'lg'].includes(v) ? v : 'md';
    localStorage.setItem(LS_KEYS.THUMB_SIZE, state.thumbSize);
    persistSearchFilters();
    updateViewModeUI();
  };
  $('#view-cols-select').onchange = (e) => {
    const v = Number(e.target.value);
    if (state.viewMode === 'card') {
      state.cardCols = [1, 2, 3].includes(v) ? v : 3;
      localStorage.setItem(LS_KEYS.CARD_COLS, String(state.cardCols));
    } else {
      state.gridCols = [1, 2, 3, 4, 5, 6, 8].includes(v) ? v : 6;
      localStorage.setItem(LS_KEYS.GRID_COLS, String(state.gridCols));
    }
    persistSearchFilters();
    updateViewModeUI();
  };
  $('#view-mode-btn').onclick = () => {
    state.viewMode = state.viewMode === 'card' ? 'grid' : 'card';
    localStorage.setItem(LS_KEYS.VIEW_MODE, state.viewMode);
    persistSearchFilters();
    updateViewModeUI();
    if (state.tab === 'home') loadHome(state.adv.page, false);
    else if (state.tab === 'favorites') handlers.loadFavorites(state.favPage);
    else if (state.tab === 'history') handlers.loadHistoryTab(state.histPage);
  };
}
