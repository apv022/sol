// Home and setup only. Other Sol app origins own their own icons.
import { html } from '/sol.js';

export function solLogo(cls, color = 'currentColor') {
  return html`<svg xmlns="http://www.w3.org/2000/svg" class="${cls}" aria-hidden="true" focusable="false" width="256" height="256" viewBox="0 0 256 256">
    <circle cx="128" cy="128" r="82" fill="none" stroke="${color}" stroke-width="12"/>
    <circle cx="128" cy="128" r="16" fill="${color}"/>
  </svg>`;
}

// A favicon is a separate document and cannot inherit CSS variables.
// Only Sol's supported hex colours may enter the image.
export function syncFavicon(doc = document) {
  const link = doc.getElementById('sol-favicon');
  if (!link) return;
  const tint = doc.defaultView.getComputedStyle(doc.documentElement).getPropertyValue('--tint').trim();
  const color = /^#(?:[\da-f]{3,4}|[\da-f]{6}|[\da-f]{8})$/i.test(tint) ? tint.toUpperCase() : '#E8AF43';
  const href = 'data:image/svg+xml,' + encodeURIComponent(solLogo('', color));
  if (link.getAttribute('href') !== href) link.href = href;
}

export function watchFavicon() {
  syncFavicon();
  matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => syncFavicon());
}
