import {showToast, confirmAction, callMPAPI} from './utils.js';

const maDialog = document.getElementById('mp-audit-modal');
const maClose = document.getElementById('ma-close');
const maRefreshBtn = document.getElementById('ma-refresh-btn');
const maFixAllBtn = document.getElementById('ma-fix-all-btn');
const maFilterTabs = document.getElementById('ma-filter-tabs');
const maStats = document.getElementById('ma-stats');
const maList = document.getElementById('ma-list');
const maToast = document.getElementById('ma-toast');

let auditItems = [];
let auditSummary = {mismatch: 0, missing: 0, new_season: 0, total: 0};
let activeFilter = 'all';
let loading = false;
let auditError = '';
const fixedKeys = new Set();

function itemKey(it) {
  return `${it.kind}:${it.sub_id || 0}:${it.tmdbid || 0}:${it.season || 0}`;
}

function formatEpTag(ep) {
  return `E${String(ep).padStart(2, '0')}`;
}

function updateSummaryUI() {
  if (maStats) {
    if (loading) {
      maStats.textContent = '正在交叉比对 TMDB 排期、Emby 片库与 MP 转移历史…';
    } else if (auditError) {
      maStats.textContent = '巡检未完成';
    } else if (auditSummary.total === 0) {
      maStats.textContent = '全部在追剧集状态健康，未发现缺集或假已下异常';
    } else {
      const parts = [];
      if (auditSummary.mismatch > 0) parts.push(`MP 假已下 ${auditSummary.mismatch} 部`);
      if (auditSummary.new_season > 0) parts.push(`新季未订 ${auditSummary.new_season} 部`);
      if (auditSummary.missing > 0) parts.push(`已播缺集 ${auditSummary.missing} 部`);
      if (auditSummary.unverified > 0) parts.push(`未核实 ${auditSummary.unverified} 部`);
      maStats.textContent = parts.join(' · ');
    }
  }
  if (maFilterTabs) {
    const counts = {
      all: auditSummary.total,
      mp_mismatch: auditSummary.mismatch,
      aired_missing: auditSummary.missing,
      new_season: auditSummary.new_season,
    };
    for (const tab of maFilterTabs.querySelectorAll('[data-ma-filter]')) {
      const f = tab.dataset.maFilter || 'all';
      tab.setAttribute('aria-selected', f === activeFilter ? 'true' : 'false');
      const badge = tab.querySelector('small');
      if (badge) badge.textContent = counts[f] > 0 ? String(counts[f]) : '';
    }
  }
  if (maFixAllBtn) {
    const remainingMismatch = auditItems.filter((it) => it.kind === 'mp_mismatch' && !fixedKeys.has(itemKey(it))).length;
    maFixAllBtn.hidden = remainingMismatch === 0;
    maFixAllBtn.textContent = `一键修复全部假已下 (${remainingMismatch})`;
  }
}

function renderLoadingSkeleton() {
  if (!maList) return;
  maList.replaceChildren();
  for (let i = 0; i < 4; i++) {
    const row = document.createElement('div');
    row.className = 'ma-row ma-skel-row';
    row.innerHTML = '<div class="rs-skel-box ma-skel-poster"></div><div class="ma-skel-body"><div class="rs-skel-box ma-skel-line"></div><div class="rs-skel-box ma-skel-line is-short"></div></div>';
    maList.append(row);
  }
}

