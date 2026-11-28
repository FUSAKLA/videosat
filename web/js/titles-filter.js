// The type and state filters of the list of titles applies as soon as it is changed (the search is sent with Enter).
(function () {
  'use strict';
  [].forEach.call(document.querySelectorAll('form.toolbar select[name=type], form.toolbar select[name=state]'), function (sel) {
    sel.addEventListener('change', function () { sel.form.submit(); });
  });
})();
