// A click on a play button (a tile, the button of a title) opens the player in this very page: the click is what the browser
// needs to allow full screen, and a new page would end it. The page that follows is fetched, the player is made the full screen
// element at once and the rest of the page is replaced with the player's. Anything unusual opens the link the usual way.
(function () {
  'use strict';
  if (!document.documentElement.requestFullscreen) return;
  var busy = false;

  function fallback(holder, href) {
    try { if (document.fullscreenElement) document.exitFullscreen(); } catch (e) { /* not in full screen */ }
    if (holder) holder.remove();
    window.location.href = href;
  }

  document.addEventListener('click', function (ev) {
    if (ev.defaultPrevented || ev.button || ev.ctrlKey || ev.metaKey || ev.shiftKey || ev.altKey || busy) return;
    if (document.getElementById('player')) return; // the player page has its own buttons
    var a = ev.target.closest ? ev.target.closest('a[href^="/play?"]') : null;
    if (!a || a.target || /[?&]orig=/.test(a.getAttribute('href'))) return;
    var href = a.getAttribute('href');
    ev.preventDefault();
    busy = true;

    // inside the click: the element that will become the player is the full screen one
    var holder = document.createElement('main');
    holder.className = 'player'; holder.id = 'player';
    document.body.appendChild(holder);
    try { var p = holder.requestFullscreen(); if (p && p.catch) p.catch(function () {}); } catch (e) { /* refused */ }

    // the probe header makes the server answer 204 (and count nothing) when the link has no player, so the fallback below, which opens
    // the link, is the only request that counts the play
    fetch(href, { credentials: 'same-origin', headers: { 'Accept': 'text/html', 'X-Videosat-Probe': '1' } }).then(function (r) {
      var u = new URL(r.url, window.location.href);
      if (!r.ok || u.origin !== window.location.origin || u.pathname !== '/watch') throw new Error('not a player page');
      return r.text().then(function (html) { return { url: u, doc: new DOMParser().parseFromString(html, 'text/html') }; });
    }).then(function (res) {
      var d = res.doc, main = d.getElementById('player');
      if (!main) throw new Error('no player');
      // styles of the player page that this page does not have yet
      [].forEach.call(d.querySelectorAll('head link[rel=stylesheet]'), function (l) {
        var href2 = l.getAttribute('href');
        if (!document.querySelector('link[rel=stylesheet][href="' + href2 + '"]')) document.head.appendChild(document.importNode(l, true));
      });
      try { sessionStorage.setItem('videosat.auto', Date.now() + ':manual'); sessionStorage.removeItem('videosat.autoleft'); } catch (e) { /* no storage */ }
      holder.innerHTML = main.innerHTML;
      // the rest of this page goes, the header of the player page takes its place
      [].slice.call(document.body.children).forEach(function (el) { if (el !== holder && el.tagName !== 'SCRIPT') el.remove(); });
      var head = d.querySelector('body > header');
      if (head) document.body.insertBefore(document.importNode(head, true), holder);
      document.body.className = d.body.className;
      document.title = d.title;
      history.pushState({ videosat: 1 }, '', res.url.pathname + res.url.search);
      [].forEach.call(d.querySelectorAll('body > script[src]'), function (s) {
        var src = s.getAttribute('src');
        if (document.querySelector('script[src="' + src + '"]') && src !== '/js/player.js') return;
        var n = document.createElement('script'); n.src = src; document.body.appendChild(n);
      });
      busy = false;
    }).catch(function () { busy = false; fallback(holder, href); });
  });
})();
