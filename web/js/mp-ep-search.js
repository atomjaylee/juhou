import {state, actions} from './state.js';
import {showToast, confirmAction, isEmbyConfigured, callMPAPI, formatTorrentBytes} from './utils.js';
import {
  getMPSitesCache,
  saveSelectedMPSites,
  defaultMPSearchSites,
  renderMPSitesChips,
  loadMPSites,
} from './mp-sites.js';

const mpEpSearchDialog = document.getElementById('mp-ep-search-modal');
const mpEpSearchTitle = document.getElementById('mp-ep-search-title');
const mpEpSearchSub = document.getElementById('mp-ep-search-sub');
const mpEpSearchClose = document.getElementById('mp-ep-search-close');
const mpEpHistoryBox = document.getElementById('mp-ep-history-box');
const mpEpSitesBar = document.getElementById('mp-ep-sites-bar');
const mpEpSitesList = document.getElementById('mp-ep-sites-list');
const mpEpSearchGo = document.getElementById('mp-ep-search-go');
const mpEpSearchBar = document.getElementById('mp-ep-search-bar');
const mpEpResSelect = document.getElementById('mp-ep-res-select');
const mpEpQualSelect = document.getElementById('mp-ep-qual-select');
const mpEpSiteSelect = document.getElementById('mp-ep-site-select');
const mpEpExactToggle = document.getElementById('mp-ep-exact-toggle');
const mpEpFreeToggle = document.getElementById('mp-ep-free-toggle');
const mpEpKeywordInput = document.getElementById('mp-ep-keyword');

const mpEpSortSelect = document.getElementById('mp-ep-sort');
const mpEpSearchCount = document.getElementById('mp-ep-search-count');
const mpEpSearchBody = document.getElementById('mp-ep-search-body');
const mpEpSearchToast = document.getElementById('mp-ep-search-toast');
let mpEpSearchController = null;
let mpEpHistoryController = null;
let mpEpSearchState = {
  work: null,
  detail: null,
  ep: null,
  token: '',
  savePath: '',
  selectedSites: [],
  history: [],
  clearHistory: false,
  deleteDest: false,
  results: [],
  searched: false,
  exactOnly: false,
  freeOnly: false,
  resFilter: 'all',
  qualFilter: 'all',
  siteFilter: 'all',
  keyword: '',
  sort: 'default',
  pushed: new Set(),
};

function renderMPEpSearchMessage(kind, text) {
  if (!mpEpSearchBody) return;
  mpEpSearchBody.replaceChildren();
  const box = document.createElement('div');
  box.className = 'mp-ep-search-state ' + kind;
  box.textContent = text;
  if (kind === 'is-loading') {
    const skel = document.createElement('div');
    skel.className = 'mp-search-skeleton';
    skel.setAttribute('aria-hidden', 'true');
    skel.innerHTML = '<span></span><span></span><span></span>';
    mpEpSearchBody.append(box, skel);
    return;
  }
  mpEpSearchBody.append(box);
}

const MP_MAX_SEARCH_SITES = 5;

function renderMPEpSitesBar() {
  renderMPSitesChips(mpEpSitesList, mpEpSearchState.selectedSites || [], (next) => {
    mpEpSearchState.selectedSites = next;
    saveSelectedMPSites(next);
    renderMPEpSitesBar();
  });
}

function updateMPEpSearchHeaderSub() {
  if (!mpEpSearchSub) return;
  const {ep} = mpEpSearchState;
  if (!ep) return;
  const subParts = [];
  if (ep.air_date) subParts.push(ep.air_date);
  if (isEmbyConfigured()) subParts.push(ep.emby ? 'Emby 已入库' : 'Emby 未入库');
  if (typeof ep.downloaded === 'boolean') subParts.push(ep.downloaded ? 'MP 已下' : 'MP 未下');
  mpEpSearchSub.textContent = subParts.join(' · ');
}

