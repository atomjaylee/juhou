import {isEmbyConfigured, parseISODateUTC, formatEpisodeRangeNums} from './utils.js';

const modalSchedule = document.getElementById('modal-schedule');

export function syncCardBadges(card, {followed, watchedEp, airedMax, mpSubscribed, mpSubId, mpState, mpTotal, mpLack, mpDownloaded, mpAiredLack, mpBest, mpQuality, doubanTotal, effectiveTotal, embyInLibrary, embyEp, embyAiredLack, embyRemaining, embyRes, embyZh}) {
  if (!card) return;
  if (typeof followed === 'boolean') {
    card.dataset.followed = followed ? '1' : '';
  }
  if (typeof watchedEp === 'number') {
    card.dataset.watchedEp = String(watchedEp);
  }
  if (typeof mpSubscribed === 'boolean') {
    card.dataset.mpSubscribed = mpSubscribed ? '1' : '';
    if (mpSubscribed) card.dataset.followed = '1';
  }
  if (typeof mpSubId === 'number') card.dataset.mpSubId = String(mpSubId);
  if (typeof mpState === 'string') card.dataset.mpState = mpState;
  if (typeof mpTotal === 'number') card.dataset.mpTotal = String(mpTotal);
  if (typeof mpLack === 'number') card.dataset.mpLack = String(mpLack);
  if (typeof mpDownloaded === 'number') card.dataset.mpDownloaded = String(mpDownloaded);
  if (typeof mpAiredLack === 'number') card.dataset.mpAiredLack = String(mpAiredLack);
  if (typeof mpBest === 'boolean') card.dataset.mpBest = mpBest ? '1' : '';
  if (typeof mpQuality === 'string') card.dataset.mpQuality = mpQuality;
  if (typeof doubanTotal === 'number') card.dataset.doubanTotal = String(doubanTotal);
  if (typeof effectiveTotal === 'number') card.dataset.effectiveTotal = String(effectiveTotal);
  if (typeof embyInLibrary === 'boolean') card.dataset.embyInLibrary = embyInLibrary ? '1' : '';
  if (typeof embyEp === 'number') card.dataset.embyEp = String(embyEp);
  if (typeof embyAiredLack === 'number') card.dataset.embyAiredLack = String(embyAiredLack);
  if (typeof embyRemaining === 'number') card.dataset.embyRemaining = String(embyRemaining);
  if (typeof embyRes === 'string') card.dataset.embyRes = embyRes;
  if (typeof embyZh === 'boolean') card.dataset.embyZh = embyZh ? '1' : '';

  const maxAired = typeof airedMax === 'number' ? airedMax : Number(card.dataset.airedMax || 0);
  const currWatched = Number(card.dataset.watchedEp || 0);
  const currFollowed = card.dataset.followed === '1';
  const currMPSub = card.dataset.mpSubscribed === '1';

  const pic = card.querySelector('.card-picture');
  if (!pic) return;

  const embyInLib = card.dataset.embyInLibrary === '1';
  let inlibBadge = pic.querySelector('.inlib-badge');
  if (embyInLib) {
    if (!inlibBadge) {
      inlibBadge = document.createElement('span');
      inlibBadge.className = 'inlib-badge';
      inlibBadge.setAttribute('aria-label', 'Emby 已入库');
      inlibBadge.innerHTML = '<svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3.2 8.4 6.5 11.6 12.8 4.8"/></svg>';
      pic.append(inlibBadge);
    }
    const res = card.dataset.embyRes || '';
    const zh = card.dataset.embyZh === '1';
    inlibBadge.title = `Emby 已入库${res ? ` · ${res}` : ''}${zh ? ' · 中字' : ''}`;
  } else if (inlibBadge) {
    inlibBadge.remove();
  }

  let badges = pic.querySelector('.card-badges');
  if (!badges && (currFollowed || currWatched > 0 || currMPSub)) {
    badges = document.createElement('span');
    badges.className = 'card-badges';
    pic.append(badges);
  }
  if (!badges) return;

  for (const old of badges.querySelectorAll('.mp-band, .film-pill.is-sub, .film-pill.is-wash, .film-pill.is-library, .film-pill.is-follow')) old.remove();

  if (currMPSub) {
    const existingFollow = badges.querySelector('.follow-band');
    if (existingFollow) existingFollow.remove();
    const existingUnwatched = badges.querySelector('.unwatched-band');
    if (existingUnwatched) existingUnwatched.remove();

    const total = Math.max(
      Number(card.dataset.effectiveTotal || 0),
      Number(card.dataset.totalEp || 0),
      Number(card.dataset.mpTotal || 0),
      Number(card.dataset.doubanTotal || 0),
    );
    const lack = Number(card.dataset.mpLack || 0);
    const isMovie = card.dataset.kind === 'movie';
    const embyOn = isEmbyConfigured();
    const curr = embyOn ? Number(card.dataset.embyEp || 0) : Number(card.dataset.mpDownloaded || 0);
    const effLack = embyOn
      ? Math.max(Number(card.dataset.embyAiredLack || 0), Number(card.dataset.mpAiredLack || 0))
      : Number(card.dataset.mpAiredLack || 0);

    if (isMovie) {
      if (card.dataset.mpBest === '1') {
        const pill = document.createElement('span');
        pill.className = 'film-pill is-wash';
        pill.innerHTML = '<i></i>洗版中';
        badges.prepend(pill);
      } else if (!embyInLib && (embyOn || lack > 0)) {
        const pill = document.createElement('span');
        pill.className = 'film-pill is-sub';
        pill.innerHTML = '<i></i>已订阅';
        badges.prepend(pill);
      }
      return;
    }

    const band = document.createElement('span');
    if (effLack > 0) {
      band.className = 'mp-band mp-band--alert';
      band.textContent = `缺 ${effLack} 集`;
    } else if (total > 1) {
      const shownCurr = Math.min(curr, total);
      band.className = 'mp-band ' + (curr >= total ? 'mp-band--ok' : 'mp-band--sub');
      band.textContent = `${shownCurr} / ${total}`;
    } else if (curr > 0) {
      band.className = 'mp-band mp-band--sub';
      band.textContent = `${embyOn ? '已入库' : '已下'} ${curr} 集`;
    } else {
      band.className = 'mp-band mp-band--sub';
      band.textContent = '待更';
    }
    badges.prepend(band);
    if (card.dataset.mpBest === '1') {
      const wash = document.createElement('span');
      wash.className = 'mp-band mp-band--wash';
      wash.textContent = '洗版';
      band.after(wash);
    }
    return;
  }

  const existingFollow = badges.querySelector('.follow-band');
  if (currFollowed && !existingFollow) {
    const el = document.createElement('span');
    el.className = 'follow-band';
    el.textContent = '★ 在追';
    badges.prepend(el);
  } else if (!currFollowed && existingFollow) {
    existingFollow.remove();
  }

  const unwatched = currFollowed && currWatched > 0 && maxAired > currWatched ? maxAired - currWatched : 0;
  const existingUnwatched = badges.querySelector('.unwatched-band');
  if (unwatched > 0) {
    const el = existingUnwatched || document.createElement('span');
    el.className = 'unwatched-band';
    el.textContent = `待看 ${unwatched} 集`;
    if (!existingUnwatched) {
      const followEl = badges.querySelector('.follow-band');
      if (followEl) followEl.after(el);
      else badges.prepend(el);
    }
  } else if (existingUnwatched) {
    existingUnwatched.remove();
  }
}

