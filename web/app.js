import {actions, hasOpenModal} from './js/state.js';
import {initPage, navigateTo, renderHiddenDrawer} from './js/page.js';
import {
  openModalWithWork,
  openActorModal,
  renderModalCast,
  renderDetailPlatform,
  renderDramaHeaderText,
  renderDetailOverview,
} from './js/detail-modal.js';
import {openMPModalWithWork, renderMPProgressCard} from './js/mp-workbench.js';
import {openMPPreSubModal} from './js/mp-presub.js';
import {openMPEpisodeSearchModal, openWorkEpisodeSearch} from './js/mp-ep-search.js';
import {initSettingsHandlers} from './js/settings.js';
import {openCmdPalette, openLinkedWork} from './js/cmd-palette.js';
import {initListsPage, openCollectionModal, loadMovieCollectionBanner} from './js/lists.js';
import './js/emby-banners.js';
import './js/emby-ribbons.js';
import './js/mp-audit.js';
import {registerPWA} from './js/pwa.js';

Object.assign(actions, {
  navigateTo,
  initPage,
  renderHiddenDrawer,
  openModalWithWork,
  openActorModal,
  openCollectionModal,
  loadMovieCollectionBanner,
  initListsPage,
  openMPModalWithWork,
  renderMPProgressCard,
  openMPPreSubModal,
  openMPEpisodeSearchModal,
  openWorkEpisodeSearch,
  openCmdPalette,
  renderModalCast,
  renderDetailPlatform,
  renderDramaHeaderText,
  renderDetailOverview,
});

const actorModal = document.getElementById('actor-modal');
const cmdDialog = document.getElementById('cmd-modal');

// Keyboard shortcuts: Cmd/Ctrl+K opens global search, "/" focuses local filter, Left/Right steps days, "T" jumps to today
document.addEventListener('keydown', (e) => {
  if (actorModal?.open) return;
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
    e.preventDefault();
    if (cmdDialog?.open) cmdDialog.close();
    else openCmdPalette();
    return;
  }
  if (e.metaKey || e.ctrlKey || e.altKey) return;
  if (hasOpenModal()) return;
  const tag = document.activeElement?.tagName;
  const typing = tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || document.activeElement?.isContentEditable;
  const searchInput = document.querySelector('[data-grid-search]');
  if (e.key === '/' && !typing && searchInput) {
    e.preventDefault();
    searchInput.focus();
    searchInput.select();
    return;
  }
  if (e.key === 'Escape' && typing && searchInput && document.activeElement === searchInput) {
    searchInput.value = '';
    searchInput.dispatchEvent(new Event('input'));
    searchInput.blur();
    return;
  }
  if (!typing && (e.key === 't' || e.key === 'T')) {
    const todayLink = document.querySelector('.today-link');
    if (todayLink) {
      e.preventDefault();
      void navigateTo(todayLink.href, true);
    }
    return;
  }
  if (!typing && (e.key === 'ArrowLeft' || e.key === 'ArrowRight')) {
    const strip = Array.from(document.querySelectorAll('.calendar-strip a'));
    const idx = strip.findIndex((a) => a.getAttribute('aria-current') === 'date');
    if (idx >= 0) {
      const next = strip[idx + (e.key === 'ArrowRight' ? 1 : -1)];
      if (next) {
        void navigateTo(next.href, true);
      } else {
        const edge = document.querySelector(e.key === 'ArrowRight' ? '[data-next-week]' : '[data-prev-week]');
        if (edge) void navigateTo(edge.href, true);
      }
    }
  }
});

initSettingsHandlers();
initPage();
void openLinkedWork();
registerPWA();