function renderMPEpHistoryBox() {
  if (!mpEpHistoryBox) return;
  mpEpHistoryBox.replaceChildren();
  const records = mpEpSearchState.history || [];
  const {work, detail, ep} = mpEpSearchState;
  const embyOn = isEmbyConfigured();
  if (records.length === 0) {
    mpEpHistoryBox.hidden = true;
    return;
  }

  const isMismatch = embyOn && ep && !ep.emby;
  mpEpHistoryBox.className = 'mp-ep-history-box ' + (isMismatch ? 'is-warn' : 'is-info');
  mpEpHistoryBox.hidden = false;

  const first = records[0];
  const destTip = [first?.mode, first?.dest, first?.date].filter(Boolean).join(' · ');

  const left = document.createElement('div');
  left.className = 'mp-ep-history-left';

  const statusTag = document.createElement('span');
  statusTag.className = 'mp-ep-history-msg';
  statusTag.textContent = isMismatch ? 'MP 已整理 · Emby 未入库' : `MP 已整理 (${records.length})`;
  if (destTip) statusTag.title = destTip;
  left.append(statusTag);

  const clearLabel = document.createElement('label');
  clearLabel.className = 'mp-ep-history-chk';
  const clearChk = document.createElement('input');
  clearChk.type = 'checkbox';
  clearChk.id = 'mp-ep-clear-history';
  clearChk.checked = Boolean(mpEpSearchState.clearHistory);
  const clearSpan = document.createElement('span');
  clearSpan.textContent = '重下前清旧记录';
  clearLabel.title = '清除 MP 整理记录以允许重新整理（不删做种源文件）';
  clearLabel.append(clearChk, clearSpan);

  const destLabel = document.createElement('label');
  destLabel.className = 'mp-ep-history-chk';
  destLabel.hidden = !clearChk.checked;
  const destChk = document.createElement('input');
  destChk.type = 'checkbox';
  destChk.id = 'mp-ep-delete-dest';
  destChk.checked = Boolean(mpEpSearchState.deleteDest);
  const destSpan = document.createElement('span');
  destSpan.textContent = '删旧目标文件';
  destLabel.append(destChk, destSpan);

  clearChk.addEventListener('change', () => {
    mpEpSearchState.clearHistory = clearChk.checked;
    destLabel.hidden = !clearChk.checked;
    if (!clearChk.checked) {
      destChk.checked = false;
      mpEpSearchState.deleteDest = false;
    }
  });
  destChk.addEventListener('change', () => {
    mpEpSearchState.deleteDest = destChk.checked;
  });

  left.append(clearLabel, destLabel);

  const acts = document.createElement('div');
  acts.className = 'mp-ep-history-acts';

  const clearOnlyBtn = document.createElement('button');
  clearOnlyBtn.type = 'button';
  clearOnlyBtn.className = 'mp-inline-edit-btn';
  clearOnlyBtn.textContent = '清记录';
  clearOnlyBtn.addEventListener('click', async () => {
    const sub = detail?.subscription || {};
    const season = Number(sub.season || work?.season || 1) || 1;
    const delDest = Boolean(mpEpSearchState.deleteDest);
    const confirmed = await confirmAction({
      title: '确认清除该集 MP 整理记录？',
      message: delDest
        ? `将删除该集 ${records.length} 条 MP 整理记录，并删除已整理目标文件（保留做种源文件），之后重新下载才会触发整理。`
        : `将清除该集 ${records.length} 条 MP 整理记录（保留源文件与目标文件），之后重新下载可重新进入整理流程。`,
      confirmText: '确认清除',
      danger: delDest,
    });
    if (!confirmed) return;
    clearOnlyBtn.disabled = true;
    clearOnlyBtn.textContent = '清除中…';
    try {
      const res = await callMPAPI('/api/mp/episode/clear-history', {
        sub_id: Number(sub.id || work?.mpSubId || 0),
        tmdbid: Number(sub.tmdbid || detail?.tmdb_id || work?.tmdbId || 0),
        media_source: sub.media_source || '',
        media_id: sub.mediaid || '',
        title: sub.name || work?.title || '',
        season,
        episode: Number(ep?.number || 0),
        history_ids: records.map((r) => r.id).filter((id) => id > 0),
        delete_dest: delDest,
      });
      showToast(res.cleared > 0 ? `已清除 ${res.cleared} 条旧整理记录` : '已清除旧整理记录');
      await loadMPEpisodeHistory();
    } catch (err) {
      showToast(err.message || '清除整理记录失败');
      clearOnlyBtn.disabled = false;
      clearOnlyBtn.textContent = '清记录';
    }
  });
  acts.append(clearOnlyBtn);

  if (embyOn) {
    const embyRefreshBtn = document.createElement('button');
    embyRefreshBtn.type = 'button';
    embyRefreshBtn.className = 'mp-inline-edit-btn';
    embyRefreshBtn.textContent = '扫 Emby';
    embyRefreshBtn.title = '通知 Emby 重新扫描媒体库';
    embyRefreshBtn.addEventListener('click', async () => {
      const subId = Number(detail?.subscription?.id || work?.mpSubId || 0);
      embyRefreshBtn.disabled = true;
      embyRefreshBtn.textContent = '扫描中…';
      try {
        await callMPAPI('/api/emby/refresh', {item_id: detail?.emby_item_id || ''});
        if (subId > 0) {
          const resp = await fetch('/api/mp/subscribe/detail?id=' + encodeURIComponent(subId), {cache: 'no-store'});
          const refreshed = await resp.json().catch(() => ({}));
          if (resp.ok && refreshed.ok !== false) {
            state.mpCurrentDetail = refreshed;
            mpEpSearchState.detail = refreshed;
            const matchEp = (refreshed.episodes || []).find((x) => x.number === ep?.number);
            if (matchEp) mpEpSearchState.ep = matchEp;
            actions.renderMPProgressCard(work, refreshed);
            updateMPEpSearchHeaderSub();
            renderMPEpHistoryBox();
          }
        }
        showToast('已触发 Emby 扫描并刷新状态');
      } catch (err) {
        showToast(err.message || 'Emby 刷新失败');
      } finally {
        embyRefreshBtn.disabled = false;
        embyRefreshBtn.textContent = '扫 Emby';
      }
    });
    acts.append(embyRefreshBtn);
  }

  mpEpHistoryBox.append(left, acts);
}

