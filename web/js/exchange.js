// The buttons of the import review: choose the same answer for every title that differs.
// Only the ordinary conflicts take part: a locked title is changed only by its own choice, never by a bulk button.
(function () {
  document.querySelectorAll('button[data-all]').forEach(function (b) {
    b.addEventListener('click', function () {
      var v = b.getAttribute('data-all');
      document.querySelectorAll('section[data-group="conflict"] input.choice[data-choice="' + v + '"]').forEach(function (r) { r.checked = true; });
    });
  });
})();
