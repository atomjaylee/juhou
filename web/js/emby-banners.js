import {showToast, confirmAction, callMPAPI} from './utils.js';

const bsDialog = document.getElementById('banner-studio-modal');
const bsClose = document.getElementById('bs-close');
const bsLibTabs = document.getElementById('bs-lib-tabs');
const bsCanvas = document.getElementById('bs-canvas');
const bsCurrentCompare = document.getElementById('bs-current-compare');
const bsCompareBadge = document.getElementById('bs-compare-badge');
const bsShuffleBtn = document.getElementById('bs-shuffle-btn');
const bsCompareBtn = document.getElementById('bs-compare-btn');
const bsDownloadBtn = document.getElementById('bs-download-btn');
const bsRestoreBtn = document.getElementById('bs-restore-btn');
const bsApplyBtn = document.getElementById('bs-apply-btn');
const bsFontGrid = document.getElementById('bs-font-grid');
const bsPaletteRow = document.getElementById('bs-palette-row');
const bsTitleInput = document.getElementById('bs-title-input');
const bsSubInput = document.getElementById('bs-sub-input');
const bsPosXInput = document.getElementById('bs-pos-x');
const bsPosYInput = document.getElementById('bs-pos-y');
const bsTintInput = document.getElementById('bs-tint');
const bsFontScaleInput = document.getElementById('bs-font-scale');
const bsPosterPicker = document.getElementById('bs-poster-picker');
const bsPosterCount = document.getElementById('bs-poster-count');
const bsReloadPosters = document.getElementById('bs-reload-posters');
const bsToast = document.getElementById('bs-toast');

const STUDIO_WEB_FONTS_CSS =
  'https://fonts.loli.net/css2?family=ZCOOL+QingKe+HuangYou&family=Ma+Shan+Zheng&family=Noto+Sans+SC:wght@900&display=swap';

const FONTS = [
  {
    id: 'huangyou',
    name: '圆角黑体',
    sample: '电影库',
    family: '"ZCOOL QingKe HuangYou", "SmileySans", "PingFang SC", sans-serif',
    loadSpec: '400 120px "ZCOOL QingKe HuangYou"',
    weight: '400',
    baseSize: 178,
    subFamily: '"Plus Jakarta Sans", -apple-system, sans-serif',
    subWeight: '700',
    subSize: 66,
    subOffsetY: 102,
    titleOffsetY: -46,
    pixel: false,
  },
  {
    id: 'smiley',
    name: '得意黑',
    sample: '电影库',
    family: '"SmileySans", "PingFang SC", sans-serif',
    loadSpec: '400 120px "SmileySans"',
    weight: '400',
    baseSize: 196,
    subFamily: '"SmileySans", "Plus Jakarta Sans", sans-serif',
    subWeight: '400',
    subSize: 74,
    subOffsetY: 106,
    titleOffsetY: -48,
    pixel: false,
  },
  {
    id: 'zpix',
    name: '像素复古',
    sample: '电影库',
    family: '"Zpix", monospace',
    loadSpec: '400 120px "Zpix"',
    weight: '400',
    baseSize: 158,
    subFamily: '"Zpix", monospace',
    subWeight: '400',
    subSize: 60,
    subOffsetY: 104,
    titleOffsetY: -46,
    pixel: true,
  },
  {
    id: 'mashan',
    name: '毛笔书法',
    sample: '电影库',
    family: '"Ma Shan Zheng", "Noto Serif SC", serif',
    loadSpec: '400 120px "Ma Shan Zheng"',
    weight: '400',
    baseSize: 196,
    subFamily: '"Plus Jakarta Sans", -apple-system, sans-serif',
    subWeight: '700',
    subSize: 62,
    subOffsetY: 106,
    titleOffsetY: -46,
    pixel: false,
  },
  {
    id: 'serif',
    name: '电影宋体',
    sample: '电影库',
    family: '"Noto Serif SC", "Songti SC", serif',
    loadSpec: '700 120px "Noto Serif SC"',
    weight: '700',
    baseSize: 164,
    subFamily: '"Source Serif 4", "Noto Serif SC", serif',
    subWeight: '600',
    subSize: 64,
    subOffsetY: 104,
    titleOffsetY: -46,
    pixel: false,
  },
  {
    id: 'black',
    name: '海报特粗',
    sample: '电影库',
    family: '"Noto Sans SC", "PingFang SC", "Microsoft YaHei", sans-serif',
    loadSpec: '900 120px "Noto Sans SC"',
    weight: '900',
    baseSize: 164,
    subFamily: '"Plus Jakarta Sans", -apple-system, sans-serif',
    subWeight: '700',
    subSize: 64,
    subOffsetY: 102,
    titleOffsetY: -46,
    pixel: false,
  },
];

