import { LS_KEYS, state } from './state.js';
import {
  $,
  $$,
  api,
  copyText,
  esc,
  fmtBytes,
  persistLrrFilters,
  syncLrrInputsFromState,
  toast,
} from './api.js';
import { switchTab } from './router.js';
import { refreshIndexStatus } from './home.js';
import { runCollectUntagged } from './library.js';

export async function loadStatsTab() {
  const body = $('#stats-body');
  if (!body) return;
  body.innerHTML = `<div class="muted small" style="padding:20px;text-align:center;">통계 계산 중...</div>`;
  try {
    const s = await api('/api/stats');
    const lib = s.library || {};
    const act = s.activity || {};
    const dl = s.downloads || {};
    const mv = s.moves || {};
    const hidx = s.hitomi_index || {};
    const mem = s.memory || {};
    const hashPct = lib.total ? Math.round((lib.hashed / lib.total) * 100) : 0;
    const readPct = lib.total ? Math.round(((lib.completed + lib.in_progress) / lib.total) * 100) : 0;

    const renderBars = (list, fillCls = '', clickable = true) => {
      if (!list || !list.length) return `<div class="muted small">데이터가 없습니다.</div>`;
      const max = Math.max(1, ...list.map(x => x.count || 0));
      return `<div class="stat-bar-list">${list.map(it => {
        const w = Math.max(2, Math.round(((it.count || 0) / max) * 100));
        return `<div class="stat-bar-row ${clickable && it.filter ? 'clickable' : ''}" ${clickable && it.filter ? `data-stat-lrr="${esc(it.filter)}"` : ''} title="${esc(it.name || it.label)}: ${(it.count || 0).toLocaleString()}건">
          <span class="stat-bar-label">${esc(it.name || it.label)}</span>
          <div class="stat-bar-track"><div class="stat-bar-fill ${fillCls}" style="width:${w}%"></div></div>
          <span class="stat-bar-count">${(it.count || 0).toLocaleString()}</span>
        </div>`;
      }).join('')}</div>`;
    };

    const months = s.monthly_added || [];
    const maxMonth = Math.max(1, ...months.map(m => m.count || 0));
    const monthHtml = months.length
      ? `<div class="stat-month-chart">${months.map(m => {
          const h = Math.max(5, Math.round(((m.count || 0) / maxMonth) * 100));
          return `<div class="stat-month-col" title="${esc(m.month)}: ${(m.count || 0).toLocaleString()}권">
            <span class="stat-month-num">${m.count}</span>
            <div class="stat-month-bar" style="height:${h}%"></div>
            <span class="stat-month-lbl">${esc(m.month.slice(2))}</span>
          </div>`;
        }).join('')}</div>`
      : `<div class="muted small">월별 데이터가 없습니다.</div>`;

    body.innerHTML = `
      <div class="stats-kpi-grid">
        <div class="stat-kpi-card">
          <span class="stat-kpi-label">라이브러리 작품</span>
          <span class="stat-kpi-val">${(lib.total || 0).toLocaleString()}권</span>
          <span class="stat-kpi-sub">${fmtBytes(lib.total_bytes || 0)} · 카테고리 ${lib.categories || 0}개</span>
        </div>
        <div class="stat-kpi-card">
          <span class="stat-kpi-label">총 페이지 / 평균</span>
          <span class="stat-kpi-val">${(lib.total_pages || 0).toLocaleString()}p</span>
          <span class="stat-kpi-sub">작품당 평균 ${lib.avg_pages || 0}p</span>
        </div>
        <div class="stat-kpi-card">
          <span class="stat-kpi-label">열람 진행률 (${readPct}%)</span>
          <span class="stat-kpi-val">${(lib.completed || 0).toLocaleString()} 완독</span>
          <span class="stat-kpi-sub">읽는중 ${lib.in_progress || 0} · NEW ${lib.is_new || 0} · 읽은 페이지 ${(lib.total_pages_read || 0).toLocaleString()}p</span>
        </div>
        <div class="stat-kpi-card">
          <span class="stat-kpi-label">표지 해시 인덱싱</span>
          <span class="stat-kpi-val">${hashPct}%</span>
          <span class="stat-kpi-sub">${(lib.hashed || 0).toLocaleString()}/${(lib.total || 0).toLocaleString()} · 중복 그룹 ${lib.hash_duplicate_groups || 0}개</span>
        </div>
        <div class="stat-kpi-card">
          <span class="stat-kpi-label">다운로드 · 이동</span>
          <span class="stat-kpi-val">${(mv.moved || 0).toLocaleString()} 이동</span>
          <span class="stat-kpi-sub">대기열 ${dl.active || 0} · 실패 ${dl.failed || 0} · 스테이징 ${s.staging_count || 0}</span>
        </div>
        <div class="stat-kpi-card">
          <span class="stat-kpi-label">광고 자동 제거</span>
          <span class="stat-kpi-val">${(mv.removed_ads || 0).toLocaleString()}장</span>
          <span class="stat-kpi-sub">등록 해시 ${act.ad_hashes || 0}개 · 중복 스킵 ${mv.skipped_duplicate || 0}건</span>
        </div>
        <div class="stat-kpi-card">
          <span class="stat-kpi-label">즐겨찾기 · 기록</span>
          <span class="stat-kpi-val">${(act.favorites || 0).toLocaleString()} 작품</span>
          <span class="stat-kpi-sub">태그 ${act.favorite_tags || 0} · 보관 ${act.read_later || 0} · 열람 ${act.history || 0}</span>
        </div>
        <div class="stat-kpi-card">
          <span class="stat-kpi-label">로컬 인덱스 · 메모리</span>
          <span class="stat-kpi-val">${mem.rss_bytes ? fmtBytes(mem.rss_bytes) : '-'}</span>
          <span class="stat-kpi-sub">최대 ${mem.hwm_bytes ? fmtBytes(mem.hwm_bytes) : '-'} · DB ${(hidx.normal_count || 0).toLocaleString()}건</span>
        </div>
      </div>

      <div class="stats-charts-grid">
        <div class="stat-panel">
          <h3>TOP 15 작가</h3>
          ${renderBars(s.top_artists, '', true)}
        </div>
        <div class="stat-panel">
          <h3>TOP 20 태그</h3>
          ${renderBars(s.top_tags, 'ok', true)}
        </div>
        <div class="stat-panel">
          <h3>TOP 15 패러디 / 시리즈</h3>
          ${renderBars(s.top_parodies, 'warn', true)}
        </div>
        <div class="stat-panel">
          <h3>월별 라이브러리 추가 추이 (최근 12개월)</h3>
          ${monthHtml}
        </div>
        <div class="stat-panel">
          <h3>페이지 수 구간 분포</h3>
          ${renderBars(s.page_buckets, 'ok', false)}
        </div>
        <div class="stat-panel">
          <h3>타입 / 언어 분포</h3>
          <div class="muted small mb-2">타입</div>
          ${renderBars(s.types, '', true)}
          <hr class="divider" />
          <div class="muted small mb-2">언어</div>
          ${renderBars(s.languages, 'warn', true)}
        </div>
      </div>
    `;

    $$('[data-stat-lrr]', body).forEach(el => {
      el.onclick = () => {
        state.lrr.filter = el.dataset.statLrr;
        state.lrr.category = '';
        state.lrr.newonly = false;
        state.lrr.untaggedonly = false;
        state.lrr.page = 1;
        syncLrrInputsFromState();
        persistLrrFilters();
        switchTab('library');
      };
    });
  } catch (err) {
    body.innerHTML = `<div class="form-error">${esc(err.message)}</div>`;
  }
}

