// Import titles: the progress table, the selection and the buttons that queue titles for the importer.
(function () {
  'use strict';
  var root = document.getElementById('importer');
  if (!root) return;
  var csrf = root.dataset.csrf, stateURL = root.dataset.state, processURL = root.dataset.process, pauseURL = root.dataset.pause, deleteURL = root.dataset.delete;
  var LABEL = { idle: 'čeká na zařazení', queued: 've frontě', searching: 'hledá se', found: 'nalezeno', uploading: 'stahuje a nahrává',
    done: 'hotovo', duplicate: 'duplicita', not_found: 'nenalezeno', error: 'chyba', interrupted: 'přerušeno', paused: 'pozastaveno' };
  var PENDING = ['queued', 'searching', 'found', 'uploading'];
  // finished: processed and complete, or a duplicate; a title that was imported and later deleted from the catalog stays finished (it does not return to the queue)
  function isOK(e) {
    if (PENDING.indexOf(e.status) >= 0) return false;
    if ((e.status === 'done' || e.status === 'duplicate') && !e.coverage.in_catalog) return true; // a duplicate: the link is already in the catalog (maybe under another name)
    return e.coverage.in_catalog && !(e.coverage.missing || []).length;
  }
  var FILTERS = [
    ['notok', 'Nehotové', function (e) { return !isOK(e); }],
    ['pending', 'Ve frontě / rozpracované', function (e) { return PENDING.indexOf(e.status) >= 0; }],
    ['incomplete', 'Chybí něco', function (e) { return e.coverage.in_catalog && (e.coverage.missing || []).length > 0; }],
    ['bad', 'Nenalezeno / chyba', function (e) { return e.status === 'not_found' || e.status === 'error'; }],
    ['notin', 'Není v katalogu', function (e) { return !e.coverage.in_catalog; }]
  ];
  var $ = function (id) { return document.getElementById(id); };
  var sel = new Set();
  var filter = 'notok', data = null, lastKey = '';

  // ✓ is there, ✗ only when the importer has finished and it is missing, ? when the importer has not got to it yet
  function mark(ok, na, unknown) {
    var s = document.createElement('span');
    s.className = 'mk ' + (na ? 'na' : ok ? 'yes' : unknown ? 'unk' : 'no');
    s.textContent = na ? '·' : ok ? '✓' : unknown ? '?' : '✗';
    return s;
  }
  var SETTLED = ['done', 'duplicate', 'not_found', 'error'];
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
    var unk = SETTLED.indexOf(e.status) < 0;
    cell('c').appendChild(mark(inCat, false, unk));
    cell('c').appendChild(mark(c.poster, !inCat, unk));
    cell('c').appendChild(mark(c.preview, !inCat, unk));
    cell('c').appendChild(mark(c.runtime, !inCat || series, unk));
    cell('c').textContent = inCat && series ? c.ep_posters + ' / ' + c.ep_previews + ' / ' + c.episodes : '';
    var last = cell();
    if (inCat && (c.missing || []).length) { var m = document.createElement('div'); m.className = 'miss'; m.textContent = 'chybí: ' + c.missing.join(', '); m.title = m.textContent; last.appendChild(m); }
    if (e.detail) { var d = document.createElement('div'); d.className = 'hint clip'; d.textContent = e.detail.length > 120 ? e.detail.slice(0, 120) + '...' : e.detail; d.title = e.detail; last.appendChild(d); }
    var edit = document.createElement('a'); edit.className = 'btn small'; edit.href = '/admin/importer/add?edit=' + encodeURIComponent(e.key); edit.textContent = 'Upravit';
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
    $('sel-count').textContent = sel.size ? 'vybráno ' + sel.size : 'Pro akce nejdřív vyber položky';
    ['do-retry', 'do-pause', 'do-delete'].forEach(function (id) { $(id).disabled = sel.size === 0; });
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

  // the segments are exclusive (first match wins) and clicking one switches the table filter
  var SEGMENTS = [
    ['paused', 'pozastaveno', 'paused', function (e) { return e.status === 'paused'; }],
    ['incomplete', 'něco chybí', 'incomplete', function (e) { return PENDING.indexOf(e.status) < 0 && e.coverage.in_catalog && (e.coverage.missing || []).length > 0; }],
    ['pending', 've frontě / rozpracováno', 'pending', function (e) { return PENDING.indexOf(e.status) >= 0; }],
    ['bad', 'nenalezeno / chyba', 'bad', function (e) { return e.status === 'not_found' || e.status === 'error'; }],
    ['notin', 'zatím mimo katalog', 'notin', function () { return true; }]
  ];
  function renderProgress(entries) {
    var counts = SEGMENTS.map(function () { return 0; });
    entries.filter(function (e) { return !isOK(e) || e.status === 'not_found' || e.status === 'error'; }).forEach(function (e) { // finished titles are not shown here, they are in Tituly
      for (var i = 0; i < SEGMENTS.length; i++) if (SEGMENTS[i][3](e)) { counts[i]++; break; }
    });
    var bar = $('pbar'), total = counts.reduce(function (a, b) { return a + b; }, 0);
    bar.replaceChildren();
    if (!total) { bar.textContent = 'Nic nečeká'; bar.className = 'pbar empty'; return; }
    bar.className = 'pbar';
    SEGMENTS.forEach(function (sg, i) {
      if (!counts[i]) return;
      var seg = document.createElement('button'); seg.type = 'button'; seg.className = 'seg-' + sg[2];
      seg.style.width = (100 * counts[i] / total) + '%';
      seg.textContent = counts[i] + ' ' + sg[1]; seg.title = counts[i] + ' ' + sg[1];
      seg.addEventListener('click', function () { filter = sg[0]; lastKey = ''; render(); });
      bar.appendChild(seg);
    });
  }

  var RANK = { debug: 0, info: 1, warn: 2, error: 3 }, logLines = [];
  function renderLog(lines) {
    if (lines) logLines = lines;
    var box = $('log'), min = RANK[$('log-level').value], q = $('log-q').value.trim().toLowerCase();
    var atEnd = box.scrollTop + box.clientHeight >= box.scrollHeight - 8;
    var shown = logLines.filter(function (l) { return RANK[l.level] >= min && (!q || l.text.toLowerCase().indexOf(q) >= 0); });
    box.replaceChildren.apply(box, shown.map(function (l) {
      var row = document.createElement('div'); row.className = 'll ll-' + l.level;
      row.textContent = l.t + ' ' + l.level.toUpperCase().slice(0, 4) + ' ' + l.text;
      return row;
    }));
    $('log-count').textContent = shown.length === logLines.length ? '' : shown.length + ' z ' + logLines.length;
    if (atEnd) box.scrollTop = box.scrollHeight;
  }
  $('log-level').addEventListener('change', function () { renderLog(); });
  $('log-q').addEventListener('input', function () { renderLog(); });

  function tick() {
    fetch(stateURL, { cache: 'no-store', credentials: 'same-origin' }).then(function (r) { return r.json(); }).then(function (d) {
      data = d;
      renderProgress(d.entries);
      var b = d.budget;
      $('b-text').textContent = b.used + ' / ' + b.limit;
      $('b-next').textContent = b.next_in_seconds > 0 ? 'další dotaz za ' + b.next_in_seconds + ' s' : 'volno';
      if (d.catalog.error) $('msg').textContent = 'Katalog se nepodařilo načíst: ' + d.catalog.error;
      render();
      renderLog(d.log || []);
    }).catch(function () { $('msg').textContent = 'Server neodpovídá.'; });
  }

  function post(fields, url) {
    var body = new URLSearchParams();
    body.append('_csrf', csrf);
    Object.keys(fields).forEach(function (k) { [].concat(fields[k]).forEach(function (v) { body.append(k, v); }); });
    return fetch(url || processURL, { method: 'POST', credentials: 'same-origin', body: body }).then(function (r) {
      if (!r.ok) throw new Error('HTTP ' + r.status);
      return r.json();
    });
  }
  function say(text) { $('msg').textContent = text; }
  function fail(e) { say('Chyba: ' + e.message); }
  function done(text) { sel.clear(); lastKey = ''; tick(); say(text); }
  // a title that was not found or failed is searched again without the cache, the rest is only completed
  $('do-retry').addEventListener('click', function () {
    var byKey = {}; data.entries.forEach(function (e) { byKey[e.key] = e; });
    var keys = Array.from(sel), bad = keys.filter(function (k) { var e = byKey[k]; return e && (e.status === 'not_found' || e.status === 'error'); });
    var rest = keys.filter(function (k) { return bad.indexOf(k) < 0; });
    var queued = 0, skipped = 0;
    function one(list, fresh) {
      if (!list.length) return Promise.resolve();
      var f = { keys: list }; if (fresh) f.fresh = '1';
      return post(f).then(function (j) { queued += j.queued; skipped += j.skipped; });
    }
    one(bad, true).then(function () { return one(rest, false); }).then(function () {
      done('Zařazeno ' + queued + (skipped ? ', přeskočeno ' + skipped + ' (už se zpracovává)' : '') + '.');
    }).catch(fail);
  });
  $('do-pause').addEventListener('click', function () {
    var n = sel.size;
    post({ keys: Array.from(sel) }, pauseURL).then(function (j) {
      done('Pozastaveno ' + j.paused + (j.paused < n ? ' (' + (n - j.paused) + ' nečeká ve frontě)' : '') + '.');
    }).catch(fail);
  });
  $('do-delete').addEventListener('click', function () {
    if (!window.confirm('Odebrat ' + sel.size + ' vybraných položek ze seznamu? To, co už je v katalogu, zůstane.')) return;
    post({ keys: Array.from(sel) }, deleteURL).then(function (j) { done('Odebráno ' + j.deleted + '.'); }).catch(fail);
  });
  $('all').addEventListener('change', function (ev) {
    visible().forEach(function (e) { if (ev.target.checked) sel.add(e.key); else sel.delete(e.key); });
    lastKey = ''; render();
  });
  tick(); setInterval(tick, 2000);
})();
