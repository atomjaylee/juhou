function replaceBrokenPoster(img) {
  if (img.dataset.fallback) {
    const fallback = img.dataset.fallback;
    delete img.dataset.fallback;
    img.src = fallback;
  } else {
    img.remove();
  }
}

for (const img of document.querySelectorAll('.poster img, .feature-art img, .card-picture > img')) {
  img.addEventListener('error', () => replaceBrokenPoster(img));
  if (img.complete && img.naturalWidth === 0) replaceBrokenPoster(img);
}