const PALETTES = [
  {id: 'auto', name: '自动跟随海报主色', auto: true, swatch: 'conic-gradient(from 45deg, #8B6F56, #5C7A99, #4A7A69, #9B6A74, #8B6F56)'},
  {id: 'neutral', name: '纯净雾灰', rgb: [36, 38, 44], swatch: 'linear-gradient(135deg, #2C2E33, #686D76)'},
  {id: 'warm_earth', name: '暖棕陶土', rgb: [58, 42, 30], swatch: 'linear-gradient(135deg, #3D2B1F, #8C664C)'},
  {id: 'slate_blue', name: '静谧灰蓝', rgb: [34, 48, 66], swatch: 'linear-gradient(135deg, #1E2C3E, #5B799E)'},
  {id: 'pine', name: '森系墨绿', rgb: [24, 46, 38], swatch: 'linear-gradient(135deg, #162A24, #497A6B)'},
  {id: 'crimson', name: '春节微醺红', rgb: [72, 24, 28], swatch: 'linear-gradient(135deg, #4A161B, #A33840)'},
];

const imageCache = new Map();
let frostedNoisePattern = null;
let studioFontsInjected = false;

let libraries = [];
let activeLib = null;
let candidatePosters = [];
let selectedPosterID = '';
let activeFont = FONTS[0];
let activePalette = PALETTES[0];
let renderSeq = 0;

function ensureStudioFontStylesheet() {
  if (studioFontsInjected) return;
  studioFontsInjected = true;
  if (!document.querySelector(`link[href="${STUDIO_WEB_FONTS_CSS}"]`)) {
    const link = document.createElement('link');
    link.rel = 'stylesheet';
    link.href = STUDIO_WEB_FONTS_CSS;
    document.head.append(link);
  }
}

async function ensureFontLoaded(fontPreset, text) {
  if (!document.fonts || !fontPreset?.loadSpec) return;
  try {
    await Promise.race([
      Promise.all([
        document.fonts.load(fontPreset.loadSpec, text || '电影库'),
        document.fonts.load('700 66px "Plus Jakarta Sans"', 'MOVIES'),
      ]),
      new Promise((resolve) => setTimeout(resolve, 2500)),
    ]);
  } catch {
    // Fallback gracefully to system font if offline
  }
}

function guessEnglishSubtitle(lib) {
  const name = (lib?.name || '').toLowerCase();
  const ctype = (lib?.collection_type || '').toLowerCase();
  if (name.includes('原盘') || name.includes('蓝光') || name.includes('remux') || name.includes('4k')) return '4K BLU-RAY';
  if (name.includes('动漫') || name.includes('动画') || name.includes('番剧')) return 'ANIME';
  if (name.includes('纪录') || name.includes('纪实')) return 'DOCUMENTARY';
  if (name.includes('综艺') || name.includes('真人秀')) return 'VARIETY';
  if (name.includes('儿童') || name.includes('少儿') || name.includes('亲子')) return 'KIDS';
  if (name.includes('音乐') || name.includes('演唱')) return 'MUSIC';
  if (name.includes('豆瓣') || name.includes('250')) return 'TOP 250';
  if (ctype === 'movies' || name.includes('电影')) return 'MOVIES';
  if (ctype === 'tvshows' || name.includes('剧')) return 'TV SHOWS';
  if (ctype === 'boxsets' || name.includes('合集') || name.includes('系列')) return 'COLLECTIONS';
  return 'LIBRARY';
}

