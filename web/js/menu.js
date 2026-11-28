// Administration: the "Akce" menus (details.menu) close with a click elsewhere or with Esc.
(function () {
  'use strict';
  var menus = [].slice.call(document.querySelectorAll('details.menu'));
  if (!menus.length) return;
  document.addEventListener('click', function (ev) {
    menus.forEach(function (m) { if (m.open && !m.contains(ev.target)) m.open = false; });
  });
  document.addEventListener('keydown', function (ev) {
    if (ev.key !== 'Escape') return;
    menus.forEach(function (m) { if (m.open) { m.open = false; m.querySelector('summary').focus(); } });
  });
})();
