import { LS_KEYS, state } from './state.js';
import { $, $$, api, esc, fmtBytes, toast } from './api.js';
import { openStagingReader } from './reader.js';

export async function enqueueDownload(gid, force = false) {
  try {
    const res = await api('/api/downloads', { method: 'POST', body: { gallery_id: gid, force } });
    const r = res.results?.[0];
    if (!r) return;
    if (r.status === 'already_owned') toast(`#${gid}: 이미 라이브러리에 보유중입니다.`);
    else if (r.status === 'already_queued') toast(`#${gid}: 이미 대기열에 있습니다.`);
    else toast(`#${gid}: NAS 다운로드 대기열에 추가했습니다.`);
    $$(`[data-gid="${gid}"]`).forEach(card => card.classList.add('is-dimmed'));
    refreshBadge();
  } catch (err) { toast(err.message, 'err'); }
}

export async function refreshBadge() {
  try {
    const [dl, st] = await Promise.all([api('/api/downloads'), api('/api/staging')]);
    const cnt = (dl.active_count || 0) + (st.count || 0);
    const badge = $('#nav-dl-badge');
    badge.textContent = String(cnt);
    badge.classList.toggle('hidden', cnt === 0);
    if (state.tab === 'downloads') {
      state.stagingItems = st.items || [];
      renderStagingList();
      renderDownloadsList(dl.items || []);
    }
  } catch (_) {}
}

export async function loadDownloadsAndStaging() {
  try {
    const [st, dl, logs] = await Promise.all([
      api('/api/staging'),
      api('/api/downloads'),
      api('/api/staging/move-logs'),
    ]);
    $('#staging-dir-label').textContent = `${st.staging_dir} → ${st.library_dir}`;
    state.stagingItems = st.items || [];
    renderStagingList();
    renderDownloadsList(dl.items || []);
    renderMoveLogs(logs.items || []);
  } catch (err) { toast(err.message, 'err'); }
}

export function syncStagingCollapseUI() {
  const body = $('#staging-body');
  const btn = $('#staging-toggle-btn');
  if (body) body.classList.toggle('hidden', !!state.stagingCollapsed);
  if (btn) btn.textContent = state.stagingCollapsed ? '펼치기' : '접기';
}

