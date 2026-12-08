import {state, actions} from './state.js';
import {
  showToast,
  copyText,
  confirmAction,
  isEmbyConfigured,
  buildEmbyPlayURL,
  buildTVPanURL,
  callMPAPI,
  MP_RESOLUTION_OPTIONS,
  MP_QUALITY_OPTIONS,
  MP_EFFECT_OPTIONS,
  findRuleOptionLabel,
} from './utils.js';
import {syncCardBadges, renderModalSchedule} from './schedule.js';
import {
  getMPSitesCache,
  parseSubSiteIds,
  formatSubSiteNames,
  renderMPSitesChips,
  loadMPSites,
} from './mp-sites.js';

const mpDialog = document.getElementById('mp-detail-modal');
const mpModalHeader = document.getElementById('mp-modal-header');
const mpModalPoster = document.getElementById('mp-modal-poster');
const mpModalTitle = document.getElementById('mp-modal-title');
const mpModalState = document.getElementById('mp-modal-state');
const mpModalMeta = document.getElementById('mp-modal-meta');
const mpModalUpdated = document.getElementById('mp-modal-updated');
const mpModalPlatform = document.getElementById('mp-modal-platform');
const mpModalDramaMeta = document.getElementById('mp-modal-drama-meta');
const mpModalDramaSub = document.getElementById('mp-modal-drama-sub');
const mpModalOverview = document.getElementById('mp-modal-overview');
const mpModalOverviewToggle = document.getElementById('mp-modal-overview-toggle');
const mpModalClose = document.getElementById('mp-modal-close');
const mpModalDone = document.getElementById('mp-modal-done');
const mpModalBody = document.getElementById('mp-modal-body');
const mpModalOverviewColumn = document.getElementById('mp-modal-overview-column');
const mpModalManagementMeta = document.getElementById('mp-modal-management-meta');
const mpModalProgressCard = document.getElementById('mp-modal-progress-card');
const mpModalCast = document.getElementById('mp-modal-cast');
const mpModalCalendarCard = document.getElementById('mp-modal-calendar-card');
const mpModalCalendarNote = document.getElementById('mp-modal-calendar-note');
const mpModalSchedule = document.getElementById('mp-modal-schedule');
const mpModalRulesCard = document.getElementById('mp-modal-rules-card');
const mpModalSearchBtn = document.getElementById('mp-modal-search');
const mpModalToggleStateBtn = document.getElementById('mp-modal-toggle-state');
const mpModalCopyBtn = document.getElementById('mp-modal-copy');
const mpModalDeleteBtn = document.getElementById('mp-modal-delete');
const mpModalToast = document.getElementById('mp-modal-toast');
let mpDetailController = null;
let mpRulesEditing = false;
const MP_SVG_NS = 'http://www.w3.org/2000/svg';
const MP_PLATFORM_LOGO_MAP = [
  ['优酷', '/logos/youku.png', '优酷'],
  ['youku', '/logos/youku.png', '优酷'],
  ['爱奇艺', '/logos/iqiyi.png', '爱奇艺'],
  ['iqiyi', '/logos/iqiyi.png', '爱奇艺'],
  ['腾讯', '/logos/tencent.png', '腾讯视频'],
  ['tencent', '/logos/tencent.png', '腾讯视频'],
  ['芒果', '/logos/mango.png', '芒果TV'],
  ['mango', '/logos/mango.png', '芒果TV'],
  ['netflix', '/logos/netflix.png', 'Netflix'],
  ['猫眼', '/logos/maoyan.png', '猫眼'],
  ['maoyan', '/logos/maoyan.png', '猫眼'],
];
const MP_EP_PAGE_SIZE = 50;
let mpProgressViewState = {subId: 0, pageIdx: -1, missingOnly: false, highlightEp: 0, hasDetail: false};

function createMPSvgEl(tag, attrs = {}) {
  const el = document.createElementNS(MP_SVG_NS, tag);
  for (const [k, v] of Object.entries(attrs)) {
    el.setAttribute(k, String(v));
  }
  return el;
}

function createMPHeaderIcon(kind) {
  const svg = createMPSvgEl('svg', {
    viewBox: '0 0 16 16',
    width: 13,
    height: 13,
    fill: 'none',
    'aria-hidden': 'true',
  });
  if (kind === 'tv') {
    svg.append(
      createMPSvgEl('rect', {x: 2, y: 3, width: 12, height: 8.5, rx: 1.7, stroke: 'currentColor', 'stroke-width': 1.35}),
      createMPSvgEl('path', {d: 'M5.5 13.5h5', stroke: 'currentColor', 'stroke-width': 1.35, 'stroke-linecap': 'round'}),
    );
    return svg;
  }
  if (kind === 'movie') {
    svg.append(
      createMPSvgEl('rect', {x: 2, y: 2.5, width: 12, height: 11, rx: 1.7, stroke: 'currentColor', 'stroke-width': 1.35}),
      createMPSvgEl('path', {d: 'M5 2.5v11M11 2.5v11M2 6h3M2 10h3M11 6h3M11 10h3', stroke: 'currentColor', 'stroke-width': 1.2}),
    );
    return svg;
  }
  if (kind === 'calendar') {
    svg.append(
      createMPSvgEl('rect', {x: 2.2, y: 3, width: 11.6, height: 10.6, rx: 1.8, stroke: 'currentColor', 'stroke-width': 1.35}),
      createMPSvgEl('path', {d: 'M5.2 1.8v2.2M10.8 1.8v2.2M2.4 6.2h11.2', stroke: 'currentColor', 'stroke-width': 1.3, 'stroke-linecap': 'round'}),
    );
    return svg;
  }
  if (kind === 'star') {
    svg.append(
      createMPSvgEl('path', {
        d: 'M8 1.8l1.85 3.76 4.15.6-3 2.93.71 4.13L8 11.27l-3.71 1.95.71-4.13-3-2.93 4.15-.6L8 1.8z',
        fill: '#D97706',
      }),
    );
    return svg;
  }
  if (kind === 'emby') {
    svg.append(
      createMPSvgEl('rect', {
        x: 2.3,
        y: 2.3,
        width: 11.4,
        height: 11.4,
        rx: 2.6,
        transform: 'rotate(45 8 8)',
        fill: '#52B54B',
      }),
      createMPSvgEl('polygon', {
        points: '6.7,5.2 11.1,8 6.7,10.8',
        fill: '#FFFFFF',
      }),
    );
    return svg;
  }
  if (kind === 'clock') {
    svg.append(
      createMPSvgEl('circle', {cx: 8, cy: 8, r: 5.8, stroke: 'currentColor', 'stroke-width': 1.35}),
      createMPSvgEl('path', {d: 'M8 4.8v3.4l2.2 1.4', stroke: 'currentColor', 'stroke-width': 1.35, 'stroke-linecap': 'round', 'stroke-linejoin': 'round'}),
    );
    return svg;
  }
  svg.append(
    createMPSvgEl('circle', {cx: 8, cy: 8, r: 5.8, stroke: 'currentColor', 'stroke-width': 1.3}),
    createMPSvgEl('polygon', {points: '6.6,5.5 10.6,8 6.6,10.5', fill: 'currentColor'}),
  );
  return svg;
}

