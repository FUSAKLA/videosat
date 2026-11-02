// The type filter of the list of titles applies as soon as it is changed (the search is sent with Enter).
(function () {
  'use strict';
  var sel = document.querySelector('form.toolbar select[name=type]');
  if (sel) sel.addEventListener('change', function () { sel.form.submit(); });
})();