async function loadMPEpisodeHistory() {
  const {work, detail, ep} = mpEpSearchState;
  if (!work || !ep) return;

  mpEpHistoryController?.abort();
  const controller = mpEpHistoryController = new AbortController();

  const sub = detail?.subscription || {};
  const season = Number(sub.season || work.season || 1) || 1;
  const qs = new URLSearchParams({
    sub_id: String(Number(sub.id || work.mpSubId || 0)),
    tmdbid: String(Number(sub.tmdbid || detail?.tmdb_id || work.tmdbId || 0)),
    media_source: sub.media_source || '',
    media_id: sub.mediaid || '',
    title: sub.name || work.title || '',
    season: String(season),
    episode: String(Number(ep.number || 0)),
  });
  try {
    const resp = await fetch('/api/mp/episode/history?' + qs.toString(), {
      signal: controller.signal,
      cache: 'no-store',
    });
    const data = await resp.json().catch(() => ({}));
    if (controller.signal.aborted) return;
    const records = Array.isArray(data.records) ? data.records : [];
    mpEpSearchState.history = records;
    const isMismatch = isEmbyConfigured() && !ep.emby;
    mpEpSearchState.clearHistory = records.length > 0 && isMismatch;
    mpEpSearchState.deleteDest = false;
    renderMPEpHistoryBox();
  } catch (err) {
    if (err && err.name === 'AbortError') return;
    mpEpSearchState.history = [];
    renderMPEpHistoryBox();
  }
}

const MP_RES_ORDER = ['4K (2160p)', '1080p', '720p', 'SD'];
const MP_QUAL_ORDER = ['WEB-DL', 'BluRay', 'Remux', 'UHD', 'HDTV', '杜比视界', 'HDR', 'H265', 'H264'];

function normalizeTorrentRes(item) {
  const raw = (item.resolution || '').trim();
  const low = `${raw} ${item.title || ''}`.toLowerCase();
  if (raw === '2160p' || /\b(2160p|4k|uhd)\b/i.test(low)) return '4K (2160p)';
  if (/\b1080[pi]\b/i.test(low)) return '1080p';
  if (/\b720[pi]\b/i.test(low)) return '720p';
  return raw || '未知分辨率';
}

