import { LS_KEYS, state } from './state.js';
import { $, $$, api, esc, syncAdvInputsFromState, toast } from './api.js';
import { switchTab } from './router.js';
import { renderGalleryList, renderPagination } from './cards.js';
import { refreshBadge } from './downloads.js';
import { loadHome } from './home.js';

export async function loadFavorites(page = 1) {
  state.favPage = page;
  if ($('#fav-sort-select')) $('#fav-sort-select').value = state.fav.sort;
  if ($('#fav-owned-select')) $('#fav-owned-select').value = state.fav.owned;
  if ($('#fav-random-refresh-btn')) $('#fav-random-refresh-btn').classList.toggle('hidden', state.fav.sort !== 'random');
  if (state.fav.sort === 'random' && !state.fav.seed) state.fav.seed = Math.floor(Date.now() / 1000);
  const fp = new URLSearchParams({
    page: String(page),
    per_page: '24',
    sort: state.fav.sort,
    owned: state.fav.owned,
  });
  if (state.fav.sort === 'random') fp.set('seed', String(state.fav.seed));
  try {
    const [ft, favs] = await Promise.all([api('/api/favorite-tags'), api(`/api/favorites?${fp}`)]);
    $('#fav-tags-list').innerHTML = (ft.items || []).map(t => `<button class="tag-chip artist" data-fav-tag-s="${esc(t.tag)}">${esc(t.tag)}${t.ko ? ` (${esc(t.ko)})` : ''}<span class="chip-x" data-fav-tag-d="${esc(t.tag)}">×</span></button>`).join('') || `<span class="muted small">즐겨찾기 태그가 없습니다.</span>`;
    $$('[data-fav-tag-s]').forEach(b => {
      b.onclick = (e) => {
        if (e.target.dataset.favTagD) return;
        const t = b.dataset.favTagS;
        if (t.startsWith('artist:')) state.adv.artist = t.slice(7);
        else if (t.startsWith('group:')) state.adv.group = t.slice(6);
        else state.adv.tags = t;
        syncAdvInputsFromState();
        switchTab('home', true);
        loadHome(1, true);
      };
    });
    $$('[data-fav-tag-d]').forEach(x => {
      x.onclick = async (e) => {
        e.stopPropagation();
        await api(`/api/favorite-tags?tag=${encodeURIComponent(x.dataset.favTagD)}`, { method: 'DELETE' });
        loadFavorites(page);
      };
    });
    state.fav.missingCount = Number(favs.missing_count || 0);
    const totalAll = Number(favs.total_all ?? favs.total ?? 0);
    const ownedCnt = Number(favs.owned_count || 0);
    const missCnt = Number(favs.missing_count || 0);
    $('#favorites-meta').textContent = `표시 ${favs.total.toLocaleString()}건 · 전체 ${totalAll.toLocaleString()}건 (보유 ${ownedCnt.toLocaleString()} / 미보유 ${missCnt.toLocaleString()})`;
    if ($('#fav-dl-missing-btn')) {
      $('#fav-dl-missing-btn').textContent = missCnt > 0 ? `미보유 전체 다운로드 (${missCnt})` : '미보유 전체 다운로드';
      $('#fav-dl-missing-btn').disabled = missCnt === 0;
    }
    renderGalleryList($('#favorites-results'), favs.items || []);
    renderPagination($('#favorites-pagination-top'), favs.page, favs.total_pages, p => loadFavorites(p));
    renderPagination($('#favorites-pagination-bottom'), favs.page, favs.total_pages, p => loadFavorites(p));
  } catch (err) { toast(err.message, 'err'); }
}

export function openBackupCategoryModal(file, preview) {
  const modal = $('#backup-import-modal');
  const body = $('#backup-import-body');
  const fmtLabel = preview.format === 'tachibk' ? 'Mihon / Tachiyomi (.tachibk)' : 'LANraragi (backup.json)';
  $('#backup-import-title').textContent = `${fmtLabel} 카테고리 선택`;
  const cats = preview.categories || [];
  body.innerHTML = `
    <div class="muted small mb-2">
      총 ${Number(preview.total_items || 0).toLocaleString()}개 항목 중 Hitomi 품번 매칭 <strong>${Number(preview.matched_total || 0).toLocaleString()}건</strong>을 찾았습니다.<br/>
      즐겨찾기로 가져올 카테고리를 선택하세요.
    </div>
    <div class="btn-group mb-2">
      <button type="button" class="btn btn-outline btn-xs" id="bk-select-all">전체 선택</button>
      <button type="button" class="btn btn-outline btn-xs" id="bk-select-none">전체 해제</button>
    </div>
    <div class="backup-cat-list">
      ${cats.map(c => `
        <label class="backup-cat-row">
          <span class="backup-cat-left">
            <input type="checkbox" class="bk-cat-cb" value="${esc(c.id)}" ${c.matched_count > 0 ? 'checked' : ''} />
            <span class="backup-cat-name" title="${esc(c.name)}">${esc(c.name)}</span>
          </span>
          <span class="muted small">품번 ${c.matched_count} / 전체 ${c.total_items}</span>
        </label>
      `).join('') || '<div class="muted small">카테고리가 없어 전체 매칭 항목을 가져옵니다.</div>'}
    </div>
    <div class="btn-group mt-2">
      <button type="button" class="btn btn-primary" id="bk-import-confirm">선택 카테고리 즐겨찾기 가져오기</button>
      <button type="button" class="btn btn-outline" id="bk-import-cancel">취소</button>
    </div>
  `;
  modal.classList.remove('hidden');
  $('#bk-select-all', body).onclick = () => $$('.bk-cat-cb', body).forEach(cb => { cb.checked = true; });
  $('#bk-select-none', body).onclick = () => $$('.bk-cat-cb', body).forEach(cb => { cb.checked = false; });
  $('#bk-import-cancel', body).onclick = () => modal.classList.add('hidden');
  $('#bk-import-confirm', body).onclick = async () => {
    const selected = $$('.bk-cat-cb:checked', body).map(cb => cb.value);
    if (cats.length && !selected.length) {
      toast('가져올 카테고리를 1개 이상 선택하세요.', 'err');
      return;
    }
    const btn = $('#bk-import-confirm', body);
    btn.disabled = true;
    btn.textContent = '가져오는 중...';
    try {
      const fd = new FormData();
      fd.append('file', file);
      fd.append('category_ids', JSON.stringify(selected));
      const r = await api('/api/favorites/import-backup', { method: 'POST', body: fd });
      toast(`가져오기 완료: 즐겨찾기 +${r.added_favorites}건 (선택 매칭 ${r.selected_count}건)`);
      modal.classList.add('hidden');
      loadFavorites(1);
    } catch (err) {
      toast(err.message, 'err');
      btn.disabled = false;
      btn.textContent = '선택 카테고리 즐겨찾기 가져오기';
    }
  };
}

