/* Hover preview of GIFs (optional extra): 600 ms delay, at most one playing tile. ES5, no modules. */
(function () {
  var DELAY_MS = 600;
  var current = null;

  function end() {
    if (current) { current.img.src = current.poster; current = null; }
  }

  document.addEventListener('visibilitychange', function () { if (document.hidden) { end(); } });
  document.addEventListener('contextmenu', function (e) { e.preventDefault(); });

  function attach(cell) {
    var img = cell.querySelector('img');
    var preview = cell.getAttribute('data-preview');
    var poster = cell.getAttribute('data-poster');
    if (!img || !preview) { return; }
    var timer = null;
    var token = 0;

    function cancel() {
      clearTimeout(timer);
      token++;
      if (current && current.img === img) { end(); }
    }
    function begin() {
      cancel();
      var mine = token;
      timer = setTimeout(function () {
        var probe = new Image();
        probe.onload = function () {
          if (mine !== token) { return; }
          end();
          img.src = preview;
          current = { img: img, poster: poster };
        };
        probe.src = preview;
      }, DELAY_MS);
    }
    cell.addEventListener('mouseenter', begin);
    cell.addEventListener('mouseleave', cancel);
    cell.addEventListener('focusin', begin);
    cell.addEventListener('focusout', cancel);
  }

  var cells = document.querySelectorAll('[data-preview]');
  for (var i = 0; i < cells.length; i++) { attach(cells[i]); }
})();
