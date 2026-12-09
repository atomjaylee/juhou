export const state = {
  activeCard: null,
  activeWork: null,
  mpCurrentDetail: null,
  applyFilter: () => {},
  syncFollowToggle: () => {},
};

// Cross-module action registry populated during app bootstrap to avoid circular imports.
export const actions = {
  navigateTo: async () => {},
  initPage: () => {},
  renderHiddenDrawer: () => {},
  openModalWithWork: () => {},
  openMPModalWithWork: async () => {},
  renderMPProgressCard: () => {},
  openMPPreSubModal: () => {},
  openMPEpisodeSearchModal: () => {},
  openWorkEpisodeSearch: () => {},
  openActorModal: () => {},
  openCollectionModal: async () => {},
  loadMovieCollectionBanner: async () => {},
  initListsPage: () => {},
  openCmdPalette: () => {},
  renderModalCast: () => {},
  renderDetailPlatform: () => {},
  renderDramaHeaderText: () => {},
  renderDetailOverview: () => {},
};

const modalIds = [
  'confirm-modal',
  'mp-ep-search-modal',
  'mp-presub-modal',
  'actor-modal',
  'collection-modal',
  'banner-studio-modal',
  'ribbon-studio-modal',
  'mp-audit-modal',
  'detail-modal',
  'mp-detail-modal',
  'cmd-modal',
];

export function hasOpenModal({excludeCmd = false} = {}) {
  for (const id of modalIds) {
    if (excludeCmd && id === 'cmd-modal') continue;
    if (document.getElementById(id)?.open) return true;
  }
  return false;
}

export function closeAllModals({excludeCmd = false} = {}) {
  for (const id of modalIds) {
    if (excludeCmd && id === 'cmd-modal') continue;
    const el = document.getElementById(id);
    if (el?.open) el.close();
  }
}
