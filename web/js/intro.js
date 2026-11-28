// The details of a series (tags, links, description) on a phone: folded by default, a button opens them. The state is kept for the tab.
// The folding is done here, not in the page, so that the details stay reachable when the script does not run.
(function () {
  'use strict';
  var intro = document.getElementById('intro'), btn = intro && intro.querySelector('.intro-toggle');
  if (!btn) return;
  var KEY = 'videosat.intro';
  function set(open) {
    intro.classList.toggle('collapsed', !open);
    btn.textContent = open ? 'Podrobnosti ▴' : 'Podrobnosti ▾';
    btn.setAttribute('aria-expanded', open ? 'true' : 'false');
    try { if (open) window.sessionStorage.setItem(KEY, '1'); else window.sessionStorage.removeItem(KEY); } catch (e) { /* no storage */ }
    window.dispatchEvent(new Event('resize')); // the description measures whether it needs the button "Více"
  }
  btn.addEventListener('click', function () { set(intro.classList.contains('collapsed')); });
  var was = false;
  try { was = window.sessionStorage.getItem(KEY) === '1'; } catch (e) { /* no storage */ }
  // the page is sent unfolded and without the button working: the script folds it, so without the script nothing is out of reach
  intro.classList.add('has-toggle');
  set(was);
})();
