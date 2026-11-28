// Settings → Appearance: choosing or dropping a picture uploads it at once (one step instead of choose and confirm).
(function () {
  'use strict';
  var form = document.getElementById('bg-upload'), input = document.getElementById('bg-file');
  if (!form || !input) return;
  var tile = form.querySelector('.gtile');
  function send() { if (input.files && input.files.length) { tile.classList.add('busy'); form.requestSubmit ? form.requestSubmit() : form.submit(); } }
  input.addEventListener('change', send);
  ['dragenter', 'dragover'].forEach(function (e) { tile.addEventListener(e, function (ev) { ev.preventDefault(); tile.classList.add('drop'); }); });
  ['dragleave', 'drop'].forEach(function (e) { tile.addEventListener(e, function () { tile.classList.remove('drop'); }); });
  tile.addEventListener('drop', function (ev) {
    ev.preventDefault();
    if (ev.dataTransfer && ev.dataTransfer.files && ev.dataTransfer.files.length) { input.files = ev.dataTransfer.files; send(); }
  });
})();
