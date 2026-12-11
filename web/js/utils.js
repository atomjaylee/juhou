const toastEl = document.getElementById('toast');
const dialog = document.getElementById('detail-modal');
const modalToast = document.getElementById('modal-toast');
const mpDialog = document.getElementById('mp-detail-modal');
const mpModalToast = document.getElementById('mp-modal-toast');
const mpEpSearchDialog = document.getElementById('mp-ep-search-modal');
const mpEpSearchToast = document.getElementById('mp-ep-search-toast');
const mpPreSubDialog = document.getElementById('mp-presub-modal');
const mpPreSubToast = document.getElementById('mp-presub-toast');
const colDialog = document.getElementById('collection-modal');
const colModalToast = document.getElementById('col-modal-toast');
const bsDialog = document.getElementById('banner-studio-modal');
const bsToast = document.getElementById('bs-toast');
const rsDialog = document.getElementById('ribbon-studio-modal');
const rsToast = document.getElementById('rs-toast');
const maDialog = document.getElementById('mp-audit-modal');
const maToast = document.getElementById('ma-toast');

const confirmDialog = document.getElementById('confirm-modal');
const confirmTitle = document.getElementById('confirm-title');
const confirmDesc = document.getElementById('confirm-desc');
const confirmCancel = document.getElementById('confirm-cancel');
const confirmOk = document.getElementById('confirm-ok');

let activeToast;
let toastTimer;
let confirmResolver = null;
let confirmAccepted = false;

export function showToast(text) {
  const toast = mpPreSubDialog?.open
    ? mpPreSubToast
    : mpEpSearchDialog?.open
      ? mpEpSearchToast
      : maDialog?.open
        ? maToast
      : rsDialog?.open
        ? rsToast
        : bsDialog?.open
          ? bsToast
        : colDialog?.open
          ? colModalToast
          : mpDialog?.open
            ? mpModalToast
            : dialog?.open
              ? modalToast
              : toastEl;
  if (!toast) return;
  if (activeToast && activeToast !== toast) activeToast.hidden = true;
  activeToast = toast;
  toast.textContent = text;
  toast.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => {
    toast.hidden = true;
  }, 2400);
}

export async function copyText(text) {
  if (!text) return;
  try {
    await navigator.clipboard.writeText(text);
    showToast(`已复制：${text}`);
  } catch {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    (mpDialog?.open ? mpDialog : dialog?.open ? dialog : document.body).append(ta);
    ta.select();
    try {
      showToast(document.execCommand('copy') ? `已复制：${text}` : '复制失败');
    } finally {
      ta.remove();
    }
  }
}

export async function savePref(key, stateVal, title, watchedEp) {
  const payload = {key, state: stateVal, title};
  if (typeof watchedEp === 'number') payload.watched_ep = watchedEp;
  const resp = await fetch('/prefs', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'X-Juhou-Action': '1',
    },
    body: JSON.stringify(payload),
  });
  if (!resp.ok) throw new Error('保存失败');
  return resp.json();
}

export function confirmAction({title, message, confirmText = '确认', cancelText = '取消', danger = false}) {
  if (!confirmDialog || !confirmDialog.showModal) {
    return Promise.resolve(window.confirm(`${title}\n${message || ''}`));
  }
  if (confirmResolver) {
    const prev = confirmResolver;
    confirmResolver = null;
    prev(false);
  }
  confirmAccepted = false;
  if (confirmTitle) confirmTitle.textContent = title || '确认操作';
  if (confirmDesc) {
    confirmDesc.textContent = message || '';
    confirmDesc.hidden = !message;
  }
  if (confirmCancel) confirmCancel.textContent = cancelText;
  if (confirmOk) {
    confirmOk.textContent = confirmText;
    confirmOk.classList.toggle('btn--danger', Boolean(danger));
    confirmOk.classList.toggle('btn--primary', !danger);
  }
  confirmDialog.showModal();
  if (danger) {
    confirmCancel?.focus({preventScroll: true});
  } else {
    confirmOk?.focus({preventScroll: true});
  }
  return new Promise((resolve) => {
    confirmResolver = resolve;
  });
}

if (confirmDialog) {
  confirmOk?.addEventListener('click', () => {
    confirmAccepted = true;
    confirmDialog.close();
  });
  confirmCancel?.addEventListener('click', () => {
    confirmAccepted = false;
    confirmDialog.close();
  });
  confirmDialog.addEventListener('click', (e) => {
    if (e.target === confirmDialog) {
      confirmAccepted = false;
      confirmDialog.close();
    }
  });
  confirmDialog.addEventListener('close', () => {
    const resolve = confirmResolver;
    confirmResolver = null;
    const ok = confirmAccepted;
    confirmAccepted = false;
    if (resolve) resolve(ok);
  });
}