export function renderStagingList() {
  syncStagingCollapseUI();
  const items = state.stagingItems;
  const totalAds = items.reduce((a, b) => a + (b.ad_count || 0), 0);
  const totalBytes = items.reduce((a, b) => a + (b.total_bytes || 0), 0);
  const activeCnt = items.filter(i => i.download_status === 'downloading' || i.download_status === 'queued').length;
  $('#staging-summary').textContent = items.length
    ? `총 ${items.length}개 항목${activeCnt ? ` (진행중 ${activeCnt}개)` : ''} · ${fmtBytes(totalBytes)} · 광고 해시 일치 ${totalAds}장`
    : '이동 대기중인 폴더가 없습니다.';
  const cont = $('#staging-list');
  if (!items.length) {
    cont.innerHTML = `<div class="muted small" style="padding:14px;text-align:center;">스테이징 폴더가 비어 있습니다.</div>`;
    return;
  }
  cont.innerHTML = items.map(it => {
    const isDl = it.download_status === 'downloading' || it.download_status === 'queued';
    const isVirt = !!it.is_virtual;
    const pct = it.total_files ? Math.round(((it.done_files || 0) / it.total_files) * 100) : 0;
    return `
    <div class="staging-item">
      <input type="checkbox" data-st-check="${esc(it.folder_name)}" ${state.selectedStaging.has(it.folder_name) ? 'checked' : ''} ${(isDl || isVirt) ? 'disabled' : ''} />
      ${it.preview_url ? `<img class="staging-thumb" loading="lazy" src="${esc(it.preview_url)}" data-st-read="${esc(it.folder_name)}" />` : `<div class="staging-thumb"></div>`}
      <div class="staging-info">
        <div class="staging-name">${esc(it.folder_name)}</div>
        <div class="card-meta mt-2">
          ${it.download_status === 'downloading' ? `<span class="badge badge-dl">다운중 ${it.done_files || 0}/${it.total_files || '?'}</span>` : ''}
          ${it.download_status === 'queued' ? `<span class="badge badge-dl">대기열</span>` : ''}
          <span class="badge badge-lang">${it.file_count}장</span>
          ${it.total_bytes ? `<span class="badge badge-lang">${fmtBytes(it.total_bytes)}</span>` : ''}
          ${it.ad_count ? `<span class="badge badge-danger">광고 ${it.ad_count}장</span>` : ''}
          ${it.already_owned ? `<span class="badge badge-owned">품번 중복</span>` : ''}
          ${it.hash_duplicate ? `<span class="badge badge-danger">표지 해시 중복!</span>` : ''}
        </div>
        ${isDl ? `<div class="progress-bar"><div class="progress-fill" style="width:${pct}%"></div></div>` : ''}
        ${it.hash_duplicate && (it.hash_duplicate_files || []).length ? `<div class="small" style="color:var(--danger);word-break:break-all;">동일 표지: ${esc(it.hash_duplicate_files.join(', '))}</div>` : ''}
        ${it.predicted_zip_name ? `<div class="muted small mt-2">→ ${esc(it.predicted_zip_name)}</div>` : ''}
      </div>
      <div class="btn-group">
        ${!isVirt ? `<button class="btn btn-outline btn-sm" data-st-read="${esc(it.folder_name)}">미리보기</button>
        <button class="btn btn-tonal btn-sm" data-st-inspect="${esc(it.folder_name)}">페이지/광고 검사</button>
        <button class="btn ${(it.hash_duplicate || it.already_owned) ? 'btn-primary' : 'btn-outline'} btn-sm" data-st-move="${esc(it.folder_name)}" data-st-force="${(it.hash_duplicate || it.already_owned) ? '1' : '0'}" ${isDl ? 'disabled' : ''}>${(it.hash_duplicate || it.already_owned) ? '강제 이동' : '이동'}</button>
        <button class="btn btn-danger btn-sm" data-st-del="${esc(it.folder_name)}" ${isDl ? 'disabled' : ''}>삭제</button>` : `<span class="muted small">준비 중...</span>`}
      </div>
    </div>`;
  }).join('');
  $$('[data-st-check]', cont).forEach(cb => {
    cb.onchange = () => {
      if (cb.checked) state.selectedStaging.add(cb.dataset.stCheck);
      else state.selectedStaging.delete(cb.dataset.stCheck);
    };
  });
  $$('[data-st-read]', cont).forEach(el => { el.onclick = () => openStagingReader(el.dataset.stRead, 0); });
  $$('[data-st-inspect]', cont).forEach(el => { el.onclick = () => openStagingInspector(el.dataset.stInspect); });
  $$('[data-st-move]', cont).forEach(el => {
    el.onclick = () => startMoveJob(false, {
      folders: [el.dataset.stMove],
      force: el.dataset.stForce === '1',
    });
  });
  $$('[data-st-del]', cont).forEach(el => {
    el.onclick = async () => {
      if (!confirm(`'${el.dataset.stDel}' 폴더를 삭제할까요?`)) return;
      await api(`/api/staging/${encodeURIComponent(el.dataset.stDel)}`, { method: 'DELETE' });
      loadDownloadsAndStaging();
    };
  });
}

