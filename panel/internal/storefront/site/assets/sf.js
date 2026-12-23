// The script of the storefront pages. The pages work without it; it adds the
// visitor statistics beacon, the click count of a hero under test, the
// contact form (which needs the proof-of-work check) and a few comforts.
(function () {
  'use strict';
  var d = document, body = d.body, lang = body.getAttribute('data-lang') || '';
  var preview = d.documentElement.hasAttribute('data-preview');

  // The customer app (checkout, account) continues in the page's language.
  try { if (lang && !preview) localStorage.setItem('iptvos.lang', lang); } catch (e) { /* private mode */ }

  function post(url, data, headers) {
    var h = { 'Content-Type': 'application/json', 'X-Requested-With': 'iptvos' };
    for (var k in headers || {}) h[k] = headers[k];
    return fetch(url, { method: 'POST', keepalive: true, credentials: 'same-origin', headers: h, body: JSON.stringify(data) });
  }

  // ---- visitor statistics: the panel's own beacon, no cookies ----
  function utm() {
    var none = { s: '', m: '', c: '', t: '' };
    try {
      var q = new URLSearchParams(location.search);
      var fresh = { s: q.get('utm_source') || '', m: q.get('utm_medium') || '', c: q.get('utm_campaign') || '', t: q.get('utm_term') || '' };
      if (fresh.s || fresh.c) { sessionStorage.setItem('iptvos.utm', JSON.stringify(fresh)); return fresh; }
      var kept = sessionStorage.getItem('iptvos.utm');
      return kept ? Object.assign(none, JSON.parse(kept)) : fresh;
    } catch (e) { return none; }
  }
  // A page view is sent once the page is shown to a person: not while the
  // browser only prerenders it. The referrer goes with the first beacon of
  // the page load; the "no such page" page sends notfound instead of a view;
  // a hero under test names its version, and a click on its button says so
  // (both counted once per session). When the
  // page is hidden or closed, leave says how many seconds it was visible
  // since the last beacon, so a visit of one page has a duration too.
  var seen = 0, shownAt = 0, sentRef = false;
  function visible() { return d.visibilityState !== 'hidden'; }
  function clock() { var s = seen + (shownAt ? Date.now() - shownAt : 0); seen = 0; shownAt = visible() ? Date.now() : 0; return Math.round(s / 1000); }
  function track(event, item) {
    if (preview || navigator.webdriver) return;
    try {
      var u = utm();
      var data = { p: location.pathname, e: event, i: item || '', w: innerWidth };
      if (event === 'leave') { data.d = clock(); if (!data.d) return; } else if (event !== 'mark') clock();
      if (event === 'mark') { data.i = ''; data.x = [item]; }
      if (event === 'view' && !sentRef) { data.r = d.referrer; sentRef = true; }
      if (event === 'view') {
        data.s = u.s; data.m = u.m; data.c = u.c; data.t = u.t;
        var marks = [], abs = d.querySelectorAll('[data-ab]');
        for (var i = 0; i < abs.length && marks.length < 8; i++) {
          var m = 'ab:' + abs[i].getAttribute('data-ab');
          if (marks.indexOf(m) < 0) marks.push(m);
        }
        if (marks.length) data.x = marks;
      }
      post('/api/a', data)['catch'](function () {});
    } catch (e) { /* statistics never break a page */ }
  }
  function start() {
    shownAt = visible() ? Date.now() : 0;
    track(body.hasAttribute('data-notfound') ? 'notfound' : 'view');
    d.addEventListener('visibilitychange', function () {
      if (visible()) { shownAt = Date.now(); return; }
      if (shownAt) track('leave');
    });
    addEventListener('pagehide', function () { if (shownAt) track('leave'); });
  }
  if (d.prerendering) d.addEventListener('prerenderingchange', start, { once: true }); else start();

  // ---- orders in another shop ----
  // A plan (or the trial) ordered in the shop the storefront sells through
  // takes the visit's campaign and referral tags along: the first tagged
  // page's, kept for the session. Tags the address has already stay.
  var PASS = ['utm_source', 'utm_medium', 'utm_campaign', 'utm_term', 'utm_content', 'ref', 'aff'];
  function passTags() {
    try {
      var q = new URLSearchParams(location.search), fresh = {}, any = false;
      for (var i = 0; i < PASS.length; i++) {
        var v = q.get(PASS[i]);
        if (v) { fresh[PASS[i]] = v.slice(0, 100); any = true; }
      }
      if (any) { sessionStorage.setItem('iptvos.pass', JSON.stringify(fresh)); return fresh; }
      return JSON.parse(sessionStorage.getItem('iptvos.pass') || '{}') || {};
    } catch (e) { return {}; }
  }
  var tags = passTags();
  var outLinks = d.querySelectorAll('a[data-pass], a[data-track="trial"]');
  for (var oi = 0; oi < outLinks.length; oi++) {
    var a = outLinks[oi];
    if (a.protocol !== 'https:' || a.host === location.host) continue;
    try {
      var u = new URL(a.href);
      for (var k in tags) if (PASS.indexOf(k) >= 0 && !u.searchParams.has(k)) u.searchParams.set(k, String(tags[k]));
      a.href = u.toString();
    } catch (e) { /* the link stays as it is */ }
  }

  d.addEventListener('click', function (ev) {
    var a = ev.target.closest && ev.target.closest('a');
    if (!a) return;
    // a plan or the trial was chosen
    var t = a.getAttribute('data-track');
    if (t) track(t, a.getAttribute('data-item') || '');
    // the call to action of a hero under test
    var ab = a.getAttribute('data-ab');
    if (ab) track('mark', 'abc:' + ab);
    // a link of the menu closes the menu
    var toggle = d.getElementById('sf-nav-toggle');
    if (toggle && toggle.checked && a.closest('.sf-nav')) toggle.checked = false;
  });

  // Escape and a click elsewhere close the menu and the language list.
  function closeLists(except) {
    var open = d.querySelectorAll('details.sf-lang[open]');
    for (var i = 0; i < open.length; i++) if (open[i] !== except) open[i].removeAttribute('open');
  }
  d.addEventListener('keydown', function (ev) {
    if (ev.key !== 'Escape') return;
    closeLists(null);
    var toggle = d.getElementById('sf-nav-toggle');
    if (toggle) toggle.checked = false;
  });
  d.addEventListener('click', function (ev) {
    closeLists(ev.target.closest ? ev.target.closest('details.sf-lang') : null);
  });

  // The bar at the bottom of a phone screen (clarity) steps aside while the
  // plans it points to are on screen. Without the script it simply stays.
  var dock = d.querySelector('[data-cy-dock]'), plans = d.getElementById('plans');
  if (dock && plans && 'IntersectionObserver' in window) {
    new IntersectionObserver(function (entries) {
      dock.classList.toggle('is-hidden', entries[0].isIntersecting);
    }).observe(plans.closest('section') || plans);
  }

  // The free trial card (a storefront option) opens after its delay or once
  // half the page is read, whichever comes first, and once per visit: not
  // again in this tab after it was shown. It takes no focus; "Not now" and
  // Escape close it. Without the script it stays hidden.
  var pop = d.getElementById('sf-pop');
  var popSeen = false;
  try { popSeen = sessionStorage.getItem('iptvos.pop') === '1'; } catch (e) { /* private mode */ }
  if (pop && (!popSeen || preview)) {
    var popTimer = 0;
    var popRead = function () {
      var h = d.documentElement.scrollHeight - innerHeight;
      if (h > 0 && scrollY >= h / 2) popOpen();
    };
    var popOpen = function () {
      clearTimeout(popTimer);
      removeEventListener('scroll', popRead);
      pop.hidden = false;
      try { if (!preview) sessionStorage.setItem('iptvos.pop', '1'); } catch (e) { /* private mode */ }
    };
    var popClose = function () {
      if (pop.contains(d.activeElement)) d.activeElement.blur();
      pop.hidden = true;
    };
    popTimer = setTimeout(popOpen, (Number(pop.getAttribute('data-delay')) || 25) * 1000);
    addEventListener('scroll', popRead, { passive: true });
    pop.addEventListener('click', function (ev) { if (ev.target.closest('[data-pop-close]')) popClose(); });
    d.addEventListener('keydown', function (ev) { if (ev.key === 'Escape' && !pop.hidden) popClose(); });
  }

  // ---- contact form ----
  // The form is protected by a proof-of-work puzzle (ALTCHA): the browser
  // looks for the number whose hash the server asked for. It starts when the
  // visitor begins to write, so sending does not have to wait for it.
  function hex(buf) {
    var b = new Uint8Array(buf), s = '';
    for (var i = 0; i < b.length; i++) s += (b[i] < 16 ? '0' : '') + b[i].toString(16);
    return s;
  }
  function solve() {
    return fetch('/api/altcha/config').then(function (r) { return r.json(); }).then(function (cfg) {
      if (!cfg.enabled) return '';
      return fetch('/api/altcha').then(function (r) { return r.json(); }).then(function (c) {
        var enc = new TextEncoder(), max = c.maxnumber || 1000000, n = 0;
        function step() {
          var tries = [];
          for (var i = 0; i < 500 && n <= max; i++, n++) {
            tries.push((function (k) {
              return crypto.subtle.digest(c.algorithm || 'SHA-256', enc.encode(c.salt + k)).then(function (h) { return hex(h) === c.challenge ? k : -1; });
            })(n));
          }
          if (!tries.length) throw new Error('no solution');
          return Promise.all(tries).then(function (res) {
            for (var j = 0; j < res.length; j++) {
              if (res[j] >= 0) return btoa(JSON.stringify({ algorithm: c.algorithm, challenge: c.challenge, number: res[j], salt: c.salt, signature: c.signature }));
            }
            return step();
          });
        }
        return step();
      });
    });
  }
  var forms = d.querySelectorAll('form[data-sf-contact]');
  Array.prototype.forEach.call(forms, function (form) {
    var puzzle = null, note = form.querySelector('.sf-form-note'), button = form.querySelector('button[type=submit]');
    function start() { if (!puzzle) puzzle = solve(); return puzzle; }
    form.addEventListener('focusin', start);
    function say(text, bad) {
      note.textContent = text;
      note.hidden = false;
      note.classList.toggle('is-error', !!bad);
    }
    form.addEventListener('submit', function (ev) {
      ev.preventDefault();
      if (!form.reportValidity()) return;
      var label = button.textContent;
      button.disabled = true;
      button.textContent = form.getAttribute('data-sending') || label;
      var data = {};
      Array.prototype.forEach.call(form.elements, function (el) { if (el.name) data[el.name] = el.value; });
      start().then(function (solution) {
        return post(form.action, data, solution ? { 'X-Altcha': solution } : {});
      }).then(function (r) {
        return r.json().then(function (j) { return { ok: r.ok, body: j }; });
      }).then(function (res) {
        if (res.ok) { say(res.body.message || '', false); form.reset(); }
        else say((res.body.error && res.body.error.message) || form.getAttribute('data-failed'), true);
      })['catch'](function () {
        say(form.getAttribute('data-failed'), true);
      }).then(function () {
        puzzle = null; // a solution counts once
        button.disabled = false;
        button.textContent = label;
      });
    });
  });
})();