function resolveMPHeaderPlatforms(work, platformStr) {
  const logos = [];
  const texts = [];
  const seenSrc = new Set();
  const seenText = new Set();

  const addLogo = (src, name) => {
    if (!src || seenSrc.has(src)) return;
    seenSrc.add(src);
    logos.push({src, name: name || ''});
    if (name) seenText.add(name.toLowerCase());
  };

  if (Array.isArray(work?.logos)) {
    for (const el of work.logos) {
      const src = el?.getAttribute?.('src') || el?.src || '';
      const name = (el?.alt || '').trim();
      addLogo(src, name);
    }
  }

  if (platformStr) {
    const parts = String(platformStr)
      .split(/[\/,、·]+/)
      .map((s) => s.trim())
      .filter(Boolean);
    for (const part of parts) {
      const lower = part.toLowerCase();
      const match = MP_PLATFORM_LOGO_MAP.find(([needle]) => lower.includes(needle));
      if (match) {
        addLogo(match[1], part || match[2]);
      } else if (!seenText.has(lower)) {
        seenText.add(lower);
        texts.push(part);
      }
    }
  }

  return {logos, texts};
}

function formatMPShortTimestamp(raw) {
  const s = String(raw || '').trim();
  const m = /^(\d{4}-\d{2}-\d{2}\s+\d{2}:\d{2}):\d{2}$/.exec(s);
  return m ? m[1] : s;
}

function appendMPMetaChip(parent, {icon, text, className = '', title = '', ariaLabel = ''}) {
  if (!parent) return null;
  const chip = document.createElement('span');
  chip.className = className ? `mp-meta-chip ${className}` : 'mp-meta-chip';
  if (title) chip.title = title;
  if (ariaLabel) chip.setAttribute('aria-label', ariaLabel);
  if (icon) chip.append(createMPHeaderIcon(icon));
  if (text) {
    const span = document.createElement('span');
    span.textContent = text;
    chip.append(span);
  }
  parent.append(chip);
  return chip;
}

function renderMPHeader(work, detail) {
  const sub = detail?.subscription;
  const title = sub?.name || work.title || '';
  const isMovie = work.kind === 'movie' || sub?.type === '电影';
  const season = sub?.season || (work.season ? Number(work.season) : 0);
  const year = sub?.year || work.year || '';
  const vote = sub?.vote > 0 ? sub.vote.toFixed(1) : work.rating;
  const subId = sub?.id || work.mpSubId || 0;
  const rawState = (sub?.state || (work.mpState === '已暂停' ? 'S' : 'R')).toUpperCase();
  const stateLabel = detail?.state_label || work.mpState || (rawState === 'S' ? '已暂停' : '订阅中');

  if (mpModalPoster) {
    mpModalPoster.replaceChildren();
    const posterURL = work.poster || sub?.poster || '';
    if (posterURL) {
      const img = document.createElement('img');
      img.src = posterURL;
      img.alt = '';
      mpModalPoster.append(img);
    }
  }
  if (mpModalTitle) mpModalTitle.textContent = title;
  if (mpModalState) {
    mpModalState.textContent = stateLabel || '订阅中';
    mpModalState.className = 'mp-modal-state ' + (rawState === 'S' ? 'is-paused' : 'is-running');
  }

  const platform = detail?.card_meta?.platforms || (work.platforms && !work.platforms.includes('订阅') ? work.platforms : '');
  const overview = isMovie ? '' : (work.overview || sub?.description || '');
  if (!mpDialog.open || mpModalOverview.textContent !== overview) {
    actions.renderDetailOverview(mpModalOverview, mpModalOverviewToggle, overview);
  }
  if (isMovie) {
    mpModalPlatform.hidden = true;
    mpModalDramaMeta.hidden = true;
    mpModalDramaSub.hidden = true;
  } else {
    actions.renderDetailPlatform({logos: work.logos, platforms: platform}, mpModalPlatform);
    actions.renderDramaHeaderText({
      ...work,
      season,
      totalEp: detail?.effective_total_ep || work.totalEp || sub?.total_episode || work.mpTotalEp,
      rating: vote || detail?.card_meta?.rating,
      genres: detail?.card_meta?.genres || work.genres,
    }, mpModalDramaMeta, mpModalDramaSub);
  }
  if (mpModalMeta) {
    mpModalMeta.replaceChildren();
    if (isMovie) {
      appendMPMetaChip(mpModalMeta, {icon: 'movie', text: '电影', title: '类型：电影'});
    }
    if (year) {
      appendMPMetaChip(mpModalMeta, {icon: 'calendar', text: String(year), title: `年份：${year}`});
    }
    if (isMovie) {
      const {logos, texts} = resolveMPHeaderPlatforms(work, platform);
      if (logos.length > 0) {
        const chip = document.createElement('span');
        chip.className = logos.length > 1 ? 'mp-meta-chip is-logo is-logo-stack' : 'mp-meta-chip is-logo';
        const combinedLabel = logos.map((l) => l.name || '播出平台').join(' / ');
        chip.title = combinedLabel;
        chip.setAttribute('aria-label', combinedLabel);
        for (const lg of logos) {
          const label = lg.name || '播出平台';
          const img = document.createElement('img');
          img.className = 'mp-meta-logo';
          img.src = lg.src;
          img.alt = label;
          img.width = 14;
          img.height = 14;
          chip.append(img);
        }
        mpModalMeta.append(chip);
      }
      for (const pName of texts) {
        appendMPMetaChip(mpModalMeta, {icon: 'platform', text: pName, title: `平台：${pName}`});
      }
      if (vote) {
        appendMPMetaChip(mpModalMeta, {icon: 'star', text: String(vote), className: 'is-rating', title: `评分：${vote}`});
      }
    }
    if (detail?.emby_configured && detail?.emby_in_library) {
      const embyText = detail.emby_resolution
        ? (detail.emby_zh_sub ? `${detail.emby_resolution} · 中字` : detail.emby_resolution)
        : (detail.emby_zh_sub ? '已入库 · 中字' : '已入库');
      appendMPMetaChip(mpModalMeta, {
        icon: 'emby',
        text: embyText,
        className: 'is-emby',
        title: `Emby 已入库（${embyText}）`,
      });
    }
    mpModalMeta.hidden = !mpModalMeta.childElementCount;
  }

  if (mpModalUpdated) {
    const upd = sub?.last_update || sub?.date || '';
    if (upd) {
      mpModalUpdated.replaceChildren(
        createMPHeaderIcon('clock'),
        document.createTextNode(formatMPShortTimestamp(upd)),
      );
      mpModalUpdated.title = `更新于 ${upd}`;
      mpModalUpdated.setAttribute('aria-label', `更新于 ${upd}`);
      mpModalUpdated.hidden = false;
    } else {
      mpModalUpdated.replaceChildren();
      mpModalUpdated.hidden = true;
    }
  }

  if (mpModalToggleStateBtn) {
    const paused = rawState === 'S';
    mpModalToggleStateBtn.textContent = paused ? '恢复' : '暂停';
    mpModalToggleStateBtn.setAttribute('aria-label', paused ? '恢复订阅' : '暂停订阅');
    mpModalToggleStateBtn.dataset.targetState = paused ? 'R' : 'S';
    mpModalToggleStateBtn.disabled = !(subId > 0);
  }
  if (mpModalSearchBtn) mpModalSearchBtn.disabled = !(subId > 0);
  if (mpModalDeleteBtn) mpModalDeleteBtn.disabled = !(subId > 0);
}

