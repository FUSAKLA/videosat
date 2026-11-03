// Queue: the imports and the actions on titles that wait, run, were paused, failed or need a look (the successful ones are gone),
// the selection and the buttons that retry, pause or remove them, the request budget of prehraj.to and the log.
(function () {
  'use strict';
  var root = document.getElementById('importer');
  if (!root) return;
  var csrf = root.dataset.csrf, stateURL = root.dataset.state;
  var URLS = { retry: root.dataset.retry, dismiss: root.dataset.dismiss, pause: root.dataset.pause };
  var NAME = { import: 'Import', images: 'Aktualizovat obrázky', metadata: 'Aktualizovat metadata', links: 'Zkontrolovat odkazy', prehraj: 'Najít na přehraj.to' };
  var STATE = { queued: 'čeká', running: 'běží', paused: 'pozastaveno', failed: 'chyba', review: 'ke kontrole' };
  var PILL = { queued: 'queued', running: 'searching', paused: 'paused', failed: 'error', review: 'not_found' };
  var RANKS = { running: 0, queued: 1, paused: 2, failed: 3, review: 4 };
  // two tabs: what runs or waits (one list, the waiting ones are grey) and what needs a look
  var FILTERS = [
    ['queue', 'Fronta', function (x) { return x.status === 'running' || x.status === 'queued' || x.status === 'paused'; }],
    ['problem', 'Ke kontrole', function (x) { return x.status === 'failed' || x.status === 'review'; }]
  ];
  var $ = function (id) { return document.getElementById(id); };
  var sel = new Set();
  var filter = 'queue', data = null, lastKey = '';

  function visible() { return data.tasks.filter(FILTERS.filter(function (f) { return f[0] === filter; })[0][2]); }

  var SHOWN = 30, expanded = false;

  // an action as an icon button (the label is the tooltip and for screen readers)
  var ICONS = {
    edit: 'M4 20h4L19 9l-4-4L4 16zM14 6l4 4',
    pause: 'M8 5v14M16 5v14',
    remove: 'M5 7h14M10 11v6M14 11v6M6 7l1 12h10l1-12M9 7V4h6v3'
  };
  function svg(d) {
    var ns = 'http://www.w3.org/2000/svg', s = document.createElementNS(ns, 'svg'), p = document.createElementNS(ns, 'path');
    s.setAttribute('viewBox', '0 0 24 24'); s.setAttribute('aria-hidden', 'true'); s.setAttribute('class', 'ico');
    p.setAttribute('d', d); p.setAttribute('fill', 'none'); p.setAttribute('stroke', 'currentColor'); p.setAttribute('stroke-width', '2');
    p.setAttribute('stroke-linecap', 'round'); p.setAttribute('stroke-linejoin', 'round');
    s.appendChild(p);
    return s;
  }
  function iconBtn(el, icon, label, danger) {
    el.className = 'btn icon small ibtn' + (danger ? ' danger' : '');
    el.title = label; el.setAttribute('aria-label', label);
    el.appendChild(svg(ICONS[icon]));
    return el;
  }
  function row(x) {
    var tr = document.createElement('div'); tr.className = 'qrow' + (sel.has(x.id) ? ' sel' : '') + (x.status === 'queued' || x.status === 'paused' ? ' wait' : '');
    var cb = document.createElement('input');
    cb.type = 'checkbox'; cb.checked = sel.has(x.id); cb.setAttribute('aria-label', 'Vybrat ' + x.label);
    cb.addEventListener('change', function () { if (cb.checked) sel.add(x.id); else sel.delete(x.id); tr.classList.toggle('sel', cb.checked); updateButtons(); });
    tr.appendChild(cb);

    var main = document.createElement('div'); main.className = 'qmain';
    var title = x.kind === 'import' ? document.createElement('span') : document.createElement('a');
    title.className = 'qtitle';
    if (x.kind === 'import') title.textContent = x.label + (x.key.indexOf('series:') === 0 ? ' (seriál)' : '');
    else { title.href = '/admin/titles/' + x.title_id; title.textContent = x.label; }
    var sub = document.createElement('div'); sub.className = 'qsub';
    sub.textContent = (NAME[x.kind] || x.name) + (x.detail ? ' · ' + (x.detail.length > 160 ? x.detail.slice(0, 160) + '…' : x.detail) : '');
    if (x.detail) sub.title = x.detail;
    main.appendChild(title); main.appendChild(sub); tr.appendChild(main);

    var pill = document.createElement('span'); pill.className = 'pill st-' + (PILL[x.status] || x.status); pill.textContent = STATE[x.status] || x.status; tr.appendChild(pill);

    var acts = document.createElement('div'); acts.className = 'qacts';
    function btn(text, key, cls) {
      var b = document.createElement('button'); b.type = 'button'; b.className = 'btn small' + (cls ? ' ' + cls : ''); b.textContent = text;
      b.addEventListener('click', function () { act(key, [x.id]); });
      return b;
    }
    if (x.status === 'failed' || x.status === 'review') acts.appendChild(btn('Zkusit znovu', 'retry'));
    if (x.status === 'paused') acts.appendChild(btn('Pokračovat', 'retry'));
    if (x.kind === 'import' && x.status !== 'running') {
      var edit = document.createElement('a'); edit.href = '/admin/importer/add?edit=' + encodeURIComponent(x.key);
      acts.appendChild(iconBtn(edit, 'edit', 'Upravit'));
    }
    if (x.status === 'queued') {
      var pause = document.createElement('button'); pause.type = 'button';
      pause.addEventListener('click', function () { act('pause', [x.id]); });
      acts.appendChild(iconBtn(pause, 'pause', 'Pozastavit'));
    }
    if (x.status !== 'running') {
      var del = document.createElement('button'); del.type = 'button';
      del.addEventListener('click', function () { act('dismiss', [x.id]); });
      acts.appendChild(iconBtn(del, 'remove', 'Odebrat z fronty', true));
    }
    tr.appendChild(acts);
    return tr;
  }

  function renderFilters() {
    var box = $('filters'); box.replaceChildren();
    FILTERS.forEach(function (f) {
      var b = document.createElement('button'); b.type = 'button'; b.className = 'btn small' + (f[0] === filter ? ' is-on' : ''); b.setAttribute('aria-pressed', f[0] === filter);
      b.textContent = f[1] + ' ' + data.tasks.filter(f[2]).length;
      b.addEventListener('click', function () { filter = f[0]; expanded = false; lastKey = ''; render(); });
      box.appendChild(b);
    });
  }
  function updateButtons() {
    $('sel-count').textContent = sel.size ? 'vybráno ' + sel.size : 'Pro akce nejdřív vyber položky';
    ['do-retry', 'do-pause', 'do-dismiss'].forEach(function (id) { $(id).disabled = sel.size === 0; });
    if (data) { var v = visible(); $('all').checked = v.length > 0 && v.every(function (x) { return sel.has(x.id); }); }
  }
  function render() {
    var k = JSON.stringify([data.tasks, filter]);
    if (k !== lastKey) {
      lastKey = k;
      // a selected task that is gone (it finished) is no longer selected
      var ids = new Set(data.tasks.map(function (x) { return x.id; }));
      sel.forEach(function (id) { if (!ids.has(id)) sel.delete(id); });
      var rows = $('rows'), list = visible(), nodes = [];
      list.sort(function (p, q) { return RANKS[p.status] - RANKS[q.status]; });
      (expanded ? list : list.slice(0, SHOWN)).forEach(function (x) { nodes.push(row(x)); });
      if (list.length > SHOWN) {
        var more = document.createElement('button'); more.type = 'button'; more.className = 'qmore';
        more.textContent = expanded ? 'Zobrazit méně ▴' : 'Zobrazit dalších ' + (list.length - SHOWN) + ' ▾';
        more.addEventListener('click', function () { expanded = !expanded; lastKey = ''; render(); });
        nodes.push(more);
      }
      rows.replaceChildren.apply(rows, nodes);
      $('empty').hidden = list.length > 0;
      renderFilters();
    }
    updateButtons();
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
      var b = d.budget, dots = $('b-dots'); dots.replaceChildren();
      for (var i = 0; i < b.limit; i++) { var dot = document.createElement('i'); dot.className = i < b.used ? 'on' : ''; dots.appendChild(dot); }
      $('b-text').textContent = b.used + ' / ' + b.limit;
      $('b-next').textContent = b.next_in_seconds > 0 ? '· další dotaz za ' + b.next_in_seconds + ' s' : '· volno';
      if (d.catalog.error) $('msg').textContent = 'Katalog se nepodařilo načíst: ' + d.catalog.error;
      render();
      renderLog(d.log || []);
    }).catch(function () { $('msg').textContent = 'Server neodpovídá.'; });
  }

  function post(fields, url) {
    var body = new URLSearchParams();
    body.append('_csrf', csrf);
    Object.keys(fields).forEach(function (k) { [].concat(fields[k]).forEach(function (v) { body.append(k, v); }); });
    return fetch(url, { method: 'POST', credentials: 'same-origin', body: body }).then(function (r) {
      if (!r.ok) throw new Error('HTTP ' + r.status);
      return r.json();
    });
  }
  function say(text) { $('msg').textContent = text; }
  var DONE = { retry: 'Zařazeno znovu: ', pause: 'Pozastaveno: ', dismiss: 'Odebráno: ' };
  function act(kind, ids) {
    if (!ids.length) return;
    if (kind === 'dismiss' && ids.length > 1 && !window.confirm('Odebrat ' + ids.length + ' vybraných položek z fronty? To, co už je v katalogu, zůstane.')) return;
    post({ ids: ids }, URLS[kind]).then(function (j) { sel.clear(); lastKey = ''; tick(); say(DONE[kind] + j.n + (j.n < ids.length ? ' z ' + ids.length : '') + '.'); })
      .catch(function (e) { say('Chyba: ' + e.message); });
  }
  $('do-retry').addEventListener('click', function () { act('retry', Array.from(sel)); });
  $('do-pause').addEventListener('click', function () { act('pause', Array.from(sel)); });
  $('do-dismiss').addEventListener('click', function () { act('dismiss', Array.from(sel)); });
  $('all').addEventListener('change', function (ev) {
    visible().forEach(function (x) { if (ev.target.checked) sel.add(x.id); else sel.delete(x.id); });
    lastKey = ''; render();
  });
  tick(); setInterval(tick, 2000);
})();
