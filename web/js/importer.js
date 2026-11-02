// Import titles: the progress table, the selection and the buttons that queue titles for the importer.
(function () {
  'use strict';
  var root = document.getElementById('importer');
  if (!root) return;
  var csrf = root.dataset.csrf, stateURL = root.dataset.state, processURL = root.dataset.process;
  var LABEL = { idle: 'čeká na zařazení', queued: 've frontě', searching: 'hledá se', found: 'nalezeno', uploading: 'stahuje a nahrává',
    done: 'hotovo', duplicate: 'duplicita', not_found: 'nenalezeno', error: 'chyba', interrupted: 'přerušeno' };
  var PENDING = ['queued', 'searching', 'found', 'uploading'];
  function isOK(e) { return e.coverage.in_catalog && !(e.coverage.missing || []).length && PENDING.indexOf(e.status) < 0; }
  var FILTERS = [
    ['notok', 'Nehotové', function (e) { return !isOK(e); }],
    ['all', 'Vše', function () { return true; }],
    ['pending', 'Ve frontě / rozpracované', function (e) { return PENDING.indexOf(e.status) >= 0; }],
    ['incomplete', 'Chybí něco', function (e) { return e.coverage.in_catalog && (e.coverage.missing || []).length > 0; }],
    ['bad', 'Nenalezeno / chyba', function (e) { return e.status === 'not_found' || e.status === 'error'; }],
    ['notin', 'Není v katalogu', function (e) { return !e.coverage.in_catalog; }],
    ['ok', 'Kompletní', isOK]
  ];
  var $ = function (id) { return document.getElementById(id); };
  var sel = new Set();
  var filter = 'notok', data = null, lastKey = '';

  function mark(ok, na) {
    var s = document.createElement('span');
    s.className = 'mk ' + (na ? 'na' : ok ? 'yes' : 'no');
    s.textContent = na ? '·' : ok ? '✓' : '✗';
    return s;
  }
  function visible() { return data.entries.filter(FILTERS.filter(function (x) { return x[0] === filter; })[0][2]); }

  function row(e) {
    var c = e.coverage, tr = document.createElement('tr'), inCat = c.in_catalog, series = e.kind === 'series';
    if (sel.has(e.key)) tr.className = 'sel';
    function cell(cls) { var td = document.createElement('td'); if (cls) td.className = cls; tr.appendChild(td); return td; }
    var cb = document.createElement('input');
    cb.type = 'checkbox'; cb.checked = sel.has(e.key); cb.setAttribute('aria-label', 'Vybrat ' + e.name);
    cb.addEventListener('change', function () { if (cb.checked) sel.add(e.key); else sel.delete(e.key); tr.classList.toggle('sel', cb.checked); updateButtons(); });
    cell('c').appendChild(cb);
    cell().textContent = e.name + (series ? ' (seriál)' : '');
    var pill = document.createElement('span'); pill.className = 'pill st-' + e.status; pill.textContent = LABEL[e.status] || e.status; cell().appendChild(pill);
    cell().textContent = e.found_in || '';
    cell('c').appendChild(mark(inCat));
    cell('c').appendChild(mark(c.poster, !inCat));
    cell('c').appendChild(mark(c.preview, !inCat));
    cell('c').appendChild(mark(c.runtime, !inCat || series));
    cell('c').textContent = inCat && series ? c.ep_posters + ' / ' + c.ep_previews + ' / ' + c.episodes : '';
    var last = cell();
    if (inCat && (c.missing || []).length) { var m = document.createElement('div'); m.className = 'miss'; m.textContent = 'chybí: ' + c.missing.join(', '); last.appendChild(m); }
    if (e.detail) { var d = document.createElement('div'); d.className = 'hint'; d.textContent = e.detail; last.appendChild(d); }
    var edit = document.createElement('a'); edit.className = 'btn small'; edit.href = '/admin/importer?edit=' + encodeURIComponent(e.key); edit.textContent = 'Upravit';
    cell().appendChild(edit);
    return tr;
  }

  function renderFilters() {
    var box = $('filters'); box.replaceChildren();
    FILTERS.forEach(function (f) {
      var b = document.createElement('button'); b.type = 'button'; b.className = 'btn small' + (f[0] === filter ? ' is-on' : '');
      b.textContent = f[1] + ' (' + data.entries.filter(f[2]).length + ')';
      b.addEventListener('click', function () { filter = f[0]; lastKey = ''; render(); });
      box.appendChild(b);
    });
  }
  function updateButtons() {
    $('sel-count').textContent = sel.size ? 'vybráno ' + sel.size : '';
    $('do-fill').disabled = $('do-fresh').disabled = sel.size === 0;
    if (data) { var v = visible(); $('all').checked = v.length > 0 && v.every(function (e) { return sel.has(e.key); }); }
  }
  function render() {
    var k = JSON.stringify([data.entries, filter]);
    if (k !== lastKey) {
      lastKey = k;
      var rows = $('rows'); rows.replaceChildren.apply(rows, visible().map(row));
      renderFilters();
    }
    updateButtons();
  }

  function tick() {
    fetch(stateURL, { cache: 'no-store', credentials: 'same-origin' }).then(function (r) { return r.json(); }).then(function (d) {
      data = d;
      var c = d.counts || {}, n = function (x) { return c[x] || 0; };
      $('c-done').textContent = n('done') + n('duplicate');
      $('c-pend').textContent = d.pending;
      $('c-inc').textContent = d.entries.filter(FILTERS[3][2]).length;
      $('c-bad').textContent = n('not_found') + n('error');
      var b = d.budget;
      $('b-text').textContent = b.used + ' / ' + b.limit;
      $('b-bar').style.width = (b.limit ? Math.min(100, 100 * b.used / b.limit) : 0) + '%';
      $('b-next').textContent = b.next_in_seconds > 0 ? 'další dotaz za ' + b.next_in_seconds + ' s' : 'volno';
      if (d.catalog.error) $('msg').textContent = 'Katalog se nepodařilo načíst: ' + d.catalog.error;
      render();
      var log = $('log'), atEnd = log.scrollTop + log.clientHeight >= log.scrollHeight - 8;
      log.textContent = (d.log || []).join('\n');
      if (atEnd) log.scrollTop = log.scrollHeight;
    }).catch(function () { $('msg').textContent = 'Server neodpovídá.'; });
  }

  function post(fields) {
    var body = new URLSearchParams();
    body.append('_csrf', csrf);
    Object.keys(fields).forEach(function (k) { [].concat(fields[k]).forEach(function (v) { body.append(k, v); }); });
    return fetch(processURL, { method: 'POST', credentials: 'same-origin', body: body }).then(function (r) {
      if (!r.ok) throw new Error('HTTP ' + r.status);
      return r.json();
    });
  }
  function reprocess(fresh) {
    var f = { keys: Array.from(sel) };
    if (fresh) f.fresh = '1';
    post(f).then(function (j) {
      $('msg').textContent = 'Zařazeno ' + j.queued + (j.skipped ? ', přeskočeno ' + j.skipped + ' (už se zpracovává)' : '') + '.';
      sel.clear(); lastKey = ''; tick();
    }).catch(function (e) { $('msg').textContent = 'Chyba: ' + e.message; });
  }
  $('do-fill').addEventListener('click', function () { reprocess(false); });
  $('do-fresh').addEventListener('click', function () { reprocess(true); });
  $('do-all').addEventListener('click', function () {
    post({ all: '1' }).then(function (j) { $('msg').textContent = 'Zařazeno ' + j.queued + ' nehotových položek.'; tick(); })
      .catch(function (e) { $('msg').textContent = 'Chyba: ' + e.message; });
  });
  $('sel-shown').addEventListener('click', function () { visible().forEach(function (e) { sel.add(e.key); }); lastKey = ''; render(); });
  $('sel-none').addEventListener('click', function () { sel.clear(); lastKey = ''; render(); });
  $('all').addEventListener('change', function (ev) {
    visible().forEach(function (e) { if (ev.target.checked) sel.add(e.key); else sel.delete(e.key); });
    lastKey = ''; render();
  });
  tick(); setInterval(tick, 2000);
})();