export function renderMPProgressCard(work, detail) {
  if (!mpModalProgressCard) return;
  mpModalProgressCard.replaceChildren();
  const sub = detail?.subscription;
  const isMovie = work.kind === 'movie' || sub?.type === '电影';
  const embyOn = Boolean(detail?.emby_configured ?? isEmbyConfigured());

  if (isMovie) {
    const lack = sub ? Number(sub.lack_episode || 0) : Number(work.mpLackEp || 0);
    const inEmby = Boolean(detail?.emby_in_library ?? work.embyInLibrary);
    const top = document.createElement('div');
    top.className = 'mp-prog-head';
    const title = document.createElement('span');
    title.className = 'mp-prog-title';
    title.textContent = '影片状态';
    const row = document.createElement('div');
    row.className = 'mp-stat-row';
    const pill = document.createElement('span');
    pill.className = 'mp-stat-pill ' + (lack > 0 ? 'is-muted' : 'is-done');
    pill.textContent = lack > 0 ? '等待检索' : 'MP 已完成';
    row.append(pill);
    if (embyOn && inEmby) {
      const embyPill = document.createElement('span');
      embyPill.className = 'mp-stat-pill is-emby-dot';
      const spec = detail?.emby_resolution || work.embyResolution;
      const zh = detail?.emby_zh_sub ?? work.embyHasZhSub;
      embyPill.textContent = spec ? `Emby 已入库 · ${spec}${zh ? ' · 中字' : ''}` : `Emby 已入库${zh ? ' · 中字' : ''}`;
      row.append(embyPill);
    }
    top.append(title, row);
    mpModalProgressCard.append(top);
    return;
  }

  let eps = Array.isArray(detail?.episodes) ? detail.episodes : [];
  const total = Math.max(
    detail?.effective_total_ep || 0,
    detail?.douban_total_ep || 0,
    sub?.total_episode || 0,
    work.effectiveTotalEp || 0,
    work.doubanTotalEp || 0,
    work.mpTotalEp || 0,
    work.totalEp || 0,
    eps.length,
  );
  const reliableTotal = total > 1;
  const downloaded = detail?.downloaded_ep ?? work.mpDownloadedEp ?? 0;
  const airedLack = detail?.aired_lack ?? work.mpAiredLack ?? 0;
  const totalLack = sub?.lack_episode ?? work.mpLackEp ?? Math.max(0, total - downloaded);

  if (eps.length === 0 && total > 0 && total <= 5000) {
    const startEp = sub?.start_episode > 0 ? sub.start_episode : 1;
    const airedMax = detail?.aired_max || work.airedMax || 0;
    const embyCount = detail?.emby_ep_count ?? work.embyEpCount ?? 0;
    eps = Array.from({length: Math.max(0, total - startEp + 1)}, (_, i) => {
      const n = startEp + i;
      return {
        number: n,
        aired: airedMax > 0 && n <= airedMax,
        downloaded: n < startEp + downloaded,
        emby: embyOn && embyCount > 0 && n < startEp + embyCount,
      };
    });
  }

  // Single source of truth: Emby library when Emby is connected, otherwise MP.
  const isEpDone = (e) => (embyOn ? Boolean(e.emby) : Boolean(e.downloaded));
  const isEpMissing = (e) => !isEpDone(e) && (Boolean(e.aired) || (embyOn && Boolean(e.downloaded)));

  const doneCount = eps.length > 0
    ? eps.filter(isEpDone).length
    : (embyOn ? (detail?.emby_ep_count ?? work.embyEpCount ?? 0) : downloaded);
  const missingCount = eps.length > 0
    ? eps.filter(isEpMissing).length
    : (embyOn ? Math.max(detail?.emby_aired_lack ?? work.embyAiredLack ?? 0, airedLack) : airedLack);
  const upcomingCount = eps.length > 0
    ? eps.filter((e) => !isEpDone(e) && !isEpMissing(e)).length
    : Math.max(0, totalLack - missingCount);
  const denom = reliableTotal ? total : Math.max(1, doneCount + missingCount);
  const pct = reliableTotal ? Math.min(100, Math.round((doneCount / denom) * 100)) : 0;

  const head = document.createElement('div');
  head.className = 'mp-prog-head';
  const leftTitle = document.createElement('span');
  leftTitle.className = 'mp-prog-title';
  leftTitle.textContent = embyOn ? '入库进度' : '更新进度';
  const rightSummary = document.createElement('span');
  rightSummary.className = 'mp-prog-fraction';
  rightSummary.textContent = reliableTotal ? `${doneCount} / ${total} 集 · ${pct}%` : `${embyOn ? '已入库' : '已下'} ${doneCount} 集 · 总集数待定`;
  head.append(leftTitle, rightSummary);

  const statsRow = document.createElement('div');
  statsRow.className = 'mp-stat-row';
  const sDone = document.createElement('span');
  sDone.className = 'mp-stat-pill is-done';
  sDone.textContent = `${embyOn ? '已入库' : '已下'} ${doneCount}`;
  statsRow.append(sDone);
  if (missingCount > 0) {
    const sMiss = document.createElement('span');
    sMiss.className = 'mp-stat-pill is-missing';
    sMiss.textContent = `缺 ${missingCount} 集`;
    statsRow.append(sMiss);
  }
  const remainingCount = upcomingCount > 0 ? upcomingCount : (missingCount === 0 ? totalLack : 0);
  if (reliableTotal && remainingCount > 0) {
    const sUp = document.createElement('span');
    sUp.className = 'mp-stat-pill is-muted';
    sUp.textContent = `待播 ${remainingCount} 集`;
    statsRow.append(sUp);
  }
  if (detail?.next_air_label) {
    const sNext = document.createElement('span');
    sNext.className = 'mp-stat-pill is-muted';
    sNext.textContent = detail.next_air_label;
    statsRow.append(sNext);
  }

  const bar = document.createElement('div');
  bar.className = 'mp-prog-bar';
  const segDone = document.createElement('span');
  segDone.className = 'mp-prog-seg is-done';
  segDone.style.width = `${Math.min(100, (doneCount / denom) * 100)}%`;
  const segMiss = document.createElement('span');
  segMiss.className = 'mp-prog-seg is-missing';
  segMiss.style.width = `${Math.min(100, (missingCount / denom) * 100)}%`;
  bar.append(segDone, segMiss);

  mpModalProgressCard.append(head, statsRow, bar);

  if (eps.length > 0) {
    const subId = Number(sub?.id || work.mpSubId || 0);
    const hasDetail = Boolean(detail);
    if (mpProgressViewState.subId !== subId || (hasDetail && !mpProgressViewState.hasDetail)) {
      mpProgressViewState = {subId, pageIdx: -1, missingOnly: false, highlightEp: 0, hasDetail};
    }
    const missingEps = eps.filter(isEpMissing);
    if (missingEps.length === 0) {
      mpProgressViewState.missingOnly = false;
    }

    const epSection = document.createElement('div');
    epSection.className = 'mp-ep-section';
    mpModalProgressCard.append(epSection);

    function renderEpisodeGrid() {
      epSection.replaceChildren();
      const sourceEps = mpProgressViewState.missingOnly ? missingEps : eps;
      const ranges = [];
      for (let i = 0; i < sourceEps.length; i += MP_EP_PAGE_SIZE) {
        const slice = sourceEps.slice(i, i + MP_EP_PAGE_SIZE);
        ranges.push({
          startIdx: i,
          endIdx: i + slice.length,
          firstNum: slice[0].number,
          lastNum: slice[slice.length - 1].number,
          missingCount: slice.filter(isEpMissing).length,
        });
      }

      if (mpProgressViewState.pageIdx < 0 && sourceEps.length > 0) {
        let focusIdx = -1;
        for (let i = sourceEps.length - 1; i >= 0; i--) {
          if (sourceEps[i].aired && !sourceEps[i].downloaded) {
            focusIdx = i;
            break;
          }
        }
        if (focusIdx < 0) {
          for (let i = sourceEps.length - 1; i >= 0; i--) {
            if (sourceEps[i].downloaded || sourceEps[i].emby || sourceEps[i].aired) {
              focusIdx = i;
              break;
            }
          }
        }
        if (focusIdx < 0) focusIdx = 0;
        mpProgressViewState.pageIdx = Math.floor(focusIdx / MP_EP_PAGE_SIZE);
      }

      const maxPageIdx = Math.max(0, ranges.length - 1);
      if (mpProgressViewState.pageIdx < 0) mpProgressViewState.pageIdx = 0;
      if (mpProgressViewState.pageIdx > maxPageIdx) mpProgressViewState.pageIdx = maxPageIdx;

      const currRange = ranges[mpProgressViewState.pageIdx];
      const pageEps = currRange ? sourceEps.slice(currRange.startIdx, currRange.endIdx) : [];

      if (eps.length > MP_EP_PAGE_SIZE) {
        const pager = document.createElement('div');
        pager.className = 'mp-ep-pager';

        const nav = document.createElement('div');
        nav.className = 'mp-ep-pager-nav';

        if (!mpProgressViewState.missingOnly && ranges.length <= 4) {
          const tabs = document.createElement('div');
          tabs.className = 'mp-ep-range-tabs';
          ranges.forEach((rg, idx) => {
            const btn = document.createElement('button');
            btn.type = 'button';
            btn.className = 'mp-ep-range-btn';
            btn.setAttribute('aria-pressed', String(idx === mpProgressViewState.pageIdx));
            btn.textContent = `${rg.firstNum}–${rg.lastNum}`;
            if (rg.missingCount > 0) {
              const dot = document.createElement('span');
              dot.className = 'gap-dot';
              dot.title = `该区间有 ${rg.missingCount} 集缺失`;
              btn.append(dot);
            }
            btn.addEventListener('click', () => {
              mpProgressViewState.pageIdx = idx;
              mpProgressViewState.highlightEp = 0;
              renderEpisodeGrid();
            });
            tabs.append(btn);
          });
          nav.append(tabs);
        } else if (ranges.length > 1) {
          const prevBtn = document.createElement('button');
          prevBtn.type = 'button';
          prevBtn.className = 'mp-ep-nav-btn';
          prevBtn.textContent = '‹';
          prevBtn.setAttribute('aria-label', '上一区间');
          prevBtn.disabled = mpProgressViewState.pageIdx <= 0;
          prevBtn.addEventListener('click', () => {
            if (mpProgressViewState.pageIdx > 0) {
              mpProgressViewState.pageIdx -= 1;
              mpProgressViewState.highlightEp = 0;
              renderEpisodeGrid();
            }
          });

          const rangeSelect = document.createElement('select');
          rangeSelect.className = 'mp-ep-range-select';
          rangeSelect.setAttribute('aria-label', '选择集数区间');
          ranges.forEach((rg, idx) => {
            const opt = document.createElement('option');
            opt.value = String(idx);
            opt.textContent = !mpProgressViewState.missingOnly && rg.missingCount > 0
              ? `${rg.firstNum}–${rg.lastNum} 集 · 缺 ${rg.missingCount}`
              : `${rg.firstNum}–${rg.lastNum} 集`;
            rangeSelect.append(opt);
          });
          rangeSelect.value = String(mpProgressViewState.pageIdx);
          rangeSelect.addEventListener('change', () => {
            mpProgressViewState.pageIdx = Number(rangeSelect.value) || 0;
            mpProgressViewState.highlightEp = 0;
            renderEpisodeGrid();
          });

          const nextBtn = document.createElement('button');
          nextBtn.type = 'button';
          nextBtn.className = 'mp-ep-nav-btn';
          nextBtn.textContent = '›';
          nextBtn.setAttribute('aria-label', '下一区间');
          nextBtn.disabled = mpProgressViewState.pageIdx >= maxPageIdx;
          nextBtn.addEventListener('click', () => {
            if (mpProgressViewState.pageIdx < maxPageIdx) {
              mpProgressViewState.pageIdx += 1;
              mpProgressViewState.highlightEp = 0;
              renderEpisodeGrid();
            }
          });

          nav.append(prevBtn, rangeSelect, nextBtn);
        } else if (mpProgressViewState.missingOnly) {
          const countNote = document.createElement('span');
          countNote.className = 'mp-ep-pager-summary';
          countNote.textContent = `共 ${sourceEps.length} 集缺集`;
          nav.append(countNote);
        }

        const tools = document.createElement('div');
        tools.className = 'mp-ep-pager-tools';

        if (missingEps.length > 0) {
          const missToggle = document.createElement('button');
          missToggle.type = 'button';
          missToggle.className = 'mp-ep-pager-chip';
          missToggle.setAttribute('aria-pressed', String(mpProgressViewState.missingOnly));
          missToggle.textContent = `缺集 ${missingEps.length}`;
          missToggle.addEventListener('click', () => {
            mpProgressViewState.missingOnly = !mpProgressViewState.missingOnly;
            mpProgressViewState.pageIdx = 0;
            mpProgressViewState.highlightEp = 0;
            renderEpisodeGrid();
          });
          tools.append(missToggle);
        }

        if (!mpProgressViewState.missingOnly) {
          const jumpForm = document.createElement('form');
          jumpForm.className = 'mp-ep-jump-form';
          const jumpInput = document.createElement('input');
          jumpInput.type = 'number';
          jumpInput.inputMode = 'numeric';
          jumpInput.className = 'mp-ep-jump-input';
          jumpInput.placeholder = '跳集';
          jumpInput.min = '1';
          jumpInput.setAttribute('aria-label', '输入集号快速跳转');
          jumpForm.append(jumpInput);
          jumpForm.addEventListener('submit', (ev) => {
            ev.preventDefault();
            const rawNum = Number(jumpInput.value.trim());
            if (!Number.isInteger(rawNum) || rawNum <= 0) return;
            let targetIdx = eps.findIndex((x) => x.number === rawNum);
            let outOfRange = false;
            if (targetIdx < 0) {
              outOfRange = true;
              if (rawNum < eps[0].number) targetIdx = 0;
              else if (rawNum > eps[eps.length - 1].number) targetIdx = eps.length - 1;
              else {
                targetIdx = eps.findIndex((x) => x.number >= rawNum);
                if (targetIdx < 0) targetIdx = eps.length - 1;
              }
            }
            const targetEp = eps[targetIdx];
            if (!targetEp) return;
            if (outOfRange) {
              showToast(`未找到第 ${rawNum} 集，已定位至第 ${targetEp.number} 集`);
            }
            mpProgressViewState.pageIdx = Math.floor(targetIdx / MP_EP_PAGE_SIZE);
            mpProgressViewState.highlightEp = targetEp.number;
            renderEpisodeGrid();
            const hitCell = epSection.querySelector(`.mp-ep-cell[data-ep="${targetEp.number}"]`);
            hitCell?.scrollIntoView({block: 'nearest', inline: 'nearest'});
            hitCell?.focus({preventScroll: true});
          });
          tools.append(jumpForm);
        }

        pager.append(nav, tools);
        epSection.append(pager);
      }

      const maxVisibleNum = pageEps.reduce((acc, e) => Math.max(acc, Number(e.number || 0)), 0);
      const matrix = document.createElement('div');
      matrix.className = maxVisibleNum >= 1000
        ? 'mp-ep-matrix is-wide-4'
        : maxVisibleNum >= 100
          ? 'mp-ep-matrix is-wide-3'
          : 'mp-ep-matrix';

      for (const ep of pageEps) {
        const cell = document.createElement('button');
        cell.type = 'button';
        cell.dataset.ep = String(ep.number);
        const done = isEpDone(ep);
        const missing = isEpMissing(ep);
        const cellState = done ? 'is-done' : missing ? 'is-missing' : 'is-upcoming';
        const isJumpHit = mpProgressViewState.highlightEp > 0 && ep.number === mpProgressViewState.highlightEp;
        cell.className = 'mp-ep-cell ' + cellState + (isJumpHit ? ' is-jump-hit' : '');
        cell.append(document.createTextNode(String(ep.number).padStart(2, '0')));
        if (missing) {
          const alertDot = document.createElement('span');
          alertDot.className = 'mp-ep-alert-dot is-missing';
          alertDot.setAttribute('aria-hidden', 'true');
          cell.append(alertDot);
        }
        let statusDesc = done ? (embyOn ? '已入库' : '已下载') : missing ? '缺集' : '待播';
        if (embyOn && missing && ep.downloaded) {
          statusDesc = '缺集（MP 已下，Emby 未入库）';
        } else if (embyOn && done) {
          const specs = [ep.emby_resolution, ep.emby_zh_sub ? '中字' : ''].filter(Boolean);
          if (specs.length > 0) statusDesc += ` (${specs.join(' · ')})`;
        }
        cell.title = `第 ${ep.number} 集${ep.air_date ? ` (${ep.air_date})` : ''} · ${statusDesc} · 点击检索下载`;
        cell.addEventListener('click', () => {
          void actions.openMPEpisodeSearchModal(work, detail, ep);
        });
        matrix.append(cell);
      }

      const legend = document.createElement('div');
      legend.className = 'mp-ep-legend';
      legend.innerHTML = `<span><i class="dot is-done"></i>${embyOn ? '已入库' : '已下载'}</span><span><i class="dot is-missing"></i>缺集</span><span><i class="dot is-upcoming"></i>待播</span><small>点击集号单集检索下载</small>`;
      epSection.append(matrix, legend);
    }

    renderEpisodeGrid();
  }
}

