// Queue: the imports and the actions on titles that wait, run, were paused, failed or need a look (the successful ones are gone),
// the selection and the buttons that retry, pause or remove them, the request budget of prehraj.to and the log.
(function () {
  'use strict';
  var root = document.getElementById('importer');
  if (!root) return;
  var csrf = root.dataset.csrf, stateURL = root.dataset.state;
  var URLS = { retry: root.dataset.retry, dismiss: root.dataset.dismiss, accept: root.dataset.accept, discard: root.dataset.discard, pause: root.dataset.pause, pick: root.dataset.pick, top: root.dataset.top, dropkept: root.dataset.dropkept };
  var NAME = { import: 'Import', update: 'Aktualizovat', images: 'Aktualizovat', metadata: 'Aktualizovat', links: 'Zkontrolovat odkazy', prehraj: 'Najít na přehraj.to (nahrazeno reimportem)' };
  var WHY = { chosen: 'vybraná', alternative: 'další možnost', other_length: 'jiná délka než díl', other_season: 'řada, kterou seriál nemá (jiný seriál?)', other_year: 'pravděpodobně jiná verze (rok v názvu)', too_short: 'kratší', too_long: 'delší' };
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
    top: 'M12 19V6M6 11l6-6 6 6M5 3h14',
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
  // an import that a worker took but that still waits for the search on prehraj.to (it goes one title at a time) is waiting, not running
  function waitingForSearch(x) { return x.status === 'running' && /^queued: /.test(x.detail || ''); }
  function row(x) {
    var shownDetail = waitingForSearch(x) ? x.detail.replace(/^queued: /, '') : (x.detail || '');
    var tr = document.createElement('div'); tr.className = 'qrow' + (sel.has(x.id) ? ' sel' : '') + (x.status === 'queued' || x.status === 'paused' || waitingForSearch(x) ? ' wait' : '');
    var cb = document.createElement('input');
    cb.type = 'checkbox'; cb.checked = sel.has(x.id); cb.setAttribute('aria-label', 'Vybrat ' + x.label);
    cb.addEventListener('change', function () { if (cb.checked) sel.add(x.id); else sel.delete(x.id); tr.classList.toggle('sel', cb.checked); updateButtons(); });
    tr.appendChild(cb);

    var main = document.createElement('div'); main.className = 'qmain';
    var inCatalog = x.kind !== 'import' || x.title_id > 0; // an import links to its title once the title is in the catalog
    var title = inCatalog ? document.createElement('a') : document.createElement('span');
    title.className = 'qtitle';
    if (inCatalog) title.href = '/admin/titles/' + x.title_id;
    title.textContent = x.label + (x.kind === 'import' && x.key.indexOf('series:') === 0 ? ' (seriál)' : '');
    var sub = document.createElement('div'); sub.className = 'qsub';
    var hasNotes = x.notes && x.notes.length > 0; // the findings of an import: a short line here, the episodes on request below
    var shortDetail = hasNotes ? notesSummary(x.notes) : (shownDetail.length > 260 ? shownDetail.slice(0, 260) + '…' : shownDetail);
    var subText = (x.reimport ? 'Reimport' : (NAME[x.kind] || x.name)) + (shortDetail ? ' · ' + shortDetail : '');
    subText.split(/(https?:\/\/[^\s…]+)/).forEach(function (part) { // the addresses in the note are links
      if (/^https?:\/\//.test(part)) {
        var a = document.createElement('a'); a.href = part; a.target = '_blank'; a.rel = 'noopener noreferrer'; a.textContent = part.replace(/^https?:\/\/(www\.)?/, '');
        sub.appendChild(a);
      } else if (part) sub.appendChild(document.createTextNode(part));
    });
    if (shownDetail) sub.title = shownDetail;
    main.appendChild(title); main.appendChild(sub);
    if (x.status === 'running' && x.total > 0) { // how far a long import is (episodes looked up, images fetched)
      var bar = document.createElement('progress'); bar.className = 'qprog'; bar.max = x.total; bar.value = Math.min(x.done, x.total);
      bar.setAttribute('aria-label', 'Průběh: ' + x.done + ' z ' + x.total);
      main.appendChild(bar);
    }
    if ((x.collections && x.collections.length) || (x.tags && x.tags.length)) { // what the title is filed under
      var filed = document.createElement('div'); filed.className = 'qfiled';
      (x.collections || []).forEach(function (c) { var p = document.createElement('span'); p.className = 'pill coll'; p.textContent = c; filed.appendChild(p); });
      (x.tags || []).forEach(function (t) { var p = document.createElement('span'); p.className = 'pill'; p.textContent = t; filed.appendChild(p); });
      main.appendChild(filed);
    }
    var links = document.createElement('div'); links.className = 'qlinks';
    if (hasNotes) links.appendChild(modalButton('Podrobnosti', 'Co import našel: chybějící díly a další', function () { openModal(x.label + ': podrobnosti', notesBody(x.notes)); }));
    if (x.candidates && x.candidates.length) {
      links.appendChild(modalButton('Nahrávky k výběru (' + x.candidates.length + ')', 'Nahrávky, ze kterých můžeš vybrat', function () {
        var dlg = null;
        dlg = openModal(x.label + ': nahrávky k výběru', candidatesBody(x, function () { if (dlg) dlg.close(); }));
      }));
    }
    if (x.status === 'failed' || x.status === 'review') { // where to look at the title by hand
      [['V katalogu', x.title_id > 0 ? '/title.html?id=' + x.title_id : '', 'Otevřít titul v katalogu'], ['ČSFD', x.csfd_url, 'Otevřít na ČSFD'], ['TMDB', x.tmdb_url, 'Otevřít na TMDB'], ['přehraj.to', x.search_url, 'Hledat na přehraj.to']].forEach(function (l) {
        if (!l[1]) return;
        var a = document.createElement('a'); a.className = 'xlink'; a.href = l[1]; a.target = '_blank'; a.rel = 'noopener noreferrer';
        a.textContent = l[0]; a.title = l[2];
        links.appendChild(a);
      });
    }
    if (links.children.length) main.appendChild(links);
    tr.appendChild(main);

    var waiting = waitingForSearch(x);
    var pill = document.createElement('span'); pill.className = 'pill st-' + (waiting ? 'queued' : (PILL[x.status] || x.status)); pill.textContent = waiting ? 'čeká' : (STATE[x.status] || x.status); tr.appendChild(pill);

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
    if (x.status === 'queued' || x.status === 'paused') {
      var top = document.createElement('button'); top.type = 'button';
      top.addEventListener('click', function () { act('top', [x.id]); });
      acts.appendChild(iconBtn(top, 'top', 'Na začátek fronty'));
    }
    if (x.status === 'queued') {
      var pause = document.createElement('button'); pause.type = 'button';
      pause.addEventListener('click', function () { act('pause', [x.id]); });
      acts.appendChild(iconBtn(pause, 'pause', 'Pozastavit'));
    }
    if (x.status === 'failed' || x.status === 'review') {
      if (x.kind !== 'import' || x.status === 'review') {
        acts.appendChild(btn('Je to OK', 'accept')).title = 'Výsledek je v pořádku: úloha zmizí a to, co hlásila, se u titulu příště nehlásí. Titul se dál aktualizuje.';
      }
      var kept = (x.notes || []).filter(function (n) { return n.kind === 'kept'; })[0];
      if (x.reimport && x.status === 'review' && kept && kept.count) {
        acts.appendChild(btn('Smazat nenalezené (' + kept.count + ')', 'dropkept', 'danger')).title = 'Smaže díly, které reimport znovu nenašel (zbytky špatného importu). Jde to vrátit tlačítkem Vrátit reimport u titulu.';
      }
      if (x.kind === 'import') {
        acts.appendChild(btn('Zahodit', 'discard', 'danger')).title = x.created ? 'Vzdát import: úloha zmizí a titul, který import založil, se smaže' : 'Vzdát import: úloha zmizí';
      }
    } else if (x.status !== 'running') {
      var del = document.createElement('button'); del.type = 'button';
      del.addEventListener('click', function () { act('dismiss', [x.id]); });
      acts.appendChild(iconBtn(del, 'remove', 'Odebrat z fronty', true));
    }
    tr.appendChild(acts);
    return tr;
  }

  // the findings of an import in a few words, and the same with the episodes in a box that opens
  function plural(n, one, few, many) { return n + ' ' + (n === 1 ? one : (n >= 2 && n <= 4 ? few : many)); }
  var NOTE_TEXT = {
    missing: function (n) { return 'chybí ' + plural(n.count, 'díl', 'díly', 'dílů'); },
    season_video: function (n) { return plural(n.count, 'řada nahrazena', 'řady nahrazeny', 'řad nahrazeno') + ' jedním videem celé řady (díly byly neúplné)'; },
    season_video_kept: function (n) { return 'video celé řady nalezeno u ' + plural(n.count, 'řady', 'řad', 'řad') + ', vlastní díly titulu se nenahrazují (nahradí je reimport, pokud jsou neúplné)'; },
    progress: function (n) { return 'nalezeno ' + n.count + ' z ' + n.total; },
    above: function (n) { return plural(n.count, 'díl číslovaný', 'díly číslované', 'dílů číslovaných') + ' nad počet v databázi'; },
    not_added: function (n) { return plural(n.count, 'nalezený díl', 'nalezené díly', 'nalezených dílů') + ' nepřidáno (řada má díly jiné délky)'; },
    no_season: function (n) { return plural(n.count, 'nalezený díl', 'nalezené díly', 'nalezených dílů') + ' nepřidáno (titul tu řadu nemá)'; },
    other_length: function (n) { return plural(n.count, 'nahrávka', 'nahrávky', 'nahrávek') + ' jiné délky než díl'; },
    unnumbered: function () { return 'díly bez čísel v názvech, řazeno podle abecedy'; },
    kept: function (n) { return plural(n.count, 'díl', 'díly', 'dílů') + ' reimport nenašel, ponecháno'; },
    other: function (n) { return n.text; }
  };
  function noteText(n) { return (NOTE_TEXT[n.kind] || function () { return n.text || n.kind; })(n); }
  function notesSummary(notes) {
    return notes.map(function (n) { return noteText(n); }).join(' · ');
  }
  // "1x05" -> season 1, episode 5: the episodes grouped by season, so a hundred codes are a few short lines
  function bySeason(codes) {
    var groups = {}, order = [];
    codes.forEach(function (c) {
      var m = /^(\d+)x(\d+)$/.exec(c); if (!m) return;
      if (!groups[m[1]]) { groups[m[1]] = []; order.push(m[1]); }
      groups[m[1]].push(parseInt(m[2], 10));
    });
    return order.map(function (se) {
      var eps = groups[se], parts = [], i = 0;
      while (i < eps.length) { // 3, 4, 5, 9 -> 3–5, 9
        var j = i; while (j + 1 < eps.length && eps[j + 1] === eps[j] + 1) j++;
        parts.push(j > i + 1 ? eps[i] + '–' + eps[j] : eps.slice(i, j + 1).join(', '));
        i = j + 1;
      }
      return se + '. řada: ' + parts.join(', ') + ' (' + eps.length + ')';
    });
  }
  // the findings and the recordings to choose from open over the page, so a row of the queue stays one row
  function openModal(heading, body) {
    var dlg = document.createElement('dialog'), head = document.createElement('div'), h = document.createElement('h2'), x = document.createElement('button');
    dlg.className = 'qdlg'; dlg.setAttribute('aria-label', heading);
    head.className = 'qdlg-head'; h.textContent = heading;
    x.type = 'button'; x.className = 'btn small'; x.textContent = 'Zavřít';
    x.addEventListener('click', function () { dlg.close(); });
    dlg.addEventListener('close', function () { dlg.remove(); });
    dlg.addEventListener('click', function (ev) { if (ev.target === dlg) dlg.close(); }); // a click on the backdrop
    head.appendChild(h); head.appendChild(x); dlg.appendChild(head); dlg.appendChild(body);
    document.body.appendChild(dlg);
    if (dlg.showModal) dlg.showModal(); else dlg.setAttribute('open', '');
    return dlg;
  }
  function modalButton(text, title, build) {
    var b = document.createElement('button'); b.type = 'button'; b.className = 'xlink dlglink'; b.textContent = text; b.title = title;
    b.addEventListener('click', function () { build(); });
    return b;
  }
  function notesBody(notes) {
    var box = document.createElement('div'); box.className = 'qnotes';
    notes.forEach(function (n) {
      var item = document.createElement('div'); item.className = 'qnote';
      var head = document.createElement('b'); head.textContent = noteText(n); item.appendChild(head);
      if (n.codes && n.codes.length) {
        bySeason(n.codes).forEach(function (line) {
          var p = document.createElement('div'); p.className = 'qnote-line'; p.textContent = line; item.appendChild(p);
        });
      }
      (n.seasons || []).forEach(function (se) {
        var p = document.createElement('div'); p.className = 'qnote-line';
        p.textContent = se.season + '. řada' + (se.total ? ': nalezeno ' + se.found + ' z ' + se.total + ' dílů' : '');
        item.appendChild(p);
      });
      box.appendChild(item);
    });
    return box;
  }

  function fmtDur(sec) {
    if (!sec) return '';
    var h = Math.floor(sec / 3600), m = Math.floor(sec % 3600 / 60), s2 = sec % 60;
    return (h ? h + ':' + (m < 10 ? '0' : '') : '') + m + ':' + (s2 < 10 ? '0' : '') + s2;
  }
  // the recordings the owner may choose in the review: a film takes one as its recording, a series assigns one to an episode
  function candidatesBody(x, close) {
    var box = document.createElement('div'); box.className = 'qcands';
    var hint = document.createElement('p'); hint.className = 'hint';
    hint.textContent = x.series ? 'Nahrávku jiné délky (třeba kompilaci) můžeš přiřadit k dílu, například 1x01. Import pak proběhne znovu.'
      : 'Vyber správnou nahrávku, nebo zamítni vybranou; zamítnutá se pro tento titul už nikdy nevybere. Import pak proběhne znovu.';
    box.appendChild(hint);
    x.candidates.forEach(function (c) {
      var li = document.createElement('div'); li.className = 'qcand';
      var a = document.createElement('a'); a.href = c.url; a.target = '_blank'; a.rel = 'noopener noreferrer'; a.textContent = c.title || c.url;
      li.appendChild(a);
      var meta = document.createElement('span'); meta.className = 'dim';
      meta.textContent = [fmtDur(c.duration_sec), c.size_mb ? Math.round(c.size_mb) + ' MB' : '', WHY[c.why] || c.why].filter(Boolean).join(' · ');
      li.appendChild(meta);
      if (x.series) {
        var code = document.createElement('input'); code.type = 'text'; code.size = 5; code.placeholder = '1x01'; code.setAttribute('aria-label', 'Díl pro ' + (c.title || c.url));
        var b = document.createElement('button'); b.type = 'button'; b.className = 'btn small'; b.textContent = 'Přiřadit k dílu';
        b.addEventListener('click', function () {
          if (!/^\s*(\d+x\d+|s\d+\s*e\d+)\s*$/i.test(code.value)) { say('Díl zadej jako 1x05.', true); code.focus(); return; }
          close(); pick(x, { url: c.url, episode: code.value.trim() });
        });
        li.appendChild(code); li.appendChild(b);
      } else if (c.chosen) {
        var r = document.createElement('button'); r.type = 'button'; r.className = 'btn small danger'; r.textContent = 'Zamítnout';
        r.title = 'Tahle nahrávka není ten film: už se nevybere a import proběhne znovu';
        r.addEventListener('click', function () { close(); pick(x, { url: c.url, reject: '1' }); });
        li.appendChild(r);
      } else {
        var u = document.createElement('button'); u.type = 'button'; u.className = 'btn small'; u.textContent = 'Použít';
        u.addEventListener('click', function () { close(); pick(x, { url: c.url }); });
        li.appendChild(u);
      }
      box.appendChild(li);
    });
    return box;
  }
  function pick(x, fields) {
    var q = x.created ? 'Import se spustí znovu s touto volbou a titul „' + x.label + '“, který minule založil, se smaže a naimportuje znovu. Pokračovat?'
      : (x.title_id > 0 ? 'Titul „' + x.label + '“ se přeimportuje s touto volbou: nahradí se jeho odkazy a obrázky z nahrávek. Pokračovat?' : '');
    var go = function () {
      fields.id = x.id;
      post(fields, URLS.pick).then(function () { lastKey = ''; tick(); say('Uloženo, import poběží znovu.'); })
        .catch(function (e) { say('Chyba: ' + e.message, true); });
    };
    if (q) window.askConfirm(q, 'Pokračovat').then(function (ok) { if (ok) go(); }); else go();
  }

  function renderFilters() {
    var box = $('filters'); box.replaceChildren();
    FILTERS.forEach(function (f) {
      var b = document.createElement('button'); b.type = 'button'; b.className = 'btn small' + (f[0] === filter ? ' is-on' : ''); b.setAttribute('aria-pressed', f[0] === filter);
      var n = data.tasks.filter(f[2]).length;
      b.appendChild(document.createTextNode(f[1]));
      if (n || f[0] === 'queue') { var badge = document.createElement('span'); badge.className = 'badge' + (f[0] === 'problem' ? ' warn' : ''); badge.textContent = n; b.appendChild(badge); }
      b.addEventListener('click', function () { filter = f[0]; expanded = false; lastKey = ''; render(); });
      box.appendChild(b);
    });
  }
  function updateButtons() {
    $('sel-count').textContent = sel.size ? 'vybráno ' + sel.size : 'Pro akce nejdřív vyber položky';
    var prob = filter === 'problem';
    $('do-retry').textContent = prob ? 'Zkusit znovu' : 'Pokračovat';
    $('do-pause').hidden = prob;
    $('do-top').hidden = prob;
    $('do-dismiss').hidden = prob;
    $('do-accept').hidden = !prob;
    $('do-discard').hidden = !prob;
    ['do-retry', 'do-pause', 'do-top', 'do-dismiss', 'do-accept', 'do-discard'].forEach(function (id) { $(id).disabled = sel.size === 0; });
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

  // the log of a period: the server filters it (from memory when it holds the period, from the file otherwise)
  var logURL = root.dataset.log, logKey = '', logTimer = null;
  var RANGES = { '5m': 5, '15m': 15, '1h': 60, '1d': 1440, start: 0 };
  try { var savedRange = localStorage.getItem('importer-log-range'); if (savedRange && RANGES[savedRange] !== undefined) $('log-range').value = savedRange; } catch (e) { /* no storage */ }
  function renderLog(lines, limit) {
    var box = $('log');
    var key = lines.length + '|' + (lines.length ? lines[lines.length - 1].at : '');
    if (key === logKey) return; // nothing new: the scroll position stays
    logKey = key;
    var atEnd = box.scrollTop + box.clientHeight >= box.scrollHeight - 8;
    box.replaceChildren.apply(box, lines.map(function (l) {
      var row = document.createElement('div'); row.className = 'll ll-' + l.level;
      row.textContent = l.t + ' ' + l.level.toUpperCase().slice(0, 4) + ' ' + l.text;
      return row;
    }));
    $('log-count').textContent = lines.length >= limit ? 'posledních ' + limit + ' řádků' : lines.length + ' řádků';
    $('empty-log').hidden = lines.length > 0;
    if (atEnd) box.scrollTop = box.scrollHeight;
  }
  function loadLog() {
    var range = $('log-range').value, mins = RANGES[range];
    var since = mins ? new Date(Date.now() - mins * 60000).toISOString() : 'start';
    var u = logURL + '?level=' + encodeURIComponent($('log-level').value) + '&q=' + encodeURIComponent($('log-q').value.trim()) + '&since=' + encodeURIComponent(since);
    fetch(u, { cache: 'no-store', credentials: 'same-origin' }).then(function (r) { return r.json(); })
      .then(function (d) { renderLog(d.lines || [], d.limit || 3000); }).catch(function () { /* the next round tries again */ });
  }
  function reloadLog() { logKey = ''; loadLog(); }
  $('log-level').addEventListener('change', reloadLog);
  $('log-range').addEventListener('change', function () {
    try { localStorage.setItem('importer-log-range', $('log-range').value); } catch (e) { /* no storage */ }
    reloadLog();
  });
  $('log-q').addEventListener('input', function () { clearTimeout(logTimer); logTimer = setTimeout(reloadLog, 300); });

  function tick() {
    fetch(stateURL, { cache: 'no-store', credentials: 'same-origin' }).then(function (r) { return r.json(); }).then(function (d) {
      data = d;
      var b = d.budget, dots = $('b-dots'); dots.replaceChildren();
      for (var i = 0; i < b.limit; i++) { var dot = document.createElement('i'); dot.className = i < b.used ? 'on' : ''; dots.appendChild(dot); }
      $('b-text').textContent = b.used + ' / ' + b.limit;
      $('b-next').textContent = b.next_in_seconds > 0 ? '· další dotaz za ' + b.next_in_seconds + ' s' : '· volno';
      if (d.catalog.error) toast('Katalog se nepodařilo načíst: ' + d.catalog.error, true);
      render();
    }).catch(function () { toast('Server neodpovídá.', true); });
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
  function say(text, bad) { toast(text, bad); }
  var DONE = { retry: 'Zařazeno znovu: ', pause: 'Pozastaveno: ', dismiss: 'Odebráno z fronty: ', accept: 'Odsouhlaseno: ', discard: 'Zahozeno: ', top: 'Na začátek fronty: ', dropkept: 'Smazány nenalezené díly: ' };
  // the titles the selected imports made (retrying or discarding such an import deletes the title)
  function madeTitles(ids) {
    return data.tasks.filter(function (x) { return ids.indexOf(x.id) >= 0 && x.created; }).map(function (x) { return x.label; });
  }
  function act(kind, ids) {
    if (!ids.length) return;
    var made = madeTitles(ids), names = made.slice(0, 5).join(', ') + (made.length > 5 ? ' a další' : '');
    if (kind === 'discard') {
      var q = made.length ? 'Zahodit ' + (ids.length > 1 ? ids.length + ' importů' : 'import') + '? Smaže se i titul, který import založil: ' + names + '. Nejde to vrátit.'
        : 'Zahodit ' + (ids.length > 1 ? ids.length + ' vybraných položek' : 'položku') + '? Úloha zmizí z fronty.';
      window.askConfirm(q, 'Zahodit').then(function (ok) { if (ok) run(); });
      return;
    }
    if (kind === 'dropkept') {
      window.askConfirm('Smazat díly, které reimport znovu nenašel? Jde to vrátit tlačítkem „Vrátit reimport“ u titulu.', 'Smazat').then(function (ok) { if (ok) run(); });
      return;
    }
    if (kind === 'retry' && made.length) {
      window.askConfirm('Import se spustí znovu od začátku a titul, který minule založil, se smaže: ' + names + '. Pokračovat?', 'Zkusit znovu').then(function (ok) { if (ok) run(); });
      return;
    }
    if (kind === 'dismiss' && ids.length > 1) {
      window.askConfirm('Odebrat ' + ids.length + ' vybraných položek z fronty? Tituly v katalogu zůstanou beze změny.', 'Odebrat').then(function (ok) { if (ok) run(); });
      return;
    }
    run();
    function run() {
      post({ ids: ids }, URLS[kind]).then(function (j) {
        sel.clear(); lastKey = ''; tick();
        var msg = DONE[kind] + j.n + (j.n < ids.length ? ' z ' + ids.length : '') + '.';
        if (j.deleted && j.deleted.length) msg += ' Smazané tituly: ' + j.deleted.join(', ') + '.';
        if (j.kept && j.kept.length) msg += ' Zamčené tituly zůstaly: ' + j.kept.join(', ') + '.';
        say(msg);
      }).catch(function (e) { say('Chyba: ' + e.message, true); });
    }
  }
  $('do-retry').addEventListener('click', function () { act('retry', Array.from(sel)); });
  $('do-pause').addEventListener('click', function () { act('pause', Array.from(sel)); });
  $('do-top').addEventListener('click', function () { act('top', Array.from(sel)); });
  $('do-dismiss').addEventListener('click', function () { act('dismiss', Array.from(sel)); });
  $('do-accept').addEventListener('click', function () { act('accept', Array.from(sel)); });
  $('do-discard').addEventListener('click', function () { act('discard', Array.from(sel)); });
  $('all').addEventListener('change', function (ev) {
    visible().forEach(function (x) { if (ev.target.checked) sel.add(x.id); else sel.delete(x.id); });
    lastKey = ''; render();
  });
  tick(); setInterval(tick, 2000);
  loadLog(); setInterval(loadLog, 4000);
})();
