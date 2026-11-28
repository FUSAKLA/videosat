// Administration: a confirmation (delete, replace the token...) as a dialog over the page instead of a page of its own. The text and the
// form come from the server's confirmation page (so the server still decides what is asked and the form is the usual one); without
// JavaScript the link just opens that page.
(function () {
  'use strict';
  // askConfirm(text, label) -> Promise<boolean>: the same dialog for the pages' own questions
  window.askConfirm = function (text, label) {
    if (!window.HTMLDialogElement) return Promise.resolve(window.confirm(text));
    return new Promise(function (resolve) {
      var dlg = document.createElement('dialog'), p = document.createElement('p'), act = document.createElement('div');
      var cancel = document.createElement('button'), ok = document.createElement('button'), answer = false;
      dlg.className = 'confirm-dlg'; dlg.setAttribute('aria-label', 'Potvrzení');
      p.textContent = text; act.className = 'actions';
      cancel.type = 'button'; cancel.className = 'btn'; cancel.textContent = 'Zrušit';
      ok.type = 'button'; ok.className = 'btn primary'; ok.textContent = label || 'Pokračovat';
      cancel.addEventListener('click', function () { dlg.close(); });
      ok.addEventListener('click', function () { answer = true; dlg.close(); });
      dlg.addEventListener('close', function () { dlg.remove(); resolve(answer); });
      act.appendChild(cancel); act.appendChild(ok); dlg.appendChild(p); dlg.appendChild(act);
      document.body.appendChild(dlg); dlg.showModal(); cancel.focus();
    });
  };
  // a button that asks first (data-ask, the label of the answer in data-ask-label): the answer clicks it again
  document.addEventListener('click', function (ev) {
    var b = ev.target && ev.target.closest ? ev.target.closest('button[data-ask]') : null;
    if (!b) return;
    if (b.dataset.asked === '1') { b.dataset.asked = ''; return; }
    ev.preventDefault();
    window.askConfirm(b.getAttribute('data-ask'), b.getAttribute('data-ask-label') || 'Pokračovat').then(function (ok) {
      if (ok) { b.dataset.asked = '1'; b.click(); }
    });
  });
  // a form of the catalog that asks first (data-confirm): the question is the dialog, the answer sends the form
  document.addEventListener('submit', function (ev) {
    var f = ev.target, q = f.getAttribute && f.getAttribute('data-confirm');
    if (!q || f.dataset.confirmed === '1') return;
    ev.preventDefault();
    window.askConfirm(q, 'Vynulovat').then(function (ok) { if (ok) { f.dataset.confirmed = '1'; f.submit(); } });
  });

  if (!window.HTMLDialogElement) return;

  function show(doc) {
    var box = doc.querySelector('[data-confirm]');
    if (!box) return false;
    var msg = box.querySelector('p'), form = box.querySelector('form');
    if (!msg || !form) return false;
    var dlg = document.createElement('dialog');
    dlg.className = 'confirm-dlg';
    dlg.setAttribute('aria-label', 'Potvrzení');
    var p = document.createElement('p');
    p.textContent = msg.textContent;
    var f = document.importNode(form, true);
    var actions = f.querySelector('.actions'), cancel = document.createElement('button');
    cancel.type = 'button'; cancel.className = 'btn'; cancel.textContent = 'Zrušit';
    cancel.addEventListener('click', function () { dlg.close(); });
    if (actions) {
      var old = actions.querySelector('a.btn');
      if (old) old.replaceWith(cancel); else actions.appendChild(cancel);
      actions.insertBefore(cancel, actions.firstChild); // the safe choice first, and it has the focus
    }
    dlg.appendChild(p); dlg.appendChild(f);
    dlg.addEventListener('close', function () { dlg.remove(); });
    document.body.appendChild(dlg);
    dlg.showModal();
    cancel.focus();
    return true;
  }
  function parse(html) { return new DOMParser().parseFromString(html, 'text/html'); }

  // links to the confirmation pages of the server
  var LINK = /^\/admin\/(?:(?:titles|seasons|episodes|media)\/[^/]+\/delete|titles\/[^/]+\/reset-progress|importer\/delete|downloads\/delete|settings\/token)(?:\?|$)/;
  document.addEventListener('click', function (ev) {
    if (ev.defaultPrevented || ev.button || ev.ctrlKey || ev.metaKey || ev.shiftKey) return;
    var a = ev.target.closest ? ev.target.closest('a[href]') : null;
    if (!a || a.target || !LINK.test(a.getAttribute('href'))) return;
    ev.preventDefault();
    var href = a.href;
    fetch(href, { credentials: 'same-origin', headers: { 'Accept': 'text/html' } }).then(function (r) { return r.text(); }).then(function (html) {
      if (!show(parse(html))) window.location.href = href;
    }).catch(function () { window.location.href = href; });
  });

  // the bulk delete of the ticked titles answers the POST with the confirmation page
  document.addEventListener('submit', function (ev) {
    var s = ev.submitter;
    if (!s || (s.value !== 'delete' && s.value !== 'progress') || !/\/admin\/bulk$/.test(s.getAttribute('formaction') || '')) return;
    ev.preventDefault();
    var form = ev.target;
    fetch(s.formAction, { method: 'POST', credentials: 'same-origin', body: new FormData(form, s) }).then(function (r) {
      if (r.redirected) { window.location.href = r.url; return null; } // e.g. nothing ticked: the page with the message
      return r.text();
    }).then(function (html) {
      if (html !== null && !show(parse(html))) form.submit();
    }).catch(function () { form.submit(); });
  });
})();