function renderMPRulesCard(work, detail) {
  if (!mpModalRulesCard) return;
  mpModalRulesCard.replaceChildren();
  const sub = detail?.subscription || {};
  const subId = sub.id || work.mpSubId || 0;

  const head = document.createElement('div');
  head.className = 'mp-rules-head';
  const title = document.createElement('span');
  title.className = 'mp-prog-title';
  title.textContent = '订阅规则';
  head.append(title);
  if (!mpRulesEditing && subId > 0) {
    const editBtn = document.createElement('button');
    editBtn.type = 'button';
    editBtn.className = 'mp-inline-edit-btn';
    editBtn.textContent = '编辑';
    editBtn.addEventListener('click', () => {
      mpRulesEditing = true;
      renderMPRulesCard(work, detail);
    });
    head.append(editBtn);
  }
  mpModalRulesCard.append(head);

  if (!mpRulesEditing) {
    const items = [];
    if (sub.resolution) items.push(['分辨率', findRuleOptionLabel(MP_RESOLUTION_OPTIONS, sub.resolution)]);
    if (sub.quality) items.push(['质量', findRuleOptionLabel(MP_QUALITY_OPTIONS, sub.quality)]);
    if (sub.effect) items.push(['视频特效', findRuleOptionLabel(MP_EFFECT_OPTIONS, sub.effect)]);
    if (sub.include) items.push(['包含词', sub.include]);
    if (sub.exclude) items.push(['排除词', sub.exclude]);
    if (sub.save_path) items.push(['保存路径', sub.save_path]);
    if (Array.isArray(sub.sites) && sub.sites.length > 0) {
      if (!Array.isArray(getMPSitesCache())) {
        items.push(['订阅站点', `已选 ${sub.sites.length} 个站点`]);
        void loadMPSites().then(() => {
          if (!mpRulesEditing && mpDialog?.open && state.mpCurrentDetail === detail) {
            renderMPRulesCard(work, detail);
          }
        });
      } else {
        items.push(['订阅站点', formatSubSiteNames(sub.sites)]);
      }
    }
    if (items.length === 0) items.push(['过滤规则', '跟随系统默认']);
    items.push(['洗版', (sub.best_version ?? work.mpBestVersion) ? '已开启' : '关闭']);
    if (work.kind !== 'movie') {
      const total = sub.total_episode || work.mpTotalEp || 0;
      const start = sub.start_episode > 1 ? ` · 第 ${sub.start_episode} 集起` : '';
      items.push(['集数范围', (total > 0 ? `共 ${total} 集` : '自动识别') + start]);
    }

    const grid = document.createElement('div');
    grid.className = 'mp-rule-chips-grid';
    for (const [k, v] of items) {
      const cell = document.createElement('div');
      cell.className = 'mp-rule-cell';
      const lbl = document.createElement('span');
      lbl.className = 'mp-rule-lbl';
      lbl.textContent = k;
      const val = document.createElement('span');
      val.className = 'mp-rule-val';
      val.textContent = v;
      val.title = v;
      cell.append(lbl, val);
      grid.append(cell);
    }
    mpModalRulesCard.append(grid);
    return;
  }

  const form = document.createElement('form');
  form.className = 'mp-rule-form';
  const makeField = (label, id, value, type = 'text', placeholder = '') => {
    const wrap = document.createElement('label');
    wrap.className = 'mp-field';
    const s = document.createElement('span');
    s.textContent = label;
    const inp = document.createElement('input');
    inp.type = type;
    inp.id = id;
    inp.value = value ?? '';
    if (placeholder) inp.placeholder = placeholder;
    wrap.append(s, inp);
    return wrap;
  };

  const makeSelectField = (label, id, currentValue, options) => {
    const wrap = document.createElement('label');
    wrap.className = 'mp-field';
    const s = document.createElement('span');
    s.textContent = label;
    const sel = document.createElement('select');
    sel.className = 'mp-select';
    sel.id = id;
    const val = (currentValue || '').trim();
    let matched = false;
    for (const opt of options) {
      const optionEl = document.createElement('option');
      optionEl.value = opt.value;
      optionEl.textContent = opt.label;
      if (opt.value === val) {
        optionEl.selected = true;
        matched = true;
      }
      sel.append(optionEl);
    }
    if (!matched && val !== '') {
      const customEl = document.createElement('option');
      customEl.value = val;
      customEl.textContent = `当前: ${findRuleOptionLabel(options, val)}`;
      customEl.selected = true;
      sel.insertBefore(customEl, sel.children[1] || null);
    }
    wrap.append(s, sel);
    return wrap;
  };

  const g1 = document.createElement('div');
  g1.className = 'mp-rule-form-grid';
  g1.append(
    makeSelectField('分辨率', 'mp-edit-res', sub.resolution || '', MP_RESOLUTION_OPTIONS),
    makeSelectField('质量', 'mp-edit-qual', sub.quality || '', MP_QUALITY_OPTIONS),
    makeSelectField('视频特效', 'mp-edit-eff', sub.effect || '', MP_EFFECT_OPTIONS),
    makeField('保存路径', 'mp-edit-path', sub.save_path || '', 'text', '系统默认'),
    makeField('包含词', 'mp-edit-inc', sub.include || '', 'text', '正则或 | 分隔'),
    makeField('排除词', 'mp-edit-exc', sub.exclude || '', 'text', '正则或 | 分隔'),
  );
  if (work.kind !== 'movie') {
    g1.append(
      makeField('总集数', 'mp-edit-total', String(sub.total_episode || work.mpTotalEp || ''), 'number', '0'),
      makeField('起始集数', 'mp-edit-start', String(sub.start_episode || 1), 'number', '1'),
    );
  }

  const sitesField = document.createElement('div');
  sitesField.className = 'mp-field mp-rule-sites-field';
  const sitesHead = document.createElement('div');
  sitesHead.className = 'mp-rule-sites-label';
  const sitesTitle = document.createElement('span');
  sitesTitle.textContent = '订阅站点';
  const sitesHint = document.createElement('small');
  sitesHint.className = 'mp-rule-sites-hint';
  sitesHint.textContent = '不选则跟随系统默认';
  sitesHead.append(sitesTitle, sitesHint);
  const sitesList = document.createElement('div');
  sitesList.className = 'mp-rule-sites-list';
  sitesList.setAttribute('role', 'group');
  sitesList.setAttribute('aria-label', '选择订阅站点');
  sitesField.append(sitesHead, sitesList);

  let editSelectedSites = parseSubSiteIds(sub.sites);
  let editSitesTouched = false;
  const renderEditSites = () => {
    renderMPSitesChips(sitesList, editSelectedSites, (next) => {
      editSelectedSites = next;
      editSitesTouched = true;
      renderEditSites();
    }, {maxSites: 0});
  };
  renderEditSites();
  if (!Array.isArray(getMPSitesCache())) {
    void loadMPSites().then(() => {
      if (!form.isConnected) return;
      if (!editSitesTouched) {
        editSelectedSites = parseSubSiteIds(sub.sites);
      }
      renderEditSites();
    });
  }

  const bestLabel = document.createElement('label');
  bestLabel.className = 'mp-check-field';
  const bestCheck = document.createElement('input');
  bestCheck.type = 'checkbox';
  bestCheck.id = 'mp-edit-best';
  bestCheck.checked = Boolean(sub.best_version ?? work.mpBestVersion);
  const bestText = document.createElement('span');
  bestText.textContent = '开启洗版（自动升级更高规格资源）';
  bestLabel.append(bestCheck, bestText);

  const actions = document.createElement('div');
  actions.className = 'mp-rule-bar';
  const cancelBtn = document.createElement('button');
  cancelBtn.type = 'button';
  cancelBtn.className = 'btn btn--sm';
  cancelBtn.textContent = '取消';
  cancelBtn.addEventListener('click', () => {
    mpRulesEditing = false;
    renderMPRulesCard(work, detail);
  });
  const saveBtn = document.createElement('button');
  saveBtn.type = 'submit';
  saveBtn.className = 'btn btn--primary btn--sm';
  saveBtn.textContent = '保存';
  actions.append(cancelBtn, saveBtn);

  form.append(g1, sitesField, bestLabel, actions);
  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    saveBtn.disabled = true;
    saveBtn.textContent = '保存中…';
    try {
      const body = {
        id: subId,
        resolution: document.getElementById('mp-edit-res')?.value.trim() || '',
        quality: document.getElementById('mp-edit-qual')?.value.trim() || '',
        effect: document.getElementById('mp-edit-eff')?.value.trim() || '',
        save_path: document.getElementById('mp-edit-path')?.value.trim() || '',
        include: document.getElementById('mp-edit-inc')?.value.trim() || '',
        exclude: document.getElementById('mp-edit-exc')?.value.trim() || '',
        best_version: bestCheck.checked ? 1 : 0,
      };
      if (editSitesTouched || Array.isArray(getMPSitesCache())) {
        body.sites = editSelectedSites;
      }
      if (work.kind !== 'movie') {
        const tVal = Number(document.getElementById('mp-edit-total')?.value || 0);
        const sVal = Number(document.getElementById('mp-edit-start')?.value || 1);
        if (tVal > 0) body.total_episode = tVal;
        if (sVal > 0) body.start_episode = sVal;
      }
      const data = await callMPAPI('/api/mp/subscribe/update', body);
      mpRulesEditing = false;
      if (data.subscription) {
        if (!state.mpCurrentDetail) state.mpCurrentDetail = {};
        state.mpCurrentDetail.subscription = data.subscription;
        work.mpBestVersion = Boolean(data.subscription.best_version);
        work.mpTotalEp = data.subscription.total_episode || work.mpTotalEp;
        work.mpLackEp = data.subscription.lack_episode ?? work.mpLackEp;
        syncCardBadges(state.activeCard, {
          mpSubscribed: true,
          mpTotal: work.mpTotalEp,
          mpLack: work.mpLackEp,
          mpBest: work.mpBestVersion,
        });
      }
      renderMPHeader(work, state.mpCurrentDetail);
      renderMPProgressCard(work, state.mpCurrentDetail);
      renderMPRulesCard(work, state.mpCurrentDetail);
      showToast(data.message || '已保存订阅规则');
    } catch (err) {
      showToast(err.message || '保存规则失败');
      saveBtn.disabled = false;
      saveBtn.textContent = '保存';
    }
  });
  mpModalRulesCard.append(form);
}