export function extractTorrentQualities(item) {
  const text = `${item.resource_type || ''} ${item.edition || ''} ${item.resource_effect || ''} ${item.video_encode || ''} ${item.title || ''}`;
  const out = [];
  if (/web[-\s.]?(dl|rip)/i.test(text)) out.push('WEB-DL');
  if (/blu[-\s.]?ray/i.test(text)) out.push('BluRay');
  if (/remux/i.test(text)) out.push('Remux');
  if (/\buhd\b|ultrahd/i.test(text)) out.push('UHD');
  if (/hdtv/i.test(text)) out.push('HDTV');
  if (/dolby[\s.]*vision|\bdovi\b|\bdv\b/i.test(text)) out.push('杜比视界');
  if (/\bhdr(10\+?)?\b/i.test(text)) out.push('HDR');
  if (/[hx]\.?265|hevc/i.test(text)) out.push('H265');
  if (/[hx]\.?264|avc/i.test(text)) out.push('H264');
  return out;
}

function populateMPEpFilterSelects() {
  const all = mpEpSearchState.results || [];
  const resCounts = new Map();
  const qualCounts = new Map();
  const siteCounts = new Map();

  for (const r of all) {
    const resKey = normalizeTorrentRes(r);
    resCounts.set(resKey, (resCounts.get(resKey) || 0) + 1);
    for (const q of extractTorrentQualities(r)) {
      qualCounts.set(q, (qualCounts.get(q) || 0) + 1);
    }
    const sName = (r.site_name || '').trim();
    if (sName) siteCounts.set(sName, (siteCounts.get(sName) || 0) + 1);
  }

  if (mpEpResSelect) {
    if (mpEpSearchState.resFilter !== 'all' && !resCounts.has(mpEpSearchState.resFilter)) {
      mpEpSearchState.resFilter = 'all';
    }
    mpEpResSelect.replaceChildren();
    const defOpt = document.createElement('option');
    defOpt.value = 'all';
    defOpt.textContent = '全部分辨率';
    mpEpResSelect.append(defOpt);
    const keys = Array.from(resCounts.keys()).sort((a, b) => {
      const ia = MP_RES_ORDER.indexOf(a);
      const ib = MP_RES_ORDER.indexOf(b);
      if (ia !== -1 || ib !== -1) return (ia === -1 ? 99 : ia) - (ib === -1 ? 99 : ib);
      return a.localeCompare(b);
    });
    for (const k of keys) {
      const opt = document.createElement('option');
      opt.value = k;
      opt.textContent = `${k} (${resCounts.get(k)})`;
      mpEpResSelect.append(opt);
    }
    mpEpResSelect.value = mpEpSearchState.resFilter;
  }

  if (mpEpQualSelect) {
    if (mpEpSearchState.qualFilter !== 'all' && !qualCounts.has(mpEpSearchState.qualFilter)) {
      mpEpSearchState.qualFilter = 'all';
    }
    mpEpQualSelect.replaceChildren();
    const defOpt = document.createElement('option');
    defOpt.value = 'all';
    defOpt.textContent = '全部质量';
    mpEpQualSelect.append(defOpt);
    const keys = Array.from(qualCounts.keys()).sort((a, b) => {
      const ia = MP_QUAL_ORDER.indexOf(a);
      const ib = MP_QUAL_ORDER.indexOf(b);
      if (ia !== -1 || ib !== -1) return (ia === -1 ? 99 : ia) - (ib === -1 ? 99 : ib);
      return a.localeCompare(b);
    });
    for (const k of keys) {
      const opt = document.createElement('option');
      opt.value = k;
      opt.textContent = `${k} (${qualCounts.get(k)})`;
      mpEpQualSelect.append(opt);
    }
    mpEpQualSelect.value = mpEpSearchState.qualFilter;
  }

  if (mpEpSiteSelect) {
    const sites = Array.from(siteCounts.keys());
    if (mpEpSearchState.siteFilter !== 'all' && !siteCounts.has(mpEpSearchState.siteFilter)) {
      mpEpSearchState.siteFilter = 'all';
    }
    mpEpSiteSelect.hidden = sites.length <= 1;
    mpEpSiteSelect.replaceChildren();
    const defOpt = document.createElement('option');
    defOpt.value = 'all';
    defOpt.textContent = '全部站点';
    mpEpSiteSelect.append(defOpt);
    for (const sName of sites) {
      const opt = document.createElement('option');
      opt.value = sName;
      opt.textContent = `${sName} (${siteCounts.get(sName)})`;
      mpEpSiteSelect.append(opt);
    }
    mpEpSiteSelect.value = mpEpSearchState.siteFilter;
  }
}

