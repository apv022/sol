# Sol kit: patterns

Ready-made components that started in Ares and are now part of the kit, so apps don't rebuild
them. They are plain HTML with kit classes from `kit.css`, plus a small helper from `kit.js` where
something needs behaviour. No framework, no build step, nothing from a CDN. Everything is styled
through tokens (`TOKENS.md`), so a theme restyles these too.

See them working, with their code, at `/kit/patterns.html` (the daemon serves the kit to every
app), or open `ui/kit/patterns.html` through any static server.

Nothing here is about music. A now bar works for playback, an upload, a call or a timer. Media
tiles and rows work for files, photos, apps or people. The art colour works for any picture.

| Pattern | Use it for | Classes | Helper |
|---|---|---|---|
| Settings rows | any setting | `sol-list.prefs`, `.pref-text`, `button[data-item]`, `.pref-range` | `bindChoice()`, `bindRange()` |
| Option menu | picking one of a few values | (generated) `.choice-menu` | `choose()` |
| Slider | progress, volume, any range | `input[type=range].slider` | `bindRange()` |
| Icon toggles | like, shuffle, mute, pin | `.icon-toggle[aria-pressed]`, `[data-fill-on]`, `.icon-mark`, `.icon-count`, `.icon-btn.round` | |
| Transport | play/pause with previous and next | `.transport`, `.transport-main` | |
| Tool tiles | a few quick settings | `.tool-tiles`, `.tool-tile[aria-pressed]`, `[data-active]` | `choose()` |
| Tiles and shelves | browsing things with pictures | `.media-shelf`, `.media-scroller`, `.media-grid`, `.media-tile`, `.media-art`, `.media-play` | |
| Media rows | lists of things with pictures | `.media-list`, `.media-row`, `.media-row-main`, `.media-text`, `[aria-current]`, `[data-unavailable]` | |
| Art colour | colouring a view from its picture | `.art-hero`, `--art`, `--art-deep` | `artColor()`, `setArtColor()` |
| Search and tabs | finding and filtering | `input[type=search].pill`, `.chips.large`, `.chips.bleed`, `.eyebrow` | |
| Now bar | what is happening now | `.now-bar`, `.now-lead`, `.now-center`, `.now-trail`, `.now-progress`, `[data-mini]` | `swipeable()` |
| Aside | a second view beside the page | `aside[slot=aside]`, `.aside-head`, `[data-aside]` on the shell | |
| Immersive view | one thing, full screen | `dialog.immersive` and its parts | `swipeable()` |

Rules that come with them: text goes in with `textContent`, never markup; pictures are
same-origin, `blob:` or `data:` URLs; no inline `style=` attributes (the UI origins' CSP forbids
them; `element.style.setProperty()` is fine).

## Settings rows

Every setting is one row in a grouped list, with its control at the end. Don't make a row of
plain text buttons, one per value: a handful of values is a choice row, two or three short ones
are a segmented control, on/off is a switch, a range is a slider.

```html
<div class="group-title">Playback</div>
<sol-list class="prefs">
  <label data-item><span class="pref-text"><span class="row-title">Play the next one automatically</span></span><input type="checkbox" role="switch" checked></label>
  <label data-item><span class="pref-text"><span class="row-title">Continue with similar</span><span class="row-sub">A second line that wraps.</span></span><input type="checkbox" role="switch"></label>
  <button data-item type="button" id="pref-speed"><span class="pref-text"><span class="row-title">Playback speed</span></span></button>
  <div data-item class="pref-range"><span class="pref-text"><span class="row-title">Volume</span></span><output>70%</output><input class="slider" type="range" min="0" max="100" value="70" aria-label="Volume"></div>
  <div data-item><span class="pref-text"><span class="row-title">Run as</span></span><div class="segmented" role="group" aria-label="Run as"><button type="button" aria-pressed="true">Listener</button><button type="button" aria-pressed="false">Creator</button></div></div>
</sol-list>
```

