// The catalog remembers its filters (type, tags, language, view) in this browser: opening the catalog in a new tab or window (a
// bookmark, the app started from the home screen) brings back the last ones. Once a tab has shown the catalog it never restores
// anything again, so a filter can always be cancelled; searching and an open collection are not remembered.
(function () {
  'use strict';
  var KEY = 'videosat.filters', SEEN = 'videosat.seen', PARAMS = ['type', 'dur', 'tag', 'lang', 'view'];
  var sp = new URLSearchParams(window.location.search);
  function read() { try { return window.localStorage.getItem(KEY) || ''; } catch (e) { return ''; } }
  function write(v) { try { if (v) window.localStorage.setItem(KEY, v); else window.localStorage.removeItem(KEY); } catch (e) { /* private mode */ } }

  // a tab that has shown the catalog already never restores anything, however the catalog is reached again (a chip, Back, the address bar)
  var seen = false;
  try { seen = window.sessionStorage.getItem(SEEN) === '1'; window.sessionStorage.setItem(SEEN, '1'); } catch (e) { /* no storage */ }
  var nav = (performance.getEntriesByType && performance.getEntriesByType('navigation')[0]) || {};
  if (window.location.search === '' && nav.type === 'navigate' && !seen) {
    var saved = read();
    if (saved) { window.location.replace('/?' + saved); return; }
  }
  if (sp.has('q') || sp.has('collection')) return; // a search or an open collection: what is remembered stays
  var keep = new URLSearchParams();
  PARAMS.forEach(function (k) { sp.getAll(k).forEach(function (v) { keep.append(k, v); }); });
  write(keep.toString());
})();
