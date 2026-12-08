import {state, actions} from './state.js';
import {
  showToast,
  copyText,
  savePref,
  confirmAction,
  isMPConfigured,
  buildEmbyPlayURL,
  buildTVPanURL,
} from './utils.js';
import {syncCardBadges, renderModalSchedule} from './schedule.js';

const dialog = document.getElementById('detail-modal');
const modalPoster = document.getElementById('modal-poster');
const modalBadges = document.getElementById('modal-badges');
const modalTitle = document.getElementById('modal-title');
const modalPlatform = document.getElementById('modal-platform');
const modalMeta = document.getElementById('modal-meta');
const modalSub = document.getElementById('modal-sub');
const modalScroll = document.getElementById('modal-scroll');
const modalContent = document.getElementById('modal-content');
const modalHeadOverview = document.getElementById('modal-head-overview');
const modalOverviewToggle = document.getElementById('modal-overview-toggle');
const modalOverview = document.getElementById('modal-overview');
const modalSchedule = document.getElementById('modal-schedule');
const modalExtra = document.getElementById('modal-extra');
const modalCast = document.getElementById('modal-cast');
const modalActions = document.getElementById('modal-actions');
const modalFooterActions = document.getElementById('modal-footer-actions');
const modalCopyFull = document.getElementById('modal-copy-full');
const modalFollow = document.getElementById('modal-follow');
const modalMpAction = document.getElementById('modal-mp-action');
const modalHide = document.getElementById('modal-hide');
const modalOpen = document.getElementById('modal-open');
const modalEmbyOpen = document.getElementById('modal-emby-open');
const modalTvPan = document.getElementById('modal-tv-pan');
const modalTmdb = document.getElementById('modal-tmdb');
const modalDouban = document.getElementById('modal-douban');
const modalClose = document.getElementById('modal-close');
const modalDone = document.getElementById('modal-done');
const modalToast = document.getElementById('modal-toast');
const actorModal = document.getElementById('actor-modal');
const actorModalFrame = document.getElementById('actor-modal-frame');
const actorModalLoading = document.getElementById('actor-modal-loading');
const actorModalClose = document.getElementById('actor-modal-close');
const mpModalCast = document.getElementById('mp-modal-cast');
const mpModalOverview = document.getElementById('mp-modal-overview');
const mpModalOverviewToggle = document.getElementById('mp-modal-overview-toggle');

function syncModalFollowButton(followed) {
  if (!modalFollow) return;
  modalFollow.textContent = followed ? '★ 已在追' : '★ 追更';
  modalFollow.classList.toggle('btn--followed', followed);
  modalFollow.setAttribute('aria-pressed', String(followed));
}

function syncModalMPControls(work) {
  const mpOn = isMPConfigured();
  const hasTmdb = Number(work.tmdbId || 0) > 0;
  const subbed = Boolean(work.mpSubscribed);

  if (mpOn && hasTmdb) {
    if (modalFollow) modalFollow.hidden = true;
    if (modalMpAction) {
      modalMpAction.hidden = subbed;
      modalMpAction.disabled = false;
    }
  } else {
    if (modalMpAction) modalMpAction.hidden = true;
    if (modalFollow) modalFollow.hidden = false;
  }
  return false;
}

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


function syncModalCastFade(list) {
  const hasMore = list.clientWidth > 0 && list.scrollWidth - list.clientWidth - list.scrollLeft > 1;
  list.classList.toggle('has-more', hasMore);
}

export function renderModalCast(actors, work, list = modalCast) {
  const back = new URL(location.href);
  back.searchParams.delete('work');
  if (work.tmdbId > 0) {
    back.searchParams.set('work', `${work.kind === 'movie' ? 'movie' : 'tv'}:${work.tmdbId}`);
  }
  const from = encodeURIComponent(back.pathname + back.search);
  const cards = actors.map((actor) => {
    const item = document.createElement('li');
    const portrait = document.createElement('span');
    portrait.className = 'dialog-cast-avatar';
    portrait.setAttribute('aria-hidden', 'true');
    portrait.textContent = [...actor.name][0] || '';
    if (actor.avatar) {
      const image = document.createElement('img');
      image.alt = '';
      image.loading = 'lazy';
      image.decoding = 'async';
      image.addEventListener('error', () => image.remove(), {once: true});
      image.src = actor.avatar;
      portrait.append(image);
    }
    const name = document.createElement('strong');
    name.className = 'dialog-cast-name';
    name.textContent = name.title = actor.name;
    if (Number.isSafeInteger(actor.person_id) && actor.person_id > 0) {
      const link = document.createElement('a');
      link.className = 'dialog-cast-link';
      link.href = `/actors/${actor.person_id}?from=${from}`;
      link.setAttribute('aria-label', `查看演员：${actor.name}`);
      link.append(portrait, name);
      item.append(link);
    } else {
      item.append(portrait, name);
    }
    return item;
  });
  list.replaceChildren(...cards);
  list.hidden = cards.length === 0;
  list.scrollLeft = 0;
  syncModalCastFade(list);
}

