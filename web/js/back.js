// The Back button of a page that is not the catalog (the detail of a title, the player) leads to the catalog exactly as it was left: the
// filters, the page, the view. The catalog remembers its address for the tab, so this works however the detail was reached (also through
// the player or another title), not only when the address carries it.
(function () {
  'use strict';
  var KEY = 'videosat.catalog';
  var onCatalog = window.location.pathname === '/';
  try {
    if (onCatalog) window.sessionStorage.setItem(KEY, window.location.pathname + window.location.search);
  } catch (e) { /* no storage */ }
  if (onCatalog) return;
  document.addEventListener('click', function (ev) {
    if (ev.defaultPrevented || ev.button || ev.ctrlKey || ev.metaKey || ev.shiftKey) return;
    var a = ev.target.closest ? ev.target.closest('a.btn.back') : null;
    if (!a) return;
    var u;
    try { u = new URL(a.getAttribute('href'), window.location.href); } catch (e) { return; }
    if (u.origin !== window.location.origin || u.pathname !== '/') return; // only the way back to the catalog
    var last = null;
    try { last = window.sessionStorage.getItem(KEY); } catch (e) { /* no storage */ }
    if (!last || last.charAt(0) !== '/') return;
    ev.preventDefault();
    window.location.href = last;
  });
})();