```js
import { bindChoice, bindRange } from '/kit/kit.js';
const speed = bindChoice(document.getElementById('pref-speed'), {
  value: 1,
  options: [0.5, 1, 1.5, 2].map((v) => ({ value: v, label: v === 1 ? 'Normal' : v + '×', short: v + '×' })),
  onChange: (v) => { audio.playbackRate = v; },
});
speed.set(1.5);   // update from code, without onChange
```

`bindChoice(row, {title, options, value, onChange})` adds the chevron and a `.row-value` that shows
the current option's `short` (or `label`), and opens `choose()` on click. The title defaults to
the row's `.row-title`. Options may carry a `hint` (a second line in the menu) and `disabled`.

## Option menu

`choose(anchor, {title, value, options})` shows a checkmark menu next to `anchor` (a bottom sheet
on phones) and resolves with the picked value, or `null` when dismissed. The current value is
checked and focused; arrow keys, Home, End, Enter and Esc work.

```js
import { choose } from '/kit/kit.js';
const v = await choose(button, { title: 'Sleep timer', value: current, options: [
  { value: 0, label: 'Off' }, { value: 15, label: '15 minutes' },
  { value: 'end', label: 'End of track', hint: 'Stops when this one finishes' }] });
if (v !== null) current = v;
```

## Slider

```html
<input class="slider" type="range" min="0" max="1000" value="0" aria-label="Seek">
```

`bindRange(input)` keeps the filled part of the track (`--fill`) in step and returns a function to
call after setting `input.value` from code. Recolour with `--slider-fill`, `--slider-track` and
`--slider-thumb`.

## Icon toggles, transport and tool tiles

```html
<button class="icon-toggle" type="button" data-fill-on aria-pressed="false" aria-label="Like"><sol-icon name="heart"></sol-icon></button>
<button class="icon-toggle" type="button" aria-pressed="true" aria-label="Repeat one"><sol-icon name="repeat"></sol-icon><span class="icon-mark">1</span></button>
<button class="icon-btn round ghost" type="button" aria-label="Up next, 3"><sol-icon name="queue"></sol-icon><span class="icon-count">3</span></button>

<div class="transport">
  <button type="button" aria-label="Previous"><sol-icon name="skip-back"></sol-icon></button>
  <button class="transport-main" type="button" aria-label="Play"><sol-icon name="play"></sol-icon></button>
  <button type="button" aria-label="Next"><sol-icon name="skip-forward"></sol-icon></button>
</div>

<div class="tool-tiles" role="group" aria-label="Quick settings">
  <button class="tool-tile" type="button" aria-pressed="false"><sol-icon name="queue"></sol-icon><span>Up next</span></button>
  <button class="tool-tile" type="button"><sol-icon name="timer"></sol-icon><span>Sleep</span></button>
</div>
```

A toggle shows a dot under its icon when `aria-pressed="true"`; with `data-fill-on` it fills its
outline icon instead. An `.icon-count` with no text hides itself. A tool tile is pressed with
`aria-pressed="true"` (a view it toggles) or marked `data-active` (a setting that is running, like
a sleep timer); a tile that opens a choice shows the current value as its label.

New icons for these: `skip-forward`, `skip-back`, `shuffle`, `repeat`, `heart`, `queue`,
`lyrics`, `radio`, `gauge`, `timer`, `expand`.

## Tiles and shelves

```html
<div class="media-shelf">
  <div class="media-shelf-head"><h2>Listen again</h2><button class="plain" type="button">See all</button></div>
  <div class="media-scroller"><!-- tiles --></div>   <!-- or .media-grid for a wrapping grid -->
</div>

<template id="tile-tpl">
  <div class="media-tile">
    <button class="media-tile-main" type="button">
      <span class="media-art fill"><img alt=""><span class="media-play"><sol-icon name="play"></sol-icon></span></span>
      <span class="row-title"></span><span class="row-sub"></span>
    </button>
    <button class="icon-btn round media-tile-more" type="button" aria-label="More"><sol-icon name="more"></sol-icon></button>
  </div>
</template>
```