export async function openStagingInspector(folderName) {
  $('#staging-modal-title').textContent = `페이지/광고 검사: ${folderName}`;
  const body = $('#staging-modal-body');
  $('#staging-modal').classList.remove('hidden');
  body.innerHTML = `<div class="muted">불러오는 중...</div>`;
  try {
    const data = await api(`/api/staging/${encodeURIComponent(folderName)}/files`);
    body.innerHTML = `<div class="inspector-grid">${(data.files || []).map((f, i) => `
      <div class="inspector-card ${f.is_ad ? 'is-ad' : ''}">
        ${f.is_image ? `<img loading="lazy" src="/api/staging/${encodeURIComponent(folderName)}/image/${encodeURIComponent(f.filename)}" data-insp-read="${i}" />` : ''}
        <div class="inspector-meta">
          <div style="word-break:break-all;font-weight:600;">${esc(f.filename)}</div>
          <div class="muted">${fmtBytes(f.size)} ${f.is_ad ? '<span class="badge badge-danger">광고</span>' : ''}</div>
          <div class="btn-group">
            <button class="btn btn-danger btn-xs" data-mark-ad="${esc(f.filename)}">광고 등록</button>
            <button class="btn btn-outline btn-xs" data-del-file="${esc(f.filename)}">삭제</button>
          </div>
        </div>
      </div>
    `).join('')}</div>`;
    $$('[data-insp-read]', body).forEach(el => { el.onclick = () => openStagingReader(folderName, Number(el.dataset.inspRead)); });
    $$('[data-mark-ad]', body).forEach(el => {
      el.onclick = async () => {
        const r = await api(`/api/staging/${encodeURIComponent(folderName)}/file/${encodeURIComponent(el.dataset.markAd)}/mark-ad`, { method: 'POST' });
        toast(`광고 해시 등록 및 삭제 완료: ${r.ad_hash.md5.slice(0, 8)}…`);
        openStagingInspector(folderName);
        loadDownloadsAndStaging();
      };
    });
    $$('[data-del-file]', body).forEach(el => {
      el.onclick = async () => {
        await api(`/api/staging/${encodeURIComponent(folderName)}/file/${encodeURIComponent(el.dataset.delFile)}`, { method: 'DELETE' });
        openStagingInspector(folderName);
        loadDownloadsAndStaging();
      };
    });
  } catch (err) { body.innerHTML = `<div class="form-error">${esc(err.message)}</div>`; }
}

export async function startMoveJob(all = false, opts = {}) {
  const folders = all ? [] : (opts.folders || Array.from(state.selectedStaging));
  const force = !!opts.force;
  if (!all && !folders.length) { toast('이동할 폴더를 선택하세요.', 'err'); return; }
  if (!state.stagingItems.length) { toast('이동할 폴더가 없습니다.', 'err'); return; }
  const label = all ? `전체 ${state.stagingItems.length}개` : (folders.length === 1 ? `'${folders[0]}'` : `선택한 ${folders.length}개`);
  const msg = force
    ? `${label} 폴더를 중복(해시/품번) 무시하고 강제 이동할까요?`
    : `${label} 폴더를 압축 및 이동할까요?`;
  if (!confirm(msg)) return;
  const body = { folders, all, skip_hash_duplicates: force ? false : !state.allowHashDupMove };
  if (force) body.skip_duplicates = false;
  try {
    const job = await api('/api/staging/move', { method: 'POST', body });
    $('#move-modal').classList.remove('hidden');
    renderMoveProgress(job);
    if (state.movePollTimer) clearInterval(state.movePollTimer);
    state.movePollTimer = setInterval(async () => {
      const cur = await api(`/api/staging/move/${job.job_id}`);
      renderMoveProgress(cur);
      if (cur.status === 'completed') {
        clearInterval(state.movePollTimer);
        state.movePollTimer = null;
        state.selectedStaging.clear();
        loadDownloadsAndStaging();
      }
    }, 800);
  } catch (err) { toast(err.message, 'err'); }
}

export function renderMoveProgress(job) {
  const pct = job.total ? Math.round((job.done / job.total) * 100) : 0;
  $('#move-modal-body').innerHTML = `
    <div class="mb-2"><strong>${job.status === 'completed' ? '완료!' : '진행중...'}</strong> (${job.done}/${job.total})</div>
    <div class="progress-bar mb-2"><div class="progress-fill" style="width:${pct}%"></div></div>
    <div class="muted small mb-2">이동: ${job.moved} · 중복 스킵: ${job.skipped} · 실패: ${job.failed} · 광고 제거: ${job.removed_ads}장</div>
    <div class="logs-list">${(job.results || []).map(r => `<div class="log-item"><div style="word-break:break-all;"><span class="badge ${r.status === 'moved' ? 'badge-owned' : r.status === 'skipped_duplicate' ? 'badge-staged' : 'badge-danger'}">${esc(r.status)}</span> <strong>${esc(r.final_zip_name || r.folder_name)}</strong><div class="muted small">${esc(r.message)}</div></div></div>`).join('')}</div>
  `;
}

