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
  // The form that is being saved is exempt from the warning of the navigation that its save starts, but it stays on the list: when
  // the owner cancels the warning (because another season has changes), nothing was saved and its changes must still be guarded.
  // The exemption is used up by the first navigation that follows and is dropped after a moment, so a submit that did not
  // navigate (refused by the validation) does not exempt a later click on a link.
  var saving = null, savingTimer = null;
  [].forEach.call(forms, function (f) {
    f.addEventListener('submit', function () {
      saving = f;
      clearTimeout(savingTimer);
      savingTimer = setTimeout(function () { saving = null; }, 3000);
    });
  });
  window.addEventListener('beforeunload', function (ev) {
    var skip = saving;
    saving = null;
    var unsaved = dirtyForms.filter(function (f) { return f !== skip; });
    if (unsaved.length) { ev.preventDefault(); ev.returnValue = ''; }
  });
})();