function loadImg(url) {
  if (!url) return Promise.resolve(null);
  if (imageCache.has(url)) return imageCache.get(url);
  const promise = new Promise((resolve) => {
    const img = new Image();
    img.crossOrigin = 'anonymous';
    img.onload = () => resolve(img);
    img.onerror = () => resolve(null);
    img.src = url;
  });
  imageCache.set(url, promise);
  return promise;
}

// Sample the poster's average color for natural frosted-glass tinting
function extractFrostedTintRGB(img) {
  if (!img || !img.naturalWidth) return [36, 38, 44];
  try {
    const c = document.createElement('canvas');
    c.width = 24;
    c.height = 24;
    const g = c.getContext('2d', {willReadFrequently: true});
    g.drawImage(img, 0, 0, 24, 24);
    const data = g.getImageData(0, 0, 24, 24).data;
    let r = 0, gr = 0, b = 0, n = 0;
    for (let i = 0; i < data.length; i += 4) {
      r += data[i];
      gr += data[i + 1];
      b += data[i + 2];
      n++;
    }
    if (!n) return [36, 38, 44];
    const avgR = r / n;
    const avgG = gr / n;
    const avgB = b / n;
    const luma = 0.299 * avgR + 0.587 * avgG + 0.114 * avgB;
    // On bright/white posters (like 日韩剧), preserve airy cool-gray glass; on dark posters, keep rich warm depth
    const factor = luma > 165 ? 0.52 : 0.44;
    return [
      Math.round(avgR * factor),
      Math.round(avgG * factor),
      Math.round(avgB * factor),
    ];
  } catch {
    return [36, 38, 44];
  }
}

// Fine sandblasted frosted-glass micro-grain matching the tactile matte finish of the original Emby covers
function getFrostedNoisePattern(ctx) {
  if (frostedNoisePattern) return frostedNoisePattern;
  const size = 180;
  const tile = document.createElement('canvas');
  tile.width = size;
  tile.height = size;
  const g = tile.getContext('2d');
  const imgData = g.createImageData(size, size);
  const d = imgData.data;
  for (let i = 0; i < d.length; i += 4) {
    const v = Math.random() > 0.5 ? 255 : 0;
    d[i] = v;
    d[i + 1] = v;
    d[i + 2] = v;
    d[i + 3] = Math.floor(Math.random() * 26 + 6);
  }
  g.putImageData(imgData, 0, 0);
  frostedNoisePattern = ctx.createPattern(tile, 'repeat');
  return frostedNoisePattern;
}

// Draw single poster covering a target rectangle with controllable X/Y focal alignment
function drawFocalCover(ctx, img, x, y, w, h, posX = 0.58, posY = 0.22) {
  if (!img || !img.naturalWidth || !img.naturalHeight) {
    ctx.fillStyle = '#1E1F22';
    ctx.fillRect(x, y, w, h);
    return;
  }
  const scale = Math.max(w / img.naturalWidth, h / img.naturalHeight);
  const dw = img.naturalWidth * scale;
  const dh = img.naturalHeight * scale;
  const dx = x + (w - dw) * posX;
  const dy = y + (h - dh) * posY;
  ctx.drawImage(img, dx, dy, dw, dh);
}

// Build a seamless 1920x1080 base layer where the poster fills the right window (36%..100%)
// and its left edge extends smoothly leftward so the blurred frosted glass has 100% matching color continuity!
function buildSeamlessBase(img, W, H, posX, posY) {
  const base = document.createElement('canvas');
  base.width = W;
  base.height = H;
  const g = base.getContext('2d');
  const rightStartX = Math.round(W * 0.36);

  if (!img || !img.naturalWidth) {
    g.fillStyle = '#1E1F22';
    g.fillRect(0, 0, W, H);
    return base;
  }

  // Right clear region
  drawFocalCover(g, img, rightStartX, 0, W - rightStartX, H, posX, posY);

  // Mirror-extend the left slice of the poster behind the frosted zone for natural vertical color continuity
  g.save();
  g.translate(rightStartX, 0);
  g.scale(-1, 1);
  g.drawImage(base, rightStartX, 0, rightStartX, H, 0, 0, rightStartX, H);
  g.restore();

  return base;
}