function syncMPModalLinks(work, detail) {
  const embyBtn = document.getElementById('mp-modal-emby-open');
  const panBtn = document.getElementById('mp-modal-pan');
  const itemId = detail?.emby_item_id || work.embyItemId || '';
  const inLib = Boolean(detail ? detail.emby_in_library : work.embyInLibrary);
  if (embyBtn) {
    const playURL = inLib ? buildEmbyPlayURL(itemId) : '';
    if (playURL) {
      embyBtn.href = playURL;
      embyBtn.hidden = false;
    } else {
      embyBtn.hidden = true;
    }
  }
  if (panBtn) {
    const isMovie = work.kind === 'movie' || detail?.subscription?.type === '电影';
    const tmdbId = Number(detail?.tmdb_id || detail?.subscription?.tmdbid || work.tmdbId || 0);
    const title = detail?.subscription?.name || work.title || '';
    const panURL = isMovie
      ? (tmdbId > 0 ? `https://re0.me/tmdb/movie/${tmdbId}` : (title ? `https://re0.me/search?tab=media&query=${encodeURIComponent(title)}&page=1&type=movie` : ''))
      : buildTVPanURL(tmdbId, title);
    if (panURL) {
      panBtn.href = panURL;
      panBtn.hidden = false;
    } else {
      panBtn.hidden = true;
    }
  }
}