export function createAiringRun(startCol, endCol) {
  const run = document.createElement('div');
  run.className = 'sched-cal-run';
  run.setAttribute('aria-hidden', 'true');
  run.style.gridColumn = `${startCol + 1} / ${endCol + 2}`;
  return run;
}

export function parseScheduleData(rawSchedule, rawDetail) {
  const dayMap = new Map();
  const monthKeys = new Set();
  const months = [];
  let currMonthKey = '';
  let fullSeason = false;

  if (rawDetail) {
    try {
      const parsed = JSON.parse(rawDetail);
      if (parsed && parsed.d && typeof parsed.d === 'object') {
        fullSeason = Boolean(parsed.full);
        const currDay = parsed.curr || '';
        for (const [isoDay, eps] of Object.entries(parsed.d)) {
          const dt = parseISODateUTC(isoDay);
          if (!dt || !Array.isArray(eps) || eps.length === 0) continue;
          const nums = eps.map((e) => Number(e.n)).filter((n) => n > 0).sort((a, b) => a - b);
          const epLabel = formatEpisodeRangeNums(nums);
          const isCurr = isoDay === currDay;
          dayMap.set(isoDay, {epLabel, isCurr, maxEp: nums[nums.length - 1] || 0});
          const ym = isoDay.slice(0, 7);
          if (!monthKeys.has(ym)) {
            monthKeys.add(ym);
            months.push({year: dt.getUTCFullYear(), month: dt.getUTCMonth() + 1, key: ym});
          }
          if (isCurr) currMonthKey = ym;
        }
      }
    } catch {
      // Fallback to rawSchedule below.
    }
  }

  if (dayMap.size === 0 && rawSchedule) {
    for (const entry of rawSchedule.split(';').map((s) => s.trim()).filter(Boolean)) {
      const [isoDay, epStr, isCurr] = entry.split('|');
      if (!isoDay || !epStr) continue;
      const dt = parseISODateUTC(isoDay);
      if (!dt) continue;
      const epLabel = epStr.replace(/^第/, '').replace(/集$/, '');
      const tailNum = /(\d+)\s*$/.exec(epLabel);
      const maxEp = tailNum ? Number(tailNum[1]) : 0;
      dayMap.set(isoDay, {epLabel, isCurr: isCurr === '1', maxEp});
      const ym = isoDay.slice(0, 7);
      if (!monthKeys.has(ym)) {
        monthKeys.add(ym);
        months.push({year: dt.getUTCFullYear(), month: dt.getUTCMonth() + 1, key: ym});
      }
      if (isCurr === '1') currMonthKey = ym;
    }
  }

  months.sort((a, b) => a.key.localeCompare(b.key));
  return {dayMap, months, currMonthKey, fullSeason};
}

