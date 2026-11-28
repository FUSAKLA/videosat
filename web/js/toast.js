// The message after an action is a floating toast (see .toast in admin.css): a click closes it, a finished one is removed, and
// ?ok= / ?err= leave the address, so reloading the page does not show the message again.
(function () {
  var box = document.querySelector('.toasts');
  if (!box) return;
  function bind(t) {
    t.addEventListener('click', function () { t.remove(); });
    t.addEventListener('animationend', function (e) { if (e.animationName === 'toast-out') t.remove(); });
  }
  // a message that the page itself wrote into its content (a failed form) moves to the corner too
  document.querySelectorAll('main .toast').forEach(function (t) { box.appendChild(t); });
  box.querySelectorAll('.toast').forEach(bind);
  // a message of a script: toast('Uloženo') or toast('Nepovedlo se', true)
  window.toast = function (text, bad) {
    var same = false; // a message that repeats (a poll that keeps failing) is shown once
    box.querySelectorAll('.toast').forEach(function (o) { if (o.textContent === text) same = true; });
    if (same) return;
    var t = document.createElement('div');
    t.className = 'toast' + (bad ? ' bad' : '');
    t.setAttribute('role', bad ? 'alert' : 'status');
    t.textContent = text;
    bind(t);
    box.appendChild(t);
  };
  try {
    var u = new URL(location.href);
    if (u.searchParams.has('ok') || u.searchParams.has('err')) {
      u.searchParams.delete('ok');
      u.searchParams.delete('err');
      history.replaceState(history.state, '', u.pathname + u.search + u.hash);
    }
  } catch (e) { /* the address stays as it is */ }
})();
