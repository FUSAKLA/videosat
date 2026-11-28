// Title form: the episodes of a season are saved with one button, so mark rows with unsaved changes and warn before leaving the page.
(function () {
  'use strict';
  // the forms (one per season) with unsaved changes: saving one season must not hide the edits of another from the warning
  var dirtyForms = [];
  function markDirty(el) {
    var f = el.closest ? el.closest('form') : null;
    if (f && dirtyForms.indexOf(f) < 0) dirtyForms.push(f);
  }
  var forms = [].map.call(document.querySelectorAll('table.eps'), function (t) { return t.closest('form'); });
  function rowOf(el) { while (el && el.tagName !== 'TR') el = el.parentNode; return el; }
  [].forEach.call(document.querySelectorAll('table.eps input, table.eps select'), function (el) {
    el.addEventListener('input', function () {
      var tr = rowOf(el);
      if (tr) tr.classList.add('dirty');
      markDirty(el);
    });
  });
  // the picker of an episode image builds its list of pictures when it is first opened (they are in a <template> once, not in every
  // row: a series with hundreds of episodes would otherwise have hundreds of thousands of elements); it shows the chosen image
  // (or the text of the empty choice) in its summary
  function showChosen(box, r) {
    var cur = box.querySelector('.imgpick-cur'), img = r.parentNode.querySelector('img');
    cur.textContent = '';
    if (img) { var c = document.createElement('img'); c.src = img.src; c.alt = ''; cur.appendChild(c); }
    else { var t = document.createElement('span'); t.className = 'dim'; t.textContent = r.getAttribute('data-none') || ''; cur.appendChild(t); }
  }
  function fillPicker(box) {
    if (box.getAttribute('data-ready')) return;
    box.setAttribute('data-ready', '1');
    var tpl = document.getElementById('pick-' + box.getAttribute('data-pick')), body = box.querySelector('.imgpick-body');
    var name = box.getAttribute('data-name'), cur = box.getAttribute('data-cur'), none = box.getAttribute('data-none') || '';
    var hidden = box.querySelector('input[type=hidden]');
    if (hidden) hidden.remove();
    var lab = document.createElement('label'), nr = document.createElement('input'), tx = document.createElement('span');
    lab.className = 'choice'; nr.type = 'radio'; nr.value = ''; nr.setAttribute('data-none', none); tx.textContent = none;
    lab.appendChild(nr); lab.appendChild(tx); body.appendChild(lab);
    if (tpl) body.appendChild(tpl.content.cloneNode(true));
    var found = false;
    [].forEach.call(body.querySelectorAll('input[type=radio]'), function (r) {
      r.name = name;
      if (r.value && r.value === cur) { r.checked = true; found = true; }
      var img = r.parentNode.querySelector('img[data-src]');
      if (img) { img.loading = 'lazy'; img.src = img.getAttribute('data-src'); }
      r.addEventListener('change', function () {
        showChosen(box, r);
        var tr = rowOf(box); if (tr) tr.classList.add('dirty');
        markDirty(box);
      });
    });
    if (!found) nr.checked = true;
  }
  document.addEventListener('toggle', function (ev) {
    var box = ev.target;
    if (box && box.classList && box.classList.contains('imgpick') && box.open) fillPicker(box);
  }, true);
  // the season of the address (what was just saved) is open, the others stay closed
  var wanted = location.hash && document.getElementById(location.hash.slice(1));
  if (wanted && wanted.tagName === 'DETAILS') { wanted.open = true; wanted.scrollIntoView(); }
  // the form that is saved is clean; the page still warns when another form has changes (the save navigates away from them)
  [].forEach.call(forms, function (f) {
    f.addEventListener('submit', function () {
      var i = dirtyForms.indexOf(f);
      if (i >= 0) dirtyForms.splice(i, 1);
    });
  });
  window.addEventListener('beforeunload', function (ev) {
    if (dirtyForms.length) { ev.preventDefault(); ev.returnValue = ''; }
  });
})();
