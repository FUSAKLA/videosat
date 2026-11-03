// Registers the service worker where the browser allows it (https or localhost; a plain http address on the LAN does not).
(function () {
  'use strict';
  if (!('serviceWorker' in navigator) || !window.isSecureContext) return;
  navigator.serviceWorker.register('/sw.js').catch(function () {});
})();