function renderMPEpSearchResults() {
  if (!mpEpSearchBody) return;
  const all = mpEpSearchState.results || [];
  populateMPEpFilterSelects();

  const exactOnly = Boolean(mpEpSearchState.exactOnly);
  const freeOnly = Boolean(mpEpSearchState.freeOnly);
  const resFilter = mpEpSearchState.resFilter || 'all';
  const qualFilter = mpEpSearchState.qualFilter || 'all';
  const siteFilter = mpEpSearchState.siteFilter || 'all';
  const kw = (mpEpSearchState.keyword || '').trim().toLowerCase();

  let shown = all.filter((r) => {
    if (exactOnly && !r.exact_episode) return false;
    if (freeOnly && !r.free) return false;
    if (resFilter !== 'all' && normalizeTorrentRes(r) !== resFilter) return false;
    if (qualFilter !== 'all' && !extractTorrentQualities(r).includes(qualFilter)) return false;
    if (siteFilter !== 'all' && (r.site_name || '') !== siteFilter) return false;
    if (kw) {
      const hay = `${r.title || ''} ${r.description || ''} ${r.edition || ''} ${r.resource_type || ''} ${r.video_encode || ''} ${r.team || ''} ${r.site_name || ''}`.toLowerCase();
      if (!hay.includes(kw)) return false;
    }
    return true;
  });

  const sortMode = mpEpSearchState.sort || 'default';
  if (sortMode !== 'default') {
    shown = shown.slice().sort((a, b) => {
      if (sortMode === 'seeders') return (b.seeders || 0) - (a.seeders || 0) || a._idx - b._idx;
      if (sortMode === 'size_desc') return (b.size_bytes || 0) - (a.size_bytes || 0) || a._idx - b._idx;
      if (sortMode === 'size_asc') return (a.size_bytes || 0) - (b.size_bytes || 0) || a._idx - b._idx;
      if (sortMode === 'newest') return String(b.pubdate || '').localeCompare(String(a.pubdate || '')) || a._idx - b._idx;
      return a._idx - b._idx;
    });
  }

  if (mpEpExactToggle) mpEpExactToggle.setAttribute('aria-pressed', String(exactOnly));
  if (mpEpFreeToggle) mpEpFreeToggle.setAttribute('aria-pressed', String(freeOnly));
  if (mpEpSearchBar) mpEpSearchBar.hidden = all.length === 0;
  if (mpEpSearchCount) mpEpSearchCount.textContent = `${shown.length}/${all.length}`;

  if (all.length === 0) {
    renderMPEpSearchMessage('is-empty', '未在所选站点检索到该集资源，可调整站点后重搜。');
    return;
  }
  if (shown.length === 0) {
    renderMPEpSearchMessage('is-empty', '没有符合当前筛选条件的种子。');
    return;
  }

  mpEpSearchBody.replaceChildren();
  const list = document.createElement('div');
  list.className = 'mp-ep-torrent-list';

  for (const item of shown) {
    const row = document.createElement('div');
    row.className = 'mp-torrent-item';

    const main = document.createElement('div');
    main.className = 'mp-torrent-main';

    const tags = document.createElement('div');
    tags.className = 'mp-torrent-tags';
    if (item.site_name) {
      const sTag = document.createElement('span');
      sTag.className = 'mp-torrent-tag is-site';
      sTag.textContent = item.site_name;
      tags.append(sTag);
    }
    const epTag = document.createElement('span');
    epTag.className = 'mp-torrent-tag ' + (item.exact_episode ? 'is-exact' : '');
    epTag.textContent = item.exact_episode ? '单集' : (item.season_episode || '多集');
    tags.append(epTag);

    if (item.free) {
      const fTag = document.createElement('span');
      fTag.className = 'mp-torrent-tag is-free';
      fTag.textContent = '免费';
      tags.append(fTag);
    }
    if (item.resolution) {
      const rTag = document.createElement('span');
      rTag.className = 'mp-torrent-tag';
      rTag.textContent = item.resolution;
      tags.append(rTag);
    }
    if (item.edition) {
      const eTag = document.createElement('span');
      eTag.className = 'mp-torrent-tag';
      eTag.textContent = item.edition;
      tags.append(eTag);
    }

    const titleEl = document.createElement('div');
    titleEl.className = 'mp-torrent-title';
    titleEl.textContent = item.title || '未命名种子';
    titleEl.title = item.title || '';

    main.append(tags, titleEl);

    if (item.description) {
      const descEl = document.createElement('div');
      descEl.className = 'mp-torrent-desc';
      descEl.textContent = item.description;
      descEl.title = item.description;
      main.append(descEl);
    }

    const metaEl = document.createElement('div');
    metaEl.className = 'mp-torrent-meta';
    const metaParts = [];
    const sizeStr = formatTorrentBytes(item.size_bytes);
    if (sizeStr) metaParts.push(sizeStr);
    metaParts.push(`↑ ${item.seeders ?? 0}`);
    if (item.peers > 0) metaParts.push(`↓ ${item.peers}`);
    if (item.pubdate) metaParts.push(item.pubdate);
    metaEl.textContent = metaParts.join(' · ');
    main.append(metaEl);

    const act = document.createElement('div');
    act.className = 'mp-torrent-act';
    const dlBtn = document.createElement('button');
    dlBtn.type = 'button';
    dlBtn.className = 'btn btn--primary btn--sm mp-torrent-dl-btn';
    const alreadyPushed = mpEpSearchState.pushed.has(item._idx);
    dlBtn.disabled = alreadyPushed;
    dlBtn.textContent = alreadyPushed ? '已推送' : '下载';
    dlBtn.addEventListener('click', async () => {
      const hasHist = (mpEpSearchState.history || []).length > 0;
      const doClear = Boolean(hasHist && mpEpSearchState.clearHistory);
      const doDelDest = Boolean(doClear && mpEpSearchState.deleteDest);
      let clearNote = '';
      if (doClear) {
        clearNote = doDelDest
          ? '\n将先清除该集 MP 旧整理记录并删除旧目标文件（保留源文件）。'
          : '\n将先清除该集 MP 旧整理记录（保留源文件），确保下载后重新整理入库。';
      }
      const confirmed = await confirmAction({
        title: '确认推送单集下载？',
        message: `将把以下资源推送给 MoviePilot 下载：\n${item.title}${item.site_name ? `\n站点：${item.site_name}` : ''}${clearNote}`,
        confirmText: '推送下载',
        danger: doDelDest,
      });
      if (!confirmed) return;
      dlBtn.disabled = true;
      dlBtn.textContent = '推送中…';
      try {
        const data = await callMPAPI('/api/mp/episode/download', {
          token: mpEpSearchState.token,
          index: item._idx,
          save_path: mpEpSearchState.savePath || '',
          clear_history: doClear,
          delete_dest: doDelDest,
        });
        mpEpSearchState.pushed.add(item._idx);
        dlBtn.textContent = '已推送';
        if (data.cleared > 0) {
          void loadMPEpisodeHistory();
          showToast(`已清除 ${data.cleared} 条旧整理记录并推送下载`);
        } else {
          showToast(data.message || '已推送下载到 MoviePilot');
        }
      } catch (err) {
        dlBtn.disabled = false;
        dlBtn.textContent = '下载';
        showToast(err.message || '推送下载失败');
      }
    });
    act.append(dlBtn);

    row.append(main, act);
    list.append(row);
  }

  mpEpSearchBody.append(list);
}