export async function loadHistoryTab(page = 1) {
  state.histPage = page;
  const isHist = state.subtab === 'recent';
  $('#clear-history-btn').classList.toggle('hidden', !isHist);
  const data = await api(isHist ? `/api/history?page=${page}&per_page=24` : `/api/read-later?page=${page}&per_page=24`);
  $('#history-meta').textContent = `${isHist ? '열람 기록' : '나중에 보기'} ${data.total.toLocaleString()}건`;
  renderGalleryList($('#history-results'), data.items || []);
  renderPagination($('#history-pagination-top'), data.page, data.total_pages, p => loadHistoryTab(p));
  renderPagination($('#history-pagination-bottom'), data.page, data.total_pages, p => loadHistoryTab(p));
}

export function bindFavoritesEvents() {
  $('#fav-tag-add-btn').onclick = async () => {
    const t = $('#fav-tag-input').value.trim();
    if (!t) return;
    await api('/api/favorite-tags', { method: 'POST', body: { tag: t } });
    $('#fav-tag-input').value = '';
    loadFavorites(state.favPage);
  };
  $('#pupil-import-input').onchange = async (e) => {
    const f = e.target.files?.[0];
    e.target.value = '';
    if (!f) return;
    toast('백업 파일 분석 중...');
    try {
      const fd = new FormData();
      fd.append('file', f);
      const preview = await api('/api/favorites/preview-backup', { method: 'POST', body: fd });
      if (preview.format === 'pupil') {
        const fd2 = new FormData();
        fd2.append('file', f);
        const r = await api('/api/favorites/import-backup', { method: 'POST', body: fd2 });
        toast(`가져오기 완료: 작품 +${r.added_favorites}, 태그 +${r.added_tags}`);
        loadFavorites(1);
      } else {
        openBackupCategoryModal(f, preview);
      }
    } catch (err) {
      toast(err.message, 'err');
    }
  };
  $('#pupil-export-btn').onclick = () => { window.location.href = '/api/favorites/export-pupil'; };
  if ($('#fav-sort-select')) {
    $('#fav-sort-select').onchange = (e) => {
      state.fav.sort = e.target.value;
      localStorage.setItem(LS_KEYS.FAV_SORT, state.fav.sort);
      if (state.fav.sort === 'random') state.fav.seed = Math.floor(Date.now() / 1000);
      loadFavorites(1);
    };
  }
  if ($('#fav-owned-select')) {
    $('#fav-owned-select').onchange = (e) => {
      state.fav.owned = e.target.value;
      localStorage.setItem(LS_KEYS.FAV_OWNED, state.fav.owned);
      loadFavorites(1);
    };
  }
  if ($('#fav-random-refresh-btn')) {
    $('#fav-random-refresh-btn').onclick = () => {
      state.fav.seed = Math.floor(Math.random() * 1e9);
      loadFavorites(1);
    };
  }
  if ($('#fav-dl-missing-btn')) {
    $('#fav-dl-missing-btn').onclick = async () => {
      const cnt = state.fav.missingCount;
      if (!cnt) { toast('다운로드할 미보유 작품이 없습니다.'); return; }
      if (!confirm(`미보유 즐겨찾기 작품 ${cnt}건을 모두 다운로드 대기열에 추가할까요?`)) return;
      try {
        const r = await api('/api/favorites/download-missing', { method: 'POST' });
        toast(`미보유 작품 ${r.queued}건 다운로드 대기열 추가 (이미 대기중 ${r.already_queued}건)`);
        refreshBadge();
      } catch (err) { toast(err.message, 'err'); }
    };
  }
  if ($('#fav-clear-all-btn')) {
    $('#fav-clear-all-btn').onclick = async () => {
      if (!confirm('즐겨찾기 작품을 모두 제거할까요? (즐겨찾기 태그와 다운로드 파일은 유지됩니다)')) return;
      try {
        const r = await api('/api/favorites', { method: 'DELETE' });
        toast(`즐겨찾기 ${r.removed}건을 모두 제거했습니다.`);
        loadFavorites(1);
      } catch (err) { toast(err.message, 'err'); }
    };
  }
  $$('.subtab').forEach(b => {
    b.onclick = () => {
      state.subtab = b.dataset.subtab;
      $$('.subtab').forEach(x => x.classList.toggle('active', x === b));
      loadHistoryTab(1);
    };
  });
  $('#clear-history-btn').onclick = async () => {
    if (confirm('기록을 삭제할까요?')) {
      await api('/api/history', { method: 'DELETE' });
      loadHistoryTab(1);
    }
  };
}
