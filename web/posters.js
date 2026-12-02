function finishPoster(img) {
  img.closest('.card-picture')?.classList.remove('is-loading');
}

function replaceBrokenPoster(img) {
  if (img.dataset.fallback) {
    const fallback = img.dataset.fallback;
    delete img.dataset.fallback;
    img.src = fallback;
  } else {
    finishPoster(img);
    img.remove();
  }
}

window.initPosters = function initPosters(root = document) {
  for (const img of root.querySelectorAll('.feature-art img, .card-picture > img')) {
    if (img.dataset.posterBound === '1') continue;
    img.dataset.posterBound = '1';
    img.addEventListener('load', () => finishPoster(img));
    img.addEventListener('error', () => replaceBrokenPoster(img));
    if (img.complete) {
      if (img.naturalWidth === 0) replaceBrokenPoster(img);
      else finishPoster(img);
    }
  }
};

window.initPosters(document);