async function runMPEpisodeSearch() {
  const {work, detail, ep} = mpEpSearchState;
  if (!work || !ep) return;

  mpEpSearchController?.abort();
  const controller = mpEpSearchController = new AbortController();

  const sub = detail?.subscription || {};
  const season = Number(sub.season || work.season || 1) || 1;
  const epNum = Number(ep.number || 0);
  const epTag = `S${String(season).padStart(2, '0')}E${String(epNum).padStart(2, '0')}`;
  const chosenSites = mpEpSearchState.selectedSites || [];
  if (chosenSites.length === 0) {
    renderMPEpSearchMessage('is-error', `请先在上方勾选 1～${MP_MAX_SEARCH_SITES} 个站点再检索（为保护远程主机已禁用全站并发检索）。`);
    showToast(`请先勾选 1～${MP_MAX_SEARCH_SITES} 个站点`);
    return;
  }
  if (chosenSites.length > MP_MAX_SEARCH_SITES) {
    renderMPEpSearchMessage('is-error', `单次最多同时检索 ${MP_MAX_SEARCH_SITES} 个站点，请取消部分站点后重试。`);
    return;
  }

  if (mpEpSearchBar) mpEpSearchBar.hidden = true;
  if (mpEpSearchGo) {
    mpEpSearchGo.disabled = true;
    mpEpSearchGo.textContent = '检索中…';
  }
  const scopeText = `所选 ${chosenSites.length} 站`;
  renderMPEpSearchMessage('is-loading', `正在从${scopeText}检索 ${epTag}…`);

  try {
    const resp = await fetch('/api/mp/episode/search', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'X-Juhou-Action': '1',
      },
      body: JSON.stringify({
        sub_id: Number(sub.id || work.mpSubId || 0),
        tmdbid: Number(sub.tmdbid || detail?.tmdb_id || work.tmdbId || 0),
        media_source: sub.media_source || '',
        media_id: sub.mediaid || '',
        title: sub.name || work.title || '',
        season,
        episode: epNum,
        sites: chosenSites,
      }),
      signal: controller.signal,
    });
    const data = await resp.json().catch(() => ({}));
    if (controller.signal.aborted) return;
    if (!resp.ok || data.ok === false) {
      throw new Error(data.error || '单集检索失败');
    }
    mpEpSearchState.searched = true;
    mpEpSearchState.token = data.token || '';
    mpEpSearchState.savePath = data.save_path || sub.save_path || '';
    mpEpSearchState.results = Array.isArray(data.results)
      ? data.results.map((item, idx) => ({...item, _idx: idx}))
      : [];
    mpEpSearchState.pushed = new Set();
    renderMPEpSearchResults();
  } catch (err) {
    if (err && err.name === 'AbortError') return;
    mpEpSearchState.searched = true;
    if (mpEpSearchBar) mpEpSearchBar.hidden = true;
    renderMPEpSearchMessage('is-error', err.message || '单集检索失败');
  } finally {
    if (!controller.signal.aborted && mpEpSearchGo) {
      mpEpSearchGo.disabled = false;
      mpEpSearchGo.textContent = mpEpSearchState.searched ? '重搜' : '检索';
    }
  }
}