```js
const tile = document.getElementById('tile-tpl').content.firstElementChild.cloneNode(true);
tile.querySelector('img').src = item.art;
tile.querySelector('.row-title').textContent = item.title;
tile.querySelector('.row-sub').textContent = item.subtitle;
shelf.append(tile);
```

`--tile-w` sets the scroller's tile width (168px, 138px on phones); `--tile-min` the grid's minimum
column. `.media-art` is any picture box: `--size` sets it, `.round` makes it a circle, `.fill`
makes it fill its column. Put a `sol-icon` in it as the placeholder.

## Media rows

```html
<div class="media-list">
  <div class="media-row" aria-current="true">
    <button class="media-row-main" type="button">
      <span class="media-num">1</span>
      <span class="media-art"><img alt=""></span>
      <span class="media-text"><span class="row-title">Saltwater Static</span><span class="row-sub">Glass Harbor</span></span>
    </button>
    <span class="badge ok">On host</span>
    <span class="media-meta wide">3:07</span>
    <button class="ghost icon-btn round" type="button" aria-label="More"><sol-icon name="more"></sol-icon></button>
  </div>
  <div class="media-row" data-unavailable> … <span class="badge warn">Offline</span> … </div>
</div>
```

`aria-current="true"` marks what is playing or open. `data-unavailable` dims something that can't
be used right now and keeps it listed; say why in a badge. `.media-meta.wide` hides on phones.

## Art colour

```js
import { artColor, setArtColor } from '/kit/kit.js';
setArtColor(await artColor(item.art));   // sets --art and --art-deep on <html>
setArtColor([200, 80, 40], heroElement);  // or on one element
setArtColor(null);                        // back to the theme's default
```

`artColor(src)` resolves `[r, g, b]` (weighted toward saturated pixels, capped in lightness so
white text stays readable) or `null` when the picture can't be read. `--art` and `--art-deep` are
RGB triplets: use them as `rgb(var(--art) / .5)`. The now bar, the phone mini bar, the immersive
view and `.art-hero` follow them.

```html
<div class="art-hero">
  <span class="media-art round"><img alt=""></span>
  <div><p class="eyebrow">Artist</p><h1>Glass Harbor</h1><p class="muted">…</p></div>
</div>
```

## Search and tabs

```html
<input class="pill" type="search" placeholder="Artists, tracks, credits" aria-label="Search">
<div class="chips large bleed" role="group" aria-label="Show">
  <button type="button" aria-pressed="true">All</button>
  <button type="button" aria-pressed="false">Tracks</button>
</div>
```

`.chips.bleed` runs to the screen edge on phones, so the row reads as one you can scroll.

## Now bar

What is happening now, docked at the bottom. On wide screens it is a full-width bar in three parts;
on phones it floats above the tab bar as a mini bar coloured from the art, with a thin progress
line, and keeps only `.now-lead` and the controls marked `data-mini`. Put it inside
`<sol-app-shell>` and set `data-now-bar` on the shell while it shows, so content and the sidebar
stop above it.

```html
<sol-app-shell heading="Ares" data-now-bar>
  <nav slot="nav">…</nav>
  <main>…</main>
  <footer class="now-bar" aria-label="Now playing">
    <div class="now-progress" aria-hidden="true"><span></span></div>
    <div class="now-lead">
      <button class="media-art" type="button" aria-label="Open the player"><img alt=""></button>
      <div class="now-text"><span class="row-title">Saltwater Static</span><span class="row-sub">Glass Harbor</span></div>
      <button class="icon-toggle" type="button" data-fill-on aria-pressed="false" aria-label="Like"><sol-icon name="heart"></sol-icon></button>
    </div>
    <div class="now-center">
      <div class="transport">
        <button type="button" aria-label="Previous"><sol-icon name="skip-back"></sol-icon></button>
        <button class="transport-main" type="button" aria-label="Play" data-mini><sol-icon name="play"></sol-icon></button>
        <button type="button" aria-label="Next" data-mini><sol-icon name="skip-forward"></sol-icon></button>
      </div>
      <div class="now-seek"><span class="now-time">0:00</span><input class="slider" type="range" min="0" max="1000" value="0" aria-label="Seek"><span class="now-time">3:07</span></div>
    </div>
    <div class="now-trail"><button class="ghost" type="button" aria-label="Up next"><sol-icon name="queue"></sol-icon><span class="icon-count"></span></button></div>
  </footer>
</sol-app-shell>
```