function drawTitleBlock(ctx, {cx, cy, title, sub, fontPreset, scalePct = 100, maxWidth = 750}) {
  ctx.save();
  ctx.textAlign = 'center';
  ctx.textBaseline = 'middle';

  const displayTitle = title || '媒体库';
  const ratio = scalePct / 100;
  let fontSize = Math.round((fontPreset.baseSize || 176) * ratio);
  const minSize = 72;

  while (fontSize > minSize) {
    ctx.font = `${fontPreset.weight} ${fontSize}px ${fontPreset.family}`;
    if (ctx.measureText(displayTitle).width <= maxWidth) break;
    fontSize -= 6;
  }

  if (fontPreset.pixel) {
    // Crisp retro pixel shadow
    ctx.shadowColor = 'rgba(0, 0, 0, 0.36)';
    ctx.shadowBlur = 0;
    ctx.shadowOffsetX = 6;
    ctx.shadowOffsetY = 6;
  } else {
    ctx.shadowColor = 'rgba(0, 0, 0, 0.24)';
    ctx.shadowBlur = 22;
    ctx.shadowOffsetX = 0;
    ctx.shadowOffsetY = 5;
  }

  ctx.fillStyle = '#F8F8F6';
  const titleY = sub ? cy + (fontPreset.titleOffsetY ?? -46) : cy;
  ctx.fillText(displayTitle, cx, titleY);

  if (sub) {
    const subSize = Math.round((fontPreset.subSize || 64) * Math.min(1.12, Math.max(0.85, ratio)));
    ctx.font = `${fontPreset.subWeight} ${subSize}px ${fontPreset.subFamily}`;
    if (fontPreset.pixel) {
      ctx.shadowOffsetX = 4;
      ctx.shadowOffsetY = 4;
    } else {
      ctx.shadowBlur = 14;
      ctx.shadowOffsetY = 3;
    }
    ctx.fillStyle = 'rgba(248, 248, 246, 0.93)';
    ctx.fillText(sub.toUpperCase(), cx, cy + (fontPreset.subOffsetY ?? 102));
  }
  ctx.restore();
}

function paintFrostedOverlay(ctx, sourceCanvas, W, H, rgb, tintAlpha, blurPx = 56, grainAlpha = 0.56) {
  ctx.fillStyle = `rgb(${rgb[0]}, ${rgb[1]}, ${rgb[2]})`;
  ctx.fillRect(0, 0, W, H);

  ctx.save();
  ctx.filter = `blur(${blurPx}px) saturate(1.12)`;
  ctx.drawImage(sourceCanvas, -80, -80, W + 160, H + 160);
  ctx.restore();

  const wash = ctx.createLinearGradient(0, 0, W * 0.65, H);
  wash.addColorStop(0, `rgba(${rgb[0]}, ${rgb[1]}, ${rgb[2]}, ${Math.min(0.88, tintAlpha + 0.06)})`);
  wash.addColorStop(1, `rgba(${rgb[0]}, ${rgb[1]}, ${rgb[2]}, ${Math.max(0.14, tintAlpha - 0.04)})`);
  ctx.fillStyle = wash;
  ctx.fillRect(0, 0, W, H);

  const pat = getFrostedNoisePattern(ctx);
  if (pat) {
    ctx.globalAlpha = grainAlpha;
    ctx.fillStyle = pat;
    ctx.fillRect(0, 0, W, H);
  }
}

