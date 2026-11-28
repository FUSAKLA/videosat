/* Browser diagnostics for the projector (DESIGN.md 9.9). A classic script on purpose (no modules) so that it runs everywhere. */
(function () {
  function $(id) { return document.getElementById(id); }
  function show(id, text) { $(id).textContent = text; }
  function now() { return Date.now(); }

  // 1. Keys
  var keyLog = [];
  var gotArrow = false;
  document.addEventListener('keydown', function (e) {
    if (e.key && e.key.indexOf('Arrow') === 0) { gotArrow = true; }
    keyLog.unshift(e.key + ' | ' + e.code + ' | ' + e.keyCode);
    keyLog = keyLog.slice(0, 20);
    show('keys', keyLog.join('\n'));
    show('keys-verdict', 'stránka dostává šipky: ' + (gotArrow ? 'ANO' : 'ne'));
  });
  show('keys-verdict', 'stránka dostává šipky: ne (zatím)');
  show('keys', '(stiskni klávesu)');

  // 2. Pointer: position, step, speed, time to cross the screen width
  var last = null;
  var speeds = [];
  var maxSpeed = 0;
  document.addEventListener('mousemove', function (e) {
    var t = now();
    var lines = ['x=' + e.clientX + ' y=' + e.clientY];
    if (last) {
      var dx = e.clientX - last.x, dy = e.clientY - last.y;
      var dist = Math.sqrt(dx * dx + dy * dy);
      var dt = Math.max(1, t - last.t);
      var speed = Math.round(dist / dt * 1000);
      if (dist > 0 && dt < 200) {
        speeds.unshift(speed);
        speeds = speeds.slice(0, 15);
        maxSpeed = Math.max(maxSpeed, speed);
      }
      lines.push('krok=' + Math.round(dist) + ' px za ' + dt + ' ms');
    }
    var avg = speeds.length ? Math.round(speeds.reduce(function (a, b) { return a + b; }, 0) / speeds.length) : 0;
    lines.push('rychlost (průměr z posledních) = ' + avg + ' px/s, max ' + maxSpeed);
    if (avg > 0) { lines.push('přejezd šířky ' + window.innerWidth + ' px ≈ ' + (window.innerWidth / avg).toFixed(1) + ' s'); }
    show('pointer', lines.join('\n'));
    last = { x: e.clientX, y: e.clientY, t: t };
  });
  show('pointer', '(pohni kurzorem)');

  // 3. Kliky
  var clicks = [];
  document.addEventListener('click', function (e) {
    clicks.unshift('klik x=' + e.clientX + ' y=' + e.clientY);
    clicks = clicks.slice(0, 8);
    show('clicks', clicks.join('\n'));
  });
  show('clicks', '(klikni)');

  // 4. Plocha
  show('screen', [
    'innerWidth=' + window.innerWidth, 'innerHeight=' + window.innerHeight,
    'devicePixelRatio=' + window.devicePixelRatio, navigator.userAgent
  ].join('\n'));

  // 5. Feature support
  function cs(prop, val) { return !!(window.CSS && CSS.supports && CSS.supports(prop, val)); }
  function focusVisible() {
    try { document.querySelector(':focus-visible'); return true; } catch (e) { return false; }
  }
  function flexGap() {
    var d = document.createElement('div');
    d.style.display = 'flex'; d.style.flexDirection = 'column'; d.style.rowGap = '1px';
    d.appendChild(document.createElement('div')); d.appendChild(document.createElement('div'));
    document.body.appendChild(d);
    var ok = d.scrollHeight === 1;
    document.body.removeChild(d);
    return ok;
  }
  var f = [
    ['ES moduly', 'noModule' in HTMLScriptElement.prototype],
    ['fetch', typeof fetch === 'function'],
    ['Promise', typeof Promise === 'function'],
    ['IntersectionObserver', typeof IntersectionObserver === 'function'],
    ['display: grid', cs('display', 'grid')],
    ['aspect-ratio', cs('aspect-ratio', '1 / 1')],
    [':focus-visible', focusVisible()],
    ['gap ve flexu', flexGap()],
    ['object-fit', cs('object-fit', 'cover')],
    ['custom properties', cs('--a', '0')],
    ['async/await', (function () { try { new Function('async function f(){await 1}'); return true; } catch (e) { return false; } })()],
    ['?. (optional chaining)', (function () { try { new Function('var a={};return a?.b'); return true; } catch (e) { return false; } })()],
    ['?? (nullish)', (function () { try { new Function('return 1??2'); return true; } catch (e) { return false; } })()],
    ['URLSearchParams', typeof URLSearchParams === 'function']
  ];
  // video codecs (local videos are MP4 with H.264 and AAC)
  var vid = document.createElement('video');
  [['video MP4 H.264 + AAC', 'video/mp4; codecs="avc1.640028, mp4a.40.2"'], ['video MP4 H.264 (1080p)', 'video/mp4; codecs="avc1.640028"'],
   ['video MP4 H.265', 'video/mp4; codecs="hvc1.1.6.L120.90"'], ['video WebM VP9', 'video/webm; codecs="vp9"'], ['zvuk AAC', 'audio/mp4; codecs="mp4a.40.2"']
  ].forEach(function (c) { f.push([c[0], !!(vid.canPlayType && vid.canPlayType(c[1]))]); });
  show('features', f.map(function (x) { return (x[1] ? 'ANO  ' : 'NE   ') + x[0]; }).join('\n'));

  // 6. Storage
  function storage(name) {
    try { var s = window[name]; s.setItem('t', '1'); var ok = s.getItem('t') === '1'; s.removeItem('t'); return ok ? 'funguje' : 'nefunguje'; }
    catch (e) { return 'nefunguje (' + e.name + ')'; }
  }
  show('storage', 'localStorage: ' + storage('localStorage') + '\nsessionStorage: ' + storage('sessionStorage'));

  // 7. Scrolling
  var scrollEvents = 0;
  window.addEventListener('scroll', function () {
    scrollEvents++;
    show('scroll', 'scroll událostí: ' + scrollEvents + '\nscrollY=' + Math.round(window.pageYOffset));
  });
  show('scroll', 'zkus rolovat kolečkem/šipkami\nvýška stránky=' + document.documentElement.scrollHeight);

  // 8. GIF: comparing two frames via canvas is not possible (cross-frame), hence a visual check + the load state
  var gif = $('gif');
  function gifState() { show('gif-info', 'GIF načten: ' + (gif.complete && gif.naturalWidth > 0 ? 'ANO' : 'ne') + '\nProužek se má posouvat zleva doprava.'); }
  gif.addEventListener('load', gifState);
  gifState();

  // 10. Target size test
  var hits = {};
  var tg = $('targets');
  [48, 72, 96].forEach(function (size) {
    hits[size] = 0;
    var box = document.createElement('div');
    box.style.width = size + 'px'; box.style.height = size + 'px'; box.style.lineHeight = size + 'px';
    box.textContent = size;
    box.addEventListener('click', function () { hits[size]++; update(); });
    tg.appendChild(box);
  });
  function update() { show('targets-info', Object.keys(hits).map(function (k) { return k + ' px: ' + hits[k] + ' kliků'; }).join('\n')); }
  update();

  // 11. Navigation: is the cursor position preserved?
  var step = location.search.indexOf('step=2') !== -1;
  var navInfo = $('nav-info');
  if (step) {
    $('nav').textContent = 'Zpět na krok 1';
    $('nav').setAttribute('href', '/diag.html');
  }
  var first = true;
  document.addEventListener('mousemove', function (e) {
    if (!first) { return; }
    first = false;
    try {
      if (step) {
        var prev = JSON.parse(sessionStorage.getItem('diagClick') || 'null');
        navInfo.textContent = 'první poloha po načtení: x=' + e.clientX + ' y=' + e.clientY +
          (prev ? '\nposlední klik předtím: x=' + prev.x + ' y=' + prev.y : '');
      }
    } catch (err) { /* storage may not work */ }
  });
  $('nav').addEventListener('click', function (e) {
    try { sessionStorage.setItem('diagClick', JSON.stringify({ x: e.clientX, y: e.clientY })); } catch (err) { /* ignored */ }
  });
  if (step) { show('nav-info', 'stránka krok 2: pohni kurzorem a porovnej polohu s polohou kliku'); }
})();