export function renderModalSchedule(work, target = modalSchedule, {minDays = 2} = {}) {
  if (!target) return false;
  target.replaceChildren();
  const {dayMap, months, currMonthKey, fullSeason} = parseScheduleData(work.schedule, work.seasonDetail);
  const minRequired = fullSeason ? 1 : minDays;
  if (dayMap.size < minRequired || months.length === 0) {
    target.hidden = true;
    return false;
  }

  let defaultIdx = currMonthKey ? months.findIndex((m) => m.key === currMonthKey) : months.length - 1;
  if (defaultIdx < 0) defaultIdx = months.length - 1;

  const beijingToday = new Date().toLocaleDateString('sv-SE', {timeZone: 'Asia/Shanghai'});
  let activeMonth = defaultIdx;

  const bar = document.createElement('div');
  bar.className = 'sched-cal-month-bar';
  const title = document.createElement('h3');
  title.className = 'sched-cal-month-title';
  title.id = target.id + '-month';
  title.setAttribute('aria-live', 'polite');

  const monthButtons = months.length > 1 ? [
    [-1, '‹', '上一个有排期的月份'],
    [1, '›', '下一个有排期的月份'],
  ].map(([step, icon, label]) => {
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'sched-cal-nav-btn';
    button.textContent = icon;
    button.setAttribute('aria-label', label);
    button.setAttribute('aria-controls', target.id + '-grid');
    button.addEventListener('click', () => {
      const next = activeMonth + step;
      if (!months[next]) return;
      renderMonth(next);
    });
    return button;
  }) : [];
  if (monthButtons.length) bar.append(monthButtons[0], title, monthButtons[1]);
  else bar.append(title);

  const grid = document.createElement('div');
  grid.id = target.id + '-grid';
  grid.className = 'sched-cal-grid';
  grid.setAttribute('role', 'table');
  grid.setAttribute('aria-labelledby', title.id);
  const weekdays = document.createElement('div');
  weekdays.className = 'sched-cal-weekdays';
  weekdays.setAttribute('role', 'row');
  for (const weekday of ['周日', '周一', '周二', '周三', '周四', '周五', '周六']) {
    const header = document.createElement('span');
    header.setAttribute('role', 'columnheader');
    header.textContent = weekday;
    weekdays.append(header);
  }
  const weeksWrap = document.createElement('div');
  weeksWrap.className = 'sched-cal-weeks';
  weeksWrap.setAttribute('role', 'rowgroup');
  grid.append(weekdays, weeksWrap);

  target.append(bar, grid);

  function renderMonth(idx) {
    activeMonth = idx;
    weeksWrap.replaceChildren();
    const {year, month} = months[idx];
    const ymPrefix = `${year}-${String(month).padStart(2, '0')}`;
    title.textContent = `${year}年${month}月`;
    if (monthButtons.length) {
      monthButtons[0].setAttribute('aria-disabled', String(idx === 0));
      monthButtons[1].setAttribute('aria-disabled', String(idx === months.length - 1));
    }

    const watchedEp = work.watchedEp || 0;
    const firstDow = new Date(Date.UTC(year, month - 1, 1)).getUTCDay();
    const daysInMonth = new Date(Date.UTC(year, month, 0)).getUTCDate();
    for (let weekStart = 1 - firstDow; weekStart <= daysInMonth; weekStart += 7) {
      const weekRow = document.createElement('div');
      weekRow.className = 'sched-cal-week';
      weekRow.setAttribute('role', 'row');
      let runStart = -1;

      for (let col = 0; col < 7; col++) {
        const dayNum = weekStart + col;
        const inMonth = dayNum > 0 && dayNum <= daysInMonth;
        const iso = inMonth ? `${ymPrefix}-${String(dayNum).padStart(2, '0')}` : '';
        const info = dayMap.get(iso);
        if (info) {
          if (runStart < 0) runStart = col;
        } else if (runStart >= 0) {
          weekRow.append(createAiringRun(runStart, col - 1));
          runStart = -1;
        }

        const cell = document.createElement('div');
        const isWatched = Boolean(info && watchedEp > 0 && info.maxEp > 0 && info.maxEp <= watchedEp);
        cell.className = 'sched-cal-cell'
          + (info ? (info.isCurr ? ' is-air is-current' : ' is-air') : '')
          + (isWatched ? ' is-watched' : '');
        cell.style.gridColumn = String(col + 1);
        cell.setAttribute('role', 'cell');
        weekRow.append(cell);
        if (!inMonth) continue;

        const isToday = iso === beijingToday;
        cell.setAttribute('aria-label', `${dayNum}日${info ? `，第${info.epLabel}集` : ''}${isToday ? '，今天' : ''}`);
        if (isToday) cell.setAttribute('aria-current', 'date');

        const dayEl = document.createElement('span');
        dayEl.className = 'sched-cal-day';
        dayEl.textContent = String(dayNum);
        cell.append(dayEl);

        if (info) {
          const epEl = document.createElement('span');
          epEl.className = 'sched-cal-ep';
          epEl.textContent = info.epLabel;
          cell.append(epEl);
        }
      }
      if (runStart >= 0) weekRow.append(createAiringRun(runStart, 6));
      weeksWrap.append(weekRow);
    }
  }

  renderMonth(defaultIdx);
  target.hidden = false;
  return true;
}

