/* Search suggestions (optional extra): titles and episodes under the field. Without JS the search works by submitting the form. ES5. */
(function () {
  var input = document.querySelector('.search input[name=q]');
  if (!input || !window.fetch) { return; }
  var box = document.createElement('div');
  box.className = 'suggest';
  box.hidden = true;
  input.parentNode.appendChild(box);
  var timer = null;
  var seq = 0;

  function fold(s) {
    try { return s.normalize('NFD').replace(/[̀-ͯ]/g, '').toLowerCase(); } catch (e) { return s.toLowerCase(); }
  }

  function label(text, q) {
    var span = document.createElement('span');
    span.className = 'sg-name';
    var i = fold(text).indexOf(fold(q));
    if (i < 0 || fold(text).length !== text.length) { span.textContent = text; return span; }
    var b = document.createElement('b');
    b.textContent = text.substr(i, q.length);
    span.appendChild(document.createTextNode(text.substr(0, i)));
    span.appendChild(b);
    span.appendChild(document.createTextNode(text.substr(i + q.length)));
    return span;
  }

  function row(it, q) {
    var a = document.createElement('a');
    a.className = 'sg';
    if (it.kind === 'episode') {
      a.href = it.url;
      a.rel = 'noopener noreferrer';
    } else {
      a.href = '/title.html?id=' + it.id;
    }
    var thumb = document.createElement('span');
    thumb.className = 'sg-thumb';
    if (it.poster_url) {
      var img = document.createElement('img');
      img.src = it.poster_url;
      img.alt = '';
      thumb.appendChild(img);
    }
    var text = document.createElement('span');
    text.className = 'sg-text';
    var sub = document.createElement('span');
    sub.className = 'sg-sub';
    sub.textContent = it.subtitle;
    text.appendChild(label(it.title, q));
    text.appendChild(sub);
    a.appendChild(thumb);
    a.appendChild(text);
    return a;
  }

  function forget(query) {
    var url = '/api/v1/search-history?' + (query === null ? 'all=1' : 'q=' + encodeURIComponent(query));
    return fetch(url, { method: 'DELETE', headers: { 'X-Katalog': '1' } });
  }

  // one recent search: the link to search again and a button that removes it from the history
  function historyRow(q) {
    var wrap = document.createElement('div');
    wrap.className = 'sg-row';
    var a = document.createElement('a');
    a.className = 'sg';
    a.href = '/?q=' + encodeURIComponent(q);
    var thumb = document.createElement('span');
    thumb.className = 'sg-thumb sg-hist';
    thumb.textContent = '\u21BA'; // ↺
    var text = document.createElement('span');
    text.className = 'sg-text';
    var name = document.createElement('span');
    name.className = 'sg-name';
    name.textContent = q;
    var sub = document.createElement('span');
    sub.className = 'sg-sub';
    sub.textContent = 'Nedávné hledání';
    text.appendChild(name);
    text.appendChild(sub);
    a.appendChild(thumb);
    a.appendChild(text);
    var del = document.createElement('button');
    del.type = 'button';
    del.className = 'sg-del';
    del.textContent = '\u2715'; // ✕
    del.title = 'Smazat z historie';
    del.setAttribute('aria-label', 'Smazat z historie: ' + q);
    del.addEventListener('click', function (e) {
      e.preventDefault();
      e.stopPropagation();
      forget(q).then(function () {
        if (wrap.parentNode) { wrap.parentNode.removeChild(wrap); }
        if (!box.querySelector('.sg-row')) { box.textContent = ''; box.hidden = true; }
      });
    });
    wrap.appendChild(a);
    wrap.appendChild(del);
    return wrap;
  }

  function clearAllRow() {
    var b = document.createElement('button');
    b.type = 'button';
    b.className = 'sg-clear';
    b.textContent = 'Smazat celou historii';
    b.addEventListener('click', function (e) {
      e.preventDefault();
      e.stopPropagation();
      forget(null).then(function () { box.textContent = ''; box.hidden = true; });
    });
    return b;
  }

  // empty field: offer recent searches
  function showHistory() {
    var mine = ++seq;
    fetch('/api/v1/search-history')
      .then(function (res) { return res.json(); })
      .then(function (data) {
        if (mine !== seq || input.value.trim()) { return; }
        box.textContent = '';
        var items = data.items || [];
        for (var i = 0; i < items.length; i++) { box.appendChild(historyRow(items[i])); }
        if (items.length) { box.appendChild(clearAllRow()); }
        box.hidden = !items.length;
      })
      .catch(function () { box.hidden = true; });
  }

  function render(items, q) {
    box.textContent = '';
    if (!items.length) { box.hidden = true; return; }
    for (var i = 0; i < items.length; i++) { box.appendChild(row(items[i], q)); }
    box.hidden = false;
  }

  // X on the right of the field: clears what is typed and closes the suggestions (the server renders a link instead
  // while a search is applied: it leaves the search)
  var clear = input.parentNode.querySelector('.search-clear');
  if (!clear) {
    clear = document.createElement('button');
    clear.type = 'button';
    clear.className = 'search-clear';
    clear.textContent = '\u2715'; // ✕
    clear.title = 'Smazat hledání';
    clear.setAttribute('aria-label', 'Smazat hledání');
    clear.hidden = !input.value;
    input.parentNode.appendChild(clear);
    clear.addEventListener('click', function () {
      clearTimeout(timer);
      seq++;
      input.value = '';
      clear.hidden = true;
      box.textContent = '';
      box.hidden = true;
      input.focus();
    });
    input.addEventListener('input', function () { clear.hidden = !input.value; });
  }

  input.addEventListener('input', function () {
    clearTimeout(timer);
    var q = input.value.trim();
    if (!q) { showHistory(); return; }
    timer = setTimeout(function () {
      var mine = ++seq;
      fetch('/api/v1/suggest?q=' + encodeURIComponent(q))
        .then(function (res) { return res.json(); })
        .then(function (data) { if (mine === seq) { render(data.items || [], q); } })
        .catch(function () { box.hidden = true; });
    }, 150);
  });
  input.addEventListener('focus', function () { if (!input.value.trim()) { showHistory(); } });
  input.addEventListener('keydown', function (e) { if (e.key === 'Escape') { box.hidden = true; } });
  document.addEventListener('click', function (e) { if (!box.contains(e.target) && e.target !== input) { box.hidden = true; } });
})();