async function loadModalMovieCast(work) {
  const id = work.tmdbId || Number(work.tmdb?.match(/\/movie\/(\d+)/)?.[1]);
  if (!Number.isSafeInteger(id) || id < 1 || work.cast?.some((actor) => actor.avatar)) return;
  try {
    const response = await fetch(`/api/movie/${id}/cast`);
    if (!response.ok) return;
    const cast = await response.json();
    if (dialog.open && state.activeWork === work && Array.isArray(cast) && cast.length) {
      renderModalCast(cast, work);
    }
  } catch {
    // Keep the locally available cast if TMDB is unavailable.
  }
}

export function renderDetailPlatform(work, target) {
  target.replaceChildren();
  if (work.logos?.length) {
    for (const logo of work.logos) target.append(logo.cloneNode(true));
  } else if (work.platforms) {
    target.textContent = work.platforms;
  }
  target.hidden = !target.hasChildNodes();
}

export function renderDramaHeaderText(work, meta, sub) {
  meta.textContent = [work.season ? `第 ${work.season} 季` : '', work.totalEp > 0 ? `共 ${work.totalEp} 集` : ''].filter(Boolean).join(' · ') || '剧集排期';
  const episodeNote = [work.episodes ? `第 ${work.episodes} 集` : '', work.releaseNote].filter(Boolean).join(' · ');
  sub.textContent = [work.rating ? `TMDB ${work.rating}` : '', episodeNote || work.state, work.genres].filter(Boolean).join(' · ');
  meta.hidden = false;
  sub.hidden = !sub.textContent;
}

export function renderDetailOverview(overview, toggle, text) {
  overview.classList.remove('is-expanded');
  overview.textContent = text;
  overview.hidden = !text;
  toggle.textContent = '展开 ▾';
  toggle.hidden = true;
  if (text) {
    requestAnimationFrame(() => {
      toggle.hidden = overview.scrollHeight <= overview.clientHeight + 2;
    });
  }
}

