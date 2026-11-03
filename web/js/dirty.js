// Title form: the episodes of a season are saved with one button, so mark rows with unsaved changes and warn before leaving the page.
(function () {
  'use strict';
  var dirty = false;
  var forms = [].map.call(document.querySelectorAll('table.eps'), function (t) { return t.closest('form'); });
  function rowOf(el) { while (el && el.tagName !== 'TR') el = el.parentNode; return el; }
  [].forEach.call(document.querySelectorAll('table.eps input, table.eps select'), function (el) {
    el.addEventListener('input', function () {
      var tr = rowOf(el);
      if (tr) tr.classList.add('dirty');
      dirty = true;
    });
  });
  // the picker shows the chosen image (or the text of the empty choice) in its summary
  [].forEach.call(document.querySelectorAll('.imgpick input[type=radio]'), function (r) {
    r.addEventListener('change', function () {
      var box = r.closest('.imgpick'), cur = box.querySelector('.imgpick-cur'), img = r.parentNode.querySelector('img');
      cur.textContent = '';
      if (img) { var c = document.createElement('img'); c.src = img.src; c.alt = ''; cur.appendChild(c); }
      else { var t = document.createElement('span'); t.className = 'dim'; t.textContent = r.getAttribute('data-none') || ''; cur.appendChild(t); }
    });
  });
  [].forEach.call(forms, function (f) { f.addEventListener('submit', function () { dirty = false; }); });
  window.addEventListener('beforeunload', function (ev) {
    if (dirty) { ev.preventDefault(); ev.returnValue = ''; }
  });
})();