async function renderBannerCanvas() {
  if (!bsCanvas) return;
  const seq = ++renderSeq;
  const ctx = bsCanvas.getContext('2d');
  const W = bsCanvas.width;
  const H = bsCanvas.height;

  const title = (bsTitleInput?.value || activeLib?.name || '媒体库').trim();
  const sub = (bsSubInput?.value || '').trim();
  const chosen = candidatePosters.find((p) => p.id === selectedPosterID) || candidatePosters[0];

  const [img] = await Promise.all([
    chosen ? loadImg(chosen.image_url) : Promise.resolve(null),
    ensureFontLoaded(activeFont, title + sub),
  ]);
  if (seq !== renderSeq) return;

  const posX = (Number(bsPosXInput?.value ?? 58) || 0) / 100;
  const posY = (Number(bsPosYInput?.value ?? 22) || 0) / 100;
  const tintAlpha = (Number(bsTintInput?.value ?? 28) || 28) / 100;
  const fontScale = Number(bsFontScaleInput?.value ?? 100) || 100;
  const rgb = activePalette.auto ? extractFrostedTintRGB(img) : activePalette.rgb;

  ctx.clearRect(0, 0, W, H);

  const base = buildSeamlessBase(img, W, H, posX, posY);
  ctx.drawImage(base, 0, 0);

  const topX = W * 0.553;
  const botX = W * 0.403;

  ctx.save();
  ctx.shadowColor = 'rgba(0, 0, 0, 0.34)';
  ctx.shadowBlur = 38;
  ctx.shadowOffsetX = 10;
  ctx.beginPath();
  ctx.moveTo(0, 0);
  ctx.lineTo(topX, 0);
  ctx.lineTo(botX, H);
  ctx.lineTo(0, H);
  ctx.closePath();
  ctx.fillStyle = `rgb(${rgb[0]}, ${rgb[1]}, ${rgb[2]})`;
  ctx.fill();
  ctx.restore();

  ctx.save();
  ctx.beginPath();
  ctx.moveTo(0, 0);
  ctx.lineTo(topX, 0);
  ctx.lineTo(botX, H);
  ctx.lineTo(0, H);
  ctx.closePath();
  ctx.clip();
  paintFrostedOverlay(ctx, base, W, H, rgb, tintAlpha, 56, 0.56);
  ctx.restore();

  drawTitleBlock(ctx, {
    cx: W * 0.242,
    cy: H * 0.505,
    title,
    sub,
    fontPreset: activeFont,
    scalePct: fontScale,
    maxWidth: 740,
  });
}

function renderFontGrid() {
  if (!bsFontGrid) return;
  bsFontGrid.replaceChildren();
  for (const f of FONTS) {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'bs-font-btn';
    btn.setAttribute('aria-pressed', String(f.id === activeFont.id));

    const sample = document.createElement('span');
    sample.className = 'bs-font-sample';
    sample.style.fontFamily = f.family;
    sample.style.fontWeight = f.weight;
    sample.textContent = f.sample;

    const label = document.createElement('span');
    label.className = 'bs-font-label';
    label.textContent = f.name;

    btn.append(sample, label);
    btn.addEventListener('click', () => {
      activeFont = f;
      renderFontGrid();
      void renderBannerCanvas();
    });
    bsFontGrid.append(btn);
  }
}

function renderPaletteSwatches() {
  if (!bsPaletteRow) return;
  bsPaletteRow.replaceChildren();
  for (const p of PALETTES) {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'bs-swatch';
    btn.style.background = p.swatch;
    btn.title = p.name;
    btn.setAttribute('aria-label', p.name);
    btn.setAttribute('aria-pressed', String(p.id === activePalette.id));
    btn.addEventListener('click', () => {
      activePalette = p;
      renderPaletteSwatches();
      void renderBannerCanvas();
    });
    bsPaletteRow.append(btn);
  }
}

function renderPosterPicker() {
  if (!bsPosterPicker) return;
  bsPosterPicker.replaceChildren();
  if (candidatePosters.length === 0) {
    const hint = document.createElement('span');
    hint.className = 'mp-sites-hint';
    hint.textContent = '该媒体库暂无可用海报';
    bsPosterPicker.append(hint);
    return;
  }
  const activeItem = candidatePosters.find((p) => p.id === selectedPosterID);
  if (bsPosterCount) {
    bsPosterCount.textContent = activeItem ? `当前：${activeItem.name}` : '单选 1 张';
  }
  for (const item of candidatePosters) {
    const active = item.id === selectedPosterID;
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'bs-pick-item';
    btn.title = item.name;
    btn.setAttribute('aria-pressed', String(active));
    const img = document.createElement('img');
    img.src = item.image_url;
    img.alt = '';
    img.loading = 'lazy';
    btn.append(img);
    if (active) {
      const num = document.createElement('span');
      num.className = 'bs-pick-num';
      num.textContent = '✓';
      btn.append(num);
    }
    btn.addEventListener('click', () => {
      selectedPosterID = item.id;
      renderPosterPicker();
      void renderBannerCanvas();
    });
    bsPosterPicker.append(btn);
  }
}

