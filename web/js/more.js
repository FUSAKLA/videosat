// A long description is clamped to a few lines; "Více" shows all of it.
(function () {
  'use strict';
  var text = document.getElementById('desc'), btn = document.getElementById('desc-more');
  if (!text || !btn) return;
  function check() { btn.hidden = text.classList.contains('clamp') ? text.scrollHeight <= text.clientHeight + 1 : false; }
  btn.addEventListener('click', function () {
    var open = text.classList.toggle('clamp') === false;
    btn.textContent = open ? 'Méně ▴' : 'Více ▾';
    btn.setAttribute('aria-expanded', open ? 'true' : 'false');
  });
  check(); window.addEventListener('resize', check);
})();