function renderAuditList() {
  if (!maList) return;
  updateSummaryUI();
  maList.replaceChildren();

  const visible = activeFilter === 'all'
    ? auditItems
    : auditItems.filter((it) => it.kind === activeFilter);

  if (visible.length === 0) {
    const empty = document.createElement('div');
    empty.className = 'ma-empty';
    empty.textContent = auditError || (auditItems.length === 0
      ? '✓ 巡检完成：所有在追剧集均无缺集、无 MP 假已下、无遗漏新季。'
      : '当前筛选分类下没有待处理异常。');
    maList.append(empty);
    return;
  }

  visible.forEach((it, idx) => {
    const key = itemKey(it);
    const isFixed = fixedKeys.has(key);
    const row = document.createElement('article');
    row.className = `ma-row is-${it.kind}${isFixed ? ' is-fixed' : ''}`;
    row.style.setProperty('--i', String(Math.min(idx, 12)));

    const poster = document.createElement('div');
    poster.className = 'ma-poster';
    if (it.poster) {
      const img = document.createElement('img');
      img.src = it.poster;
      img.alt = '';
      img.loading = 'lazy';
      poster.append(img);
    } else {
      poster.textContent = '剧';
    }

    const body = document.createElement('div');
    body.className = 'ma-body';

    const titleRow = document.createElement('div');
    titleRow.className = 'ma-title-row';
    const title = document.createElement('h3');
    title.className = 'ma-title';
    title.textContent = `${it.title} · 第 ${it.season} 季`;
    const kindPill = document.createElement('span');
    kindPill.className = `ma-kind-pill is-${it.kind}`;
    if (it.kind === 'mp_mismatch') kindPill.textContent = 'MP 假已下';
    else if (it.kind === 'new_season') kindPill.textContent = '新季未订阅';
    else if (it.kind === 'unverified') kindPill.textContent = '未核实';
    else kindPill.textContent = '已播缺集';
    titleRow.append(title, kindPill);

    const meta = document.createElement('p');
    meta.className = 'ma-meta';
    if (it.kind === 'unverified') {
      meta.textContent = '片库或整理记录不完整，请同步后重新巡检。';
    } else if (it.kind === 'new_season') {
      meta.textContent = `当前仅订阅至第 ${it.prev_season} 季 · 第 ${it.season} 季${it.next_air_label ? `（${it.next_air_label}）` : '已出现在排期日历中'}`;
    } else {
      const parts = [];
      if (it.aired_max > 0) parts.push(`已播至 E${String(it.aired_max).padStart(2, '0')}`);
      parts.push(`Emby 实际在库 ${it.emby_count || 0} 集`);
      if (it.mismatch_count > 0) parts.push(`其中 ${it.mismatch_count} 集 MP 误判已下`);
      if (it.sub_state) parts.push(`MP 状态：${it.sub_state}`);
      meta.textContent = parts.join(' · ');
    }

    body.append(titleRow, meta);

    if (Array.isArray(it.episodes) && it.episodes.length > 0) {
      const epWrap = document.createElement('div');
      epWrap.className = 'ma-ep-chips';
      for (const ep of it.episodes) {
        const chip = document.createElement('span');
        chip.className = `ma-ep-chip is-${ep.kind}`;
        chip.textContent = ep.kind === 'mp_mismatch'
          ? `${formatEpTag(ep.episode)} 假已下`
          : formatEpTag(ep.episode);
        if (ep.last_dest || ep.last_date) {
          chip.title = `MP 历史记录：${[ep.last_date, ep.last_dest].filter(Boolean).join(' · ')}`;
        }
        epWrap.append(chip);
      }
      body.append(epWrap);
    }

    const actions = document.createElement('div');
    actions.className = 'ma-actions';
    const actBtn = document.createElement('button');
    actBtn.type = 'button';
    actBtn.className = it.kind === 'aired_missing' ? 'btn btn--sm' : 'btn btn--primary btn--sm';

    if (it.kind === 'unverified') {
      actBtn.textContent = '请重新巡检';
      actBtn.disabled = true;
    } else if (isFixed) {
      actBtn.textContent = '已处理';
      actBtn.disabled = true;
    } else if (it.kind === 'mp_mismatch') {
      actBtn.textContent = '清历史并补搜';
      actBtn.addEventListener('click', () => void fixMismatchItem(it, actBtn));
    } else if (it.kind === 'new_season') {
      actBtn.textContent = `订阅第 ${it.season} 季`;
      actBtn.addEventListener('click', () => void subscribeNewSeason(it, actBtn));
    } else {
      actBtn.textContent = '立即补搜';
      actBtn.addEventListener('click', () => void searchMissingItem(it, actBtn));
    }

    actions.append(actBtn);
    row.append(poster, body, actions);
    maList.append(row);
  });
}

async function fixMismatchItem(it, btn) {
  const mismatchEps = (it.episodes || []).filter((e) => e.kind === 'mp_mismatch').map((e) => e.episode);
  if (btn) {
    btn.disabled = true;
    btn.textContent = '处理中…';
  }
  try {
    const res = await callMPAPI('/api/mp/audit/fix', {
      action: 'clear_and_search',
      sub_id: it.sub_id,
      tmdbid: it.tmdbid || 0,
      media_source: it.media_source || '',
      media_id: it.media_id || '',
      title: it.title,
      season: it.season,
      episodes: mismatchEps,
    });
    fixedKeys.add(itemKey(it));
    renderAuditList();
    showToast(res.message || `已清除《${it.title}》旧整理记录并触发补搜`);
  } catch (err) {
    if (btn) {
      btn.disabled = false;
      btn.textContent = '清历史并补搜';
    }
    showToast(err.message || '修复失败');
  }
}

