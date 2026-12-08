import {showToast} from './utils.js';

export const MP_MAX_SEARCH_SITES = 5;
const MP_SITES_STORAGE_KEY = 'juhou_mp_search_sites';

let mpSitesCache = null;
let mpSitesPromise = null;

export function getMPSitesCache() {
  return mpSitesCache;
}

export function getSavedMPSites() {
  try {
    const raw = JSON.parse(localStorage.getItem(MP_SITES_STORAGE_KEY) || '[]');
    if (Array.isArray(raw)) {
      return raw.map(Number).filter((n) => Number.isInteger(n) && n > 0);
    }
  } catch {
    // ignore storage errors
  }
  return [];
}

export function saveSelectedMPSites(ids) {
  try {
    if (Array.isArray(ids) && ids.length > 0) {
      localStorage.setItem(MP_SITES_STORAGE_KEY, JSON.stringify(ids.slice(0, MP_MAX_SEARCH_SITES)));
    } else {
      localStorage.removeItem(MP_SITES_STORAGE_KEY);
    }
  } catch {
    // ignore storage errors
  }
}

export function defaultMPSearchSites() {
  if (!Array.isArray(mpSitesCache) || mpSitesCache.length === 0) return [];
  const validSet = new Set(mpSitesCache.map((s) => s.id));
  const saved = getSavedMPSites().filter((id) => validSet.has(id)).slice(0, MP_MAX_SEARCH_SITES);
  if (saved.length > 0) return saved;
  const audience = mpSitesCache.find((site) => site.name === '观众');
  return audience ? [audience.id] : [];
}

export function parseSubSiteIds(rawSites) {
  if (!Array.isArray(rawSites)) return [];
  const out = [];
  const seen = new Set();
  for (const item of rawSites) {
    const str = String(item ?? '').trim();
    if (!str) continue;
    let id = Number(str);
    if (!(Number.isInteger(id) && id > 0) && Array.isArray(mpSitesCache)) {
      const matched = mpSitesCache.find((s) => s.name === str);
      if (matched) id = matched.id;
    }
    if (Number.isInteger(id) && id > 0 && !seen.has(id)) {
      seen.add(id);
      out.push(id);
    }
  }
  return out;
}

export function formatSubSiteNames(rawSites) {
  if (!Array.isArray(rawSites) || rawSites.length === 0) return '';
  const byId = new Map((Array.isArray(mpSitesCache) ? mpSitesCache : []).map((s) => [String(s.id), s.name]));
  const names = [];
  const seen = new Set();
  for (const item of rawSites) {
    const str = String(item ?? '').trim();
    if (!str) continue;
    const label = byId.get(str) || str;
    if (!seen.has(label)) {
      seen.add(label);
      names.push(label);
    }
  }
  return names.join('、');
}

export function renderMPSitesChips(container, selected, onUpdate, {maxSites = MP_MAX_SEARCH_SITES} = {}) {
  if (!container) return;
  container.replaceChildren();
  if (!Array.isArray(mpSitesCache)) {
    const hint = document.createElement('span');
    hint.className = 'mp-sites-hint';
    hint.textContent = '正在加载站点列表…';
    container.append(hint);
    return;
  }
  const sites = mpSitesCache;
  if (sites.length === 0) {
    const hint = document.createElement('span');
    hint.className = 'mp-sites-hint';
    hint.textContent = '暂无可用站点';
    container.append(hint);
    return;
  }

  for (const site of sites) {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'mp-filter-chip';
    btn.textContent = site.name;
    btn.dataset.siteId = String(site.id);
    const isActive = selected.includes(site.id);
    btn.setAttribute('aria-pressed', String(isActive));
    btn.addEventListener('click', () => {
      const next = new Set(selected);
      if (next.has(site.id)) {
        next.delete(site.id);
      } else {
        if (maxSites > 0 && next.size >= maxSites) {
          showToast(`为避免远程主机负载过高，单次最多选择 ${maxSites} 个站点`);
          return;
        }
        next.add(site.id);
      }
      onUpdate(Array.from(next));
    });
    container.append(btn);
  }
}

export async function loadMPSites() {
  if (Array.isArray(mpSitesCache)) return mpSitesCache;
  if (!mpSitesPromise) {
    mpSitesPromise = (async () => {
      try {
        const resp = await fetch('/api/mp/sites', {cache: 'no-store'});
        const data = await resp.json().catch(() => ({}));
        if (resp.ok && data.ok !== false && Array.isArray(data.sites)) {
          mpSitesCache = data.sites;
        }
      } catch {
        // leave empty until user retries
      } finally {
        mpSitesPromise = null;
      }
      return mpSitesCache;
    })();
  }
  return mpSitesPromise;
}