export function renderDownloadsList(items) {
  const failedCnt = items.filter(d => d.status === 'failed' || d.status === 'cancelled').length;
  const doneCnt = items.filter(d => d.status === 'completed' || d.status === 'moved').length;
  const retryAllBtn = $('#downloads-retry-all-btn');
  if (retryAllBtn) {
    retryAllBtn.textContent = failedCnt ? `전체 재시도 (${failedCnt})` : '전체 재시도';
    retryAllBtn.disabled = failedCnt === 0;
  }
  const clearDoneBtn = $('#downloads-clear-done-btn');
  if (clearDoneBtn) {
    clearDoneBtn.textContent = doneCnt ? `완료 항목 제거 (${doneCnt})` : '완료 항목 제거';
    clearDoneBtn.disabled = doneCnt === 0;
  }
  const cont = $('#downloads-list');
  if (!items.length) {
    cont.innerHTML = `<div class="muted small" style="padding:12px;text-align:center;">다운로드 기록이 없습니다.</div>`;
    return;
  }
  cont.innerHTML = items.map(d => {
    const pct = d.total_files ? Math.round((d.done_files / d.total_files) * 100) : 0;
    const cls = d.status === 'completed' || d.status === 'moved' ? 'badge-owned' : d.status === 'failed' || d.status === 'cancelled' ? 'badge-danger' : 'badge-dl';
    return `<div class="download-item">
      <a class="download-thumb-link" href="/gallery/${d.gallery_id}" target="_blank" rel="noopener">
        <img class="download-thumb" loading="lazy" src="/api/proxy/gallery/${d.gallery_id}/cover" alt="" />
      </a>
      <div class="download-info">
        <div class="download-title"><span class="badge ${cls}">${esc(d.status)}</span> <a href="/gallery/${d.gallery_id}" target="_blank" rel="noopener">#${d.gallery_id} ${esc(d.title || d.folder_name || '')}</a></div>
        <div class="muted small">${d.done_files}/${d.total_files}장 ${d.error_message ? '· ' + esc(d.error_message) : ''}</div>
        ${(d.status === 'downloading' || d.status === 'queued') ? `<div class="progress-bar"><div class="progress-fill" style="width:${pct}%"></div></div>` : ''}
      </div>
      <div class="btn-group">
        ${(d.status === 'downloading' || d.status === 'queued') ? `<button class="btn btn-danger btn-xs" data-dl-cancel="${d.gallery_id}">취소</button>` : ''}
        ${(d.status === 'failed' || d.status === 'cancelled') ? `<button class="btn btn-tonal btn-xs" data-dl-retry="${d.gallery_id}">재시도</button>` : ''}
        ${(d.status !== 'downloading' && d.status !== 'queued') ? `<button class="btn btn-outline btn-xs" data-dl-rm="${d.gallery_id}">제거</button>` : ''}
      </div>
    </div>`;
  }).join('');
  $$('[data-dl-cancel]', cont).forEach(el => { el.onclick = async () => { await api(`/api/downloads/${el.dataset.dlCancel}`, { method: 'DELETE' }); refreshBadge(); }; });
  $$('[data-dl-retry]', cont).forEach(el => { el.onclick = () => enqueueDownload(Number(el.dataset.dlRetry), true); });
  $$('[data-dl-rm]', cont).forEach(el => { el.onclick = async () => { await api(`/api/downloads/${el.dataset.dlRm}?remove_record=1`, { method: 'DELETE' }); refreshBadge(); }; });
}

