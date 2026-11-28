// Player: big buttons for a projector with a cursor instead of the native controls (no text fields), continues where the
// viewer stopped, reports the position (which also tells the importer and the downloader to wait) and previews the seek bar.
(function () {
  'use strict';
  var v = document.getElementById('v'), box = document.getElementById('pctl');
  if (!v || !box) return;
  var play = document.getElementById('p-play'), cur = document.getElementById('p-cur'), dur = document.getElementById('p-dur');
  var seek = document.getElementById('p-seek'), fill = document.getElementById('p-fill');
  v.removeAttribute('controls');
  box.hidden = false;

  function fmt(s) {
    if (!isFinite(s)) return '–:––';
    s = Math.floor(s);
    var h = Math.floor(s / 3600), m = Math.floor(s % 3600 / 60), r = s % 60;
    return (h ? h + ':' + (m < 10 ? '0' : '') : '') + m + ':' + (r < 10 ? '0' : '') + r;
  }
  function paint() {
    play.setAttribute('data-state', v.paused ? 'play' : 'pause');
    cur.textContent = fmt(v.currentTime);
    dur.textContent = fmt(v.duration);
    fill.style.width = (v.duration ? 100 * v.currentTime / v.duration : 0) + '%';
  }
  // the first play of a page that is not in full screen also enters it (a click is what the browser wants for that)
  function toggle() { if (v.paused) { if (wantFull && !fullEl()) enterFull(); var p = v.play(); if (p && p.catch) p.catch(function () {}); } else { v.pause(); } }
  function skip(d) { v.currentTime = Math.max(0, Math.min(v.duration || 0, v.currentTime + d)); }
  function fraction(ev) {
    var r = seek.getBoundingClientRect();
    return Math.max(0, Math.min(1, (ev.clientX - r.left) / r.width));
  }

  play.addEventListener('click', toggle);
  v.addEventListener('click', toggle);
  document.getElementById('p-back').addEventListener('click', function () { skip(-10); });
  document.getElementById('p-fwd').addEventListener('click', function () { skip(10); });
  seek.addEventListener('click', function (ev) { if (v.duration) v.currentTime = v.duration * fraction(ev); });
  ['play', 'pause', 'timeupdate', 'loadedmetadata', 'durationchange'].forEach(function (e) { v.addEventListener(e, paint); });
  document.addEventListener('keydown', function (ev) {
    if (ev.key === ' ' && document.activeElement && document.activeElement.tagName === 'BUTTON') return; // the focused button handles it
    if (ev.key === ' ' || ev.key === 'k') { ev.preventDefault(); toggle(); }
    else if (ev.key === 'ArrowLeft') { ev.preventDefault(); skip(-10); }
    else if (ev.key === 'ArrowRight') { ev.preventDefault(); skip(10); }
  });

  // volume: a mute button and a bar, remembered on this device; arrows up / down change it, M mutes
  var muteBtn = document.getElementById('p-mute'), volBar = document.getElementById('p-vol'), volFill = document.getElementById('p-vol-fill');
  function remember(vol, muted) { try { localStorage.setItem('videosat.volume', JSON.stringify({ v: vol, m: muted })); } catch (e) { /* private mode */ } }
  try {
    var saved = JSON.parse(localStorage.getItem('videosat.volume') || 'null');
    if (saved && typeof saved.v === 'number') { v.volume = Math.max(0, Math.min(1, saved.v)); v.muted = !!saved.m; }
  } catch (e) { /* no saved volume */ }
  function paintVolume() {
    var shown = v.muted ? 0 : v.volume;
    volFill.style.width = Math.round(shown * 100) + '%';
    volBar.setAttribute('aria-valuenow', Math.round(shown * 100));
    muteBtn.setAttribute('data-v', shown === 0 ? 'mute' : (shown < 0.5 ? 'low' : 'high'));
  }
  function setVolume(x) { v.muted = false; v.volume = Math.max(0, Math.min(1, x)); remember(v.volume, false); paintVolume(); }
  function toggleMute() { v.muted = !v.muted; if (!v.muted && v.volume === 0) v.volume = 0.5; remember(v.volume, v.muted); paintVolume(); }
  muteBtn.addEventListener('click', toggleMute);
  volBar.addEventListener('click', function (ev) {
    var r = volBar.getBoundingClientRect();
    setVolume((ev.clientX - r.left) / r.width);
  });
  v.addEventListener('volumechange', paintVolume);
  document.addEventListener('keydown', function (ev) {
    if (ev.key === 'ArrowUp') { ev.preventDefault(); setVolume((v.muted ? 0 : v.volume) + 0.1); }
    else if (ev.key === 'ArrowDown') { ev.preventDefault(); setVolume((v.muted ? 0 : v.volume) - 0.1); }
    else if (ev.key === 'm' || ev.key === 'M') { ev.preventDefault(); toggleMute(); }
  });
  paintVolume();

  // full screen: the whole player (video and controls), not only the video, so the buttons stay usable
  var holder = document.getElementById('player'), fullBtn = document.getElementById('p-full');
  var reqFull = holder && (holder.requestFullscreen || holder.webkitRequestFullscreen || holder.msRequestFullscreen);
  function fullEl() { return document.fullscreenElement || document.webkitFullscreenElement || null; }
  var wantFull = true, cameAuto = false;
  // a page that was opened by the Previous/Next button or by the end of the previous episode starts at once (the mark is fresh for 20 s)
  var autoKind = 'manual'; // how the page was reached: by itself (the end of an episode) or by the viewer (a button, the catalog)
  try {
    var mark = (sessionStorage.getItem('videosat.auto') || '0').split(':');
    cameAuto = parseInt(mark[0], 10) > 0 && Date.now() - parseInt(mark[0], 10) < 20000;
    if (mark[1] === 'auto') autoKind = 'auto';
    sessionStorage.removeItem('videosat.auto');
  } catch (e) { /* no storage */ }

  // how many episodes follow by themselves after the one the viewer started (kept on this device; the default is 5, 0 = off, -1 = no limit)
  var AUTO_KEY = 'videosat.autolimit', LEFT_KEY = 'videosat.autoleft', LIMITS = [0, 1, 3, 5, 10, -1], AUTO_DEFAULT = 5;
  function autoLimit() {
    try { var n = parseInt(localStorage.getItem(AUTO_KEY), 10); if (LIMITS.indexOf(n) >= 0) return n; } catch (e) { /* default */ }
    return AUTO_DEFAULT;
  }
  function leftGet() { try { var v = sessionStorage.getItem(LEFT_KEY); return v === null ? null : parseInt(v, 10); } catch (e) { return null; } }
  function leftSet(n) { try { sessionStorage.setItem(LEFT_KEY, String(n)); } catch (e) { /* no storage */ } }
  if (!cameAuto || autoKind === 'manual') leftSet(autoLimit()); // the viewer started it: the count begins again
  var autoBtn = document.getElementById('p-auto'), note = document.getElementById('p-note'), noteTimer = null;
  function autoLabel() {
    var lim = autoLimit(), left = leftGet();
    if (lim === 0) return 'Samo: vypnuto';
    if (lim < 0) return 'Samo: bez limitu';
    return 'Samo: ' + (left === null || left >= lim ? lim + '×' : 'ještě ' + left + ' z ' + lim);
  }
  function paintAuto() { if (autoBtn) autoBtn.textContent = autoLabel(); }
  function say(text) {
    if (!note) return;
    note.textContent = text; note.hidden = false;
    clearTimeout(noteTimer); noteTimer = setTimeout(function () { note.hidden = true; }, 7000);
  }
  if (autoBtn) {
    paintAuto();
    autoBtn.title = 'Kolik dílů se pustí samo za sebou po tom, který jsi spustil. Kliknutím změníš (vypnuto, 1, 3, 5, 10, bez limitu).';
    autoBtn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      var i = LIMITS.indexOf(autoLimit()), n = LIMITS[(i + 1) % LIMITS.length];
      try { localStorage.setItem(AUTO_KEY, String(n)); } catch (e) { /* not kept */ }
      leftSet(n); paintAuto();
    });
  }

  // go to another episode: in the same page, so the full screen stays; a page that is not a player (or an error) is opened the usual way.
  // kind: "auto" at the end of an episode (it counts against the limit), "manual" when the viewer chose it (the count begins again)
  function goAuto(href, kind) {
    try { sessionStorage.setItem('videosat.auto', Date.now() + ':' + kind); } catch (e) { /* no storage */ }
    if (kind === 'manual') leftSet(autoLimit());
    swap(href).catch(function () { window.location.href = href; });
  }
  function enterFull() {
    if (!reqFull || fullEl()) return;
    try { var p = reqFull.call(holder); if (p && p.catch) p.catch(function () {}); } catch (e) { /* refused */ }
  }
  function toggleFull() {
    if (fullEl()) {
      (document.exitFullscreen || document.webkitExitFullscreen || document.msExitFullscreen).call(document);
    } else if (reqFull) {
      var p = reqFull.call(holder);
      if (p && p.catch) p.catch(function () {});
    }
  }
  // in full screen the controls and the cursor hide after a few seconds of quiet while the video plays, and return on any movement
  var IDLE_MS = 3000, idleTimer = null;
  function wake() {
    holder.classList.remove('idle');
    clearTimeout(idleTimer);
    if (fullEl() && !v.paused) idleTimer = setTimeout(function () { if (fullEl() && !v.paused) holder.classList.add('idle'); }, IDLE_MS);
  }
  ['mousemove', 'mousedown', 'touchstart', 'keydown', 'wheel'].forEach(function (e) { holder.addEventListener(e, wake, { passive: true }); });
  document.addEventListener('keydown', wake);
  v.addEventListener('play', wake);
  v.addEventListener('pause', wake); // paused: the controls stay visible

  if (fullBtn && reqFull) {
    fullBtn.hidden = false;
    fullBtn.setAttribute('data-state', 'enter');
    fullBtn.addEventListener('click', toggleFull);
    v.addEventListener('dblclick', toggleFull);
    // full screen is always the way to play: every play (a click on it) enters it, leaving it is not remembered
    ['fullscreenchange', 'webkitfullscreenchange'].forEach(function (e) {
      document.addEventListener(e, function () {
        var on = !!fullEl();
        holder.classList.toggle('is-full', on);
        fullBtn.setAttribute('data-state', on ? 'exit' : 'enter');
        fullBtn.setAttribute('aria-label', on ? 'Zmenšit' : 'Na celou obrazovku');
        fullBtn.title = on ? 'Zmenšit (Esc nebo F)' : 'Na celou obrazovku (F)';
        var sb = document.getElementById('p-start');
        if (sb && on) sb.hidden = true;
        wake();
      });
    });
    document.addEventListener('keydown', function (ev) { if (ev.key === 'f' || ev.key === 'F') { ev.preventDefault(); toggleFull(); } });
  }

  // Start. A page opened from the catalog has no click of its own, so the browser refuses full screen; the first click on the
  // player's ▶ (or the big button on the video) then does both at once: starts the video and enters full screen.
  // The episode that follows by itself plays at once (only full screen waits for a click), so the viewer is not stopped between episodes.
  var startBtn = document.getElementById('p-start');
  function tryPlay() { var p = v.play(); if (p && p.catch) p.catch(function () {}); }
  function hideStart() { if (startBtn) startBtn.hidden = true; }
  if (!reqFull || !wantFull) {
    tryPlay();
  } else if (cameAuto) {
    tryPlay();
    try { var first = reqFull.call(holder); if (first && first.catch) first.catch(function () {}); } catch (e) { /* needs a click */ }
    if (startBtn) { startBtn.setAttribute('data-mode', 'full'); startBtn.hidden = !!fullEl(); }
    var once = function (ev) {
      ['click', 'touchend'].forEach(function (e) { holder.removeEventListener(e, once, true); });
      document.removeEventListener('keydown', once, true);
      ev.stopPropagation(); ev.preventDefault(); // this first click or key only enters full screen, it does not also pause the video
      enterFull();
    };
    if (!fullEl()) { // already in full screen (the click on the play button of the catalog did it): nothing to wait for
      ['click', 'touchend'].forEach(function (e) { holder.addEventListener(e, once, true); });
      document.addEventListener('keydown', once, true);
    }
  } else if (startBtn) {
    startBtn.setAttribute('data-mode', 'play');
    startBtn.hidden = false;
  }
  if (startBtn) startBtn.addEventListener('click', function (ev) { ev.stopPropagation(); enterFull(); tryPlay(); hideStart(); });
  v.addEventListener('play', function () { if (startBtn && startBtn.getAttribute('data-mode') === 'play') hideStart(); });

  // continue where the viewer stopped
  var start = 0, restart = null;
  function setupStart() {
    start = parseInt(v.getAttribute('data-start') || '0', 10); restart = document.getElementById('p-restart');
    if (start > 0) {
      v.addEventListener('loadedmetadata', function () {
        if (v.duration && start < v.duration * 0.95) v.currentTime = start;
      }, { once: true });
      if (restart) restart.addEventListener('click', function () { v.currentTime = 0; restart.hidden = true; });
    }
  }
  setupStart();

  // report the position every 15 s while playing, and once on pause, end and leaving the page
  var pos = v.getAttribute('data-pos');
  // the net time of playing of this video (the pauses and the jumps do not count); the server counts the viewing as a play after enough of it
  var played = 0, lastT = null, counted = false;
  v.addEventListener('timeupdate', function () {
    if (v.paused || v.seeking) { lastT = null; return; }
    var t = v.currentTime;
    if (lastT !== null && t - lastT > 0 && t - lastT < 2) played += t - lastT;
    lastT = t;
  });
  ['pause', 'seeking', 'waiting'].forEach(function (e) { v.addEventListener(e, function () { lastT = null; }); });
  function report() {
    if (!pos || !v.duration) return;
    var body = 's=' + Math.floor(v.currentTime) + '&d=' + Math.floor(v.duration) + '&p=' + Math.floor(played);
    if (!counted && played >= Math.min(300, Math.floor(v.duration / 2))) { body += '&c=1'; counted = true; } // the first report that is enough
    try {
      if (navigator.sendBeacon) { navigator.sendBeacon(pos, new Blob([body], { type: 'application/x-www-form-urlencoded' })); return; }
    } catch (e) { /* falls back to fetch */ }
    fetch(pos, { method: 'POST', headers: { 'Content-Type': 'application/x-www-form-urlencoded' }, body: body, keepalive: true }).catch(function () {});
  }
  var timer = null;
  v.addEventListener('play', function () { if (!timer) timer = setInterval(report, 15000); report(); });
  v.addEventListener('pause', function () { clearInterval(timer); timer = null; report(); });
  v.addEventListener('ended', function () {
    clearInterval(timer); timer = null; report();
    var next = v.getAttribute('data-next');
    if (!next) return;
    var lim = autoLimit(), left = leftGet();
    if (left === null) left = lim;
    if (lim < 0 || left > 0) { // the next episode follows by itself
      if (lim > 0) leftSet(left - 1);
      goAuto(next, 'auto');
    } else {
      say(lim === 0 ? 'Automatické přehrávání je vypnuté. Další díl spustíš tlačítkem Další.' : 'Samo se pustil' + (lim === 1 ? ' ' : 'y ') + lim + (lim === 1 ? ' díl' : lim < 5 ? ' díly' : ' dílů') + ', dál už ne. Další díl spustíš tlačítkem Další.');
    }
  });
  window.addEventListener('pagehide', report);

  // the next or previous episode without leaving the page (leaving it would end the full screen)
  function swap(href) {
    report();
    return fetch(href, { credentials: 'same-origin', headers: { 'Accept': 'text/html' } }).then(function (r) {
      var u = new URL(r.url, window.location.href);
      if (!r.ok || u.origin !== window.location.origin || u.pathname !== '/watch') throw new Error('not a player page');
      return r.text().then(function (html) { return { url: u, doc: new DOMParser().parseFromString(html, 'text/html') }; });
    }).then(function (res) {
      var d = res.doc, nv = d.getElementById('v');
      if (!nv) throw new Error('no video');
      ['data-next', 'data-pos', 'data-start', 'data-thumbs', 'poster'].forEach(function (a) {
        if (nv.hasAttribute(a)) v.setAttribute(a, nv.getAttribute(a)); else v.removeAttribute(a);
      });
      v.src = nv.getAttribute('src');
      pos = v.getAttribute('data-pos');
      played = 0; lastT = null; counted = false; // a new video, a new count
      base = v.getAttribute('data-thumbs'); count = 0; probing = false;
      var ft = d.querySelector('.watch-title'), tt = document.querySelector('.watch-title');
      if (ft && tt) tt.innerHTML = ft.innerHTML;
      var fp = d.getElementById('p-top'), tp = document.getElementById('p-top');
      if (fp && tp) tp.innerHTML = fp.innerHTML;
      if (autoBtn) { autoBtn.hidden = !d.getElementById('p-auto'); paintAuto(); }
      // only the links and the restart button are replaced: the other buttons keep their handlers
      var pc = document.querySelector('.pc'), npc = d.querySelector('.pc');
      if (pc && npc) {
        [].forEach.call(pc.querySelectorAll('a.btn[href]'), function (a) { a.remove(); });
        var links = npc.querySelectorAll('a.btn[href]');
        [].forEach.call(links, function (a) {
          var mine = document.importNode(a, true);
          if (a.getAttribute('aria-label') === 'Předchozí díl') pc.insertBefore(mine, pc.firstChild); else pc.appendChild(mine);
        });
      }
      var oldRestart = document.getElementById('p-restart'), newRestart = d.getElementById('p-restart');
      if (oldRestart) oldRestart.remove();
      if (newRestart && fullBtn && fullBtn.parentNode) fullBtn.parentNode.insertBefore(document.importNode(newRestart, true), fullBtn.parentNode.firstChild);
      var o1 = d.querySelector('.bar .group:last-child a'), o2 = document.querySelector('.bar .group:last-child a');
      if (o1 && o2) o2.href = o1.href;
      document.title = d.title;
      history.pushState({ videosat: 1 }, '', res.url.pathname + res.url.search);
      setupStart(); paint(); tryPlay();
    });
  }
  // the buttons of the neighbouring episodes (they are replaced with every episode, so the click is caught on the holder)
  if (holder) holder.addEventListener('click', function (ev) {
    var a = ev.target.closest ? ev.target.closest('.pc a.btn[href]') : null;
    if (!a || ev.ctrlKey || ev.metaKey || ev.shiftKey || ev.button) return;
    ev.preventDefault();
    goAuto(a.href, 'manual');
  });
  window.addEventListener('popstate', function () { window.location.reload(); }); // back: the usual way, from the server

  // preview of the seek bar: the numbered snapshots of the recording, evenly spread over its length
  var base = v.getAttribute('data-thumbs'), thumb = document.getElementById('p-thumb');
  var count = 0, probing = false;
  function probe() { // the number of snapshots is not known: load them one after another until one is missing
    if (probing || !base) return;
    probing = true;
    var i = 0;
    (function next() {
      var img = new Image();
      img.onload = function () { count = ++i; if (i < 120) next(); };
      img.onerror = function () {};
      img.src = base + (i + 1) + '.jpg';
    })();
  }
  // hovering the seek bar always shows the time under the cursor; the snapshot is added when the recording has them
  if (thumb) {
    var img = document.getElementById('p-thumb-img'), label = document.getElementById('p-thumb-time');
    if (!base) img.hidden = true;
    seek.addEventListener('mouseenter', probe);
    seek.addEventListener('mousemove', function (ev) {
      var f = fraction(ev), r = seek.getBoundingClientRect();
      label.textContent = fmt((v.duration || 0) * f);
      var half = thumb.offsetWidth / 2 || 80; // keep the box inside the bar's width
      thumb.style.left = Math.max(half, Math.min(r.width - half, ev.clientX - r.left)) + 'px';
      if (base && count > 0) {
        img.src = base + (Math.min(count, Math.floor(f * count) + 1)) + '.jpg';
        img.hidden = false;
      } else {
        img.hidden = true; // no snapshots, or still finding out how many there are: only the time
      }
      thumb.hidden = false;
    });
    seek.addEventListener('mouseleave', function () { thumb.hidden = true; });
  }
  paint();
})();