```js
import { bindRange, swipeable } from '/kit/kit.js';
const seek = bar.querySelector('.slider'), fill = bindRange(seek);
audio.addEventListener('timeupdate', () => {
  seek.value = String(Math.round(audio.currentTime / audio.duration * 1000)); fill();
  bar.style.setProperty('--progress', (audio.currentTime / audio.duration * 100) + '%');
});
swipeable(bar.querySelector('.now-lead'), { onLeft: next, onRight: previous,
  onTap: () => { if (matchMedia('(max-width: 760px)').matches) immersive.showModal(); } });
```

Outside `<sol-app-shell>`, give your own content bottom padding of `var(--now-bar-h)` (desktop)
or `calc(var(--tab-h) + var(--mini-bar-h) + var(--safe-bottom))` (phone). Add `.no-tabs` to a
now bar that is a direct child of `<body>` in an app with no tab bar.

## Aside

A second view beside the page on wide screens: a queue, details, comments, lyrics. Set
`data-aside` on the shell to show it; main and the toolbar make room. It is hidden on phones; use
an immersive view or a sheet there.

```html
<aside slot="aside" aria-label="Up next">
  <div class="aside-head">
    <div class="segmented" role="group" aria-label="Panel"><button type="button" aria-pressed="true">Up next</button><button type="button" aria-pressed="false">Lyrics</button></div>
    <button class="ghost icon-btn round" type="button" aria-label="Close panel"><sol-icon name="close"></sol-icon></button>
  </div>
  <div class="media-list">…</div>
</aside>
```

## Immersive view

One thing, full screen, coloured from its art: art first, then title, a slider, the transport and
tool tiles. On screens 1000px and wider the art sits left and the controls right.
`.immersive-panel` takes the art's place for lyrics, Up next or details.

```html
<dialog class="immersive" aria-label="Now playing">
  <div class="immersive-inner">
    <header class="immersive-head">
      <button type="button" aria-label="Close"><sol-icon name="chevron-down"></sol-icon></button>
      <div class="immersive-caption"><small>Playing from</small><span>Liked</span></div>
      <button type="button" aria-label="More"><sol-icon name="more"></sol-icon></button>
    </header>
    <div class="immersive-main">
      <div class="immersive-stage">
        <div class="media-art immersive-art"><img alt=""></div>
        <div class="immersive-panel" hidden>…</div>
      </div>
      <div class="immersive-meta">
        <div class="immersive-titles"><h2>Saltwater Static</h2><p>Glass Harbor</p></div>
        <button class="icon-toggle" type="button" data-fill-on aria-pressed="false" aria-label="Like"><sol-icon name="heart"></sol-icon></button>
      </div>
      <div class="immersive-seek"><input class="slider" type="range" min="0" max="1000" value="0" aria-label="Seek"><div class="immersive-times"><span>0:00</span><span>3:07</span></div></div>
      <div class="transport">…</div>
      <div class="tool-tiles" role="group" aria-label="Player tools">…</div>
    </div>
  </div>
</dialog>
```

```js
immersive.showModal();
swipeable(immersive.querySelector('.immersive-stage'), { onDown: () => immersive.close() });
```

## Swipes

`swipeable(el, {onLeft, onRight, onDown, onTap, follow})` handles touch, pen and mouse swipes with
pointer events. The element (or `follow`) moves with the finger and springs back. A press that
starts on a button or field keeps its own behaviour unless the button has `data-swipe-through`.
Returns an unbind function.
