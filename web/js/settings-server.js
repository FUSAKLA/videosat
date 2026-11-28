// Settings → Server and limits: marks the changed fields (with a button to take the change back), shows the bar with the number of
// unsaved changes, and asks before a change that needs a restart of the server is saved.
(function () {
  'use strict';
  var form = document.getElementById('server-form'), bar = document.getElementById('savebar');
  if (!form || !bar) return;
  var fields = [].slice.call(form.querySelectorAll('input[name]:not([type=hidden])')).filter(function (el) { return el.name !== '_csrf'; });
  var info = document.getElementById('save-info');

  function changed(el) { return el.type === 'checkbox' ? el.checked !== el.defaultChecked : el.value.trim() !== el.defaultValue.trim(); }
  function holder(el) { return el.closest('.inp') || el.closest('.fswitch'); }

  function refresh() {
    var all = 0, restart = 0;
    fields.forEach(function (el) {
      var on = changed(el), h = holder(el);
      if (on) { all++; if (el.hasAttribute('data-restart')) restart++; }
      if (h) h.classList.toggle('changed', on);
      var rv = h && h.querySelector('.revert');
      if (rv) rv.hidden = !on;
    });
    bar.hidden = all === 0;
    var word = all === 1 ? 'neuložená změna' : (all >= 2 && all <= 4 ? 'neuložené změny' : 'neuložených změn');
    info.textContent = all + ' ' + word + (restart ? ' · ' + restart + ' vyžaduje restart' : '');
    return restart;
  }

  fields.forEach(function (el) {
    el.addEventListener('input', refresh);
    el.addEventListener('change', refresh);
    var rv = holder(el) && holder(el).querySelector('.revert');
    if (rv) rv.addEventListener('click', function () {
      if (el.type === 'checkbox') el.checked = el.defaultChecked; else el.value = el.defaultValue;
      el.dispatchEvent(new Event('input', { bubbles: true }));
      el.focus();
    });
  });
  document.getElementById('save-discard').addEventListener('click', function () {
    fields.forEach(function (el) { if (el.type === 'checkbox') el.checked = el.defaultChecked; else el.value = el.defaultValue; el.dispatchEvent(new Event('input', { bubbles: true })); });
    refresh();
  });
  var confirmed = false;
  form.addEventListener('submit', function (ev) {
    var n = refresh();
    if (n > 0 && !confirmed) {
      ev.preventDefault();
      window.askConfirm((n === 1 ? 'Tato změna se projeví' : 'Tyto změny (' + n + ') se projeví') + ' až po restartu serveru. Uložit?', 'Uložit').then(function (ok) {
        if (ok) { confirmed = true; if (form.requestSubmit) form.requestSubmit(ev.submitter || undefined); else form.submit(); }
      });
    }
  });
  refresh();
})();
