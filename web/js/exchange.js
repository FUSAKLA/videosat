// The buttons of the import review: choose the same answer for every title that differs.
(function () {
  document.querySelectorAll('button[data-all]').forEach(function (b) {
    b.addEventListener('click', function () {
      var v = b.getAttribute('data-all');
      document.querySelectorAll('input.choice[data-choice="' + v + '"]').forEach(function (r) { r.checked = true; });
    });
  });
})();