export function openModalWithWork(work, card) {
  if (!dialog || !dialog.showModal) return;
  state.activeCard = card || (work.key ? document.querySelector(`.card[data-key="${CSS.escape(work.key)}"]`) : null);
  state.activeWork = work;
  const isDrama = work.kind === 'drama';

  dialog.classList.add('detail-dialog--drama');
  modalDone.hidden = false;
  modalFooterActions.prepend(modalActions);

  modalPoster.replaceChildren();
  if (work.poster) {
    const img = document.createElement('img');
    img.src = work.poster;
    img.alt = '';
    modalPoster.append(img);
  }

  modalBadges.replaceChildren();

  renderDetailPlatform(work, modalPlatform);
  modalPlatform.classList.toggle('movie-platform-logos', !isDrama && work.logos?.length > 1);

  modalTitle.textContent = work.title;
  if (modalCopyFull) modalCopyFull.hidden = !work.title;
  let extraText = '';
  if (isDrama) {
    renderDramaHeaderText(work, modalMeta, modalSub);
    extraText = work.source ? `排期补充来源：${work.source}` : '';
    modalOpen.textContent = '分集排期';
  } else {
    modalMeta.textContent = work.info || (work.date ? `档期 · ${work.date}` : '电影排期');
    modalSub.textContent = [work.rating ? `TMDB ${work.rating}` : '', work.date ? `日期 ${work.date}` : '', work.year, work.genres].filter(Boolean).join(' · ');
    modalOpen.textContent = '详情';
  }

  modalSub.hidden = !modalSub.textContent;
  renderDetailOverview(modalHeadOverview, modalOverviewToggle, work.overview || '');
  modalOverview.textContent = '';
  modalOverview.hidden = true;

  renderModalCast(work.cast || [], work);

  const hasSchedule = isDrama ? renderModalSchedule(work) : false;
  if (!isDrama && modalSchedule) {
    modalSchedule.replaceChildren();
    modalSchedule.hidden = true;
  }
  if (extraText) {
    modalExtra.textContent = extraText;
    modalExtra.hidden = false;
  } else {
    modalExtra.textContent = '';
    modalExtra.hidden = true;
  }
  const hasMPBar = syncModalMPControls(work);
  if (modalContent) {
    modalContent.hidden = !hasMPBar && !hasSchedule && !extraText;
  }

  syncModalFollowButton(work.followed);

  if (work.page) {
    modalOpen.href = work.page;
    modalOpen.hidden = false;
  } else {
    modalOpen.hidden = true;
  }

  if (work.tmdb && work.tmdb !== work.page) {
    modalTmdb.href = work.tmdb;
    modalTmdb.hidden = false;
  } else {
    modalTmdb.hidden = true;
  }

  if (modalEmbyOpen) {
    const playURL = work.embyInLibrary ? buildEmbyPlayURL(work.embyItemId) : '';
    if (playURL) {
      modalEmbyOpen.href = playURL;
      modalEmbyOpen.hidden = false;
    } else {
      modalEmbyOpen.hidden = true;
    }
  }

  if (modalTvPan) {
    let panURL = '';
    if (isDrama) {
      panURL = buildTVPanURL(work.tmdbId, work.title);
    } else if (work.panSearchHref) {
      panURL = work.panSearchHref;
    } else if (Number(work.tmdbId) > 0) {
      panURL = `https://re0.me/tmdb/movie/${Number(work.tmdbId)}`;
    } else if (work.title) {
      panURL = `https://re0.me/search?keyword=${encodeURIComponent(work.title)}`;
    }
    if (panURL) {
      modalTvPan.href = panURL;
      modalTvPan.hidden = false;
    } else {
      modalTvPan.hidden = true;
    }
  }

  if (modalDouban) {
    if (work.title) {
      modalDouban.href = 'https://search.douban.com/movie/subject_search?search_text=' + encodeURIComponent(work.title);
      modalDouban.hidden = false;
    } else {
      modalDouban.hidden = true;
    }
  }

  dialog.showModal();
  modalScroll.scrollTop = 0;
  modalCast.scrollLeft = 0;
  syncModalCastFade(modalCast);
  modalTitle.focus({preventScroll: true});
  if (!isDrama) void loadModalMovieCast(work);
  void actions.loadMovieCollectionBanner(work);
}

document.addEventListener('click', (e) => {
  const panLink = e.target.closest('a.film-reference[data-pan-title]');
  if (!panLink) return;
  const title = panLink.dataset.panTitle || '';
  if (title) {
    navigator.clipboard?.writeText(title).catch(() => {});
    showToast(`已复制「${title}」并打开搜盘`);
  }
});

for (const [overview, toggle] of [[modalHeadOverview, modalOverviewToggle], [mpModalOverview, mpModalOverviewToggle]]) {
  toggle?.addEventListener('click', () => {
    const expanded = overview.classList.toggle('is-expanded');
    toggle.textContent = expanded ? '收起 ▴' : '展开 ▾';
  });
}


export function openActorModal(url) {
  if (!url) return false;
  if (actorModal && actorModalFrame && window.matchMedia('(min-width: 900px) and (hover: hover)').matches) {
    if (actorModalLoading) actorModalLoading.hidden = false;
    actorModalFrame.src = url;
    actorModal.showModal();
    return true;
  }
  location.href = url;
  return true;
}

