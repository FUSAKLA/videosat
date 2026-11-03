/* A name cut off with an ellipsis scrolls to its end while the cursor is on the tile (optional extra). ES5, no modules. */
(function () {
  var DELAY_MS = 400;   // delay before it starts, so that passing over a tile does nothing
  var SPEED = 45;       // px per second
  var PAUSE_MS = 800;   // pause at the start and at the end
  if (window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches) { return; }
  var active = null, timer = null, frame = 0;

  function stop() {
    clearTimeout(timer);
    if (frame) { cancelAnimationFrame(frame); frame = 0; }
    if (active) { active.scrollLeft = 0; active.style.textOverflow = ''; active = null; }
  }

  function run(el) {
    var max = el.scrollWidth - el.clientWidth;
    if (max <= 1) { return; }
    var move = max / SPEED * 1000, total = PAUSE_MS * 2 + move, t0 = null;
    active = el;
    el.style.textOverflow = 'clip';
    function step(now) {
      if (t0 === null) { t0 = now; }
      var t = now - t0;
      if (t >= total) { t0 = now; t = 0; }
      el.scrollLeft = t < PAUSE_MS ? 0 : t < PAUSE_MS + move ? max * (t - PAUSE_MS) / move : max;
      frame = requestAnimationFrame(step);
    }
    frame = requestAnimationFrame(step);
  }

  function attach(cell) {
    var el = cell.querySelector('.name, .li-name');
    if (!el) { return; }
    function begin() { stop(); timer = setTimeout(function () { run(el); }, DELAY_MS); }
    cell.addEventListener('mouseenter', begin);
    cell.addEventListener('mouseleave', stop);
    cell.addEventListener('focusin', begin);
    cell.addEventListener('focusout', stop);
  }

  document.addEventListener('visibilitychange', function () { if (document.hidden) { stop(); } });
  var cells = document.querySelectorAll('.cell, .li');
  for (var i = 0; i < cells.length; i++) { attach(cells[i]); }
})();