export function openMPEpisodeSearchModal(work, detail, ep) {
  if (!mpEpSearchDialog || !mpEpSearchDialog.showModal) return;
  mpEpSearchController?.abort();
  mpEpHistoryController?.abort();

  const sub = detail?.subscription || {};
  const season = Number(sub.season || work.season || 1) || 1;
  const epNum = Number(ep.number || 0);
  const epTag = `S${String(season).padStart(2, '0')}E${String(epNum).padStart(2, '0')}`;
  const sitesCached = Array.isArray(getMPSitesCache());

  const searchState = mpEpSearchState = {
    work,
    detail,
    ep,
    token: '',
    savePath: sub.save_path || '',
    selectedSites: defaultMPSearchSites(),
    history: [],
    clearHistory: false,
    deleteDest: false,
    results: [],
    searched: false,
    exactOnly: false,
    freeOnly: false,
    resFilter: 'all',
    qualFilter: 'all',
    siteFilter: 'all',
    keyword: '',
    sort: 'default',
    pushed: new Set(),
  };

  if (mpEpSearchTitle) {
    mpEpSearchTitle.textContent = `${sub.name || work.title || '剧集'} · ${epTag}`;
  }
  updateMPEpSearchHeaderSub();
  if (mpEpHistoryBox) mpEpHistoryBox.hidden = true;
  if (mpEpSearchBar) mpEpSearchBar.hidden = true;
  if (mpEpKeywordInput) mpEpKeywordInput.value = '';
  if (mpEpSortSelect) mpEpSortSelect.value = 'default';
  if (mpEpExactToggle) mpEpExactToggle.setAttribute('aria-pressed', 'false');
  if (mpEpFreeToggle) mpEpFreeToggle.setAttribute('aria-pressed', 'false');
  if (mpEpSearchGo) {
    mpEpSearchGo.disabled = false;
    mpEpSearchGo.textContent = '检索';
  }
  renderMPEpSearchMessage('is-empty', '选择站点后点击「检索」');

  mpEpSearchDialog.showModal();
  mpEpSearchTitle?.focus({preventScroll: true});
  if (!sitesCached) {
    void loadMPSites().then(() => {
      if (mpEpSearchState !== searchState || !mpEpSearchDialog.open) return;
      mpEpSearchState.selectedSites = defaultMPSearchSites();
      renderMPEpSitesBar();
    });
  } else {
    renderMPEpSitesBar();
  }
  void loadMPEpisodeHistory();
}