function syncActiveLibControls() {
  if (!activeLib) return;
  if (bsTitleInput) bsTitleInput.value = activeLib.name;
  if (bsSubInput) bsSubInput.value = guessEnglishSubtitle(activeLib);
  if (bsCurrentCompare) {
    bsCurrentCompare.src = activeLib.image_url || '';
    bsCurrentCompare.hidden = true;
  }
  if (bsCompareBadge) bsCompareBadge.hidden = true;
  if (bsCompareBtn) bsCompareBtn.hidden = !activeLib.image_url;
  if (bsRestoreBtn) bsRestoreBtn.hidden = !activeLib.has_backup;
}

async function loadLibraryPosters(libId, random = false) {
  if (!libId) return;
  if (bsPosterPicker) {
    bsPosterPicker.replaceChildren();
    const hint = document.createElement('span');
    hint.className = 'mp-sites-hint';
    hint.textContent = '正在加载库内海报…';
    bsPosterPicker.append(hint);
  }
  try {
    const resp = await fetch(`/api/emby/libraries/${encodeURIComponent(libId)}/posters?limit=20${random ? '&random=1' : ''}`, {
      cache: 'no-store',
    });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok || data.ok === false) throw new Error(data.error || '加载海报失败');
    candidatePosters = data.posters || [];
    selectedPosterID = candidatePosters[0]?.id || '';
    renderPosterPicker();
    void renderBannerCanvas();
  } catch (err) {
    candidatePosters = [];
    selectedPosterID = '';
    renderPosterPicker();
    void renderBannerCanvas();
    showToast(err.message || '加载媒体库海报失败');
  }
}

function renderLibTabs() {
  if (!bsLibTabs) return;
  bsLibTabs.replaceChildren();
  for (const lib of libraries) {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.role = 'tab';
    btn.className = 'bs-lib-tab';
    btn.setAttribute('aria-selected', String(activeLib?.id === lib.id));
    if (lib.image_url) {
      const thumb = document.createElement('img');
      thumb.className = 'bs-lib-thumb';
      thumb.src = lib.image_url;
      thumb.alt = '';
      btn.append(thumb);
    }
    const label = document.createElement('span');
    label.textContent = lib.name;
    btn.append(label);
    btn.addEventListener('click', () => {
      if (activeLib?.id === lib.id) return;
      activeLib = lib;
      renderLibTabs();
      syncActiveLibControls();
      void loadLibraryPosters(lib.id, false);
    });
    bsLibTabs.append(btn);
  }
}

export async function openBannerStudio() {
  if (!bsDialog || !bsDialog.showModal) return;
  ensureStudioFontStylesheet();
  renderFontGrid();
  renderPaletteSwatches();
  bsDialog.showModal();
  document.getElementById('bs-modal-title')?.focus({preventScroll: true});

  if (bsLibTabs) {
    bsLibTabs.replaceChildren();
    const hint = document.createElement('span');
    hint.className = 'mp-sites-hint';
    hint.textContent = '正在读取 Emby 媒体库…';
    bsLibTabs.append(hint);
  }
  try {
    const resp = await fetch('/api/emby/libraries', {cache: 'no-store'});
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok || data.ok === false) throw new Error(data.error || '读取媒体库失败');
    libraries = data.libraries || [];
    if (libraries.length === 0) {
      showToast('未读取到 Emby 媒体库');
      return;
    }
    if (!activeLib || !libraries.some((l) => l.id === activeLib.id)) {
      activeLib = libraries[0];
    } else {
      activeLib = libraries.find((l) => l.id === activeLib.id);
    }
    renderLibTabs();
    syncActiveLibControls();
    await loadLibraryPosters(activeLib.id, false);
  } catch (err) {
    showToast(err.message || '读取 Emby 媒体库失败');
  }
}

