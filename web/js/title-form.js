// Title form: the lists (director, collections, tags) as tokens with a cross, the library of images that opens under the tiles and the name of the chosen file.
(function () {
  'use strict';
  function tokens(input) {
    var max = parseInt(input.getAttribute('data-max') || '0', 10), box = document.createElement('div'), typed = document.createElement('input');
    var counter = input.closest('label').querySelector('[data-count]'), items = [];
    box.className = 'tokens'; typed.type = 'text'; typed.className = 'tok-in'; typed.placeholder = input.getAttribute('data-add') || '';
    if (input.getAttribute('list')) typed.setAttribute('list', input.getAttribute('list'));
    typed.setAttribute('aria-label', input.getAttribute('data-add') || '');
    if (input.getAttribute('aria-invalid')) box.classList.add('invalid');
    input.type = 'hidden';
    input.value.split(',').forEach(function (v) { v = v.trim(); if (v && items.indexOf(v) < 0) items.push(v); });
    function sync() {
      input.value = items.join(', ');
      box.querySelectorAll('.tok').forEach(function (t) { t.remove(); });
      items.forEach(function (v, i) {
        var t = document.createElement('span'), x = document.createElement('button');
        t.className = 'tok'; t.textContent = v;
        x.type = 'button'; x.textContent = '×'; x.setAttribute('aria-label', 'Odebrat ' + v);
        x.addEventListener('click', function () { items.splice(i, 1); sync(); typed.focus(); });
        t.appendChild(x); box.insertBefore(t, typed);
      });
      if (counter) counter.textContent = max ? items.length + ' / ' + max : '';
      typed.placeholder = items.length ? '' : (input.getAttribute('data-add') || '');
    }
    function add() {
      typed.value.split(',').forEach(function (v) {
        v = v.trim();
        if (v && items.indexOf(v) < 0 && (!max || items.length < max)) items.push(v);
      });
      typed.value = ''; sync();
    }
    typed.addEventListener('keydown', function (ev) {
      if (ev.key === 'Enter' || ev.key === ',') { ev.preventDefault(); add(); }
      else if (ev.key === 'Backspace' && !typed.value && items.length) { items.pop(); sync(); }
    });
    typed.addEventListener('change', add);
    typed.addEventListener('blur', add);
    box.addEventListener('click', function (ev) { if (ev.target === box) typed.focus(); });
    box.appendChild(typed);
    input.parentNode.insertBefore(box, input.nextSibling);
    sync();
    // Enter in the token field must not submit the form
  }
  [].forEach.call(document.querySelectorAll('input[data-tokens]'), tokens);

  [].forEach.call(document.querySelectorAll('[data-more]'), function (b) {
    var n = b.querySelector('[data-n]'), lib0 = document.getElementById(b.getAttribute('data-more'));
    // the library is a <template> in the hidden box, put in when the box is first opened (hundreds of pictures are not in the page otherwise)
    var lib0tpl = lib0 && lib0.querySelector('template'), count = lib0tpl ? lib0tpl.content.children.length : (lib0 ? lib0.children.length : 0);
    if (n && lib0) n.textContent = count;
    if (lib0 && !count) b.hidden = true;
    b.addEventListener('click', function () {
      var lib = document.getElementById(b.getAttribute('data-more')), open = lib.hidden, tpl = lib.querySelector('template');
      if (tpl) { lib.appendChild(tpl.content); tpl.remove(); }
      lib.hidden = !open; b.setAttribute('aria-expanded', open);
    });
  });
  [].forEach.call(document.querySelectorAll('.gt-upload input[type=file]'), function (f) {
    f.addEventListener('change', function () {
      var t = f.parentNode.querySelector('[data-file]');
      t.textContent = f.files.length ? f.files[0].name : 'Nahrát nový';
      f.parentNode.classList.toggle('sel', f.files.length > 0);
    });
  });
})();
