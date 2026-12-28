(() => {
  'use strict';

  const DEFAULT_EXCLUDES = [
    '*.tmp',
    'Thumbs.db',
    'desktop.ini',
    '$RECYCLE.BIN/**',
    'System Volume Information/**'
  ];

  const MODE_HINTS = {
    copy: 'Chép file mới/đổi lên Drive mã hóa. Không bao giờ xóa file cũ trên Drive.',
    sync: 'Drive giống hệt máy tính. File cũ/bị xóa tự động chuyển an toàn vào _Archive.',
    bisync: 'Đồng bộ hai chiều Máy ↔ Drive mã hóa (lần đầu cần bật --resync trong Nâng cao).',
    restore: 'Tải & giải mã dữ liệu từ Drive về lại đúng thư mục local trên máy tính.'
  };

  const MAX_DOM_LOG_LINES = 250;

  const state = {
    data: { version: 1, settings: {}, sync_groups: [], presets: [], history: [] },
    dataFile: '',
    rclone: { found: false, path: '', version: '', os: '' },
    remotes: [],
    currentGroupId: '',
    currentGroup: null,
    groupPreviewText: '',
    groupPreviewValid: false,
    singleSrcType: 'local',
    singleDstType: 'remote',
    singlePreviewText: '',
    runState: { running: false, items: [], logs: [] },
    elapsedTimer: null,
    browserCtx: null,
    confirmCallback: null,
    sse: null,
    lastSseAt: 0,
    lastLogModalText: '',
    logBodyOpen: true,
    pendingLogs: [],
    logFlushTimer: null,
    logFlushRAF: null,
    lastFocusRefreshAt: 0,
    gdriveAbort: null
  };
  state.currentGroup = createBlankGroup();

  function createBlankGroup() {
    const defT = state?.data?.settings?.default_transfers || 4;
    const defC = state?.data?.settings?.default_checkers || 8;
    const firstCrypt = state?.remotes?.find(r => r.is_crypt);
    const firstAny = state?.remotes?.[0];
    return {
      id: '',
      name: '',
      description: '',
      pinned: false,
      mode: 'sync',
      remote: (firstCrypt || firstAny)?.name || '',
      base_path: '',
      folders: [],
      guard_empty_local: true,
      backup_deleted: true,
      stop_on_error: false,
      update_only: false,
      skip_existing: false,
      fast_list: true,
      checksum: false,
      resync: false,
      transfers: defT,
      checkers: defC,
      bw_limit: '',
      excludes: [...DEFAULT_EXCLUDES],
      includes: [],
      extra_flags: ''
    };
  }

  function $(id) { return document.getElementById(id); }

  function esc(str) {
    return String(str ?? '')
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }

  function toast(msg, kind = 'info') {
    const box = $('toast-container');
    const el = document.createElement('div');
    el.className = `toast ${kind}`;
    el.textContent = msg;
    box.appendChild(el);
    setTimeout(() => el.remove(), 3600);
  }

  async function api(method, url, body, extraOpts = {}) {
    const opts = {
      method,
      headers: { 'X-Rclone-Easy': '1' },
      ...extraOpts
    };
    if (body !== undefined) {
      opts.headers['Content-Type'] = 'application/json';
      opts.body = JSON.stringify(body);
    }
    const resp = await fetch(url, opts);
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
      const err = new Error(data.error || `Lỗi HTTP ${resp.status}`);
      err.status = resp.status;
      throw err;
    }
    return data;
  }

  function genTempId() {
    return 'fld_' + Math.random().toString(16).slice(2, 10);
  }

  function parseLines(text) {
    return String(text || '')
      .split(/\r?\n/)
      .map(s => s.trim())
      .filter(Boolean);
  }

  function joinRemote(remote, base, sub) {
    if (!remote) return '';
    const r = remote.endsWith(':') ? remote : remote + ':';
    const parts = [base, sub]
      .map(p => String(p || '').trim().replace(/\\/g, '/').replace(/^\/+|\/+$/g, ''))
      .filter(Boolean);
    return r + parts.join('/');
  }

  function formatDuration(ms) {
    if (!ms || ms < 0) return '0s';
    const s = Math.floor(ms / 1000);
    if (s < 60) return `${s}s`;
    const m = Math.floor(s / 60);
    return `${m}p ${s % 60}s`;
  }

  function formatTime(iso) {
    if (!iso) return '';
    try {
      return new Date(iso).toLocaleString('vi-VN', {
        hour12: false,
        year: 'numeric',
        month: '2-digit',
        day: '2-digit',
        hour: '2-digit',
        minute: '2-digit'
      });
    } catch {
      return iso;
    }
  }

  function statusLabel(st) {
    const map = {
      pending: 'Chờ',
      running: 'Đang chạy',
      success: 'Thành công',
      partial: 'Lỗi một phần',
      failed: 'Thất bại',
      skipped: 'Bỏ qua',
      cancelled: 'Đã dừng'
    };
    return map[st] || st;
  }

  function applyTheme(theme) {
    const t = theme || state.data.settings.theme || 'system';
    document.documentElement.setAttribute('data-theme', t);
    const labelMap = { system: 'Hệ thống', light: 'Sáng', dark: 'Tối' };
    $('theme-label').textContent = `Giao diện: ${labelMap[t] || t}`;
  }

  async function cycleTheme() {
    const cur = state.data.settings.theme || 'system';
    const next = cur === 'light' ? 'dark' : cur === 'dark' ? 'system' : 'light';
    state.data.settings.theme = next;
    applyTheme(next);
    $('set-theme').value = next;
    try {
      await api('PUT', '/api/settings', state.data.settings);
    } catch (e) {
      toast(e.message, 'error');
    }
  }

  function switchTab(tab) {
    document.querySelectorAll('.nav-item').forEach(btn => {
      btn.classList.toggle('active', btn.dataset.tab === tab);
    });
    document.querySelectorAll('.tab-panel').forEach(panel => {
      panel.classList.toggle('active', panel.id === `tab-${tab}`);
    });
    if (tab === 'history') renderHistory();
    if (tab === 'single') { renderPresets(); scheduleSinglePreview(); }
    if (tab === 'settings') renderSettings();
  }

  async function copyText(text, okMsg = 'Đã sao chép vào clipboard') {
    try {
      await navigator.clipboard.writeText(text);
      toast(okMsg, 'success');
    } catch {
      const ta = document.createElement('textarea');
      ta.value = text;
      document.body.appendChild(ta);
      ta.select();
      document.execCommand('copy');
      ta.remove();
      toast(okMsg, 'success');
    }
  }

  function toggleAccordion(btnId, panelId, caretId) {
    const btn = $(btnId);
    const panel = $(panelId);
    const caret = $(caretId);
    const open = panel.style.display === 'none';
    panel.style.display = open ? 'block' : 'none';
    btn.setAttribute('aria-expanded', open ? 'true' : 'false');
    if (caret) caret.textContent = open ? '▾' : '▸';
  }

  function updateBadges() {
    $('badge-groups').textContent = (state.data.sync_groups || []).length;
    $('badge-presets').textContent = (state.data.presets || []).length;
    $('badge-history').textContent = (state.data.history || []).length;
  }

  function updateRclonePill() {
    const pill = $('rc-status-pill');
    const txt = $('rc-status-text');
    pill.classList.remove('ok', 'err');
    if (state.rclone.found) {
      pill.classList.add('ok');
      txt.textContent = state.rclone.version || 'Đã sẵn sàng';
      pill.title = state.rclone.path;
      $('set-rclone-detected').textContent = `Đã phát hiện: ${state.rclone.path} (${state.rclone.version})`;
      $('winget-hint').style.display = 'none';
    } else {
      pill.classList.add('err');
      txt.textContent = 'Chưa tìm thấy rclone';
      $('set-rclone-detected').textContent = 'Chưa tìm thấy rclone.exe trên máy tính.';
      $('winget-hint').style.display = 'flex';
    }
  }

  function updateSetupBanner() {
    const hasCrypt = state.remotes.some(r => r.is_crypt);
    $('setup-banner').style.display = hasCrypt ? 'none' : 'flex';
  }

  function updateAdvSummaryChips() {
    const chips = [];
    if ($('grp-guard-empty').checked) chips.push('Bảo vệ rỗng');
    if ($('grp-backup-deleted').checked && state.currentGroup.mode === 'sync') chips.push('Lưu _Archive');
    if ($('grp-fast-list').checked) chips.push('Fast-list');
    if ($('grp-update-only').checked) chips.push('--update');
    if ($('grp-resync').checked && state.currentGroup.mode === 'bisync') chips.push('--resync');
    $('group-adv-summary').innerHTML = chips.map(c => `<span class="pill pill-muted">${esc(c)}</span>`).join('');
  }

  function updateGroupActionNote() {
    const g = state.currentGroup;
    const enabledCount = (g.folders || []).filter(f => f.enabled && f.local_path.trim()).length;
    const remote = $('group-remote').value || g.remote;
    const base = $('group-basepath').value.trim();
    const target = remote ? joinRemote(remote, base, '') : '';
    const note = $('group-summary-note');
    if (enabledCount === 0) {
      note.textContent = 'Thêm thư mục để bắt đầu đồng bộ.';
    } else if (!remote) {
      note.textContent = `Đã chọn ${enabledCount} thư mục — vui lòng chọn kho mã hóa đích.`;
    } else {
      note.innerHTML = `Sẵn sàng: <b>${enabledCount} thư mục</b> ${g.mode === 'restore' ? '←' : '→'} <code>${esc(target)}</code>`;
    }
  }

  // ---------------- Remotes ----------------
  async function loadRemotes(silent = false, forceRefresh = false) {
    try {
      const url = forceRefresh ? '/api/remotes?refresh=1' : '/api/remotes';
      const res = await api('GET', url);
      if (res.rclone) {
        state.rclone = res.rclone;
        updateRclonePill();
      }
      state.remotes = res.remotes || [];
      if (!res.rclone_found && !silent) {
        toast('Chưa tìm thấy rclone trên máy tính.', 'error');
      }
      renderRemoteSelects();
      renderSettingsRemotes();
      updateSetupBanner();
      if (!state.currentGroup.remote && state.remotes.length > 0) {
        const crypt = state.remotes.find(r => r.is_crypt);
        state.currentGroup.remote = (crypt || state.remotes[0]).name;
        $('group-remote').value = state.currentGroup.remote;
      }
      updateRemoteBadge();
      updateGroupActionNote();
      renderFolderRows();
      scheduleGroupPreview();
    } catch (e) {
      if (!silent) toast(e.message, 'error');
    }
  }

  function renderRemoteSelects() {
    const fill = (sel, allowEmptyText, currentVal, preferNonCrypt = false) => {
      if (!sel) return;
      const list = preferNonCrypt
        ? [...state.remotes].filter(r => !r.is_crypt)
        : state.remotes;
      const prev = currentVal !== undefined ? currentVal : sel.value;
      sel.innerHTML = '';
      if (allowEmptyText || list.length === 0) {
        const opt = document.createElement('option');
        opt.value = '';
        opt.textContent = list.length === 0 ? '-- Chưa có remote --' : allowEmptyText;
        sel.appendChild(opt);
      }
      for (const r of list) {
        const opt = document.createElement('option');
        opt.value = r.name;
        opt.textContent = r.is_crypt ? `${r.name} (crypt)` : `${r.name} (${r.type})`;
        sel.appendChild(opt);
      }
      if (prev && [...sel.options].some(o => o.value === prev)) {
        sel.value = prev;
      } else if (!allowEmptyText && list.length > 0) {
        sel.value = list[0].name;
      }
    };

    fill($('group-remote'), '-- Chọn kho mã hóa --', state.currentGroup.remote);
    fill($('sng-src-remote'), '-- Chọn remote --');
    fill($('sng-dst-remote'), '-- Chọn remote --');
    fill($('crypt-base-remote'), '-- Chọn Google Drive gốc --', undefined, true);
    if ($('crypt-base-remote').options.length === 2 && !$('crypt-base-remote').value) {
      $('crypt-base-remote').selectedIndex = 1;
    }
  }

  function updateRemoteBadge() {
    const val = $('group-remote').value || state.currentGroup.remote;
    const badge = $('group-remote-badge');
    const warn = $('crypt-warning-banner');
    const info = state.remotes.find(r => r.name === val);
    if (!val) {
      badge.className = 'pill pill-muted';
      badge.textContent = 'Chưa chọn';
      warn.style.display = 'none';
    } else if (info && info.is_crypt) {
      badge.className = 'pill pill-crypt';
      badge.textContent = 'Đã mã hóa (crypt)';
      warn.style.display = 'none';
    } else {
      badge.className = 'pill pill-warning';
      badge.textContent = info ? `Chưa mã hóa (${info.type})` : 'Không rõ loại';
      warn.style.display = 'block';
    }
  }

  function renderSettingsRemotes() {
    const tb = $('settings-remotes-tbody');
    if (state.remotes.length === 0) {
      tb.innerHTML = '<tr><td colspan="3" class="muted" style="text-align:center; padding:14px">Chưa có remote nào. Bấm <b>Kết nối Google Drive</b> ở bước 1 phía trên để bắt đầu.</td></tr>';
      return;
    }
    tb.innerHTML = state.remotes.map(r => `
      <tr>
        <td><code>${esc(r.name)}</code></td>
        <td><span class="pill ${r.is_crypt ? 'pill-crypt' : 'pill-muted'}">${r.is_crypt ? 'Mã hóa (crypt)' : esc(r.type)}</span></td>
        <td class="muted">${r.is_crypt
          ? 'An toàn — nội dung &amp; tên file được mã hóa trước khi tải lên.'
          : 'Remote gốc chưa mã hóa — nên tạo 1 kho <code>crypt</code> bọc lên remote này.'}</td>
      </tr>
    `).join('');
  }

  // ---------------- Sync Groups (Main Tab) ----------------
  function renderGroupSelect() {
    const sel = $('group-select');
    const groups = [...(state.data.sync_groups || [])].sort((a, b) => {
      if (!!a.pinned !== !!b.pinned) return a.pinned ? -1 : 1;
      return a.name.localeCompare(b.name, 'vi');
    });
    sel.innerHTML = '<option value="">-- Bộ mới chưa lưu --</option>';
    for (const g of groups) {
      const opt = document.createElement('option');
      opt.value = g.id;
      opt.textContent = `${g.pinned ? '★ ' : ''}${g.name} (${(g.folders || []).length})`;
      sel.appendChild(opt);
    }
    sel.value = state.currentGroupId || '';
    $('btn-delete-group').style.display = state.currentGroupId ? 'inline-flex' : 'none';
  }

  function loadGroupIntoForm(g) {
    state.currentGroup = JSON.parse(JSON.stringify(g));
    state.currentGroupId = g.id || '';
    $('group-name').value = g.name || '';
    $('group-pinned').checked = !!g.pinned;
    $('group-remote').value = g.remote || '';
    $('group-basepath').value = g.base_path || '';
    $('grp-guard-empty').checked = g.guard_empty_local !== false;
    $('grp-backup-deleted').checked = g.backup_deleted !== false;
    $('grp-fast-list').checked = g.fast_list !== false;
    $('grp-update-only').checked = !!g.update_only;
    $('grp-skip-existing').checked = !!g.skip_existing;
    $('grp-checksum').checked = !!g.checksum;
    $('grp-stop-on-error').checked = !!g.stop_on_error;
    $('grp-resync').checked = !!g.resync;
    $('grp-transfers').value = g.transfers || state.data.settings.default_transfers || 4;
    $('grp-checkers').value = g.checkers || state.data.settings.default_checkers || 8;
    $('grp-bwlimit').value = g.bw_limit || '';
    $('grp-excludes').value = (g.excludes || []).join('\n');
    $('grp-includes').value = (g.includes || []).join('\n');
    $('grp-extra').value = g.extra_flags || '';

    const mode = g.mode || 'sync';
    document.querySelectorAll('#group-mode-grid .mode-pill').forEach(p => {
      p.classList.toggle('active', p.dataset.mode === mode);
    });
    $('group-mode-hint').textContent = MODE_HINTS[mode] || '';

    renderGroupSelect();
    updateRemoteBadge();
    updateAdvSummaryChips();
    updateGroupActionNote();
    renderFolderRows();
    scheduleGroupPreview();
  }

  function collectGroupFromForm() {
    const g = state.currentGroup;
    g.name = $('group-name').value.trim();
    g.pinned = $('group-pinned').checked;
    g.remote = $('group-remote').value;
    g.base_path = $('group-basepath').value.trim();
    g.guard_empty_local = $('grp-guard-empty').checked;
    g.backup_deleted = $('grp-backup-deleted').checked;
    g.fast_list = $('grp-fast-list').checked;
    g.update_only = $('grp-update-only').checked;
    g.skip_existing = $('grp-skip-existing').checked;
    g.checksum = $('grp-checksum').checked;
    g.stop_on_error = $('grp-stop-on-error').checked;
    g.resync = $('grp-resync').checked;
    g.transfers = parseInt($('grp-transfers').value, 10) || 4;
    g.checkers = parseInt($('grp-checkers').value, 10) || 8;
    g.bw_limit = $('grp-bwlimit').value.trim();
    g.excludes = parseLines($('grp-excludes').value);
    g.includes = parseLines($('grp-includes').value);
    g.extra_flags = $('grp-extra').value.trim();
    return JSON.parse(JSON.stringify(g));
  }

  function renderFolderRows() {
    const folders = state.currentGroup.folders || [];
    const tbody = $('group-folders-tbody');
    const empty = $('group-folders-empty');
    empty.style.display = folders.length === 0 ? 'block' : 'none';
    const remote = $('group-remote').value || state.currentGroup.remote;
    const base = $('group-basepath').value || state.currentGroup.base_path;

    const statusById = {};
    if (state.runState && state.runState.kind === 'group') {
      for (const it of (state.runState.items || [])) {
        statusById[it.folder_id] = it;
      }
    }

    tbody.innerHTML = folders.map((f, idx) => {
      const target = joinRemote(remote, base, f.remote_subpath);
      const rs = statusById[f.id];
      const stPill = rs
        ? `<span class="pill pill-${esc(rs.status)}" title="${esc(rs.error_summary || '')}">${esc(statusLabel(rs.status))}</span>`
        : `<span class="pill pill-muted">${f.enabled ? 'Sẵn sàng' : 'Tắt'}</span>`;

      return `
        <tr data-idx="${idx}">
          <td style="text-align:center; padding-top:13px">
            <input type="checkbox" class="fld-enabled" ${f.enabled ? 'checked' : ''}>
          </td>
          <td>
            <div class="input-group">
              <input type="text" class="fld-local" value="${esc(f.local_path)}" placeholder="D:\\TaiLieu">
              <button class="btn btn-secondary btn-sm btn-fld-pick" type="button">Chọn</button>
            </div>
            <div class="target-preview">${target ? '→ ' + esc(target) : 'Chưa chọn kho đích'}</div>
          </td>
          <td>
            <input type="text" class="fld-sub" value="${esc(f.remote_subpath)}" placeholder="TaiLieu">
          </td>
          <td>
            <div class="row-status-actions">
              ${stPill}
              <button class="btn btn-secondary btn-icon-only btn-fld-run" type="button" title="Chạy riêng thư mục này">▶</button>
              <button class="btn btn-ghost btn-icon-only danger-text btn-fld-del" type="button" title="Bỏ dòng này">&times;</button>
            </div>
          </td>
        </tr>
      `;
    }).join('');

    $('chk-all-folders').checked = folders.length > 0 && folders.every(f => f.enabled);

    tbody.querySelectorAll('tr').forEach(tr => {
      const idx = parseInt(tr.dataset.idx, 10);
      const fld = state.currentGroup.folders[idx];

      tr.querySelector('.fld-enabled').addEventListener('change', e => {
        fld.enabled = e.target.checked;
        updateGroupActionNote();
        scheduleGroupPreview();
      });
      tr.querySelector('.fld-local').addEventListener('input', e => {
        fld.local_path = e.target.value;
        updateGroupActionNote();
        scheduleGroupPreview();
      });
      tr.querySelector('.fld-sub').addEventListener('input', e => {
        fld.remote_subpath = e.target.value;
        const t = joinRemote($('group-remote').value, $('group-basepath').value, fld.remote_subpath);
        tr.querySelector('.target-preview').textContent = t ? '→ ' + t : 'Chưa chọn kho đích';
        scheduleGroupPreview();
      });
      tr.querySelector('.btn-fld-pick').addEventListener('click', () => pickLocalFolderForRow(idx));
      tr.querySelector('.btn-fld-run').addEventListener('click', () => runGroupAction(false, [fld.id]));
      tr.querySelector('.btn-fld-del').addEventListener('click', () => {
        state.currentGroup.folders.splice(idx, 1);
        updateGroupActionNote();
        renderFolderRows();
        scheduleGroupPreview();
      });
    });
  }

  async function suggestSubpathForFolder(fld, excludeIdx = -1) {
    const existing = state.currentGroup.folders
      .filter((_, i) => i !== excludeIdx)
      .map(f => f.remote_subpath)
      .filter(Boolean);
    try {
      const res = await api('POST', '/api/groups/suggest-subpath', {
        local_path: fld.local_path,
        existing
      });
      fld.remote_subpath = res.subpath;
    } catch {
      const parts = fld.local_path.replace(/\\/g, '/').replace(/\/+$/, '').split('/');
      fld.remote_subpath = parts[parts.length - 1] || 'Folder';
    }
    updateGroupActionNote();
    renderFolderRows();
    scheduleGroupPreview();
  }

  async function pickLocalFolderForRow(idx) {
    const fld = state.currentGroup.folders[idx];
    const apply = async picked => {
      fld.local_path = picked;
      if (!fld.remote_subpath) await suggestSubpathForFolder(fld, idx);
      else { updateGroupActionNote(); renderFolderRows(); scheduleGroupPreview(); }
    };
    try {
      const res = await api('POST', '/api/system/pick-folder', {
        title: 'Chọn thư mục local cần đồng bộ',
        initial_dir: fld.local_path || ''
      });
      if (res.path) await apply(res.path);
    } catch (e) {
      if (e.status === 501) openLocalBrowser(fld.local_path || '', apply);
      else toast(e.message, 'error');
    }
  }

  async function addLocalFolder() {
    const addWithPath = async picked => {
      const existing = state.currentGroup.folders.map(f => f.remote_subpath).filter(Boolean);
      let sub = '';
      try {
        const sr = await api('POST', '/api/groups/suggest-subpath', { local_path: picked, existing });
        sub = sr.subpath;
      } catch {
        const parts = picked.replace(/\\/g, '/').replace(/\/+$/, '').split('/');
        sub = parts[parts.length - 1] || 'Folder';
      }
      state.currentGroup.folders.push({
        id: genTempId(),
        local_path: picked,
        remote_subpath: sub,
        enabled: true,
        note: ''
      });
      updateGroupActionNote();
      renderFolderRows();
      scheduleGroupPreview();
    };

    try {
      const res = await api('POST', '/api/system/pick-folder', { title: 'Thêm thư mục local vào bộ đồng bộ' });
      if (res.path) await addWithPath(res.path);
    } catch (e) {
      if (e.status === 501) openLocalBrowser('', addWithPath);
      else toast(e.message, 'error');
    }
  }

  let groupPrevTimer = null;
  function scheduleGroupPreview() {
    clearTimeout(groupPrevTimer);
    groupPrevTimer = setTimeout(updateGroupPreview, 180);
  }

  async function updateGroupPreview() {
    const g = collectGroupFromForm();
    const banner = $('group-collision-banner');
    const pre = $('group-cmd-preview');
    const sumEl = $('group-cmd-summary');
    if (!g.folders || g.folders.length === 0) {
      banner.style.display = 'none';
      pre.textContent = 'Thêm ít nhất 1 thư mục để xem lệnh...';
      sumEl.textContent = 'Bấm để xem hoặc copy câu lệnh';
      state.groupPreviewText = '';
      state.groupPreviewValid = false;
      return;
    }
    try {
      const res = await api('POST', '/api/groups/preview', { group: g, dry_run: false });
      if (!res.valid) {
        banner.textContent = res.error || 'Cấu hình chưa hợp lệ';
        banner.style.display = 'block';
        pre.textContent = '# ' + (res.error || 'Chưa thể tạo lệnh');
        sumEl.textContent = 'Có cảnh báo trùng lặp';
        state.groupPreviewText = '';
        state.groupPreviewValid = false;
        return;
      }
      banner.style.display = 'none';
      const lines = (res.commands || []).map((c, i) => `[${i + 1}/${res.commands.length}] ${c.command_preview}`);
      state.groupPreviewText = lines.join('\n');
      state.groupPreviewValid = true;
      pre.textContent = state.groupPreviewText;
      sumEl.textContent = `${res.commands.length} lệnh sẵn sàng`;
    } catch (e) {
      pre.textContent = '# ' + e.message;
    }
  }

  async function saveCurrentGroup(silent = false) {
    const g = collectGroupFromForm();
    if (!g.name) {
      if (!silent) {
        toast('Vui lòng nhập tên bộ đồng bộ trước khi lưu.', 'error');
        $('group-name').focus();
      }
      return null;
    }
    try {
      const res = await api('POST', '/api/groups', g);
      state.data.sync_groups = res.groups || [];
      state.currentGroup = res.group;
      state.currentGroupId = res.group.id;
      updateBadges();
      renderGroupSelect();
      renderFolderRows();
      if (!silent) toast(`Đã lưu bộ "${res.group.name}" vào rclone-easy.json`, 'success');
      return res.group;
    } catch (e) {
      if (!silent) toast(e.message, 'error');
      return null;
    }
  }

  function deleteCurrentGroup() {
    if (!state.currentGroupId) return;
    openConfirm(
      'Xóa bộ đồng bộ',
      `<p>Bạn chắc chắn muốn xóa bộ <b>${esc(state.currentGroup.name)}</b> khỏi <code>rclone-easy.json</code>?</p><p class="muted">Dữ liệu trên máy tính và Google Drive không bị ảnh hưởng.</p>`,
      async () => {
        try {
          const res = await api('DELETE', `/api/groups/${encodeURIComponent(state.currentGroupId)}`);
          state.data.sync_groups = res.groups || [];
          updateBadges();
          loadGroupIntoForm(createBlankGroup());
          toast('Đã xóa bộ đồng bộ', 'success');
        } catch (e) {
          toast(e.message, 'error');
        }
      },
      true
    );
  }

  async function runGroupAction(dryRun, onlyFolderIDs = null) {
    let g = collectGroupFromForm();
    // Tự động lưu nếu đây là bộ đã lưu để tránh bị lệch "(0 thư mục)" với bản ghi JSON.
    if (g.id && g.name) {
      const saved = await saveCurrentGroup(true);
      if (saved) g = saved;
    }
    const doRun = async () => {
      try {
        const res = await api('POST', '/api/groups/run', {
          group: g,
          only_folder_ids: onlyFolderIDs || [],
          dry_run: dryRun
        });
        if (res.run_state) {
          state.runState = res.run_state;
          state.lastSseAt = Date.now();
          state.pendingLogs = [];
          renderConsoleHeader();
          renderBatchChips();
          renderProgressOnly();
          flushLogsDOM(res.run_state.logs || []);
          startElapsedClock();
        }
        toast(dryRun ? 'Đang chạy thử (Dry-run)...' : 'Đã bắt đầu đồng bộ!', 'info');
      } catch (e) {
        toast(e.message, 'error');
      }
    };

    if (!dryRun && state.data.settings.confirm_dangerous !== false && ['sync', 'bisync'].includes(g.mode)) {
      const count = onlyFolderIDs ? onlyFolderIDs.length : g.folders.filter(f => f.enabled).length;
      const msg = g.mode === 'sync'
        ? `Chế độ <b>sync</b> sẽ làm cho <b>${count} thư mục</b> trên kho <code>${esc(g.remote)}</code> giống hệt máy tính.${g.backup_deleted ? ' Các file cũ/bị xóa sẽ được chuyển an toàn vào <code>_Archive</code>.' : ' <b>Lưu ý:</b> Bạn đang tắt <code>_Archive</code>, file thừa ở đích sẽ bị xóa!'}`
        : `Chế độ <b>bisync</b> sẽ đồng bộ 2 chiều cho <b>${count} thư mục</b>.`;
      openConfirm('Xác nhận đồng bộ dữ liệu thật', `<p>${msg}</p><p class="muted">Mẹo: Lần đầu nên chạy nút <b>Chạy thử (Dry-run)</b> trước.</p>`, doRun);
      return;
    }
    await doRun();
  }

  // ---------------- Single Task & Presets ----------------
  function collectSingleConfig() {
    const action = $('sng-action').value;
    const src = state.singleSrcType === 'local'
      ? { type: 'local', remote: '', path: $('sng-src-local').value.trim() }
      : { type: 'remote', remote: $('sng-src-remote').value, path: $('sng-src-rpath').value.trim() };
    const dst = state.singleDstType === 'local'
      ? { type: 'local', remote: '', path: $('sng-dst-local').value.trim() }
      : { type: 'remote', remote: $('sng-dst-remote').value, path: $('sng-dst-rpath').value.trim() };
    return {
      action,
      source: src,
      dest: dst,
      update_only: $('sng-update').checked,
      skip_existing: $('sng-skip-existing').checked,
      fast_list: $('sng-fast-list').checked,
      checksum: $('sng-checksum').checked,
      transfers: parseInt($('sng-transfers').value, 10) || 4,
      checkers: parseInt($('sng-checkers').value, 10) || 8,
      excludes: parseLines($('sng-excludes').value),
      includes: [],
      extra_flags: $('sng-extra').value.trim()
    };
  }

  function applySingleConfig(cfg) {
    $('sng-action').value = cfg.action || 'copy';
    $('sng-transfers').value = cfg.transfers || 4;
    $('sng-checkers').value = cfg.checkers || 8;
    $('sng-fast-list').checked = !!cfg.fast_list;
    $('sng-update').checked = !!cfg.update_only;
    $('sng-skip-existing').checked = !!cfg.skip_existing;
    $('sng-checksum').checked = !!cfg.checksum;
    $('sng-excludes').value = (cfg.excludes || []).join('\n');
    $('sng-extra').value = cfg.extra_flags || '';

    setEpType('src', cfg.source?.type || 'local');
    if (state.singleSrcType === 'local') $('sng-src-local').value = cfg.source?.path || '';
    else { $('sng-src-remote').value = cfg.source?.remote || ''; $('sng-src-rpath').value = cfg.source?.path || ''; }

    setEpType('dst', cfg.dest?.type || 'remote');
    if (state.singleDstType === 'local') $('sng-dst-local').value = cfg.dest?.path || '';
    else { $('sng-dst-remote').value = cfg.dest?.remote || ''; $('sng-dst-rpath').value = cfg.dest?.path || ''; }

    updateSingleDestVisibility();
    scheduleSinglePreview();
  }

  function setEpType(which, type) {
    if (which === 'src') {
      state.singleSrcType = type;
      $('sng-src-local-wrap').style.display = type === 'local' ? 'block' : 'none';
      $('sng-src-remote-wrap').style.display = type === 'remote' ? 'block' : 'none';
    } else {
      state.singleDstType = type;
      $('sng-dst-local-wrap').style.display = type === 'local' ? 'block' : 'none';
      $('sng-dst-remote-wrap').style.display = type === 'remote' ? 'block' : 'none';
    }
    document.querySelectorAll(`.seg-toggle[data-ep="${which}"] button`).forEach(b => {
      b.classList.toggle('active', b.dataset.type === type);
    });
  }

  function updateSingleDestVisibility() {
    const a = $('sng-action').value;
    const needsDest = ['copy', 'sync', 'move', 'bisync', 'check'].includes(a);
    $('sng-dest-box').style.opacity = needsDest ? '1' : '0.45';
    $('btn-sng-swap').disabled = !needsDest;
  }

  let sngPrevTimer = null;
  function scheduleSinglePreview() {
    clearTimeout(sngPrevTimer);
    sngPrevTimer = setTimeout(async () => {
      try {
        const res = await api('POST', '/api/preview', { config: collectSingleConfig(), dry_run: false });
        state.singlePreviewText = res.valid ? res.command_preview : '';
        $('sng-cmd-preview').textContent = res.valid ? res.command_preview : '# ' + (res.error || 'Chưa hợp lệ');
      } catch (e) {
        $('sng-cmd-preview').textContent = '# ' + e.message;
      }
    }, 180);
  }

  async function runSingle(dryRun, cfgOverride = null, presetId = '', presetName = '') {
    const cfg = cfgOverride || collectSingleConfig();
    const execRun = async () => {
      try {
        const res = await api('POST', '/api/run', { config: cfg, dry_run: dryRun, preset_id: presetId, preset_name: presetName });
        if (res.run_state) {
          state.runState = res.run_state;
          state.lastSseAt = Date.now();
          state.pendingLogs = [];
          renderConsoleHeader();
          renderBatchChips();
          renderProgressOnly();
          flushLogsDOM(res.run_state.logs || []);
          startElapsedClock();
        }
        toast(dryRun ? 'Đang chạy thử lệnh đơn...' : 'Đã bắt đầu chạy!', 'info');
      } catch (e) {
        toast(e.message, 'error');
      }
    };
    if (!dryRun && state.data.settings.confirm_dangerous !== false && ['sync', 'move', 'bisync', 'delete'].includes(cfg.action)) {
      openConfirm(
        'Xác nhận lệnh có thể thay đổi/xóa dữ liệu',
        `<p>Hành động <code>${esc(cfg.action)}</code> có thể ghi đè hoặc xóa file. Bạn có chắc muốn chạy thật không?</p>`,
        execRun
      );
      return;
    }
    await execRun();
  }

  function saveCurrentAsPreset() {
    const cfg = collectSingleConfig();
    openConfirm(
      'Lưu làm mẫu lệnh đơn',
      `<div class="field"><label for="modal-preset-name">Tên mẫu</label><input id="modal-preset-name" type="text" placeholder="Ví dụ: Kiểm tra dung lượng Drive mã hóa"></div>`,
      async () => {
        const name = $('modal-preset-name').value.trim();
        if (!name) { toast('Tên mẫu không được để trống', 'error'); return; }
        try {
          const res = await api('POST', '/api/presets', { name, config: cfg, pinned: false });
          state.data.presets = res.presets || [];
          updateBadges();
          renderPresets();
          toast(`Đã lưu mẫu "${name}"`, 'success');
        } catch (e) {
          toast(e.message, 'error');
        }
      }
    );
    setTimeout(() => $('modal-preset-name')?.focus(), 50);
  }

  function renderPresets() {
    const q = ($('preset-search').value || '').trim().toLowerCase();
    const box = $('presets-list');
    const items = [...(state.data.presets || [])]
      .filter(p => !q || p.name.toLowerCase().includes(q) || (p.config?.action || '').includes(q))
      .sort((a, b) => (!!b.pinned - !!a.pinned) || a.name.localeCompare(b.name, 'vi'));

    if (items.length === 0) {
      box.innerHTML = '<div class="empty-inline">Chưa có mẫu lệnh đơn nào.</div>';
      return;
    }
    box.innerHTML = items.map(p => `
      <div class="entry-card">
        <div class="entry-top">
          <div>
            <strong>${p.pinned ? '★ ' : ''}${esc(p.name)}</strong>
            <div class="entry-meta">
              <span class="pill pill-muted">${esc(p.config?.action || '')}</span>
              <span>Đã chạy: ${p.run_count || 0} lần</span>
              ${p.last_run_at ? `<span>Gần nhất: ${esc(formatTime(p.last_run_at))}</span>` : ''}
            </div>
          </div>
          <div class="btn-row">
            <button class="btn btn-secondary btn-sm" data-pre-load="${esc(p.id)}" type="button">Nạp lại</button>
            <button class="btn btn-secondary btn-sm" data-pre-dry="${esc(p.id)}" type="button">Thử</button>
            <button class="btn btn-primary btn-sm" data-pre-run="${esc(p.id)}" type="button">Chạy</button>
            <button class="btn btn-ghost btn-sm danger-text" data-pre-del="${esc(p.id)}" type="button">Xóa</button>
          </div>
        </div>
      </div>
    `).join('');

    box.querySelectorAll('[data-pre-load]').forEach(b => b.addEventListener('click', () => {
      const p = state.data.presets.find(x => x.id === b.dataset.preLoad);
      if (p) applySingleConfig(p.config);
      toast('Đã nạp mẫu vào form', 'info');
    }));
    box.querySelectorAll('[data-pre-dry]').forEach(b => b.addEventListener('click', () => {
      const p = state.data.presets.find(x => x.id === b.dataset.preDry);
      if (p) runSingle(true, p.config, p.id, p.name);
    }));
    box.querySelectorAll('[data-pre-run]').forEach(b => b.addEventListener('click', () => {
      const p = state.data.presets.find(x => x.id === b.dataset.preRun);
      if (p) runSingle(false, p.config, p.id, p.name);
    }));
    box.querySelectorAll('[data-pre-del]').forEach(b => b.addEventListener('click', async () => {
      try {
        const res = await api('DELETE', `/api/presets/${encodeURIComponent(b.dataset.preDel)}`);
        state.data.presets = res.presets || [];
        updateBadges();
        renderPresets();
        toast('Đã xóa mẫu', 'success');
      } catch (e) { toast(e.message, 'error'); }
    }));
  }

  // ---------------- History ----------------
  function renderHistory() {
    const q = ($('history-search').value || '').trim().toLowerCase();
    const flt = $('history-filter').value;
    const box = $('history-list');

    const list = (state.data.history || []).filter(h => {
      if (flt === 'group' && h.kind !== 'group') return false;
      if (flt === 'single' && h.kind !== 'single') return false;
      if (['success', 'partial', 'failed'].includes(flt) && h.status !== flt) return false;
      if (flt === 'dryrun' && !h.dry_run) return false;
      if (!q) return true;
      const hay = [h.group_name, h.preset_name, h.command_preview, h.error_summary].join(' ').toLowerCase();
      return hay.includes(q);
    });

    if (list.length === 0) {
      box.innerHTML = '<div class="empty-inline">Chưa có lịch sử phù hợp.</div>';
      return;
    }

    box.innerHTML = list.map(h => {
      const isGrp = h.kind === 'group';
      const title = isGrp ? (h.group_name || 'Đồng bộ nhóm thư mục') : (h.preset_name || h.config?.action || 'Lệnh đơn');
      const failedIds = isGrp ? (h.items || []).filter(it => it.status === 'failed' || it.status === 'cancelled').map(it => it.folder_id) : [];

      const itemsHtml = isGrp && (h.items || []).length > 0
        ? `<div class="hist-items">${h.items.map(it => `
            <div class="hist-item-row">
              <span><strong>${esc(it.local_path)}</strong> → <code>${esc(it.remote_target)}</code></span>
              <span class="btn-row">
                ${it.error_summary ? `<span class="danger-text" style="max-width:280px; overflow:hidden; text-overflow:ellipsis; white-space:nowrap" title="${esc(it.error_summary)}">${esc(it.error_summary)}</span>` : ''}
                <span class="pill pill-${esc(it.status)}">${esc(statusLabel(it.status))}</span>
              </span>
            </div>
          `).join('')}</div>`
        : '';

      return `
        <div class="entry-card">
          <div class="entry-top">
            <div>
              <strong>${esc(title)}</strong>
              <div class="entry-meta">
                <span class="pill pill-${esc(h.status)}">${esc(statusLabel(h.status))}</span>
                ${h.dry_run ? '<span class="pill pill-running">Dry-run</span>' : ''}
                <span class="pill pill-muted">${isGrp ? `Nhóm (${h.success_count}/${h.total_count})` : 'Lệnh đơn'}</span>
                <span>${esc(formatTime(h.started_at))}</span>
                <span>${esc(formatDuration(h.duration_ms))}</span>
              </div>
            </div>
            <div class="btn-row">
              ${failedIds.length > 0 && h.group_snapshot ? `<button class="btn btn-accent-soft btn-sm" data-his-retry-failed="${esc(h.id)}" type="button">Chạy lại ${failedIds.length} lỗi</button>` : ''}
              <button class="btn btn-secondary btn-sm" data-his-load="${esc(h.id)}" type="button">Nạp lại</button>
              <button class="btn btn-secondary btn-sm" data-his-rerun="${esc(h.id)}" type="button">Chạy lại</button>
              <button class="btn btn-secondary btn-sm" data-his-log="${esc(h.id)}" type="button">Xem log</button>
              <button class="btn btn-ghost btn-sm danger-text" data-his-del="${esc(h.id)}" type="button">Xóa</button>
            </div>
          </div>
          ${h.error_summary ? `<div class="muted danger-text mt-xs">${esc(h.error_summary)}</div>` : ''}
          ${itemsHtml}
        </div>
      `;
    }).join('');

    box.querySelectorAll('[data-his-load]').forEach(b => b.addEventListener('click', () => {
      const h = state.data.history.find(x => x.id === b.dataset.hisLoad);
      if (!h) return;
      if (h.kind === 'group' && h.group_snapshot) {
        loadGroupIntoForm(h.group_snapshot);
        switchTab('groups');
      } else if (h.config) {
        applySingleConfig(h.config);
        switchTab('single');
      }
      toast('Đã nạp cấu hình từ lịch sử', 'info');
    }));

    box.querySelectorAll('[data-his-rerun]').forEach(b => b.addEventListener('click', () => {
      const h = state.data.history.find(x => x.id === b.dataset.hisRerun);
      if (!h) return;
      if (h.kind === 'group' && h.group_snapshot) {
        api('POST', '/api/groups/run', { group: h.group_snapshot, dry_run: h.dry_run })
          .then(res => {
            if (res.run_state) {
              state.runState = res.run_state;
              state.lastSseAt = Date.now();
              renderConsoleHeader(); renderBatchChips(); renderProgressOnly(); flushLogsDOM(res.run_state.logs || []);
              startElapsedClock();
            }
            toast('Đã chạy lại bộ đồng bộ', 'info');
          })
          .catch(e => toast(e.message, 'error'));
      } else if (h.config) {
        runSingle(h.dry_run, h.config, h.preset_id || '', h.preset_name || '');
      }
    }));

    box.querySelectorAll('[data-his-retry-failed]').forEach(b => b.addEventListener('click', () => {
      const h = state.data.history.find(x => x.id === b.dataset.hisRetryFailed);
      if (!h || !h.group_snapshot) return;
      const failedIds = (h.items || []).filter(it => it.status === 'failed' || it.status === 'cancelled').map(it => it.folder_id);
      api('POST', '/api/groups/run', { group: h.group_snapshot, only_folder_ids: failedIds, dry_run: h.dry_run })
        .then(res => {
          if (res.run_state) {
            state.runState = res.run_state;
            state.lastSseAt = Date.now();
            renderConsoleHeader(); renderBatchChips(); renderProgressOnly(); flushLogsDOM(res.run_state.logs || []);
            startElapsedClock();
          }
          toast(`Đang chạy lại ${failedIds.length} thư mục lỗi`, 'info');
        })
        .catch(e => toast(e.message, 'error'));
    }));

    box.querySelectorAll('[data-his-log]').forEach(b => b.addEventListener('click', () => {
      const h = state.data.history.find(x => x.id === b.dataset.hisLog);
      if (!h) return;
      const cmdBlock = h.command_preview ? `$ ${h.command_preview}\n\n` : '';
      state.lastLogModalText = cmdBlock + (h.log_tail || '(Chưa có log)');
      $('log-modal-title').textContent = `Log — ${h.group_name || h.preset_name || h.id}`;
      $('log-modal-content').textContent = state.lastLogModalText;
      $('modal-log').style.display = 'flex';
    }));

    box.querySelectorAll('[data-his-del]').forEach(b => b.addEventListener('click', async () => {
      try {
        const res = await api('DELETE', `/api/history/${encodeURIComponent(b.dataset.hisDel)}`);
        state.data.history = res.history || [];
        updateBadges();
        renderHistory();
      } catch (e) { toast(e.message, 'error'); }
    }));
  }

  // ---------------- Settings ----------------
  function renderSettings() {
    const st = state.data.settings || {};
    $('set-rclone-path').value = st.rclone_path || '';
    $('set-datafile-path').value = state.dataFile || '';
    $('set-transfers').value = st.default_transfers || 4;
    $('set-checkers').value = st.default_checkers || 8;
    $('set-max-history').value = st.max_history || 200;
    $('set-theme').value = st.theme || 'system';
    $('set-confirm-dangerous').checked = st.confirm_dangerous !== false;
    updateRclonePill();
    renderSettingsRemotes();
  }

  async function saveSettings() {
    const st = {
      rclone_path: $('set-rclone-path').value.trim(),
      default_transfers: parseInt($('set-transfers').value, 10) || 4,
      default_checkers: parseInt($('set-checkers').value, 10) || 8,
      max_history: parseInt($('set-max-history').value, 10) || 200,
      theme: $('set-theme').value,
      confirm_dangerous: $('set-confirm-dangerous').checked
    };
    try {
      const res = await api('PUT', '/api/settings', st);
      state.data.settings = res.settings;
      state.rclone = res.rclone;
      applyTheme(st.theme);
      updateRclonePill();
      await loadRemotes(true, true);
      toast('Đã lưu cài đặt vào rclone-easy.json', 'success');
    } catch (e) {
      toast(e.message, 'error');
    }
  }

  // ---------------- 1-Click Connect Google Drive Modal ----------------
  function openGDriveModal() {
    $('gdrive-use-custom-id').checked = false;
    $('gdrive-custom-id-panel').style.display = 'none';
    $('gdrive-client-id').value = '';
    $('gdrive-client-secret').value = '';
    $('gdrive-connecting-note').style.display = 'none';
    $('btn-submit-gdrive').disabled = false;
    $('modal-gdrive').style.display = 'flex';
    setTimeout(() => $('gdrive-name-input')?.focus(), 50);
  }

  async function submitConnectGDrive() {
    const name = $('gdrive-name-input').value.trim() || 'gdrive';
    const useCustom = $('gdrive-use-custom-id').checked;
    const client_id = useCustom ? $('gdrive-client-id').value.trim() : '';
    const client_secret = useCustom ? $('gdrive-client-secret').value.trim() : '';

    if (useCustom && (!client_id || !client_secret)) {
      toast('Vui lòng nhập đầy đủ cả Client ID và Client Secret (hoặc bỏ tích để dùng mặc định của rclone).', 'error');
      if (!client_id) $('gdrive-client-id').focus();
      else $('gdrive-client-secret').focus();
      return;
    }

    const btn = $('btn-submit-gdrive');
    btn.disabled = true;
    $('gdrive-connecting-note').style.display = 'block';
    const ctrl = new AbortController();
    state.gdriveAbort = ctrl;
    try {
      const res = await api('POST', '/api/remotes/connect-gdrive', { name, client_id, client_secret }, { signal: ctrl.signal });
      if (res.rclone) { state.rclone = res.rclone; updateRclonePill(); }
      state.remotes = res.remotes || [];
      renderRemoteSelects();
      renderSettingsRemotes();
      updateSetupBanner();
      updateRemoteBadge();
      $('modal-gdrive').style.display = 'none';
      toast(`Đã kết nối Google Drive (${res.created_name})!`, 'success');
    } catch (e) {
      if (e.name !== 'AbortError') toast(e.message, 'error');
    } finally {
      state.gdriveAbort = null;
      btn.disabled = false;
      $('gdrive-connecting-note').style.display = 'none';
      $('gdrive-client-secret').value = '';
    }
  }

  // ---------------- Crypt Wizard ----------------
  function openCryptWizard() {
    renderRemoteSelects();
    $('crypt-password').value = '';
    $('crypt-password-confirm').value = '';
    $('crypt-salt').value = '';
    $('modal-crypt').style.display = 'flex';
  }

  async function submitCryptWizard() {
    const pw = $('crypt-password').value;
    const pw2 = $('crypt-password-confirm').value;
    if (pw !== pw2) {
      toast('Mật khẩu nhập lại không khớp!', 'error');
      return;
    }
    const payload = {
      crypt_name: $('crypt-name').value.trim(),
      base_remote: $('crypt-base-remote').value,
      folder_name: $('crypt-folder-name').value.trim(),
      password: pw,
      salt: $('crypt-salt').value,
      filename_encryption: $('crypt-fn-enc').value,
      dir_name_encryption: $('crypt-dir-enc').checked
    };
    const btn = $('btn-submit-crypt');
    btn.disabled = true;
    try {
      const res = await api('POST', '/api/remotes/create-crypt', payload);
      if (res.rclone) { state.rclone = res.rclone; updateRclonePill(); }
      state.remotes = res.remotes || [];
      state.currentGroup.remote = res.created_name;
      renderRemoteSelects();
      $('group-remote').value = res.created_name;
      updateSetupBanner();
      updateRemoteBadge();
      updateGroupActionNote();
      renderSettingsRemotes();
      renderFolderRows();
      scheduleGroupPreview();
      $('modal-crypt').style.display = 'none';
      toast(`Đã tạo và chọn kho mã hóa ${res.created_name}`, 'success');
    } catch (e) {
      toast(e.message, 'error');
    } finally {
      btn.disabled = false;
      $('crypt-password').value = '';
      $('crypt-password-confirm').value = '';
      $('crypt-salt').value = '';
    }
  }

  // ---------------- Folder Browser Modal (Local + Cloud with mkdir) ----------------
  function openLocalBrowser(initialDir, onPick) {
    state.browserCtx = { kind: 'local', current: '', parent: '', onPick };
    $('browser-title').textContent = 'Chọn thư mục trên máy tính';
    $('browser-notice').style.display = 'none';
    $('browser-mkdir-row').style.display = 'none';
    $('modal-browser').style.display = 'flex';
    loadBrowserDir(initialDir || '');
  }

  function openRemoteBrowser(remote, initialPath, onPick) {
    if (!remote) {
      toast('Vui lòng chọn Remote trước khi duyệt Cloud.', 'error');
      return;
    }
    state.browserCtx = { kind: 'remote', remote, current: initialPath || '', onPick };
    $('browser-title').textContent = `Duyệt thư mục trên ${remote}`;
    $('browser-new-folder').value = '';
    $('browser-mkdir-row').style.display = 'flex';
    $('modal-browser').style.display = 'flex';
    loadBrowserDir(initialPath || '');
  }

  function renderBrowserRemoteResult(res) {
    const ctx = state.browserCtx;
    const listEl = $('browser-list');
    const noticeEl = $('browser-notice');
    ctx.current = res.path || '';
    $('browser-current-path').value = `${ctx.remote}${ctx.current}`;
    if (res.notice) {
      noticeEl.textContent = res.notice;
      noticeEl.style.display = 'block';
    } else {
      noticeEl.style.display = 'none';
    }
    if (!res.dirs || res.dirs.length === 0) {
      listEl.innerHTML = '<div class="muted" style="padding:14px">Chưa có thư mục con. Bạn có thể tạo mới ở ô bên dưới hoặc bấm <b>Chọn thư mục này</b>.</div>';
      return;
    }
    listEl.innerHTML = res.dirs.map(d => {
      const next = ctx.current ? `${ctx.current}/${d}` : d;
      return `<button class="browser-row" type="button" data-path="${esc(next)}">☁ ${esc(d)}</button>`;
    }).join('');
    listEl.querySelectorAll('.browser-row').forEach(b => b.addEventListener('click', () => loadBrowserDir(b.dataset.path)));
  }

  async function loadBrowserDir(target) {
    const ctx = state.browserCtx;
    const listEl = $('browser-list');
    $('browser-notice').style.display = 'none';
    listEl.innerHTML = '<div class="muted" style="padding:14px">Đang tải...</div>';
    try {
      if (ctx.kind === 'local') {
        const res = await api('GET', `/api/fs/list?path=${encodeURIComponent(target)}`);
        ctx.current = res.current;
        ctx.parent = res.parent;
        $('browser-current-path').value = res.current || 'Danh sách ổ đĩa';
        if (!res.entries || res.entries.length === 0) {
          listEl.innerHTML = '<div class="muted" style="padding:14px">Thư mục trống (không có thư mục con).</div>';
          return;
        }
        listEl.innerHTML = res.entries.map(e => `
          <button class="browser-row" type="button" data-path="${esc(e.path)}">▸ ${esc(e.name)}</button>
        `).join('');
        listEl.querySelectorAll('.browser-row').forEach(b => b.addEventListener('click', () => loadBrowserDir(b.dataset.path)));
      } else {
        const res = await api('GET', `/api/remotes/lsdirs?remote=${encodeURIComponent(ctx.remote)}&path=${encodeURIComponent(target)}`);
        renderBrowserRemoteResult(res);
      }
    } catch (e) {
      listEl.innerHTML = `<div class="danger-text" style="padding:14px">${esc(e.message)}</div>`;
    }
  }

  async function createFolderInRemoteBrowser() {
    const ctx = state.browserCtx;
    if (!ctx || ctx.kind !== 'remote') return;
    const name = $('browser-new-folder').value.trim().replace(/^\/+|\/+$/g, '');
    if (!name) {
      toast('Nhập tên thư mục cần tạo trước.', 'error');
      $('browser-new-folder').focus();
      return;
    }
    const targetPath = ctx.current ? `${ctx.current}/${name}` : name;
    const btn = $('btn-browser-mkdir');
    btn.disabled = true;
    try {
      const res = await api('POST', '/api/remotes/mkdir', { remote: ctx.remote, path: targetPath });
      $('browser-new-folder').value = '';
      renderBrowserRemoteResult(res);
      toast(`Đã tạo thư mục ${targetPath}`, 'success');
    } catch (e) {
      toast(e.message, 'error');
    } finally {
      btn.disabled = false;
    }
  }

  // ---------------- Confirm modal ----------------
  function openConfirm(title, htmlBody, onOk, isDanger = false) {
    $('confirm-title').textContent = title;
    $('confirm-body').innerHTML = htmlBody;
    const btn = $('btn-confirm-ok');
    btn.className = isDanger ? 'btn btn-danger' : 'btn btn-primary';
    state.confirmCallback = onOk;
    $('modal-confirm').style.display = 'flex';
  }

  // ---------------- Anti-freeze Console & SSE ----------------
  function renderConsoleHeader() {
    const rs = state.runState;
    const drawer = $('console-drawer');
    if (!rs || (!rs.running && (!rs.logs || rs.logs.length === 0))) {
      drawer.style.display = 'none';
      return;
    }
    drawer.style.display = 'block';
    const pill = $('run-status-pill');
    if (rs.running) {
      pill.className = 'pill pill-running';
      pill.textContent = rs.dry_run ? 'Đang chạy thử' : 'Đang chạy';
    } else {
      const finalSt = rs.status || rs.lastStatus || 'success';
      pill.className = `pill pill-${finalSt}`;
      pill.textContent = statusLabel(finalSt);
      if (rs.duration_ms !== undefined && rs.duration_ms !== null && rs.duration_ms >= 0) {
        $('run-elapsed').textContent = formatDuration(rs.duration_ms);
      }
    }
    $('run-title').textContent = rs.title || 'Tác vụ rclone';
    $('btn-stop-run').style.display = rs.running ? 'inline-flex' : 'none';
    $('btn-close-console').style.display = rs.running ? 'none' : 'inline-flex';
    $('run-log-viewport').style.display = state.logBodyOpen ? 'block' : 'none';
    $('btn-toggle-log-body').textContent = state.logBodyOpen ? 'Ẩn log' : 'Hiện log';
  }

  function renderBatchChips() {
    const rs = state.runState;
    if (rs && rs.kind === 'group' && rs.total_items > 0) {
      const done = (rs.items || []).filter(i => ['success', 'failed', 'skipped', 'cancelled'].includes(i.status)).length;
      $('run-batch-counter').textContent = `Tiến độ nhóm: ${done}/${rs.total_items} thư mục`;
      $('run-batch-chips').innerHTML = (rs.items || []).map(it => `
        <span class="pill pill-${esc(it.status)}" title="${esc(it.remote_target)}">${esc(it.local_path.replace(/\\/g, '/').split('/').pop() || it.local_path)}: ${esc(statusLabel(it.status))}</span>
      `).join('');
    } else {
      $('run-batch-counter').textContent = '';
      $('run-batch-chips').innerHTML = '';
    }
  }

  function renderProgressOnly() {
    const rs = state.runState;
    if (rs && rs.progress) {
      const p = rs.progress;
      $('run-progress-text').textContent = `${p.transferred || ''} · ${p.speed || ''}${p.eta ? ' · ETA ' + p.eta : ''}`;
      $('run-progress-fill').style.width = p.has_percent ? `${Math.min(100, Math.max(0, p.percent))}%` : (rs.running ? '40%' : '100%');
    } else if (rs && !rs.running) {
      $('run-progress-text').textContent = 'Hoàn tất';
      $('run-progress-fill').style.width = '100%';
    } else {
      $('run-progress-text').textContent = 'Đang quét file...';
      $('run-progress-fill').style.width = '10%';
    }
  }

  function flushLogsDOM(lines) {
    const logEl = $('run-log-viewport');
    const slice = lines.length > MAX_DOM_LOG_LINES ? lines.slice(-MAX_DOM_LOG_LINES) : lines;
    logEl.textContent = slice.join('\n');
    if (state.logBodyOpen) {
      logEl.scrollTop = logEl.scrollHeight;
    }
  }

  function scheduleLogFlush() {
    if (state.logFlushTimer) return;
    state.logFlushTimer = setTimeout(() => {
      state.logFlushTimer = null;
      if (state.logFlushRAF) return;
      state.logFlushRAF = requestAnimationFrame(() => {
        state.logFlushRAF = null;
        if (state.pendingLogs.length === 0) return;
        if (!state.runState.logs) state.runState.logs = [];
        state.runState.logs.push(...state.pendingLogs);
        state.pendingLogs.length = 0;
        if (state.runState.logs.length > MAX_DOM_LOG_LINES) {
          state.runState.logs = state.runState.logs.slice(-MAX_DOM_LOG_LINES);
        }
        if (state.logBodyOpen) {
          flushLogsDOM(state.runState.logs);
        }
      });
    }, 150);
  }

  function enqueueLogs(lines) {
    if (!lines || lines.length === 0) return;
    state.pendingLogs.push(...lines);
    if (state.pendingLogs.length > MAX_DOM_LOG_LINES * 2) {
      state.pendingLogs = state.pendingLogs.slice(-MAX_DOM_LOG_LINES);
    }
    scheduleLogFlush();
  }

  async function finalizeRunUI(status, durationMs, showToast) {
    const finalStatus = status || state.runState.status || state.runState.lastStatus || 'success';
    clearInterval(state.elapsedTimer);
    state.elapsedTimer = null;
    if (state.pendingLogs.length > 0) {
      if (!state.runState.logs) state.runState.logs = [];
      state.runState.logs.push(...state.pendingLogs);
      state.pendingLogs.length = 0;
      if (state.runState.logs.length > MAX_DOM_LOG_LINES) {
        state.runState.logs = state.runState.logs.slice(-MAX_DOM_LOG_LINES);
      }
    }
    state.runState.running = false;
    state.runState.status = finalStatus;
    state.runState.lastStatus = finalStatus;
    if (durationMs !== undefined && durationMs !== null) {
      state.runState.duration_ms = durationMs;
      $('run-elapsed').textContent = formatDuration(durationMs);
    }
    renderConsoleHeader();
    renderBatchChips();
    renderProgressOnly();
    flushLogsDOM(state.runState.logs || []);
    renderFolderRows();
    if (showToast) {
      toast(`Hoàn tất: ${statusLabel(finalStatus)}`, finalStatus === 'success' ? 'success' : 'error');
    }
    try {
      const boot = await api('GET', '/api/bootstrap');
      state.data = boot.data;
      if (boot.run_state && !boot.run_state.running && !state.runState.running) {
        state.runState.status = boot.run_state.status || finalStatus;
        state.runState.duration_ms = boot.run_state.duration_ms ?? state.runState.duration_ms;
        renderConsoleHeader();
      }
      updateBadges();
      renderGroupSelect();
      renderHistory();
      renderPresets();
    } catch {}
  }

  function startElapsedClock() {
    clearInterval(state.elapsedTimer);
    let polling = false;
    state.elapsedTimer = setInterval(async () => {
      if (!state.runState?.running) {
        clearInterval(state.elapsedTimer);
        state.elapsedTimer = null;
        return;
      }
      if (state.runState.started_at) {
        const ms = Date.now() - new Date(state.runState.started_at).getTime();
        $('run-elapsed').textContent = formatDuration(ms);
      }
      if (!polling && Date.now() - (state.lastSseAt || 0) > 2500) {
        polling = true;
        try {
          const boot = await api('GET', '/api/bootstrap');
          if (boot.run_state && !boot.run_state.running && state.runState?.running) {
            state.runState = boot.run_state;
            state.data = boot.data;
            await finalizeRunUI(boot.run_state.status || 'success', boot.run_state.duration_ms || 0, true);
          }
        } catch {}
        polling = false;
      }
    }, 1000);
  }

  function connectSSE() {
    if (state.sse) state.sse.close();
    const es = new EventSource('/api/events');
    state.sse = es;

    es.addEventListener('state', e => {
      state.lastSseAt = Date.now();
      const prevRunning = !!state.runState?.running;
      state.runState = JSON.parse(e.data);
      if (prevRunning && !state.runState.running) {
        finalizeRunUI(state.runState.status || 'success', state.runState.duration_ms || 0, true);
        return;
      }
      renderConsoleHeader();
      renderBatchChips();
      renderProgressOnly();
      flushLogsDOM(state.runState.logs || []);
      if (state.runState.running) startElapsedClock();
    });

    es.addEventListener('job_start', e => {
      state.lastSseAt = Date.now();
      state.pendingLogs = [];
      state.runState = JSON.parse(e.data);
      state.runState.lastStatus = 'running';
      state.runState.status = 'running';
      renderConsoleHeader();
      renderBatchChips();
      renderProgressOnly();
      flushLogsDOM(state.runState.logs || []);
      renderFolderRows();
      startElapsedClock();
    });

    es.addEventListener('job_item_start', e => {
      state.lastSseAt = Date.now();
      const payload = JSON.parse(e.data);
      if (state.runState.items && state.runState.items[payload.index]) {
        state.runState.items[payload.index] = payload.item;
      }
      state.runState.progress = null;
      renderBatchChips();
      renderProgressOnly();
      renderFolderRows();
    });

    es.addEventListener('job_item_end', e => {
      state.lastSseAt = Date.now();
      const payload = JSON.parse(e.data);
      if (state.runState.items && state.runState.items[payload.index]) {
        state.runState.items[payload.index] = payload.item;
      }
      renderBatchChips();
      renderFolderRows();
    });

    es.addEventListener('job_progress', e => {
      state.lastSseAt = Date.now();
      state.runState.progress = JSON.parse(e.data);
      renderProgressOnly();
    });

    es.addEventListener('job_log', e => {
      state.lastSseAt = Date.now();
      const { line } = JSON.parse(e.data);
      if (line) enqueueLogs([line]);
    });

    es.addEventListener('job_logs', e => {
      state.lastSseAt = Date.now();
      const { lines } = JSON.parse(e.data);
      if (Array.isArray(lines) && lines.length > 0) enqueueLogs(lines);
    });

    es.addEventListener('job_end', e => {
      state.lastSseAt = Date.now();
      const entry = JSON.parse(e.data);
      finalizeRunUI(entry.status, entry.duration_ms, true);
    });
  }

  // ---------------- Wire Events ----------------
  function bindEvents() {
    document.querySelectorAll('.nav-item').forEach(btn => {
      btn.addEventListener('click', () => switchTab(btn.dataset.tab));
    });

    document.querySelectorAll('[data-close]').forEach(btn => {
      btn.addEventListener('click', () => {
        const id = btn.dataset.close;
        if (id === 'modal-gdrive' && state.gdriveAbort) {
          state.gdriveAbort.abort();
        }
        $(id).style.display = 'none';
      });
    });

    $('btn-theme-toggle').addEventListener('click', cycleTheme);
    $('btn-reveal-sidebar').addEventListener('click', () => api('POST', '/api/system/reveal-data').catch(e => toast(e.message, 'error')));
    $('btn-quit').addEventListener('click', () => {
      api('POST', '/api/shutdown').then(() => {
        document.body.innerHTML = '<div style="display:flex;height:100vh;align-items:center;justify-content:center;font-family:Segoe UI,sans-serif"><h2>Đã đóng Rclone Easy an toàn.</h2></div>';
      }).catch(() => window.close());
    });

    // Tự động dò lại rclone & remote khi người dùng quay lại cửa sổ (khỏi phải tắt mở lại app!).
    window.addEventListener('focus', () => {
      if (state.runState?.running) return;
      const now = Date.now();
      if (now - state.lastFocusRefreshAt < 3000) return;
      state.lastFocusRefreshAt = now;
      loadRemotes(true, true);
    });

    // Banner setup shortcuts
    $('btn-banner-connect-gdrive').addEventListener('click', openGDriveModal);
    $('btn-banner-create-crypt').addEventListener('click', openCryptWizard);
    $('btn-warn-create-crypt').addEventListener('click', openCryptWizard);

    // Group events
    $('group-select').addEventListener('change', e => {
      const id = e.target.value;
      if (!id) { loadGroupIntoForm(createBlankGroup()); return; }
      const g = (state.data.sync_groups || []).find(x => x.id === id);
      if (g) loadGroupIntoForm(g);
    });
    $('btn-new-group').addEventListener('click', () => loadGroupIntoForm(createBlankGroup()));
    $('btn-save-group').addEventListener('click', () => saveCurrentGroup(false));
    $('btn-delete-group').addEventListener('click', deleteCurrentGroup);

    $('group-remote').addEventListener('change', () => {
      state.currentGroup.remote = $('group-remote').value;
      updateRemoteBadge();
      updateGroupActionNote();
      renderFolderRows();
      scheduleGroupPreview();
    });
    $('group-basepath').addEventListener('input', () => {
      state.currentGroup.base_path = $('group-basepath').value;
      updateGroupActionNote();
      renderFolderRows();
      scheduleGroupPreview();
    });
    $('btn-refresh-remotes').addEventListener('click', () => loadRemotes(false, true));
    $('btn-browse-group-remote').addEventListener('click', () => {
      openRemoteBrowser($('group-remote').value, $('group-basepath').value, picked => {
        $('group-basepath').value = picked;
        state.currentGroup.base_path = picked;
        updateGroupActionNote();
        renderFolderRows();
        scheduleGroupPreview();
      });
    });

    document.querySelectorAll('#group-mode-grid .mode-pill').forEach(pill => {
      pill.addEventListener('click', () => {
        document.querySelectorAll('#group-mode-grid .mode-pill').forEach(c => c.classList.remove('active'));
        pill.classList.add('active');
        state.currentGroup.mode = pill.dataset.mode;
        $('group-mode-hint').textContent = MODE_HINTS[pill.dataset.mode] || '';
        updateAdvSummaryChips();
        updateGroupActionNote();
        scheduleGroupPreview();
      });
    });

    $('btn-add-folder-pick').addEventListener('click', addLocalFolder);
    $('chk-all-folders').addEventListener('change', e => {
      for (const f of state.currentGroup.folders) f.enabled = e.target.checked;
      updateGroupActionNote();
      renderFolderRows();
      scheduleGroupPreview();
    });

    $('btn-toggle-group-adv').addEventListener('click', () => toggleAccordion('btn-toggle-group-adv', 'group-adv-panel', 'caret-group-adv'));
    $('btn-toggle-group-cmd').addEventListener('click', () => toggleAccordion('btn-toggle-group-cmd', 'group-cmd-panel', 'caret-group-cmd'));
    $('btn-toggle-sng-adv').addEventListener('click', () => toggleAccordion('btn-toggle-sng-adv', 'sng-adv-panel', 'caret-sng-adv'));

    ['grp-guard-empty', 'grp-backup-deleted', 'grp-fast-list', 'grp-update-only',
      'grp-skip-existing', 'grp-checksum', 'grp-stop-on-error', 'grp-resync',
      'grp-transfers', 'grp-checkers', 'grp-bwlimit', 'grp-excludes', 'grp-includes', 'grp-extra'
    ].forEach(id => {
      $(id).addEventListener('input', () => { updateAdvSummaryChips(); scheduleGroupPreview(); });
      $(id).addEventListener('change', () => { updateAdvSummaryChips(); scheduleGroupPreview(); });
    });

    document.querySelectorAll('.chip-row .chip').forEach(chip => {
      chip.addEventListener('click', () => {
        const ta = $(chip.parentElement.dataset.target);
        const lines = parseLines(ta.value);
        if (!lines.includes(chip.dataset.val)) {
          lines.push(chip.dataset.val);
          ta.value = lines.join('\n');
          scheduleGroupPreview();
        }
      });
    });

    $('btn-copy-group-cmd').addEventListener('click', () => {
      if (state.groupPreviewText) copyText(state.groupPreviewText, 'Đã sao chép lệnh rclone');
    });
    $('btn-group-dryrun').addEventListener('click', () => runGroupAction(true));
    $('btn-group-run').addEventListener('click', () => runGroupAction(false));

    // Single task events
    $('sng-action').addEventListener('change', () => { updateSingleDestVisibility(); scheduleSinglePreview(); });
    ['sng-transfers', 'sng-checkers', 'sng-src-local', 'sng-src-remote', 'sng-src-rpath',
      'sng-dst-local', 'sng-dst-remote', 'sng-dst-rpath', 'sng-fast-list', 'sng-update',
      'sng-skip-existing', 'sng-checksum', 'sng-excludes', 'sng-extra'
    ].forEach(id => {
      $(id).addEventListener('input', scheduleSinglePreview);
      $(id).addEventListener('change', scheduleSinglePreview);
    });

    document.querySelectorAll('.seg-toggle button').forEach(btn => {
      btn.addEventListener('click', () => {
        setEpType(btn.parentElement.dataset.ep, btn.dataset.type);
        scheduleSinglePreview();
      });
    });

    $('btn-sng-swap').addEventListener('click', () => {
      const sType = state.singleSrcType, dType = state.singleDstType;
      const sLoc = $('sng-src-local').value, sRem = $('sng-src-remote').value, sRp = $('sng-src-rpath').value;
      const dLoc = $('sng-dst-local').value, dRem = $('sng-dst-remote').value, dRp = $('sng-dst-rpath').value;
      setEpType('src', dType); setEpType('dst', sType);
      $('sng-src-local').value = dLoc; $('sng-src-remote').value = dRem; $('sng-src-rpath').value = dRp;
      $('sng-dst-local').value = sLoc; $('sng-dst-remote').value = sRem; $('sng-dst-rpath').value = sRp;
      scheduleSinglePreview();
    });

    const wirePick = (btnId, inputId) => {
      $(btnId).addEventListener('click', async () => {
        try {
          const res = await api('POST', '/api/system/pick-folder', { initial_dir: $(inputId).value });
          if (res.path) { $(inputId).value = res.path; scheduleSinglePreview(); }
        } catch (e) {
          if (e.status === 501) openLocalBrowser($(inputId).value, p => { $(inputId).value = p; scheduleSinglePreview(); });
          else toast(e.message, 'error');
        }
      });
    };
    wirePick('btn-sng-src-pick', 'sng-src-local');
    wirePick('btn-sng-dst-pick', 'sng-dst-local');
    $('btn-sng-src-rbrowse').addEventListener('click', () => {
      openRemoteBrowser($('sng-src-remote').value, $('sng-src-rpath').value, p => { $('sng-src-rpath').value = p; scheduleSinglePreview(); });
    });
    $('btn-sng-dst-rbrowse').addEventListener('click', () => {
      openRemoteBrowser($('sng-dst-remote').value, $('sng-dst-rpath').value, p => { $('sng-dst-rpath').value = p; scheduleSinglePreview(); });
    });

    $('btn-copy-sng-cmd').addEventListener('click', () => {
      if (state.singlePreviewText) copyText(state.singlePreviewText);
    });
    $('btn-sng-dryrun').addEventListener('click', () => runSingle(true));
    $('btn-sng-run').addEventListener('click', () => runSingle(false));
    $('btn-save-preset').addEventListener('click', saveCurrentAsPreset);
    $('preset-search').addEventListener('input', renderPresets);

    // History events
    $('history-search').addEventListener('input', renderHistory);
    $('history-filter').addEventListener('change', renderHistory);
    $('btn-clear-history').addEventListener('click', () => {
      openConfirm('Xóa toàn bộ lịch sử', '<p>Bạn chắc chắn muốn xóa toàn bộ lịch sử chạy khỏi <code>rclone-easy.json</code>?</p>', async () => {
        try {
          await api('DELETE', '/api/history');
          state.data.history = [];
          updateBadges();
          renderHistory();
          toast('Đã xóa toàn bộ lịch sử', 'success');
        } catch (e) { toast(e.message, 'error'); }
      }, true);
    });

    // Settings & Setup events
    $('btn-settings-refresh-remotes').addEventListener('click', () => loadRemotes(false, true));
    $('btn-connect-gdrive').addEventListener('click', openGDriveModal);
    $('gdrive-use-custom-id').addEventListener('change', e => {
      const open = e.target.checked;
      $('gdrive-custom-id-panel').style.display = open ? 'block' : 'none';
      if (open) setTimeout(() => $('gdrive-client-id')?.focus(), 50);
    });
    $('btn-submit-gdrive').addEventListener('click', submitConnectGDrive);
    $('btn-crypt-connect-gdrive').addEventListener('click', () => {
      $('modal-crypt').style.display = 'none';
      openGDriveModal();
    });
    $('btn-crypt-refresh-remotes').addEventListener('click', () => loadRemotes(false, true));
    $('btn-settings-create-crypt').addEventListener('click', openCryptWizard);
    $('btn-open-rclone-config').addEventListener('click', () => api('POST', '/api/system/rclone-config').catch(e => toast(e.message, 'error')));
    $('btn-submit-crypt').addEventListener('click', submitCryptWizard);
    $('btn-pick-rclone').addEventListener('click', async () => {
      try {
        const res = await api('POST', '/api/system/pick-file', { title: 'Chọn file rclone.exe', filter: 'rclone.exe|rclone.exe|All files (*.*)|*.*' });
        if (res.path) $('set-rclone-path').value = res.path;
      } catch (e) { toast(e.message, 'error'); }
    });
    $('btn-copy-winget').addEventListener('click', () => copyText('winget install Rclone.Rclone', 'Đã copy lệnh cài đặt rclone'));
    $('btn-reveal-data').addEventListener('click', () => api('POST', '/api/system/reveal-data').catch(e => toast(e.message, 'error')));
    $('btn-save-settings').addEventListener('click', saveSettings);

    // Browser modal events
    $('btn-browser-up').addEventListener('click', () => {
      const ctx = state.browserCtx;
      if (!ctx) return;
      if (ctx.kind === 'local') {
        loadBrowserDir(ctx.parent || '');
      } else {
        const parts = (ctx.current || '').split('/').filter(Boolean);
        parts.pop();
        loadBrowserDir(parts.join('/'));
      }
    });
    $('btn-browser-mkdir').addEventListener('click', createFolderInRemoteBrowser);
    $('browser-new-folder').addEventListener('keydown', e => {
      if (e.key === 'Enter') createFolderInRemoteBrowser();
    });
    $('btn-browser-select').addEventListener('click', () => {
      const ctx = state.browserCtx;
      if (!ctx) return;
      if (ctx.kind === 'local' && !ctx.current) {
        toast('Hãy mở một ổ đĩa hoặc thư mục trước khi bấm Chọn.', 'error');
        return;
      }
      $('modal-browser').style.display = 'none';
      if (ctx.onPick) ctx.onPick(ctx.current);
    });

    // Confirm modal
    $('btn-confirm-ok').addEventListener('click', () => {
      const cb = state.confirmCallback;
      state.confirmCallback = null;
      $('modal-confirm').style.display = 'none';
      if (cb) cb();
    });

    // Console & log modal
    $('btn-toggle-log-body').addEventListener('click', () => {
      state.logBodyOpen = !state.logBodyOpen;
      renderConsoleHeader();
      if (state.logBodyOpen) flushLogsDOM(state.runState.logs || []);
    });
    $('btn-stop-run').addEventListener('click', () => api('POST', '/api/stop').catch(e => toast(e.message, 'error')));
    $('btn-close-console').addEventListener('click', () => { $('console-drawer').style.display = 'none'; });
    $('btn-copy-log').addEventListener('click', () => copyText((state.runState.logs || []).join('\n'), 'Đã copy log'));
    $('btn-copy-log-modal').addEventListener('click', () => copyText(state.lastLogModalText, 'Đã copy log'));
  }

  // ---------------- Init ----------------
  async function init() {
    bindEvents();
    try {
      const boot = await api('GET', '/api/bootstrap');
      state.data = boot.data;
      state.dataFile = boot.data_file;
      state.rclone = boot.rclone;
      state.runState = boot.run_state || state.runState;

      applyTheme(state.data.settings.theme);
      updateRclonePill();
      updateBadges();
      await loadRemotes(true, true);

      const groups = state.data.sync_groups || [];
      if (groups.length > 0) {
        const pinned = groups.find(g => g.pinned) || groups[0];
        loadGroupIntoForm(pinned);
      } else {
        loadGroupIntoForm(createBlankGroup());
      }

      renderConsoleHeader();
      renderBatchChips();
      renderProgressOnly();
      flushLogsDOM(state.runState.logs || []);
      connectSSE();
    } catch (e) {
      toast('Không thể khởi tạo ứng dụng: ' + e.message, 'error');
    }
  }

  init();
})();
