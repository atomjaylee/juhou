// ==UserScript==
// @name         剧候 · 影巢 Emby 查库
// @namespace    https://github.com/atomjaylee/juhou
// @version      1.0.1
// @description  在影巢的影视卡片和详情页显示 Emby 在库状态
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

  const config = GM_getValue('emby', {});
  const badgeClass = 'juhou-re0-emby-status';
  const cardSelector = 'a[class*="MediaCard_card__"], a[href^="/movie/"], a[href^="/tv/"], a[href^="/tmdb/"]';
  const mediaMarkerSelector = '[data-hdhive-emby-card]';
  const checks = new Map();
  const badges = new WeakMap();
  const seenCards = new WeakSet();

  function configure() {
    const address = window.prompt('Emby 服务器地址（如 http://192.168.1.2:8096）', config.url || '');
    if (address === null) return;
    let url;
    try {
      url = new URL(address.trim());
      if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password || url.search || url.hash ||
          /(^|\.)re0\.me$/i.test(url.hostname)) throw new Error();
    } catch {
      window.alert('请输入可直接访问的 Emby 地址。');
      return;
    }
    const key = window.prompt('Emby API 密钥（在 Emby 管理后台的「API 密钥」中创建）');
    if (!key?.trim()) return;
    GM_setValue('emby', {url: url.href.replace(/\/+$/, ''), key: key.trim()});
    window.location.reload();
  }

  function request(url) {
    return new Promise((resolve, reject) => {
      // Tampermonkey 的匿名请求使用 fetch，需在脚本里处理超时。
      const timeout = setTimeout(() => {
        reject(new Error('Emby 请求超时'));
        req.abort();
      }, 8000);
      const failed = () => {
        clearTimeout(timeout);
        reject(new Error('连不上 Emby，请检查地址或浏览器授权'));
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
    });
  }

  async function searchItems(type, filters) {
    const params = new URLSearchParams({
      Recursive: 'true', IncludeItemTypes: type, Fields: 'ProviderIds,OriginalTitle',
      EnableImages: 'false', EnableUserData: 'false', GroupItemsIntoCollections: 'false', Limit: '30', ...filters,
    });
    const base = config.url.endsWith('/emby') ? config.url : `${config.url}/emby`;
    let response = await request(`${base}/Items?${params}`);
    if (response.status === 404 && base !== config.url) {
      response = await request(`${config.url}/Items?${params}`);
    }
    if (response.status === 401 || response.status === 403) throw new Error('请检查 Emby API 密钥');
    if (response.status !== 200) throw new Error(`Emby 返回错误（${response.status}）`);
    const data = response.response;
    if (!Array.isArray(data?.Items)) throw new Error('Emby 返回的数据格式不正确');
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

  function showBadge(target, media) {
    if (!target) return;
    const previous = badges.get(target);
    if (!media) {
      previous?.badge.remove();
      badges.delete(target);
      return;
    }
    const key = JSON.stringify(media);
    if (previous?.key === key && previous.badge.isConnected) return;
    previous?.badge.remove();

    const badge = document.createElement('span');
    badge.className = badgeClass;
    badge.setAttribute('role', 'status');
    badge.style.cssText = 'display:inline-block;margin-inline-start:.5em;padding:.12em .45em;border-radius:.35em;' +
      'font:600 12px/1.5 system-ui;vertical-align:middle;white-space:nowrap;color:#fff';
    target.after(badge);
    badges.set(target, {key, badge});
    const setStatus = (label, color, hint = '') => {
      badge.textContent = `Emby ${label}`;
      badge.style.backgroundColor = color;
      badge.title = hint;
    };

    if (!config.url || !config.key) {
      setStatus('待配置', '#52525b', '油猴菜单 → 剧候：配置 Emby 查库');
      return;
    }
    if (!media.id && !(media.title && media.year)) {
      setStatus('资料不足', '#52525b', '缺少 TMDB 编号或片名、年份，无法可靠匹配');
      return;
    }
    setStatus('查库中', '#52525b');
    if (!checks.has(key)) {
      checks.set(key, inLibrary(media));
    }
    checks.get(key).then(found => {
      setStatus(found ? '已入库' : '未查到', found ? '#166534' : '#52525b',
        found && media.type === 'Series' ? '已找到这部剧，季集完整度需在 Emby 查看' : '');
    }, error => setStatus('查询失败', '#9a3412', error.message));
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
        showBadge(title, mediaInfo(href.pathname, title.textContent, year, card.querySelector(mediaMarkerSelector)));
      });
    }

    const hero = document.querySelector('[class*="MediaInfo_hero__"]');
    const heading = hero?.querySelector('h1') || document.querySelector('main h1');
    const marker = hero?.querySelector(`${mediaMarkerSelector}, [data-title][data-year]`);
    const tmdbLink = hero?.querySelector('a[href^="https://www.themoviedb.org/"], a[href^="https://themoviedb.org/"]');
    const title = heading?.textContent;
    const year = title?.match(/\((\d{4})\)\s*$/)?.[1];
    const media = mediaInfo(location.pathname, title?.replace(/\s*\(\d{4}\)\s*$/, ''), year, marker,
      tmdbLink ? new URL(tmdbLink.href).pathname : undefined);
    showBadge(heading, media);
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
  new MutationObserver(() => {
    if (scheduled) return;
    scheduled = requestAnimationFrame(() => {
      scheduled = null;
      scan();
    });
  }).observe(document.body, {childList: true, subtree: true, characterData: true, attributes: true,
    attributeFilter: ['href', 'data-tmdb-id', 'data-title', 'data-year', 'data-original-title']});
  window.addEventListener('popstate', scan);
  scan();
})();