export function collectCardLogos(card) {
  const images = card?.querySelectorAll('.card-meta .logos img, .market-label .mini-logo, .film-platform-line .logos img');
  return Array.from(images || [], (image) => image.cloneNode());
}

export function workFromCard(card) {
  const gridImgSrc = card.querySelector('.card-picture > img')?.currentSrc || card.querySelector('.card-picture > img')?.getAttribute('src') || '';
  return {
    key: card.dataset.key || '',
    tmdbId: Number(card.dataset.tmdbId || 0),
    kind: card.dataset.kind || 'drama',
    title: card.dataset.title || '',
    season: card.dataset.season || '',
    episodes: card.dataset.episodes || '',
    totalEp: Number(card.dataset.totalEp || 0),
    releaseNote: card.dataset.releaseNote || '',
    rating: card.dataset.rating || '',
    year: card.dataset.year || '',
    genres: card.dataset.genres || '',
    overview: card.dataset.overview || '',
    cast: JSON.parse(card.dataset.cast || '[]'),
    schedule: card.dataset.schedule || '',
    seasonDetail: card.dataset.seasonDetail || '',
    watchedEp: Number(card.dataset.watchedEp || 0),
    airedMax: Number(card.dataset.airedMax || 0),
    region: card.dataset.region || '',
    platforms: card.dataset.platforms || '',
    state: card.dataset.state || '',
    source: card.dataset.source || '',
    page: card.dataset.page || '',
    tmdb: card.dataset.tmdb || '',
    poster: gridImgSrc || card.dataset.poster || '',
    info: card.dataset.info || '',
    date: card.dataset.date || '',
    followed: card.dataset.followed === '1',
    mpSubscribed: card.dataset.mpSubscribed === '1',
    mpSubId: Number(card.dataset.mpSubId || 0),
    mpState: card.dataset.mpState || '',
    mpTotalEp: Number(card.dataset.mpTotal || 0),
    mpLackEp: Number(card.dataset.mpLack || 0),
    mpDownloadedEp: Number(card.dataset.mpDownloaded || 0),
    mpAiredLack: Number(card.dataset.mpAiredLack || 0),
    mpBestVersion: card.dataset.mpBest === '1',
    mpQuality: card.dataset.mpQuality || '',
    doubanTotalEp: Number(card.dataset.doubanTotal || 0),
    effectiveTotalEp: Number(card.dataset.effectiveTotal || 0),
    embyInLibrary: card.dataset.embyInLibrary === '1',
    embyItemId: card.dataset.embyItemId || '',
    embyEpCount: Number(card.dataset.embyEp || 0),
    embyAiredLack: Number(card.dataset.embyAiredLack || 0),
    embyRemaining: Number(card.dataset.embyRemaining || 0),
    embyResolution: card.dataset.embyRes || '',
    embyHasZhSub: card.dataset.embyZh === '1',
    logos: collectCardLogos(card),
  };
}
