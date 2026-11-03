// The state and the result of the check of links / update of images and metadata (a run in the background); polled while
// the page is open. Used by the list of titles and by the queue.
(function () {
  'use strict';
  var $ = function (id) { return document.getElementById(id); };
  if (!$('rescan-state')) return;
  var idleText = $('rescan-state').textContent;

  function renderRescan(r) {
    if (!r) return;
    var st = $('rescan-state'), tbl = $('rescan-broken'), rows = $('rescan-rows'), PH = { links: 'kontrola odkazů', images: 'obnova obrázků', metadata: 'doplnění údajů' };
    var bar = $('rescan-bar');
    if (bar) { bar.parentNode.hidden = !r.running; var pct = r.total ? Math.min(100, 100 * r.done / r.total) : 0; bar.style.width = pct + '%'; bar.parentNode.setAttribute('aria-valuenow', Math.round(pct)); }
    if (r.running) st.textContent = 'Běží: ' + (PH[r.phase] || r.phase) + ' (' + r.done + ' / ' + r.total + ')';
    else if (r.finished && r.finished.indexOf('0001') !== 0) st.textContent = 'Poslední kontrola: ' + new Date(r.finished).toLocaleString('cs-CZ') + ', nefunkčních odkazů: ' + (r.broken || []).length + (r.refreshed ? ', obnoveno obrázků: ' + r.refreshed : '');
    else st.textContent = idleText;
    var key = JSON.stringify(r.broken || []);
    if (key === renderRescan.key) return;
    renderRescan.key = key;
    tbl.hidden = !(r.broken || []).length;
    rows.replaceChildren.apply(rows, (r.broken || []).map(function (b) {
      var tr = document.createElement('tr');
      function td(node) { var c = document.createElement('td'); c.appendChild(node); tr.appendChild(c); }
      var a = document.createElement('a'); a.href = '/admin/titles/' + b.title_id; a.textContent = b.title; td(a);
      td(document.createTextNode(b.where));
      var l = document.createElement('a'); l.href = b.url; l.rel = 'noopener noreferrer'; l.textContent = b.url; td(l);
      td(document.createTextNode(b.reason));
      return tr;
    }));
  }


  function tick() {
    fetch('/admin/importer/state.json', { cache: 'no-store', credentials: 'same-origin' }).then(function (r) { return r.json(); })
      .then(function (d) { renderRescan(d.rescan); }).catch(function () {});
  }
  tick();
  setInterval(tick, 3000);
})();