async function searchMissingItem(it, btn) {
  if (btn) {
    btn.disabled = true;
    btn.textContent = '补搜中…';
  }
  try {
    const res = await callMPAPI('/api/mp/audit/fix', {
      action: 'search',
      sub_id: it.sub_id,
    });
    fixedKeys.add(itemKey(it));
    renderAuditList();
    showToast(res.message || `已触发《${it.title}》立即补搜`);
  } catch (err) {
    if (btn) {
      btn.disabled = false;
      btn.textContent = '立即补搜';
    }
    showToast(err.message || '触发补搜失败');
  }
}

async function subscribeNewSeason(it, btn) {
  if (btn) {
    btn.disabled = true;
    btn.textContent = '订阅中…';
  }
  try {
    const res = await callMPAPI('/api/mp/subscribe', {
      tmdbid: it.tmdbid,
      name: it.title,
      type: '电视剧',
      season: it.season,
      year: it.year || '',
    });
    fixedKeys.add(itemKey(it));
    renderAuditList();
    showToast(res.message || `已订阅《${it.title}》第 ${it.season} 季`);
  } catch (err) {
    if (btn) {
      btn.disabled = false;
      btn.textContent = `订阅第 ${it.season} 季`;
    }
    showToast(err.message || '添加新季订阅失败');
  }
}

async function runAudit() {
  loading = true;
  auditError = '';
  fixedKeys.clear();
  if (maRefreshBtn) maRefreshBtn.disabled = true;
  updateSummaryUI();
  renderLoadingSkeleton();
  try {
    const resp = await fetch('/api/mp/audit', {cache: 'no-store'});
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok || data.ok !== true) throw new Error(data.error || '异常巡检失败');
    auditItems = data.items || [];
    auditSummary = data.summary || {mismatch: 0, missing: 0, new_season: 0, total: auditItems.length};
  } catch (err) {
    auditItems = [];
    auditSummary = {mismatch: 0, missing: 0, new_season: 0, total: 0};
    auditError = err.message || '巡检失败，请稍后重试';
    showToast(auditError);
  } finally {
    loading = false;
    if (maRefreshBtn) maRefreshBtn.disabled = false;
    renderAuditList();
  }
}

export async function openMPAuditModal() {
  if (!maDialog || !maDialog.showModal) return;
  maDialog.showModal();
  document.getElementById('ma-modal-title')?.focus({preventScroll: true});
  await runAudit();
}

if (maDialog) {
  maClose?.addEventListener('click', () => maDialog.close());
  maDialog.addEventListener('click', (e) => {
    if (e.target === maDialog) maDialog.close();
  });
  maDialog.addEventListener('close', () => {
    if (maToast) maToast.hidden = true;
  });

  maRefreshBtn?.addEventListener('click', () => void runAudit());

  maFilterTabs?.addEventListener('click', (e) => {
    const tab = e.target.closest('[data-ma-filter]');
    if (!tab) return;
    activeFilter = tab.dataset.maFilter || 'all';
    renderAuditList();
  });

  maFixAllBtn?.addEventListener('click', async () => {
    const targets = auditItems.filter((it) => it.kind === 'mp_mismatch' && !fixedKeys.has(itemKey(it)));
    if (targets.length === 0) return;
    const ok = await confirmAction({
      title: `一键修复 ${targets.length} 部「MP 假已下」剧集？`,
      message: '仅清除这些缺集在 MoviePilot 里的旧整理历史记录（绝不删除任何已下载的源文件），并依次触发 MoviePilot 立即补搜。',
      confirmText: '开始一键修复',
      danger: false,
    });
    if (!ok) return;
    maFixAllBtn.disabled = true;
    let done = 0;
    let failed = 0;
    for (const it of targets) {
      const mismatchEps = (it.episodes || []).filter((e) => e.kind === 'mp_mismatch').map((e) => e.episode);
      try {
        await callMPAPI('/api/mp/audit/fix', {
          action: 'clear_and_search',
          sub_id: it.sub_id,
          tmdbid: it.tmdbid || 0,
          media_source: it.media_source || '',
          media_id: it.media_id || '',
          title: it.title,
          season: it.season,
          episodes: mismatchEps,
        });
        fixedKeys.add(itemKey(it));
        done++;
      } catch {
        failed++;
      }
      renderAuditList();
    }
    maFixAllBtn.disabled = false;
    showToast(`批量修复完成：成功 ${done} 部${failed ? ` · 失败 ${failed} 部` : ''}`);
  });
}

document.addEventListener('click', (e) => {
  if (e.target.closest('[data-open-mp-audit]')) {
    e.preventDefault();
    void openMPAuditModal();
  }
});