export async function loadSettingsTab() {
  try {
    const [lib, s, ads, lrrInfo] = await Promise.all([
      api('/api/library/status'),
      api('/api/settings'),
      api('/api/ad-hashes'),
      api('/api/lrr/info-web'),
    ]);
    state.settings = s;
    state.lrrInfo = lrrInfo;
    $('#lrr-conn-box').innerHTML = `
      <div>Mihon 서버 주소: <code>${esc(lrrInfo.server_url)}</code></div>
      <div>API Key: <code>${esc(lrrInfo.api_key)}</code></div>
      <div>OPDS 주소: <code>${esc(lrrInfo.opds_url)}</code></div>
      <div>인덱싱된 LRR 아카이브: <strong>${lrrInfo.total_archives.toLocaleString()}</strong>권</div>
      ${lrrInfo.env_locked ? '<div class="muted small">※ 환경 변수(LRR_API_KEY)로 고정되어 있어 웹에서 변경할 수 없습니다.</div>' : ''}
    `;
    $('#lrr-custom-key-input').value = lrrInfo.api_key || '';
    $('#lrr-custom-key-input').disabled = !!lrrInfo.env_locked;
    $('#lrr-save-key-btn').disabled = !!lrrInfo.env_locked;
    $('#lrr-regen-key-btn').disabled = !!lrrInfo.env_locked;
    $('#library-status-box').innerHTML = `
      <div>경로: <code>${esc(lib.library_dir)}</code> (${lib.exists ? '연결됨' : '없음'})</div>
      <div>ZIP 파일: <strong>${lib.total_zips.toLocaleString()}</strong>개 (인덱싱 품번: ${lib.indexed_ids.toLocaleString()}개)</div>
      <div>중복 품번: <strong>${lib.duplicate_id_count}</strong>개</div>
    `;
    $('#set-default-lang').value = s.default_language;
    $('#set-default-exclude').value = s.default_exclude_tags || '';
    $('#set-download-format').value = s.download_format;
    $('#set-reader-mode').value = s.reader_mode;
    if ($('#set-webtoon-scroll')) $('#set-webtoon-scroll').value = s.webtoon_scroll_mode || 'smooth';
    $('#set-dl-conc').value = String(s.download_concurrency || 6);
    $('#set-zip-workers').value = String(s.zip_workers || 8);
    $('#set-sync-interval').value = String(s.index_sync_interval || 3600);
    $('#set-auto-sync').checked = !!s.auto_index_sync;
    $('#set-artist-prefix').checked = !!s.include_artist_prefix;
    $('#set-japanese-title').checked = !!s.use_japanese_title;
    $('#set-skip-dups').checked = !!s.skip_duplicates;
    $('#set-lrr-url').value = s.lanraragi_url || '';
    $('#set-lrr-key').placeholder = s.lanraragi_api_key_set ? '저장됨 (변경 시에만 입력)' : 'API Key 입력';
    $('#ad-hashes-list').innerHTML = (ads.items || []).map(it => `<div class="ad-hash-row"><code>${esc(it.md5)}</code><span class="muted small" style="flex:1;">${esc(it.note || '')}</span><button class="btn btn-danger btn-xs" data-del-hash="${esc(it.md5)}">삭제</button></div>`).join('');
    $$('[data-del-hash]').forEach(b => { b.onclick = async () => { await api(`/api/ad-hashes/${b.dataset.delHash}`, { method: 'DELETE' }); loadSettingsTab(); }; });
    refreshIndexStatus();
    loadHashDuplicates(false);
  } catch (err) { toast(err.message, 'err'); }
}