function renderMPUpdateCalendar(work) {
  mpModalCalendarNote.hidden = renderModalSchedule(work, mpModalSchedule, {minDays: 1});
}

function renderMPDramaExtras(work) {
  const isDrama = work.kind === 'drama';
  actions.renderModalCast(isDrama ? work.cast || [] : [], work, mpModalCast);
  mpModalCalendarCard.hidden = !isDrama;
  if (!isDrama) return;
  renderMPUpdateCalendar(work);
  mpModalCalendarNote.textContent = '暂无可用的分集排期。';
}

async function loadMPDramaExtras(work, id, season, signal) {
  if (work.kind !== 'drama' || !(id > 0) || !(season > 0)) return;
  const needsCast = !mpModalCast.querySelector('.dialog-cast-link');
  const needsSchedule = mpModalSchedule.hidden;
  if (!needsCast && !needsSchedule) return;
  if (needsSchedule) mpModalCalendarNote.textContent = '正在读取更新排期…';
  try {
    const response = await fetch(`/api/tv/${id}/season/${season}/details`, {signal});
    if (!response.ok) return;
    const data = await response.json();
    if (signal.aborted || !mpDialog.open || state.activeWork !== work) return;
    if (needsCast && data.cast?.length) actions.renderModalCast(data.cast, {...work, tmdbId: id}, mpModalCast);
    if (needsSchedule) {
      const seasonWork = {...work, schedule: data.schedule, seasonDetail: data.season_detail};
      renderMPUpdateCalendar(seasonWork);
    }
  } catch {
    // Keep local cast and dates when the season lookup fails.
  } finally {
    if (!signal.aborted && mpDialog.open && state.activeWork === work && mpModalSchedule.hidden) {
      mpModalCalendarNote.textContent = '暂无可用的分集排期。';
    }
  }
}

