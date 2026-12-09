// ==UserScript==
// @name         剧候 · 影巢 Emby 查库
// @namespace    https://github.com/atomjaylee/juhou
// @version      2.2.0
// @description  直接调用 Emby API，在影巢显示影视入库状态，支持一键仅显示不在库资源
// @match        https://re0.me/*
// @match        https://www.re0.me/*
// @run-at       document-idle
// @noframes
// @sandbox      DOM
// @grant        GM_getValue
// @grant        GM_setValue
// @grant        GM_registerMenuCommand
// @grant        GM_xmlhttpRequest
// @connect      *
// ==/UserScript==

(() => {
  'use strict';

  const saved = GM_getValue('emby', {}) ?? {};
  const config = {url: normalizeEmbyURL(saved.url || ''), key: saved.key || ''};
  let onlyMissing = Boolean(GM_getValue('onlyMissing', false));

  const styleId = 'juhou-re0-emby-style';
  const barId = 'juhou-re0-emby-bar';
  const badgeClass = 'juhou-re0-emby-status';
  const posterFoundClass = 'juhou-re0-emby-poster-found';
  const hiddenClass = 'juhou-re0-emby-hidden';
  const cardSelector = 'a[class*="MediaCard_card__"], a[href^="/movie/"], a[href^="/tv/"], a[href^="/tmdb/"]';
  const posterSelector = '[class*="MediaCard_poster__"], [class*="Poster_poster__"]';
  const mediaMarkerSelector = '[data-hdhive-emby-card]';

  const checks = new Map();
  const badges = new WeakMap();
  const seenCards = new WeakSet();
  const cardStates = new WeakMap();
  let controlBar = null;

  const ICONS = {
    found: '<svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M3.2 8.4 6.4 11.6 12.8 4.8"/></svg>',
    missing: '<svg viewBox="0 0 16 16" width="11" height="11" fill="none" stroke="currentColor" stroke-width="1.8"><circle cx="8" cy="8" r="4.5"/></svg>',
    error: '<svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M8 4.5v4"/><circle cx="8" cy="11.5" r=".7" fill="currentColor" stroke="none"/></svg>',
    setup: '<svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><circle cx="8" cy="8" r="2.2"/><path d="M8 2.2v1.3M8 12.5v1.3M2.2 8h1.3M12.5 8h1.3M3.9 3.9l.9.9M11.2 11.2l.9.9M12.1 3.9l-.9.9M4.8 11.2l-.9.9"/></svg>',
  };

  function ensureStyles() {
    if (document.getElementById?.(styleId)) return;
    const target = document.head || document.documentElement || document.body;
    if (!target?.append) return;
    const style = document.createElement('style');
    style.id = styleId;
    style.textContent = `
      @keyframes juhou-re0-spin {
        to { transform: rotate(360deg); }
      }
      @keyframes juhou-re0-pulse {
        0%, 100% { opacity: 1; }
        50% { opacity: .45; }
      }
      .${hiddenClass} {
        display: none !important;
      }
      .${posterFoundClass}::after {
        content: "";
        position: absolute;
        inset: 0;
        border-radius: inherit;
        box-shadow: inset 0 0 0 2px rgba(52, 211, 153, 0.72);
        pointer-events: none;
        z-index: 5;
      }
      .${badgeClass} {
        display: inline-flex;
        align-items: center;
        gap: 5px;
        box-sizing: border-box;
        height: 24px;
        padding: 0 9px 0 7px;
        border-radius: 999px;
        font: 600 11.5px/1 -apple-system, BlinkMacSystemFont, "PingFang SC", "Segoe UI", system-ui, sans-serif;
        letter-spacing: 0.02em;
        white-space: nowrap;
        vertical-align: middle;
        backdrop-filter: blur(10px) saturate(150%);
        -webkit-backdrop-filter: blur(10px) saturate(150%);
        transition: transform .16s ease, background-color .16s ease, border-color .16s ease, opacity .16s ease;
        user-select: none;
      }
      .${badgeClass}.is-inline {
        margin-inline-start: 10px;
        height: 26px;
        padding: 0 11px 0 9px;
        font-size: 12px;
      }
      .${badgeClass}.is-poster {
        position: absolute;
        right: 8px;
        bottom: 8px;
        z-index: 6;
        margin: 0;
        height: 22px;
        padding: 0 8px 0 6px;
        font-size: 11px;
        max-width: calc(100% - 16px);
        overflow: hidden;
        text-overflow: ellipsis;
      }
      .${badgeClass}.is-poster.is-detail {
        right: 10px;
        bottom: 10px;
        height: 26px;
        padding: 0 10px 0 8px;
        font-size: 12px;
      }
      .${badgeClass} .juhou-re0-emby-icon {
        display: inline-flex;
        align-items: center;
        justify-content: center;
        flex: none;
      }
      .${badgeClass} .juhou-re0-emby-label {
        overflow: hidden;
        text-overflow: ellipsis;
      }
      .${badgeClass}.is-found {
        background: linear-gradient(135deg, rgba(6, 78, 59, 0.88), rgba(4, 120, 87, 0.84));
        border: 1px solid rgba(52, 211, 153, 0.62);
        color: #ecfdf5;
        box-shadow: 0 4px 12px rgba(0, 0, 0, 0.34), 0 0 0 1px rgba(16, 185, 129, 0.16);
      }
      .${badgeClass}.is-found .juhou-re0-emby-icon {
        color: #34d399;
      }
      .${badgeClass}.is-missing {
        background: rgba(15, 23, 42, 0.56);
        border: 1px solid rgba(255, 255, 255, 0.16);
        color: rgba(226, 232, 240, 0.84);
        box-shadow: 0 2px 8px rgba(0, 0, 0, 0.22);
      }
      .${badgeClass}.is-missing .juhou-re0-emby-icon {
        color: rgba(148, 163, 184, 0.82);
      }
      .${badgeClass}.is-loading {
        background: rgba(15, 23, 42, 0.54);
        border: 1px solid rgba(255, 255, 255, 0.14);
        color: rgba(226, 232, 240, 0.78);
        box-shadow: 0 2px 8px rgba(0, 0, 0, 0.2);
      }
      .${badgeClass}.is-error {
        background: rgba(124, 45, 18, 0.86);
        border: 1px solid rgba(251, 146, 60, 0.55);
        color: #ffedd5;
        box-shadow: 0 4px 12px rgba(0, 0, 0, 0.3);
        cursor: pointer;
      }
      .${badgeClass}.is-error .juhou-re0-emby-icon {
        color: #fdba74;
      }
      .${badgeClass}.is-setup {
        background: rgba(30, 41, 59, 0.86);
        border: 1px solid rgba(148, 163, 184, 0.48);
        color: #f8fafc;
        box-shadow: 0 4px 12px rgba(0, 0, 0, 0.28);
        cursor: pointer;
      }
      .${badgeClass}.is-setup:hover,
      .${badgeClass}.is-error:hover {
        transform: translateY(-1px);
      }
      .juhou-re0-emby-spinner {
        width: 10px;
        height: 10px;
        border-radius: 50%;
        border: 1.6px solid rgba(226, 232, 240, 0.25);
        border-top-color: #34d399;
        animation: juhou-re0-spin .75s linear infinite;
        box-sizing: border-box;
      }

      #${barId} {
        position: fixed;
        right: 20px;
        bottom: 20px;
        z-index: 9999;
        display: inline-flex;
        align-items: center;
        gap: 12px;
        padding: 8px 10px 8px 14px;
        border-radius: 999px;
        background: rgba(15, 18, 25, 0.86);
        border: 1px solid rgba(255, 255, 255, 0.13);
        box-shadow: 0 12px 32px rgba(0, 0, 0, 0.38), inset 0 1px 0 rgba(255, 255, 255, 0.08);
        backdrop-filter: blur(16px) saturate(160%);
        -webkit-backdrop-filter: blur(16px) saturate(160%);
        color: #f8fafc;
        font: 500 12.5px/1 -apple-system, BlinkMacSystemFont, "PingFang SC", "Segoe UI", system-ui, sans-serif;
        user-select: none;
      }
      #${barId}.${hiddenClass} {
        display: none !important;
      }
      .juhou-re0-emby-bar-status {
        display: inline-flex;
        align-items: center;
        gap: 7px;
        color: rgba(241, 245, 249, 0.92);
        white-space: nowrap;
      }
      .juhou-re0-emby-bar-dot {
        width: 8px;
        height: 8px;
        border-radius: 50%;
        background: #34d399;
        box-shadow: 0 0 8px rgba(52, 211, 153, 0.65);
        flex: none;
      }
      .juhou-re0-emby-bar-dot.is-loading {
        animation: juhou-re0-pulse 1.1s ease-in-out infinite;
      }
      .juhou-re0-emby-bar-dot.is-warn {
        background: #fb923c;
        box-shadow: 0 0 8px rgba(251, 146, 60, 0.55);
      }
      .juhou-re0-emby-bar-sep {
        width: 1px;
        height: 15px;
        background: rgba(255, 255, 255, 0.14);
        flex: none;
      }
      .juhou-re0-emby-switch {
        display: inline-flex;
        align-items: center;
        gap: 8px;
        cursor: pointer;
        white-space: nowrap;
        color: #f8fafc;
      }
      .juhou-re0-emby-switch-input {
        position: absolute;
        opacity: 0;
        width: 1px;
        height: 1px;
        margin: 0;
        pointer-events: none;
      }
      .juhou-re0-emby-switch-track {
        position: relative;
        width: 34px;
        height: 20px;
        border-radius: 999px;
        background: rgba(148, 163, 184, 0.34);
        border: 1px solid rgba(255, 255, 255, 0.14);
        transition: background-color .18s ease, border-color .18s ease;
        box-sizing: border-box;
        flex: none;
      }
      .juhou-re0-emby-switch-thumb {
        position: absolute;
        top: 2px;
        left: 2px;
        width: 14px;
        height: 14px;
        border-radius: 50%;
        background: #ffffff;
        box-shadow: 0 1px 3px rgba(0, 0, 0, 0.35);
        transition: transform .18s cubic-bezier(.4, 0, .2, 1);
      }
      .juhou-re0-emby-switch-input:checked + .juhou-re0-emby-switch-track {
        background: #10b981;
        border-color: rgba(110, 231, 183, 0.7);
      }
      .juhou-re0-emby-switch-input:checked + .juhou-re0-emby-switch-track .juhou-re0-emby-switch-thumb {
        transform: translateX(14px);
      }
      .juhou-re0-emby-switch-input:focus-visible + .juhou-re0-emby-switch-track {
        outline: 2px solid #34d399;
        outline-offset: 2px;
      }
      .juhou-re0-emby-cfg-btn {
        display: inline-flex;
        align-items: center;
        justify-content: center;
        width: 26px;
        height: 26px;
        padding: 0;
        border: 0;
        border-radius: 50%;
        background: rgba(255, 255, 255, 0.08);
        color: rgba(226, 232, 240, 0.88);
        cursor: pointer;
        transition: background-color .16s ease, color .16s ease;
        flex: none;
      }
      .juhou-re0-emby-cfg-btn:hover {
        background: rgba(255, 255, 255, 0.16);
        color: #ffffff;
      }
      @media (max-width: 640px) {
        #${barId} {
          right: 12px;
          bottom: 12px;
          gap: 9px;
          padding: 7px 8px 7px 12px;
          font-size: 12px;
        }
      }
    `;
    target.append(style);
  }

  function normalizeEmbyURL(address) {
    try {
      const url = new URL(address.trim());
      if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password ||
          /(^|\.)re0\.me\.?$/i.test(url.hostname)) return '';
      url.pathname = url.pathname.replace(/\/+$/, '').replace(/\/web(?:\/index\.html)?$/i, '');
      url.search = '';
      url.hash = '';
      return url.href.replace(/\/$/, '');
    } catch {
      return '';
    }
  }

  function configure() {
    const address = window.prompt('Emby 服务器地址（可以粘贴浏览器里的 Emby 网页地址）', config.url);
    if (address === null) return;
    const url = normalizeEmbyURL(address);
    if (!url) {
      window.alert('请输入可直接访问的 Emby 地址。');
      return;
    }
    const reuseKey = url === config.url && config.key;
    const entry = window.prompt(reuseKey ? 'Emby API 密钥（留空沿用已保存的密钥）' : 'Emby API 密钥（在 Emby 管理后台创建）');
    if (entry === null) return;
    const key = entry.trim() || reuseKey;
    if (!key) return;
    GM_setValue('emby', {url, key});
    window.location.reload();
  }

  function lookupError(label, hint) {
    return Object.assign(new Error(hint), {label});
  }

  function request(url) {
    return new Promise((resolve, reject) => {
      let timeout;
      const failed = () => {
        clearTimeout(timeout);
        reject(lookupError('连不上', '请用浏览器打开 Emby，填写跳转后的地址，并确认油猴已获准访问该地址'));
      };
      const req = GM_xmlhttpRequest({
        method: 'GET', url, anonymous: true, redirect: 'error', responseType: 'json',
        headers: {'Accept': 'application/json', 'X-Emby-Token': config.key},
        onload: response => {
          clearTimeout(timeout);
          resolve(response);
        },
        onerror: failed, onabort: failed,
      });
      // Tampermonkey 的匿名请求使用 fetch，需在脚本里处理超时。
      timeout = setTimeout(() => {
        reject(lookupError('请求超时', 'Emby 没有在 8 秒内响应'));
        req.abort();
      }, 8000);
    });
  }

  async function searchItems(type, filters) {
    const params = new URLSearchParams({
      Recursive: 'true', IncludeItemTypes: type, Fields: 'ProviderIds,OriginalTitle',
      EnableImages: 'false', EnableUserData: 'false', GroupItemsIntoCollections: 'false', Limit: '30', ...filters,
    });
    const base = /\/emby$/i.test(new URL(config.url).pathname) ? config.url : `${config.url}/emby`;
    let response = await request(`${base}/Items?${params}`);
    if (base !== config.url && (response.status === 404 || (response.status === 200 && !Array.isArray(response.response?.Items)))) {
      response = await request(`${config.url}/Items?${params}`);
    }
    if (response.status === 401 || response.status === 403) {
      throw lookupError('鉴权失败', `Emby 拒绝访问（${response.status}），请检查 API 密钥和访问权限`);
    }
    if (response.status === 404) throw lookupError('接口未找到', '请检查 Emby 服务器地址和反向代理路径');
    if (response.status !== 200) throw lookupError('服务异常', `Emby 返回 HTTP ${response.status}`);
    const data = response.response;
    if (!Array.isArray(data?.Items)) throw lookupError('响应异常', 'Emby 接口没有返回媒体列表，请检查地址是否指向 Emby');
    return data.Items.filter(item => item?.Type === type);
  }

  const normalizeTitle = title => String(title || '').normalize('NFKC').trim().toLowerCase();
  const tmdbID = item => Object.entries(item.ProviderIds || {})
    .find(([provider]) => provider.toLowerCase() === 'tmdb')?.[1];

  async function inLibrary({type, id, title, year}) {
    if (id) {
      const items = await searchItems(type, {AnyProviderIdEquals: `tmdb.${id}`});
      if (items.some(item => String(tmdbID(item)) === id)) return true;
    }
    if (!title || !year) return false;
    const items = await searchItems(type, {SearchTerm: title, Years: year});
    const normalized = normalizeTitle(title);
    return items.some(item => String(item.ProductionYear) === year &&
      [item.Name, item.OriginalTitle].some(name => normalizeTitle(name) === normalized) &&
      (!id || !tmdbID(item) || String(tmdbID(item)) === id));
  }

  function mediaInfo(path, title, year, marker, tmdbPath) {
    const match = path.match(/^\/(tmdb\/)?(movie|tv)\/[^/]+\/?$/);
    if (!match) return null;
    const type = match[2] === 'movie' ? 'Movie' : 'Series';
    const markerID = marker?.dataset.tmdbId?.match(/^[1-9]\d*$/)?.[0];
    const idFromPath = (match[1] ? path : tmdbPath)?.match(new RegExp(`^/(?:tmdb/)?${match[2]}/([1-9]\\d*)(?:-[^/]+)?/?$`))?.[1];
    return {
      type, id: idFromPath || markerID || '',
      title: (marker?.dataset.title || marker?.dataset.originalTitle || title || '').trim(),
      year: (marker?.dataset.year || year)?.match(/\b(?:18|19|20)\d{2}\b/)?.[0] || '',
    };
  }

  function findPoster(scope) {
    const poster = scope?.querySelector(posterSelector);
    return poster?.tagName === 'IMG' || poster?.tagName === 'PICTURE' ? poster.parentElement : poster;
  }

  function findCardContainer(card) {
    const parent = card?.parentElement;
    if (!parent || parent === document.body || parent.tagName === 'MAIN') return card;
    if (parent.tagName === 'LI' && parent.querySelectorAll?.(cardSelector).length === 1) {
      return parent;
    }
    const grand = parent.parentElement;
    if (parent.children?.length === 1 && grand && grand.children?.length > 1) {
      return parent;
    }
    return card;
  }

  function setHidden(el, hidden) {
    if (!el) return;
    if (el.classList?.toggle) {
      el.classList.toggle(hiddenClass, hidden);
    } else if (el.style) {
      el.style.display = hidden ? 'none' : '';
    }
    if (el.dataset) {
      if (hidden) el.dataset.juhouEmbyHidden = '1';
      else delete el.dataset.juhouEmbyHidden;
    }
  }

  function applyCardVisibility(card) {
    const state = cardStates.get(card);
    if (!state) return;
    const container = state.container || card;
    setHidden(container, Boolean(onlyMissing && state.status === 'found'));
  }

  function getPageCards() {
    return Array.from(document.querySelectorAll(cardSelector)).filter(card => {
      try {
        return new URL(card.href).origin === location.origin && Boolean(card.querySelector('h3, [class*="MediaCard_title__"]'));
      } catch {
        return false;
      }
    });
  }

  function ensureControlBar() {
    if (controlBar?.root?.isConnected) return controlBar;
    if (!document.body?.append) return null;
    ensureStyles();

    const root = document.createElement('div');
    root.id = barId;
    root.setAttribute('role', 'region');
    root.setAttribute('aria-label', 'Emby 查库筛选');

    const statusWrap = document.createElement('span');
    statusWrap.className = 'juhou-re0-emby-bar-status';
    const dot = document.createElement('span');
    dot.className = 'juhou-re0-emby-bar-dot';
    dot.setAttribute('aria-hidden', 'true');
    const statsText = document.createElement('span');
    statsText.className = 'juhou-re0-emby-bar-text';
    statusWrap.append(dot, statsText);

    const sep = document.createElement('span');
    sep.className = 'juhou-re0-emby-bar-sep';
    sep.setAttribute('aria-hidden', 'true');

    const switchLabel = document.createElement('label');
    switchLabel.className = 'juhou-re0-emby-switch';
    const checkbox = document.createElement('input');
    checkbox.type = 'checkbox';
    checkbox.className = 'juhou-re0-emby-switch-input';
    checkbox.checked = onlyMissing;
    checkbox.setAttribute('role', 'switch');
    checkbox.setAttribute('aria-checked', String(onlyMissing));
    checkbox.addEventListener?.('change', () => {
      onlyMissing = Boolean(checkbox.checked);
      checkbox.setAttribute('aria-checked', String(onlyMissing));
      GM_setValue('onlyMissing', onlyMissing);
      syncFilterAndBar();
      scan();
    });

    const track = document.createElement('span');
    track.className = 'juhou-re0-emby-switch-track';
    track.setAttribute('aria-hidden', 'true');
    const thumb = document.createElement('span');
    thumb.className = 'juhou-re0-emby-switch-thumb';
    track.append(thumb);

    const labelText = document.createElement('span');
    labelText.className = 'juhou-re0-emby-switch-label';
    labelText.textContent = '仅显示不在库';
    switchLabel.append(checkbox, track, labelText);

    const cfgBtn = document.createElement('button');
    cfgBtn.type = 'button';
    cfgBtn.className = 'juhou-re0-emby-cfg-btn';
    cfgBtn.title = '配置 Emby 查库';
    cfgBtn.setAttribute('aria-label', '配置 Emby 查库');
    cfgBtn.innerHTML = ICONS.setup;
    cfgBtn.addEventListener?.('click', configure);

    root.append(statusWrap, sep, switchLabel, cfgBtn);
    document.body.append(root);
    controlBar = {root, dot, statsText, sep, switchLabel, checkbox, cfgBtn};
    return controlBar;
  }

  function syncFilterAndBar() {
    const cards = getPageCards();
    let foundCount = 0;
    let missingCount = 0;
    let loadingCount = 0;
    let errorCount = 0;

    for (const card of cards) {
      applyCardVisibility(card);
      const st = cardStates.get(card)?.status;
      if (st === 'found') foundCount++;
      else if (st === 'missing') missingCount++;
      else if (st === 'loading') loadingCount++;
      else if (st === 'error') errorCount++;
    }

    const configured = Boolean(config.url && config.key);
    const shouldShowBar = cards.length > 0 || !configured;
    if (!shouldShowBar) {
      if (controlBar?.root) setHidden(controlBar.root, true);
      return;
    }

    const bar = ensureControlBar();
    if (!bar) return;
    setHidden(bar.root, false);
    bar.checkbox.checked = onlyMissing;
    bar.checkbox.setAttribute('aria-checked', String(onlyMissing));

    const showSwitch = configured && cards.length > 0;
    setHidden(bar.sep, !showSwitch);
    setHidden(bar.switchLabel, !showSwitch);

    bar.dot.className = 'juhou-re0-emby-bar-dot' +
      (!configured || errorCount > 0 ? ' is-warn' : (loadingCount > 0 ? ' is-loading' : ''));

    const nextText = !configured
      ? 'Emby 待配置'
      : onlyMissing
        ? (loadingCount > 0 ? `已隐藏 ${foundCount} · 查库中` : `已隐藏 ${foundCount} · 显示 ${cards.length - foundCount}`)
        : (foundCount + missingCount === 0 && loadingCount > 0
            ? `查库中 (${cards.length})`
            : (loadingCount > 0 ? `在库 ${foundCount} · 未入库 ${missingCount} · 查库中` : `在库 ${foundCount} · 未入库 ${missingCount}`));
    if (bar.statsText.textContent !== nextText) {
      bar.statsText.textContent = nextText;
    }
  }

  function showBadge(target, media, poster, options = {}) {
    const {card = null, isDetail = false} = options;
    const anchor = poster || target;
    if (!anchor) return;
    ensureStyles();

    if (poster && target !== poster) {
      badges.get(target)?.badge.remove?.();
      badges.delete(target);
    }
    const previous = badges.get(anchor);
    if (!media) {
      previous?.badge.remove?.();
      badges.delete(anchor);
      poster?.classList?.remove(posterFoundClass);
      return;
    }
    const key = JSON.stringify(media);
    if (previous?.key === key && previous.badge.isConnected !== false) return;
    previous?.badge.remove?.();
    poster?.classList?.remove(posterFoundClass);

    const badge = document.createElement('span');
    badge.className = `${badgeClass} ${poster ? 'is-poster' : 'is-inline'}${isDetail ? ' is-detail' : ''}`;
    badge.setAttribute('role', 'status');

    const iconEl = document.createElement('span');
    iconEl.className = 'juhou-re0-emby-icon';
    iconEl.setAttribute('aria-hidden', 'true');
    const labelEl = document.createElement('span');
    labelEl.className = 'juhou-re0-emby-label';
    badge.append?.(iconEl, labelEl);

    if (poster) {
      if (getComputedStyle(poster).position === 'static') poster.style.position = 'relative';
      poster.append(badge);
    } else {
      target.after(badge);
    }
    badges.set(anchor, {key, badge});

    if (card) {
      cardStates.set(card, {container: findCardContainer(card), status: 'loading', key});
      applyCardVisibility(card);
    }

    const baseClass = `${badgeClass} ${poster ? 'is-poster' : 'is-inline'}${isDetail ? ' is-detail' : ''}`;
    const setStatus = (state, label, hint = '', clickable = false) => {
      if (badges.get(anchor)?.badge !== badge) return;
      badge.className = `${baseClass} is-${state}`;
      badge.dataset && (badge.dataset.state = state);
      labelEl.textContent = label;
      if (!badge.append) badge.textContent = label;
      if (state === 'loading') {
        iconEl.innerHTML = '<span class="juhou-re0-emby-spinner"></span>';
      } else {
        iconEl.innerHTML = ICONS[state] || '';
      }
      badge.title = hint;
      badge.onclick = clickable ? event => {
        event.preventDefault?.();
        event.stopPropagation?.();
        configure();
      } : null;
      if (poster?.classList) {
        poster.classList.toggle(posterFoundClass, state === 'found');
      }
      if (card) {
        cardStates.set(card, {container: findCardContainer(card), status: state, key});
        syncFilterAndBar();
      }
    };

    if (!config.url || !config.key) {
      setStatus('setup', 'Emby 待配置', '点击配置 Emby 服务器地址和 API 密钥', true);
      return;
    }
    if (!media.id && !(media.title && media.year)) {
      setStatus('missing', '资料不足', '缺少 TMDB 编号或片名、年份，无法可靠匹配');
      return;
    }
    setStatus('loading', '查库中', '正在查询 Emby 媒体库…');
    if (!checks.has(key)) {
      checks.set(key, inLibrary(media));
    }
    checks.get(key).then(found => {
      setStatus(
        found ? 'found' : 'missing',
        found ? '已入库' : '未入库',
        found
          ? (media.type === 'Series' ? 'Emby 已入库（季集完整度需在 Emby 查看）' : 'Emby 已入库')
          : 'Emby 媒体库中未查到此资源'
      );
    }, error => {
      const label = error.label || '查询失败';
      const clickable = label === '鉴权失败' || label === '连不上' || label === '接口未找到';
      setStatus('error', label, error.message, clickable);
    });
  }

  function scan() {
    if (config.url && config.key) {
      document.querySelectorAll(cardSelector).forEach(card => {
        const href = new URL(card.href);
        if (href.origin !== location.origin) return;
        const title = card.querySelector('h3, [class*="MediaCard_title__"]');
        if (!title) return;
        if (!seenCards.has(card)) {
          visibleCards.observe(card);
          return;
        }
        const year = card.querySelector('[class*="MediaCard_meta__"]')?.textContent;
        showBadge(
          title,
          mediaInfo(href.pathname, title.textContent, year, card.querySelector(mediaMarkerSelector)),
          findPoster(card),
          {card, isDetail: false}
        );
      });
    }

    const hero = document.querySelector('[class*="MediaInfo_hero__"]');
    const heading = hero?.querySelector('h1') || document.querySelector('main h1');
    const poster = findPoster(hero);
    const marker = hero?.querySelector(`${mediaMarkerSelector}, [data-title][data-year]`);
    const tmdbLink = hero?.querySelector('a[href^="https://www.themoviedb.org/"], a[href^="https://themoviedb.org/"]');
    const title = heading?.textContent;
    const year = title?.match(/\((\d{4})\)\s*$/)?.[1];
    const media = mediaInfo(location.pathname, title?.replace(/\s*\(\d{4}\)\s*$/, ''), year, marker,
      tmdbLink ? new URL(tmdbLink.href).pathname : undefined);
    showBadge(heading || poster, media, poster, {isDetail: true});
    syncFilterAndBar();
  }

  GM_registerMenuCommand('剧候：配置 Emby 查库', configure);
  GM_registerMenuCommand('剧候：重新查库', () => window.location.reload());
  const visibleCards = new IntersectionObserver(entries => {
    for (const {target, isIntersecting} of entries) {
      if (!isIntersecting) continue;
      seenCards.add(target);
      visibleCards.unobserve(target);
    }
    scan();
  });
  let scheduled;
  const isOwnNode = node => {
    const el = node?.nodeType === 1 ? node : node?.parentElement;
    return Boolean(el?.closest?.(`#${barId}, .${badgeClass}, #${styleId}`));
  };
  new MutationObserver(mutations => {
    if (scheduled) return;
    if (Array.isArray(mutations) && mutations.length > 0 && mutations.every(m => isOwnNode(m.target))) return;
    scheduled = requestAnimationFrame(() => {
      scheduled = null;
      scan();
    });
  }).observe(document.body, {childList: true, subtree: true, characterData: true, attributes: true,
    attributeFilter: ['href', 'data-tmdb-id', 'data-title', 'data-year', 'data-original-title']});
  window.addEventListener('popstate', scan);
  scan();
})();
