// "Všechny štítky" next to the row of chips opens one panel instead of the row: the types and every tag once, with how many filters
// are on and a way to cancel them. The chips are links, so choosing one works as in the row (the page reloads with the filter);
// the panel stays open for the tab until it is folded.
(function () {
  'use strict';
  var row = document.querySelector('.chips-bar .tag-chips');
  if (!row || !row.children.length) return;
  var bar = row.closest('.chips-bar'), group = row.parentNode;
  var toggle = group.querySelector('.tags-toggle'); // the link to the picker (the fallback without scripts) becomes the toggle
  if (!toggle) return;
  var KEY = 'videosat.tags-open';
  var CHEVRON = '<svg class="ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M6 9l6 6 6-6" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"></path></svg>';
  toggle.setAttribute('role', 'button');
  toggle.setAttribute('aria-expanded', 'false');
  toggle.innerHTML = 'Všechny štítky ' + CHEVRON;

  function plural(n) { return n === 1 ? 'vybraný' : (n >= 2 && n <= 4 ? 'vybrané' : 'vybraných'); }
  function row2(label, chips) {
    var r = document.createElement('div'), l = document.createElement('span'), c = document.createElement('div');
    r.className = 'tp-row'; l.className = 'tp-label'; l.textContent = label; c.className = 'tp-chips';
    [].forEach.call(chips, function (x) { c.appendChild(x.cloneNode(true)); });
    r.appendChild(l); r.appendChild(c);
    return r;
  }
  var types = [].filter.call(group.children, function (c) { return c.classList.contains('filter') && !c.classList.contains('btn-reset') && !c.classList.contains('tags-toggle'); });
  var active = parseInt(bar.getAttribute('data-active') || '0', 10);
  var found = bar.getAttribute('data-found'), of = bar.getAttribute('data-of');

  var panel = document.createElement('div');
  panel.className = 'tags-panel';
  panel.hidden = true;
  panel.appendChild(row2('Typ', types));
  panel.appendChild(row2('Štítky', row.children));
  var foot = document.createElement('div');
  foot.className = 'tp-foot';
  var info = document.createElement('span');
  info.className = 'tp-info';
  var sel = document.createElement('b');
  sel.textContent = active + ' ' + plural(active);
  info.appendChild(sel);
  info.appendChild(document.createTextNode(' · ' + found + ' z ' + of + ' položek'));
  foot.appendChild(info);
  if (active > 0) {
    var cancel = document.createElement('a');
    cancel.className = 'tp-cancel'; cancel.href = '/'; cancel.textContent = 'Zrušit výběr';
    foot.appendChild(cancel);
  }
  var fold = document.createElement('button');
  fold.type = 'button'; fold.className = 'tp-fold';
  fold.innerHTML = 'Sbalit <svg class="ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M6 15l6-6 6 6" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"></path></svg>';
  foot.appendChild(fold);
  panel.appendChild(foot);
  bar.parentNode.insertBefore(panel, bar.nextSibling);

  function open(on) {
    panel.hidden = !on;
    bar.hidden = on;
    toggle.setAttribute('aria-expanded', on ? 'true' : 'false');
    try { if (on) window.sessionStorage.setItem(KEY, '1'); else window.sessionStorage.removeItem(KEY); } catch (e) { /* no storage */ }
    if (on) { var first = panel.querySelector('a'); if (first) first.focus({ preventScroll: true }); }
  }
  toggle.addEventListener('click', function (e) { e.preventDefault(); open(true); });
  fold.addEventListener('click', function () { open(false); toggle.focus(); });
  panel.addEventListener('keydown', function (e) { if (e.key === 'Escape') { open(false); toggle.focus(); } });
  var was = false;
  try { was = window.sessionStorage.getItem(KEY) === '1'; } catch (e) { /* no storage */ }
  if (was) open(true);
})();
