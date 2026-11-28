// Administration: a menu on the left that scrolls to the headings of the page (built from h1 and h2).
(function () {
  'use strict';
  var main = document.querySelector('main');
  if (!main || main.querySelector('[data-no-toc]')) return; // a page with its own tabs has no side menu
  var heads = [].slice.call(main.querySelectorAll('h1, h2')).filter(function (h) { return h.textContent.trim() && !h.hasAttribute('data-toc-skip'); });
  if (heads.length < (main.querySelector('[data-toc-skip]') ? 2 : 3)) return; // the title and at least two sections
  var nav = document.createElement('nav'), links = [];
  nav.className = 'toc'; nav.setAttribute('aria-label', 'Na stránce');
  heads.forEach(function (h, i) {
    if (!h.id) h.id = 'sec-' + (i + 1);
    var a = document.createElement('a');
    a.href = '#' + h.id; a.textContent = h.textContent;
    if (h.tagName === 'H1') a.className = 'top';
    nav.appendChild(a); links.push(a);
  });
  document.body.classList.add('has-toc');
  document.body.appendChild(nav);

  function mark() {
    var cur = 0;
    heads.forEach(function (h, i) { if (h.getBoundingClientRect().top < window.innerHeight * 0.3) cur = i; });
    links.forEach(function (a, i) { a.classList.toggle('on', i === cur); });
  }
  window.addEventListener('scroll', mark, { passive: true });
  mark();
})();
