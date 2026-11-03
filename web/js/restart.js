// After "save & restart": waits until the server answers again and returns to the settings.
(function () {
  'use strict';
  var tries = 0;
  function poll() {
    tries++;
    fetch('/healthz', { cache: 'no-store' }).then(function (r) {
      if (r.ok && tries > 2) { window.location.href = '/admin/settings'; } else { setTimeout(poll, 1000); }
    }).catch(function () { setTimeout(poll, 1000); });
  }
  setTimeout(poll, 1500);
})();
