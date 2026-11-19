function replaceBrokenPoster(img) {
  if (img.dataset.fallback) {
    const fallback = img.dataset.fallback;
    delete img.dataset.fallback;
    img.src = fallback;
  } else {
    img.remove();
  }
}

for (const img of document.querySelectorAll('.poster img')) {
  img.addEventListener('error', () => replaceBrokenPoster(img));
  if (img.complete && img.naturalWidth === 0) replaceBrokenPoster(img);
}

const dateStrip = document.querySelector('.calendar-strip');
const selectedDate = dateStrip?.querySelector('[aria-current="date"]');
if (selectedDate) {
  dateStrip.scrollLeft = selectedDate.getBoundingClientRect().left - dateStrip.getBoundingClientRect().left
    - (dateStrip.clientWidth - selectedDate.offsetWidth) / 2;
}