export function openWorkEpisodeSearch(work, season, episode) {
  if (!mpEpSearchDialog?.showModal || !work || !Number.isSafeInteger(work.tmdbId) || work.tmdbId < 1 ||
    !Number.isSafeInteger(season) || season < 1 || !Number.isSafeInteger(episode) || episode < 1) return false;
  const mpSubId = Number(work.season) === season ? work.mpSubId : 0;
  openMPEpisodeSearchModal({...work, season, mpSubId}, {emby_item_id: work.embyItemId}, {number: episode, emby: false});
  return true;
}

if (mpEpSearchDialog) {
  mpEpSearchClose?.addEventListener('click', () => mpEpSearchDialog.close());
  mpEpSearchDialog.addEventListener('click', (e) => {
    if (e.target === mpEpSearchDialog) mpEpSearchDialog.close();
  });
  mpEpSearchDialog.addEventListener('close', () => {
    mpEpSearchController?.abort();
    mpEpHistoryController?.abort();
    if (mpEpSearchToast) mpEpSearchToast.hidden = true;
  });
  mpEpSearchGo?.addEventListener('click', () => {
    void runMPEpisodeSearch();
  });
  mpEpSitesBar?.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' && e.target.closest('.mp-filter-chip')) {
      e.preventDefault();
      void runMPEpisodeSearch();
    }
  });
  mpEpResSelect?.addEventListener('change', () => {
    mpEpSearchState.resFilter = mpEpResSelect.value || 'all';
    renderMPEpSearchResults();
  });
  mpEpQualSelect?.addEventListener('change', () => {
    mpEpSearchState.qualFilter = mpEpQualSelect.value || 'all';
    renderMPEpSearchResults();
  });
  mpEpSiteSelect?.addEventListener('change', () => {
    mpEpSearchState.siteFilter = mpEpSiteSelect.value || 'all';
    renderMPEpSearchResults();
  });
  mpEpExactToggle?.addEventListener('click', () => {
    mpEpSearchState.exactOnly = !mpEpSearchState.exactOnly;
    renderMPEpSearchResults();
  });
  mpEpFreeToggle?.addEventListener('click', () => {
    mpEpSearchState.freeOnly = !mpEpSearchState.freeOnly;
    renderMPEpSearchResults();
  });
  mpEpKeywordInput?.addEventListener('input', () => {
    mpEpSearchState.keyword = mpEpKeywordInput.value || '';
    renderMPEpSearchResults();
  });
  mpEpSortSelect?.addEventListener('change', () => {
    mpEpSearchState.sort = mpEpSortSelect.value || 'default';
    renderMPEpSearchResults();
  });
}