export function renderMoveLogs(logs) {
  const clearBtn = $('#move-logs-clear-btn');
  if (clearBtn) {
    clearBtn.textContent = logs.length ? `로그 정리 (${logs.length})` : '로그 정리';
    clearBtn.disabled = logs.length === 0;
  }
  $('#move-logs-list').innerHTML = logs.slice(0, 30).map(l => `
    <div class="log-item">
      <div style="word-break:break-all;"><span class="badge ${l.status === 'moved' ? 'badge-owned' : l.status === 'skipped_duplicate' ? 'badge-staged' : 'badge-danger'}">${esc(l.status)}</span> <strong>${esc(l.final_zip_name || l.folder_name)}</strong> <span class="muted small">· ${esc(l.message)}</span></div>
      <span class="muted small">${new Date(l.created_at * 1000).toLocaleString('ko-KR')}</span>
    </div>
  `).join('') || `<div class="muted small" style="text-align:center;">이동 기록이 없습니다.</div>`;
}

export function bindDownloadsEvents() {
  $('#staging-refresh-btn').onclick = loadDownloadsAndStaging;
  $('#downloads-refresh-btn').onclick = loadDownloadsAndStaging;
  const allowHashCb = $('#staging-allow-hash-dup');
  if (allowHashCb) {
    allowHashCb.checked = !!state.allowHashDupMove;
    allowHashCb.onchange = () => {
      state.allowHashDupMove = allowHashCb.checked;
      localStorage.setItem(LS_KEYS.ALLOW_HASH_DUP, state.allowHashDupMove ? '1' : '0');
    };
  }
  const retryAllBtn = $('#downloads-retry-all-btn');
  if (retryAllBtn) {
    retryAllBtn.onclick = async () => {
      try {
        const r = await api('/api/downloads/retry-failed', { method: 'POST' });
        toast(r.count ? `${r.count}건 재시도 대기열에 추가했습니다.` : '재시도할 실패/취소 항목이 없습니다.');
        refreshBadge();
      } catch (err) { toast(err.message, 'err'); }
    };
  }
  const clearDoneBtn = $('#downloads-clear-done-btn');
  if (clearDoneBtn) {
    clearDoneBtn.onclick = async () => {
      try {
        const r = await api('/api/downloads/completed', { method: 'DELETE' });
        toast(r.removed ? `완료 항목 ${r.removed}건을 제거했습니다.` : '제거할 완료 항목이 없습니다.');
        refreshBadge();
      } catch (err) { toast(err.message, 'err'); }
    };
  }
  const clearLogsBtn = $('#move-logs-clear-btn');
  if (clearLogsBtn) {
    clearLogsBtn.onclick = async () => {
      if (!confirm('최근 ZIP 이동 로그를 모두 삭제할까요?')) return;
      try {
        const r = await api('/api/staging/move-logs', { method: 'DELETE' });
        toast(r.removed ? `이동 로그 ${r.removed}건을 정리했습니다.` : '정리할 이동 로그가 없습니다.');
        loadDownloadsAndStaging();
      } catch (err) { toast(err.message, 'err'); }
    };
  }
  $('#staging-toggle-btn').onclick = () => {
    state.stagingCollapsed = !state.stagingCollapsed;
    localStorage.setItem(LS_KEYS.STAGING_COLLAPSED, state.stagingCollapsed ? '1' : '0');
    syncStagingCollapseUI();
  };
  syncStagingCollapseUI();
  $('#staging-select-all-btn').onclick = () => {
    const selectable = state.stagingItems.filter(i => !i.is_virtual && i.download_status !== 'downloading' && i.download_status !== 'queued');
    if (state.selectedStaging.size === selectable.length && selectable.length > 0) state.selectedStaging.clear();
    else selectable.forEach(i => state.selectedStaging.add(i.folder_name));
    renderStagingList();
  };
  $('#move-selected-btn').onclick = () => startMoveJob(false);
  $('#move-all-btn').onclick = () => startMoveJob(true);
}
