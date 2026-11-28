// Administration forms: each field says what is wrong while it is being filled in, not only after the submit.
// It uses the rules the fields already have (required, minlength, min, max, type, pattern) and adds
//   data-msg    the message for a pattern or match that fails,
//   data-match  the name of the field whose value this one must repeat,
//   data-check  an address that tells whether the value is acceptable (answers {"error": "..."} or {}).
(function () {
  'use strict';
  var forms = document.querySelectorAll('main form');
  if (!forms.length) return;

  function message(el) {
    var v = el.validity;
    if (v.valueMissing) return el.type === 'file' ? 'Vyber soubor.' : el.type === 'checkbox' ? 'Toto je potřeba zaškrtnout.' : 'Vyplň toto pole.';
    if (v.customError) return el.validationMessage;
    if (v.typeMismatch) return el.type === 'url' ? 'Zadej platnou adresu, například https://…' : 'Zadej platnou hodnotu.';
    if (v.badInput) return 'Zadej číslo.';
    if (v.tooShort) return 'Aspoň ' + el.minLength + ' znaků (zatím ' + el.value.length + ').';
    if (v.tooLong) return 'Nejvýš ' + el.maxLength + ' znaků.';
    if (v.rangeUnderflow) return 'Nejméně ' + el.min + '.';
    if (v.rangeOverflow) return 'Nejvíce ' + el.max + '.';
    if (v.stepMismatch) return 'Zadej celé číslo.';
    if (v.patternMismatch) return el.getAttribute('data-msg') || 'Hodnota nemá správný tvar.';
    return '';
  }

  function slot(el) {
    var box = el.closest('label.field');
    if (!box) return null;
    var e = box.querySelector('.error[data-live]');
    if (!e) {
      e = document.createElement('span');
      e.className = 'error'; e.setAttribute('data-live', ''); e.setAttribute('role', 'alert');
      box.appendChild(e);
    }
    return e;
  }

  function show(el) {
    var text = el.validity.valid ? '' : message(el), e = slot(el);
    el.setAttribute('aria-invalid', text ? 'true' : 'false');
    if (e) e.textContent = text; else el.title = text;
  }

  // a field shows problems once it was left or something was typed into it (an untouched empty field stays quiet)
  var touched = new WeakSet(), timers = new WeakMap();

  function match(el) {
    var other = el.form.elements[el.getAttribute('data-match')];
    if (!other) return;
    el.setCustomValidity(el.value && el.value !== other.value ? (el.getAttribute('data-msg') || 'Hodnoty se neshodují.') : '');
  }

  function remote(el) {
    var url = el.getAttribute('data-check');
    clearTimeout(timers.get(el));
    el.setCustomValidity('');
    if (!url || !el.value.trim()) return;
    var asked = el.value;
    timers.set(el, setTimeout(function () {
      fetch(url + '&value=' + encodeURIComponent(asked), { credentials: 'same-origin' })
        .then(function (r) { return r.json(); })
        .then(function (d) {
          if (el.value !== asked) return; // typed on meanwhile; a newer answer is on the way
          el.setCustomValidity(d.error || '');
          if (touched.has(el)) show(el);
        }).catch(function () {});
    }, 300));
  }

  function check(el, force) {
    if (el.getAttribute('data-match')) match(el);
    if (force || touched.has(el)) show(el);
  }

  [].forEach.call(forms, function (form) {
    [].forEach.call(form.elements, function (el) {
      if (!el.willValidate || el.type === 'hidden' || el.type === 'submit' || el.type === 'button') return;
      var again = function () { // the fields that must repeat this one
        [].forEach.call(form.querySelectorAll('[data-match="' + el.name + '"]'), function (o) { check(o, touched.has(o)); });
      };
      el.addEventListener('input', function () {
        touched.add(el);
        if (el.hasAttribute('data-check')) remote(el);
        check(el, true);
        again();
      });
      el.addEventListener('change', function () { touched.add(el); check(el, true); again(); });
      el.addEventListener('blur', function () { touched.add(el); check(el, true); });
      if (el.hasAttribute('data-check') && el.value) remote(el);
    });
    // a submit that the browser stops reports every invalid field, also the ones not touched yet
    form.addEventListener('invalid', function (ev) { touched.add(ev.target); check(ev.target, true); }, true);
  });
})();