if (actorModal) {
  function closeActorModal() {
    if (!actorModal.open || actorModal.classList.contains('is-closing')) return;
    actorModal.classList.add('is-closing');
    const animation = actorModal.getAnimations?.().find((item) => item.animationName === 'actor-modal-exit');
    const finish = () => actorModal.close();
    if (animation) animation.finished.then(finish, finish);
    else finish();
  }

  function openCastMember(e) {
    const link = e.target.closest('.dialog-cast-link');
    if (!link || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey ||
      !window.matchMedia('(min-width: 900px) and (hover: hover)').matches) return;
    e.preventDefault();
    actorModalLoading.hidden = false;
    actorModalFrame.src = link.href;
    actorModal.showModal();
  }
  for (const list of [modalCast, mpModalCast]) {
    list.addEventListener('click', openCastMember);
    list.addEventListener('scroll', () => syncModalCastFade(list), {passive: true});
  }
  window.addEventListener('resize', () => {
    syncModalCastFade(modalCast);
    syncModalCastFade(mpModalCast);
  });
  actorModalClose.addEventListener('click', closeActorModal);
  actorModal.addEventListener('click', (e) => {
    if (e.target === actorModal) closeActorModal();
  });
  actorModal.addEventListener('cancel', (e) => {
    e.preventDefault();
    closeActorModal();
  });
  actorModal.addEventListener('close', () => {
    actorModal.classList.remove('is-closing');
    actorModalFrame.classList.remove('is-ready');
    actorModalFrame.removeAttribute('src');
    actorModalLoading.hidden = true;
  });
  function revealActorContent() {
    const content = actorModalFrame.contentDocument;
    if (!actorModal.open || !content || content.URL === 'about:blank' ||
      actorModalFrame.classList.contains('is-ready')) return;
    actorModalFrame.classList.add('is-ready');
    content.addEventListener('keydown', (e) => {
      if (e.key !== 'Escape' || !actorModal.open) return;
      e.preventDefault();
      closeActorModal();
    });
  }

  actorModalFrame.addEventListener('actor-ready', revealActorContent);
  actorModalFrame.addEventListener('load', revealActorContent);
  actorModalFrame.addEventListener('actor-episode-search', (event) => {
    if (!actorModal.open) return;
    const {work, season, episode} = event.detail || {};
    if (actions.openWorkEpisodeSearch(work, season, episode)) event.preventDefault();
  });
}

if (dialog) {
  modalClose?.addEventListener('click', () => dialog.close());
  modalDone?.addEventListener('click', () => dialog.close());
  dialog.addEventListener('close', () => { modalToast.hidden = true; });
  dialog.addEventListener('click', (e) => {
    if (e.target === dialog) dialog.close();
  });
  modalCopyFull?.addEventListener('click', () => {
    if (state.activeWork?.title) void copyText(state.activeWork.title);
  });

  modalFollow?.addEventListener('click', async () => {
    if (!state.activeWork) return;
    const key = state.activeWork.key;
    const title = state.activeWork.title || '';
    const next = !state.activeWork.followed;
    try {
      await savePref(key, next ? 'follow' : 'clear', title);
      state.activeWork.followed = next;
      syncModalFollowButton(next);
      syncCardBadges(state.activeCard, {followed: next, airedMax: state.activeWork.airedMax});
      state.syncFollowToggle();
      state.applyFilter();
      showToast(next ? `已加入追更：${title}` : `已取消追更：${title}`);
      if (new URLSearchParams(location.search).get('view') === 'following') {
        setTimeout(() => void actions.navigateTo(location.href, false), 300);
      }
    } catch {
      showToast('保存追更状态失败');
    }
  });

  modalHide?.addEventListener('click', async () => {
    if (!state.activeWork) return;
    const key = state.activeWork.key;
    const title = state.activeWork.title || '';
    const confirmed = await confirmAction({
      title: '确认隐藏此作品？',
      message: `隐藏后《${title}》将不再显示在排期列表中，可随时在页底「已隐藏记录」中恢复。`,
      confirmText: '确认隐藏',
      danger: true,
    });
    if (!confirmed) return;
    try {
      const data = await savePref(key, 'hide', title);
      if (state.activeCard) {
        state.activeCard.dataset.removed = '1';
        state.activeCard.dataset.followed = '';
      }
      state.syncFollowToggle();
      state.applyFilter();
      actions.renderHiddenDrawer(data.hidden || []);
      dialog.close();
      showToast(`已隐藏《${title}》，可在页底恢复`);
    } catch {
      showToast('隐藏操作失败');
    }
  });

  modalMpAction?.addEventListener('click', () => {
    if (!state.activeWork || !(state.activeWork.tmdbId > 0)) return;
    actions.openMPPreSubModal(state.activeWork, state.activeCard);
  });
}