if (bsDialog) {
  bsClose?.addEventListener('click', () => bsDialog.close());
  bsDialog.addEventListener('click', (e) => {
    if (e.target === bsDialog) bsDialog.close();
  });
  bsDialog.addEventListener('close', () => {
    if (bsToast) bsToast.hidden = true;
  });

  for (const inp of [bsTitleInput, bsSubInput, bsPosXInput, bsPosYInput, bsTintInput, bsFontScaleInput]) {
    inp?.addEventListener('input', () => void renderBannerCanvas());
  }

  bsShuffleBtn?.addEventListener('click', () => {
    if (candidatePosters.length <= 1) return;
    const others = candidatePosters.filter((p) => p.id !== selectedPosterID);
    const pick = others[Math.floor(Math.random() * others.length)];
    if (pick) {
      selectedPosterID = pick.id;
      renderPosterPicker();
      void renderBannerCanvas();
    }
  });

  bsReloadPosters?.addEventListener('click', () => {
    if (activeLib) void loadLibraryPosters(activeLib.id, true);
  });

  if (bsCompareBtn && bsCurrentCompare) {
    const showOrig = () => {
      if (!activeLib?.image_url) return;
      bsCurrentCompare.hidden = false;
      if (bsCompareBadge) bsCompareBadge.hidden = false;
    };
    const hideOrig = () => {
      bsCurrentCompare.hidden = true;
      if (bsCompareBadge) bsCompareBadge.hidden = true;
    };
    bsCompareBtn.addEventListener('pointerdown', showOrig);
    bsCompareBtn.addEventListener('pointerup', hideOrig);
    bsCompareBtn.addEventListener('pointerleave', hideOrig);
    bsCompareBtn.addEventListener('pointercancel', hideOrig);
  }

  bsDownloadBtn?.addEventListener('click', () => {
    if (!bsCanvas) return;
    const a = document.createElement('a');
    a.download = `${(bsTitleInput?.value || activeLib?.name || 'emby-library').trim()}-banner.png`;
    a.href = bsCanvas.toDataURL('image/png');
    a.click();
    showToast('已下载 1920×1080 高清封面');
  });

  bsApplyBtn?.addEventListener('click', async () => {
    if (!activeLib || !bsCanvas) return;
    bsApplyBtn.disabled = true;
    bsApplyBtn.textContent = '上传中…';
    try {
      const dataUrl = bsCanvas.toDataURL('image/png');
      const res = await callMPAPI(`/api/emby/libraries/${encodeURIComponent(activeLib.id)}/banner`, {
        image_base64: dataUrl,
        content_type: 'image/png',
      });
      activeLib.has_backup = Boolean(res.has_backup);
      if (res.image_url) activeLib.image_url = res.image_url;
      renderLibTabs();
      syncActiveLibControls();
      showToast(res.message || `已更新「${activeLib.name}」封面`);
    } catch (err) {
      showToast(err.message || '上传封面失败');
    } finally {
      bsApplyBtn.disabled = false;
      bsApplyBtn.textContent = '应用到 Emby';
    }
  });

  bsRestoreBtn?.addEventListener('click', async () => {
    if (!activeLib) return;
    const ok = await confirmAction({
      title: `还原「${activeLib.name}」原封面？`,
      message: '将把首次修改前自动备份的 Emby 原始媒体库封面重新上传还原。',
      confirmText: '确认还原',
      danger: false,
    });
    if (!ok) return;
    bsRestoreBtn.disabled = true;
    try {
      const res = await callMPAPI(`/api/emby/libraries/${encodeURIComponent(activeLib.id)}/banner/restore`, {});
      if (res.image_url) activeLib.image_url = res.image_url;
      renderLibTabs();
      syncActiveLibControls();
      showToast(res.message || '已还原原封面');
    } catch (err) {
      showToast(err.message || '还原失败');
    } finally {
      bsRestoreBtn.disabled = false;
    }
  });
}

document.addEventListener('click', (e) => {
  if (e.target.closest('[data-open-banner-studio]')) {
    e.preventDefault();
    void openBannerStudio();
  }
});