export async function openMPModalWithWork(work, card) {
  if (!mpDialog || !mpDialog.showModal) {
    actions.openModalWithWork(work, card);
    return;
  }
  state.activeCard = card || (work.key ? document.querySelector(`.card[data-key="${CSS.escape(work.key)}"]`) : null);
  state.activeWork = work;
  state.mpCurrentDetail = null;
  mpRulesEditing = false;
  mpProgressViewState = {subId: Number(work.mpSubId || 0), pageIdx: -1, missingOnly: false, highlightEp: 0, hasDetail: false};

  const isDrama = work.kind === 'drama';
  if (mpDialog.classList.contains('detail-dialog--drama') !== isDrama) {
    mpDialog.classList.toggle('detail-dialog--drama', isDrama);
    if (isDrama) {
      mpModalOverviewColumn.prepend(mpModalHeader);
      mpModalManagementMeta.append(mpModalState, mpModalMeta, mpModalUpdated);
    } else {
      mpModalBody.before(mpModalHeader);
      mpModalTitle.after(mpModalState);
      mpModalHeader.querySelector('.mp-modal-head-main').append(mpModalMeta, mpModalUpdated);
    }
    mpModalManagementMeta.hidden = !isDrama;
    mpModalDone.hidden = !isDrama;
  }

  renderMPHeader(work, null);
  renderMPProgressCard(work, null);
  renderMPRulesCard(work, null);
  syncMPModalLinks(work, null);

  mpDialog.showModal();
  if (mpModalBody) mpModalBody.scrollTop = 0;
  mpModalTitle?.focus({preventScroll: true});
  renderMPDramaExtras(work);

  mpDetailController?.abort();
  const controller = mpDetailController = new AbortController();
  const season = Number(work.season);
  const hasSeasonTarget = work.tmdbId > 0 && season > 0;
  if (hasSeasonTarget || !(work.mpSubId > 0)) {
    void loadMPDramaExtras(work, work.tmdbId, season || 1, controller.signal);
  }
  if (!(work.mpSubId > 0)) return;
  try {
    const resp = await fetch('/api/mp/subscribe/detail?id=' + encodeURIComponent(work.mpSubId), {
      signal: controller.signal,
      cache: 'no-store',
    });
    const detail = await resp.json().catch(() => ({}));
    if (controller.signal.aborted || !resp.ok || detail.ok === false) return;
    state.mpCurrentDetail = detail;
    renderMPHeader(work, detail);
    renderMPProgressCard(work, detail);
    renderMPRulesCard(work, detail);
    syncMPModalLinks(work, detail);
  } catch (err) {
    if (err && err.name === 'AbortError') return;
  } finally {
    if (!hasSeasonTarget && !controller.signal.aborted && mpDialog.open && state.activeWork === work) {
      const id = state.mpCurrentDetail?.tmdb_id || work.tmdbId;
      const subSeason = state.mpCurrentDetail?.subscription?.season || season || 1;
      void loadMPDramaExtras(work, id, subSeason, controller.signal);
    }
  }
}