export function isMPConfigured() {
  return document.querySelector('main.page-main')?.dataset.mpConfigured === '1';
}

export function isEmbyConfigured() {
  return document.querySelector('main.page-main')?.dataset.embyConfigured === '1';
}

export function buildEmbyPlayURL(itemId) {
  const main = document.querySelector('main.page-main');
  const base = (main?.dataset.embyUrl || '').replace(/\/+$/, '');
  const sid = main?.dataset.embyServerId || '';
  if (!base || !itemId) return '';
  return `${base}/web/index.html#!/item?id=${encodeURIComponent(itemId)}${sid ? `&serverId=${encodeURIComponent(sid)}` : ''}`;
}

export function buildTVPanURL(tmdbId, title) {
  if (tmdbId > 0) {
    return `https://re0.me/tmdb/tv/${encodeURIComponent(String(tmdbId))}`;
  }
  const cleanTitle = (title || '').trim();
  return cleanTitle ? `https://re0.me/search?keyword=${encodeURIComponent(cleanTitle)}` : '';
}

export async function callMPAPI(url, body) {
  const resp = await fetch(url, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'X-Juhou-Action': '1',
    },
    body: JSON.stringify(body || {}),
  });
  const data = await resp.json().catch(() => ({}));
  if (!resp.ok || data.ok === false) {
    throw new Error(data.error || '操作失败');
  }
  return data;
}

export async function postMPJSON(url, body) {
  const resp = await fetch(url, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'X-Juhou-Action': '1',
    },
    body: JSON.stringify(body || {}),
  });
  const data = await resp.json().catch(() => ({}));
  return {ok: resp.ok && data.ok !== false, data};
}

export const MP_RESOLUTION_OPTIONS = [
  {label: '全部（跟随默认）', value: ''},
  {label: '4K', value: '4K|2160p|x2160'},
  {label: '1080p', value: '1080[pi]|x1080'},
  {label: '720p', value: '720[pi]|x720'},
];

export const MP_QUALITY_OPTIONS = [
  {label: '全部（跟随默认）', value: ''},
  {label: '蓝光原盘', value: 'Blu-?Ray.+?BMDV|BDMV|ISO'},
  {label: 'Remux', value: 'Remux'},
  {label: 'BluRay', value: 'Blu-?Ray'},
  {label: 'UHD', value: 'UHD|UltraHD'},
  {label: 'WEB-DL', value: 'WEB-?DL|WEB-?Rip'},
  {label: 'HDTV', value: 'HDTV'},
  {label: 'H265', value: '[Hx].?265|HEVC'},
  {label: 'H264', value: '[Hx].?264|AVC'},
];

export const MP_EFFECT_OPTIONS = [
  {label: '不限（跟随默认）', value: ''},
  {label: '杜比视界', value: 'Dolby[\\s.]*Vision|DOVI|[\\s.]DV[\\s.]'},
  {label: '杜比全景声', value: 'Dolby[\\s.]*Atmos|Atmos'},
  {label: 'HDR', value: '[\\s.]HDR|HDR10\\+?'},
  {label: 'SDR', value: '[\\s.]SDR[\\s.]'},
];

export function findRuleOptionLabel(options, value) {
  const raw = (value || '').trim();
  if (!raw) return '';
  const exact = options.find((opt) => opt.value === raw);
  if (exact) return exact.label;
  const byLabel = options.find((opt) => opt.value && opt.label.toLowerCase() === raw.toLowerCase());
  if (byLabel) return byLabel.label;
  return raw.replaceAll('|', ' / ');
}

export function formatTorrentBytes(bytes) {
  const n = Number(bytes || 0);
  if (!(n > 0)) return '';
  if (n >= 1024 ** 3) return `${(n / 1024 ** 3).toFixed(2)} GB`;
  if (n >= 1024 ** 2) return `${(n / 1024 ** 2).toFixed(0)} MB`;
  return `${Math.round(n / 1024)} KB`;
}

export function parseISODateUTC(str) {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(str);
  if (!m) return null;
  return new Date(Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3])));
}

export function formatEpisodeRangeNums(nums) {
  if (!nums || nums.length === 0) return '';
  const minEp = nums[0];
  const maxEp = nums[nums.length - 1];
  return minEp === maxEp ? String(minEp) : `${minEp}–${maxEp}`;
}
