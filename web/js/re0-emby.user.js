// ==UserScript==
// @name         剧候 · 影巢 Emby 查库
// @namespace    https://github.com/atomjaylee/juhou
// @version      2.0.0
// @description  用剧候已连接的 Emby 媒体库标记影巢影视入库状态
// @match        https://re0.me/*
// @match        https://www.re0.me/*
// @run-at       document-idle
// @noframes
// @sandbox      DOM
// @grant        GM_info
// @grant        GM_getValue
// @grant        GM_setValue
// @grant        GM_deleteValue
// @grant        GM_registerMenuCommand
// @grant        GM_xmlhttpRequest
// @connect      *
// ==/UserScript==

(() => {
  'use strict';

  const scriptURL = GM_info.script.downloadURL || GM_info.script.fileURL || '';
  const installedFrom = normalizeJuhouURL(scriptURL.replace(/\/js\/re0-emby\.user\.js(?:\?.*)?$/, '/'));
  const juhouURL = GM_getValue('juhouURL', '') || installedFrom;
  if (GM_getValue('emby', null) !== null) GM_deleteValue('emby');
  const badgeClass = 'juhou-re0-emby-status';
  const cardSelector = 'a[class*="MediaCard_card__"], a[href^="/movie/"], a[href^="/tv/"], a[href^="/tmdb/"]';
  const mediaMarkerSelector = '[data-hdhive-emby-card]';
  const checks = new Map();
  const badges = new WeakMap();
  const seenCards = new WeakSet();

  function normalizeJuhouURL(address) {
    try {
      const url = new URL(address.trim());
      if (['http:', 'https:'].includes(url.protocol) && !url.username && !url.password &&
          !/(^|\.)re0\.me\.?$/i.test(url.hostname) && url.pathname === '/') return url.origin;
    } catch {
      // 粘贴源码安装时可能没有脚本下载地址。
    }
    return '';
  }

  function configure() {
    const address = window.prompt('请输入平时打开剧候的网址。Emby 连接配置从剧候读取。', juhouURL);
    if (address === null) return;
    const url = normalizeJuhouURL(address);
    if (!url) {
      window.alert('请输入剧候的 http:// 或 https:// 首页地址。');
      return;
    }
    GM_setValue('juhouURL', url);
    window.location.reload();
  }

  function request(url) {
    return new Promise((resolve, reject) => {
      // Tampermonkey 在禁止跳转时使用 fetch，需在脚本里处理超时。
      const timeout = setTimeout(() => {
        reject(new Error('剧候查库请求超时'));
        req.abort();
      }, 8000);
      const failed = () => {
        clearTimeout(timeout);
        reject(new Error('连不上剧候，请检查剧候地址和油猴的访问授权'));
      };
      const req = GM_xmlhttpRequest({
        method: 'GET', url, redirect: 'error', responseType: 'json',
        headers: {'Accept': 'application/json', 'X-Juhou-Action': '1'},
        onload: response => {
          clearTimeout(timeout);
          resolve(response);
        },
        onerror: failed, onabort: failed,
      });
    });
  }

  async function inLibrary({type, id, title, year}) {
    const params = new URLSearchParams({type: type === 'Movie' ? 'movie' : 'tv', tmdb_id: id, title, year});
    const {status, response} = await request(`${juhouURL}/api/emby/lookup?${params}`);
    if (status === 401) return 'login_required';
    if (status === 404) return 'update_required';
    if (status === 503) return response?.status;
    if (status !== 200 || typeof response?.found !== 'boolean') throw new Error(`剧候没有返回有效的查库结果（${status}）`);
    return response.found ? 'found' : 'missing';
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

    if (!juhouURL) {
      setStatus('待连接剧候', '#52525b', '从剧候的 Emby 设置安装脚本，或在油猴菜单填写剧候地址');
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
    checks.get(key).then(status => {
      const statuses = {
        found: ['已入库', '#166534', media.type === 'Series' ? '已找到这部剧，季集完整度需在 Emby 查看' : ''],
        missing: ['未查到', '#52525b', '剧候已同步的媒体库中未找到这部作品'],
        login_required: ['请登录剧候', '#9a3412', '在同一个 Chrome 浏览器里登录剧候，再刷新影巢'],
        update_required: ['请更新剧候', '#9a3412', '当前剧候还没有影巢查库功能'],
        unconfigured: ['剧候未连接', '#9a3412', '请在剧候设置中连接 Emby'],
        pending: ['剧候待同步', '#52525b', '请等待剧候首次同步 Emby 媒体库'],
        sync_failed: ['剧候同步失败', '#9a3412', '请在剧候设置中查看 Emby 同步异常'],
      };
      setStatus(...(Object.hasOwn(statuses, status) ? statuses[status] : ['查询失败', '#9a3412']));
    }, error => setStatus('查询失败', '#9a3412', error.message));
  }

  function scan() {
    if (juhouURL) {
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

  GM_registerMenuCommand('剧候：设置剧候地址', configure);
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
