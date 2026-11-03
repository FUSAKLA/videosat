// Tituly: the selection of titles for the actions in the menu.
(function () {
  'use strict';
  var form = document.getElementById('sel-form');
  if (!form) return;
  var $ = function (id) { return document.getElementById(id); };
  var picks = [].slice.call(document.querySelectorAll('input.pick'));

  function update() {
    var n = picks.filter(function (c) { return c.checked; }).length;
    [].forEach.call(document.querySelectorAll('.menu-body button'), function (b) { b.disabled = n === 0; });
    $('pick-count').textContent = n ? 'vybráno: ' + n : 'Pro akce nejdřív vyber tituly';
    $('pick-all').checked = n > 0 && n === picks.length;
  }
  picks.forEach(function (c) { c.addEventListener('change', update); });
  $('pick-all').addEventListener('change', function (ev) { picks.forEach(function (c) { c.checked = ev.target.checked; }); update(); });
  update();
})();
