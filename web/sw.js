/* Service worker (works only on https or localhost): keeps the static files (styles, scripts, icons) so that the app still has its look
   when the server is briefly unreachable and shows a short message offline. Pages are never cached: the state (filters, pins, the queue) must always come from the server. */
var CACHE = 'videosat-static-v1'; // a new name drops the cache of the older worker
var OFFLINE = '<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Videosat</title>' +
  '<body style="font:18px system-ui;background:#131316;color:#F1F1F3;display:flex;min-height:100vh;align-items:center;justify-content:center;text-align:center">' +
  '<p>Videosat není dostupný.<br>Zkontroluj, že server běží a jsi na stejné síti.</p>';

self.addEventListener('install', function () { self.skipWaiting(); });
self.addEventListener('activate', function (e) {
  e.waitUntil(caches.keys().then(function (keys) {
    return Promise.all(keys.filter(function (k) { return k !== CACHE; }).map(function (k) { return caches.delete(k); }));
  }).then(function () { return self.clients.claim(); }));
});

function isStatic(url) {
  return /^\/(css|js|icons)\//.test(url.pathname) || url.pathname === '/favicon.svg' || url.pathname === '/manifest.webmanifest';
}

self.addEventListener('fetch', function (e) {
  var req = e.request, url = new URL(req.url);
  if (req.method !== 'GET' || url.origin !== self.location.origin) { return; }
  if (isStatic(url)) { // from the server (so a changed file is never one reload late), the cache only when the server is not reachable
    // storage is optional: when the cache cannot be opened (a private window, a full disk) the file still comes from the server
    e.respondWith(caches.open(CACHE).catch(function () { return null; }).then(function (cache) {
      if (!cache) { return fetch(req); }
      return fetch(req).then(function (res) {
        // the write is part of the event, so the browser does not stop the worker before it is done; a failing cache never
        // replaces the answer of the server
        if (res.ok) { e.waitUntil(cache.put(req, res.clone()).catch(function () {})); }
        return res;
      })
        .catch(function () { return cache.match(req).then(function (hit) { return hit || Response.error(); }); });
    }));
  } else if (req.mode === 'navigate') {
    e.respondWith(fetch(req).catch(function () {
      return new Response(OFFLINE, { status: 503, headers: { 'Content-Type': 'text/html; charset=utf-8' } });
    }));
  }
});