export async function loadHashDuplicates(showList = true) {
  try {
    const data = await api('/api/library/hash-duplicates');
    const st = data.stats || {};
    const scan = data.scan || {};
    const box = $('#library-hash-status');
    if (scan.running) {
      const pct = scan.total ? Math.round((scan.done / scan.total) * 100) : 0;
      box.innerHTML = `
        <div>표지 SHA-512 스캔 중... <strong>${scan.done} / ${scan.total}</strong> (완료 ${st.hashed || 0}/${st.total || 0}, 중복 그룹 ${st.duplicate_groups || 0}개)</div>
        <div class="progress-bar"><div class="progress-fill" style="width:${pct}%"></div></div>
      `;
      if (!state.hashPollTimer) {
        state.hashPollTimer = setInterval(() => {
          if (state.tab !== 'settings') return;
          loadHashDuplicates(showList);
        }, 2000);
      }
    } else {
      if (state.hashPollTimer) { clearInterval(state.hashPollTimer); state.hashPollTimer = null; }
      box.innerHTML = `표지 SHA-512 인덱싱: <strong>${(st.hashed || 0).toLocaleString()} / ${(st.total || 0).toLocaleString()}</strong> (미계산 ${(st.unhashed || 0).toLocaleString()}개 · 중복 그룹 <strong>${st.duplicate_groups || 0}</strong>개)`;
    }

    if (!showList) return;
    const el = $('#library-hash-dups-list');
    const items = data.items || [];
    if (!items.length) {
      el.innerHTML = `<span class="badge badge-owned">표지 해시 중복이 없습니다.</span>`;
      return;
    }
    el.innerHTML = `<div class="hash-dup-list">${items.map(g => `
      <div class="dup-group">
        <div class="row-between mb-2">
          <span><code>${esc(g.sha512.slice(0, 16))}…</code></span>
          <span class="badge badge-danger">${g.count}개 중복</span>
        </div>
        ${(g.archives || []).map(a => `
          <div class="hash-dup-row">
            <img class="hash-dup-thumb" loading="lazy" src="/api/archives/${encodeURIComponent(a.arcid)}/thumbnail" alt="" />
            <div class="hash-dup-info">
              <div><strong>${esc(a.title)}</strong></div>
              <div class="muted small">${esc(a.filename)}</div>
              <div class="muted small">${a.pagecount || 0}p · ${fmtBytes(a.file_size || 0)}${a.gallery_id ? ` · #${a.gallery_id}` : ''}</div>
            </div>
            <div class="btn-group">
              <button type="button" class="btn btn-outline btn-xs" data-hdup-read="${esc(a.arcid)}">새 탭 읽기</button>
              <button type="button" class="btn btn-danger btn-xs" data-hdup-del="${esc(a.arcid)}" data-hdup-fn="${esc(a.filename)}">ZIP 삭제</button>
            </div>
          </div>
        `).join('')}
      </div>
    `).join('')}</div>`;
    $$('[data-hdup-read]', el).forEach(b => {
      b.onclick = () => window.open(`/library/reader/${encodeURIComponent(b.dataset.hdupRead)}?page=0`, '_blank');
    });
    $$('[data-hdup-del]', el).forEach(b => {
      b.onclick = async () => {
        if (!confirm(`'${b.dataset.hdupFn}' 파일과 DB 항목을 삭제할까요?`)) return;
        try {
          await api(`/api/archives/${encodeURIComponent(b.dataset.hdupDel)}?delete_file=1`, { method: 'DELETE' });
          toast('중복 ZIP을 삭제했습니다.');
          loadHashDuplicates(true);
        } catch (err) { toast(err.message, 'err'); }
      };
    });
  } catch (err) { toast(err.message, 'err'); }
}

export function bindSettingsEvents(onLogout) {
  const statsRefreshBtn = $('#stats-refresh-btn');
  if (statsRefreshBtn) statsRefreshBtn.onclick = loadStatsTab;
  const statsGcBtn = $('#stats-gc-btn');
  if (statsGcBtn) {
    statsGcBtn.onclick = async () => {
      try {
        const r = await api('/api/system/gc', { method: 'POST' });
        const b = r.before?.rss_bytes ? fmtBytes(r.before.rss_bytes) : '-';
        const a = r.after?.rss_bytes ? fmtBytes(r.after.rss_bytes) : '-';
        toast(`메모리 정리 완료 (${b} → ${a})`);
        loadStatsTab();
      } catch (err) { toast(err.message, 'err'); }
    };
  }

  $('#lrr-copy-key-btn').onclick = () => { if (state.lrrInfo) copyText(state.lrrInfo.api_key, 'API Key 복사됨'); };
  $('#lrr-copy-opds-btn').onclick = () => { if (state.lrrInfo) copyText(state.lrrInfo.opds_url, 'OPDS URL 복사됨'); };
  $('#lrr-regen-key-btn').onclick = async () => {
    try { await api('/api/lrr/regenerate-key', { method: 'POST' }); toast('API Key 재발급 완료'); loadSettingsTab(); }
    catch (err) { toast(err.message, 'err'); }
  };
  $('#lrr-set-key-form').onsubmit = async (e) => {
    e.preventDefault();
    const key = $('#lrr-custom-key-input').value.trim();
    if (key.length < 4) { toast('API Key는 최소 4자 이상이어야 합니다.', 'err'); return; }
    if (/\s/.test(key)) { toast('API Key에는 공백을 포함할 수 없습니다.', 'err'); return; }
    try {
      await api('/api/lrr/api-key', { method: 'PUT', body: { api_key: key } });
      toast('API Key가 저장되었습니다.');
      loadSettingsTab();
    } catch (err) { toast(err.message, 'err'); }
  };
  $('#lrr-import-input').onchange = async (e) => {
    const f = e.target.files?.[0];
    if (!f) return;
    const fd = new FormData();
    fd.append('file', f);
    toast('백업 가져오는 중...');
    try {
      const r = await api('/api/lrr/import-backup', { method: 'POST', body: fd });
      toast(`LRR 백업 완료: ${r.imported_archives}건 (매칭 ${r.matched_files}건)`);
      loadSettingsTab();
    } catch (err) { toast(err.message, 'err'); }
    e.target.value = '';
  };
  $('#lrr-export-btn').onclick = () => { window.location.href = '/api/lrr/export-backup'; };
  if ($('#lrr-export-pretty-btn')) $('#lrr-export-pretty-btn').onclick = () => { window.location.href = '/api/lrr/export-backup?pretty=true'; };
  $('#set-index-sync-btn').onclick = async () => { await api('/api/hitomi/index/sync', { method: 'POST' }); toast('증분 동기화 시작'); refreshIndexStatus(); };
  $('#set-index-bootstrap-btn').onclick = async () => {
    if (!confirm('/mnt/hitomi_data 전체를 다시 임포트할까요?')) return;
    await api('/api/hitomi/index/sync?bootstrap=1', { method: 'POST' });
    toast('전체 재임포트 시작');
    refreshIndexStatus();
  };
  $('#library-rescan-btn').onclick = async () => { toast('스캔 중...'); await api('/api/library/rescan', { method: 'POST' }); toast('완료'); loadSettingsTab(); };
  if ($('#library-collect-untagged-btn')) $('#library-collect-untagged-btn').onclick = () => runCollectUntagged($('#library-collect-untagged-btn'));
  $('#library-dups-btn').onclick = async () => {
    const d = await api('/api/library/duplicates');
    $('#library-dups-list').innerHTML = d.items.length
      ? d.items.map(x => `<div class="dup-group"><strong>#${x.gallery_id}</strong><br/>${x.files.map(f => esc(f)).join('<br/>')}</div>`).join('')
      : `<span class="badge badge-owned">중복 품번이 없습니다.</span>`;
  };
  $('#library-hash-scan-btn').onclick = async () => {
    try {
      await api('/api/library/hash-scan', { method: 'POST' });
      toast('표지 SHA-512 해시 스캔을 시작했습니다. (기존 완료분은 건너뜀)');
      loadHashDuplicates(true);
    } catch (err) { toast(err.message, 'err'); }
  };
  $('#library-hash-dups-btn').onclick = () => loadHashDuplicates(true);
  $('#settings-form').onsubmit = async (e) => {
    e.preventDefault();
    const updated = await api('/api/settings', {
      method: 'PUT',
      body: {
        default_language: $('#set-default-lang').value,
        default_exclude_tags: $('#set-default-exclude').value.trim(),
        download_format: $('#set-download-format').value,
        reader_mode: $('#set-reader-mode').value,
        webtoon_scroll_mode: $('#set-webtoon-scroll') ? $('#set-webtoon-scroll').value : 'smooth',
        download_concurrency: Number($('#set-dl-conc').value) || 6,
        zip_workers: Number($('#set-zip-workers').value) || 8,
        index_sync_interval: Number($('#set-sync-interval').value) || 3600,
        auto_index_sync: $('#set-auto-sync').checked,
        include_artist_prefix: $('#set-artist-prefix').checked,
        use_japanese_title: $('#set-japanese-title').checked,
        skip_duplicates: $('#set-skip-dups').checked,
        lanraragi_url: $('#set-lrr-url').value.trim(),
        lanraragi_api_key: $('#set-lrr-key').value.trim(),
      },
    });
    state.settings = updated;
    $('#set-lrr-key').value = '';
    state.reader.mode = updated.reader_mode || $('#set-reader-mode').value;
    state.reader.webtoonScrollMode = updated.webtoon_scroll_mode || 'smooth';
    localStorage.setItem(LS_KEYS.READER_MODE, state.reader.mode);
    localStorage.setItem(LS_KEYS.WEBTOON_SCROLL, state.reader.webtoonScrollMode);
    $('#reader-mode-select').value = state.reader.mode;
    toast('설정을 저장했습니다.');
  };
  $('#ad-hash-add-btn').onclick = async () => {
    try {
      await api('/api/ad-hashes', { method: 'POST', body: { md5: $('#ad-hash-input').value.trim(), note: $('#ad-hash-note').value.trim() } });
      $('#ad-hash-input').value = '';
      $('#ad-hash-note').value = '';
      loadSettingsTab();
    } catch (err) { toast(err.message, 'err'); }
  };
  $('#ad-hash-upload-input').onchange = async (e) => {
    const f = e.target.files?.[0];
    if (!f) return;
    const fd = new FormData();
    fd.append('file', f);
    await api('/api/ad-hashes/upload', { method: 'POST', body: fd });
    loadSettingsTab();
    e.target.value = '';
  };
  $('#password-form').onsubmit = async (e) => {
    e.preventDefault();
    try {
      await api('/api/auth/password', { method: 'POST', body: { current_password: $('#pw-current').value, new_password: $('#pw-new').value } });
      $('#pw-current').value = '';
      $('#pw-new').value = '';
      toast('비밀번호 변경 완료');
    } catch (err) { toast(err.message, 'err'); }
  };
  $('#logout-btn').onclick = async () => {
    await api('/api/auth/logout', { method: 'POST' });
    if (typeof onLogout === 'function') onLogout();
  };
}