if (mpDialog) {
  mpModalClose?.addEventListener('click', () => mpDialog.close());
  mpModalDone?.addEventListener('click', () => mpDialog.close());
  mpDialog.addEventListener('click', (e) => {
    if (e.target === mpDialog) mpDialog.close();
  });
  mpDialog.addEventListener('close', () => {
    mpDetailController?.abort();
    mpModalToast.hidden = true;
    mpRulesEditing = false;
  });
  mpModalCopyBtn?.addEventListener('click', () => {
    if (state.activeWork?.title) void copyText(state.activeWork.title);
  });
  mpModalSearchBtn?.addEventListener('click', async () => {
    if (!state.activeWork || !(state.activeWork.mpSubId > 0)) return;
    const title = state.activeWork.title || '该订阅';
    const confirmed = await confirmAction({
      title: '确认触发立即补搜？',
      message: `将通知 MoviePilot 立即执行一次《${title}》的全站检索与下载匹配。`,
      confirmText: '开始补搜',
      danger: false,
    });
    if (!confirmed) return;
    const orig = mpModalSearchBtn.textContent;
    mpModalSearchBtn.disabled = true;
    mpModalSearchBtn.textContent = '搜索中…';
    try {
      const data = await callMPAPI('/api/mp/subscribe/search', {id: state.activeWork.mpSubId});
      showToast(data.message || '已触发 MoviePilot 立即搜索');
    } catch (err) {
      showToast(err.message || '触发搜索失败');
    } finally {
      mpModalSearchBtn.disabled = false;
      mpModalSearchBtn.textContent = orig;
    }
  });
  mpModalToggleStateBtn?.addEventListener('click', async () => {
    if (!state.activeWork || !(state.activeWork.mpSubId > 0)) return;
    const nextState = mpModalToggleStateBtn.dataset.targetState || 'S';
    const title = state.activeWork.title || '该订阅';
    const isPause = nextState === 'S';
    const confirmed = await confirmAction({
      title: isPause ? '确认暂停订阅？' : '确认恢复订阅？',
      message: isPause
        ? `将暂停 MoviePilot 对《${title}》的自动检索与追更，后续可随时恢复。`
        : `将恢复 MoviePilot 对《${title}》的自动检索与追更。`,
      confirmText: isPause ? '确认暂停' : '确认恢复',
      danger: isPause,
    });
    if (!confirmed) return;
    mpModalToggleStateBtn.disabled = true;
    try {
      const data = await callMPAPI('/api/mp/subscribe/status', {id: state.activeWork.mpSubId, state: nextState});
      if (!state.mpCurrentDetail) state.mpCurrentDetail = {subscription: {id: state.activeWork.mpSubId}};
      if (!state.mpCurrentDetail.subscription) state.mpCurrentDetail.subscription = {id: state.activeWork.mpSubId};
      state.mpCurrentDetail.subscription.state = data.state;
      state.mpCurrentDetail.state_label = data.state_label;
      state.activeWork.mpState = data.state_label;
      syncCardBadges(state.activeCard, {mpSubscribed: true, mpState: data.state_label});
      renderMPHeader(state.activeWork, state.mpCurrentDetail);
      showToast(data.message || `订阅状态已更新为「${data.state_label}」`);
    } catch (err) {
      mpModalToggleStateBtn.disabled = false;
      showToast(err.message || '更新状态失败');
    }
  });
  mpModalDeleteBtn?.addEventListener('click', async () => {
    if (!state.activeWork || !(state.activeWork.mpSubId > 0)) return;
    const title = state.activeWork.title || '该订阅';
    const confirmed = await confirmAction({
      title: '确认取消订阅？',
      message: `将从 MoviePilot 中移除《${title}》的订阅记录，不会删除已入库的本地文件。`,
      confirmText: '确认取消订阅',
      danger: true,
    });
    if (!confirmed) return;
    mpModalDeleteBtn.disabled = true;
    mpModalDeleteBtn.textContent = '取消中…';
    try {
      await callMPAPI('/api/mp/subscribe/delete', {id: state.activeWork.mpSubId});
      state.activeWork.mpSubscribed = false;
      state.activeWork.mpSubId = 0;
      state.activeWork.mpTotalEp = 0;
      state.activeWork.mpLackEp = 0;
      state.activeWork.mpDownloadedEp = 0;
      state.activeWork.mpAiredLack = 0;
      state.activeWork.followed = false;
      syncCardBadges(state.activeCard, {followed: false, mpSubscribed: false});
      state.syncFollowToggle();
      state.applyFilter();
      mpDialog.close();
      showToast(`已取消订阅：${title}`);
      if (new URLSearchParams(location.search).get('view') === 'following') {
        setTimeout(() => void actions.navigateTo(location.href, false), 260);
      }
    } catch (err) {
      mpModalDeleteBtn.disabled = false;
      mpModalDeleteBtn.textContent = '取消订阅';
      showToast(err.message || '取消订阅失败');
    }
  });
}
