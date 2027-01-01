/* IPTVOS set-top box portal (MAG / Smart STB / browser).
 * Plain ES5 on purpose: MAG 250-class boxes run a WebKit from ~2012.
 * Data comes from the panel's player_api.php and line API, exactly like the
 * IPTV apps, after a MAC login at <portal base>/stb/api/login – the base is
 * the line's own /s/<token> the page was loaded from. The box never sees a
 * password: it gets a session token (used in place of the password) that is
 * kept alive by a ping and renewed transparently when it ran out. */
(function () {
  'use strict';

  var CFG = window.PORTAL || {};
  var stage = document.getElementById('stage');
  var app = document.getElementById('app');

  // ---------------------------------------------------------------- helpers
  function esc(s) {
    return String(s == null ? '' : s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
  }
  // cssUrl makes s safe inside style="...url('…')": characters that end the
  // CSS string or url() are percent-encoded, then the attribute is escaped.
  function cssUrl(s) {
    return esc(String(s == null ? '' : s).replace(/[\s'"\\()]/g, function (c) {
      return '%' + ('0' + c.charCodeAt(0).toString(16).toUpperCase()).slice(-2);
    }));
  }
  function pad2(n) { return (n < 10 ? '0' : '') + n; }
  function hhmm(ts) { var d = new Date(ts * 1000); return pad2(d.getHours()) + ':' + pad2(d.getMinutes()); }
  function dur(sec) {
    sec = Math.max(0, Math.floor(sec || 0));
    var h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), s = sec % 60;
    return (h ? h + ':' + pad2(m) : m) + ':' + pad2(s);
  }
  function b64(s) {
    if (!s) return '';
    try { return decodeURIComponent(escape(window.atob(s))); } catch (e) { return s; }
  }
  function now() { return Date.now() / 1000; }
  function qs(o) {
    var out = [];
    for (var k in o) if (o.hasOwnProperty(k) && o[k] !== undefined && o[k] !== null) out.push(encodeURIComponent(k) + '=' + encodeURIComponent(o[k]));
    return out.join('&');
  }
  function xhr(method, url, body, cb) {
    var x = new XMLHttpRequest();
    x.open(method, url, true);
    x.timeout = 30000;
    if (body) x.setRequestHeader('Content-Type', 'application/x-www-form-urlencoded');
    x.onreadystatechange = function () {
      if (x.readyState !== 4) return;
      var data = null;
      try { data = x.responseText ? JSON.parse(x.responseText) : null; } catch (e) { data = null; }
      if (x.status >= 200 && x.status < 300) cb(null, data);
      else cb({ status: x.status, message: data && data.error ? data.error.message : 'HTTP ' + x.status, code: data && data.error ? data.error.code : '' }, data);
    };
    x.ontimeout = function () { cb({ status: 0, message: 'timeout' }); };
    x.send(body ? qs(body) : null);
  }
  var store = {
    get: function (k, d) { try { var v = window.localStorage.getItem('iptvos.' + k); return v ? JSON.parse(v) : d; } catch (e) { return d; } },
    set: function (k, v) { try { window.localStorage.setItem('iptvos.' + k, JSON.stringify(v)); } catch (e) { /* no storage */ } }
  };

  // ------------------------------------------------------------------ texts
  var TEXTS = {
    en: {
      live: 'Live TV', movies: 'Movies', series: 'Series', favorites: 'Favourites', all: 'All channels', cont: 'Continue watching',
      categories: 'Categories', channels: 'Channels', loading: 'Loading…', empty: 'Nothing here.', noepg: 'No programme information',
      ok: 'OK', back: 'Back', play: 'Play', resume: 'Resume at', fromstart: 'From start', fav: 'Favourite', archive: 'Archive',
      unlock: 'Unlock 18+', expires: 'Valid until', never: 'unlimited', conns: 'Connections', season: 'Season', episodes: 'Episodes',
      unknown_title: 'Device not activated', unknown_text: 'Ask your provider to activate this box. Device MAC:',
      error: 'Error', retry: 'OK: try again', pin_title: 'Enter PIN', pin_text: 'Adult content is locked.', wrongpin: 'Wrong PIN',
      added: 'Added to favourites', removed: 'Removed from favourites', archive_title: 'Watch again', noarchive: 'No archive for this channel',
      zap: 'Channel', next: 'Next', live_badge: 'LIVE', paused: 'Paused', expiry: 'Your subscription expires on', message: 'Message',
      portal_invalid: 'This portal address is not valid for your box. Enter the portal URL you got from your provider.'
    },
    de: {
      live: 'Live-TV', movies: 'Filme', series: 'Serien', favorites: 'Favoriten', all: 'Alle Kanäle', cont: 'Weiterschauen',
      categories: 'Kategorien', channels: 'Kanäle', loading: 'Lädt…', empty: 'Hier ist nichts.', noepg: 'Keine Programminformation',
      ok: 'OK', back: 'Zurück', play: 'Abspielen', resume: 'Weiter bei', fromstart: 'Von vorn', fav: 'Favorit', archive: 'Archiv',
      unlock: '18+ entsperren', expires: 'Gültig bis', never: 'unbegrenzt', conns: 'Verbindungen', season: 'Staffel', episodes: 'Folgen',
      unknown_title: 'Gerät nicht freigeschaltet', unknown_text: 'Bitte lassen Sie diese Box bei Ihrem Anbieter freischalten. Geräte-MAC:',
      error: 'Fehler', retry: 'OK: erneut versuchen', pin_title: 'PIN eingeben', pin_text: 'Inhalte ab 18 sind gesperrt.', wrongpin: 'Falsche PIN',
      added: 'Zu Favoriten hinzugefügt', removed: 'Aus Favoriten entfernt', archive_title: 'Sendung nachschauen', noarchive: 'Kein Archiv für diesen Kanal',
      zap: 'Kanal', next: 'Danach', live_badge: 'LIVE', paused: 'Pause', expiry: 'Ihr Abo läuft ab am', message: 'Nachricht',
      portal_invalid: 'Diese Portal-Adresse gilt nicht für Ihre Box. Tragen Sie die Portal-URL Ihres Anbieters ein.'
    },
    tr: {
      live: 'Canlı TV', movies: 'Filmler', series: 'Diziler', favorites: 'Favoriler', all: 'Tüm kanallar', cont: 'İzlemeye devam et',
      categories: 'Kategoriler', channels: 'Kanallar', loading: 'Yükleniyor…', empty: 'Burada bir şey yok.', noepg: 'Program bilgisi yok',
      ok: 'Tamam', back: 'Geri', play: 'Oynat', resume: 'Devam et', fromstart: 'Baştan', fav: 'Favori', archive: 'Arşiv',
      unlock: '18+ kilidi aç', expires: 'Geçerlilik', never: 'sınırsız', conns: 'Bağlantılar', season: 'Sezon', episodes: 'Bölümler',
      unknown_title: 'Cihaz etkin değil', unknown_text: 'Lütfen bu cihazı sağlayıcınıza etkinleştirtin. Cihaz MAC:',
      error: 'Hata', retry: 'Tamam: tekrar dene', pin_title: 'PIN girin', pin_text: 'Yetişkin içeriği kilitli.', wrongpin: 'Yanlış PIN',
      added: 'Favorilere eklendi', removed: 'Favorilerden çıkarıldı', archive_title: 'Tekrar izle', noarchive: 'Bu kanal için arşiv yok',
      zap: 'Kanal', next: 'Sonra', live_badge: 'CANLI', paused: 'Duraklatıldı', expiry: 'Aboneliğiniz şu tarihte bitiyor', message: 'Mesaj',
      portal_invalid: 'Bu portal adresi kutunuz için geçerli değil. Sağlayıcınızdan aldığınız portal adresini girin.'
    },
    fr: {
      live: 'TV en direct', movies: 'Films', series: 'Séries', favorites: 'Favoris', all: 'Toutes les chaînes', cont: 'Continuer à regarder',
      categories: 'Catégories', channels: 'Chaînes', loading: 'Chargement…', empty: 'Rien ici.', noepg: 'Aucune information sur le programme',
      ok: 'OK', back: 'Retour', play: 'Lire', resume: 'Reprendre à', fromstart: 'Depuis le début', fav: 'Favori', archive: 'Archives',
      unlock: 'Déverrouiller 18+', expires: 'Valable jusqu’au', never: 'illimité', conns: 'Connexions', season: 'Saison', episodes: 'Épisodes',
      unknown_title: 'Appareil non activé', unknown_text: 'Demandez à votre fournisseur d’activer cet appareil. MAC de l’appareil :',
      error: 'Erreur', retry: 'OK : réessayer', pin_title: 'Saisir le code PIN', pin_text: 'Le contenu pour adultes est verrouillé.', wrongpin: 'Code PIN incorrect',
      added: 'Ajouté aux favoris', removed: 'Retiré des favoris', archive_title: 'Revoir', noarchive: 'Pas d’archives pour cette chaîne',
      zap: 'Chaîne', next: 'Ensuite', live_badge: 'DIRECT', paused: 'En pause', expiry: 'Votre abonnement expire le', message: 'Message',
      portal_invalid: 'Cette adresse de portail n’est pas valable pour votre appareil. Saisissez l’URL du portail reçue de votre fournisseur.'
    },
    es: {
      live: 'TV en directo', movies: 'Películas', series: 'Series', favorites: 'Favoritos', all: 'Todos los canales', cont: 'Seguir viendo',
      categories: 'Categorías', channels: 'Canales', loading: 'Cargando…', empty: 'No hay nada aquí.', noepg: 'Sin información del programa',
      ok: 'OK', back: 'Atrás', play: 'Reproducir', resume: 'Continuar en', fromstart: 'Desde el principio', fav: 'Favorito', archive: 'Archivo',
      unlock: 'Desbloquear 18+', expires: 'Válido hasta', never: 'ilimitado', conns: 'Conexiones', season: 'Temporada', episodes: 'Episodios',
      unknown_title: 'Dispositivo no activado', unknown_text: 'Pida a su proveedor que active este dispositivo. MAC del dispositivo:',
      error: 'Error', retry: 'OK: reintentar', pin_title: 'Introduzca el PIN', pin_text: 'El contenido para adultos está bloqueado.', wrongpin: 'PIN incorrecto',
      added: 'Añadido a favoritos', removed: 'Quitado de favoritos', archive_title: 'Volver a ver', noarchive: 'Este canal no tiene archivo',
      zap: 'Canal', next: 'Después', live_badge: 'EN DIRECTO', paused: 'En pausa', expiry: 'Su suscripción caduca el', message: 'Mensaje',
      portal_invalid: 'Esta dirección del portal no es válida para su dispositivo. Introduzca la URL del portal que le dio su proveedor.'
    }
  };
  var LANG = 'en';
  function setLang(l) {
    l = String(l || '').slice(0, 2).toLowerCase();
    LANG = TEXTS[l] ? l : (TEXTS[String(navigator.language || '').slice(0, 2)] ? String(navigator.language).slice(0, 2) : 'en');
  }
  function T(k) { return (TEXTS[LANG] && TEXTS[LANG][k]) || TEXTS.en[k] || k; }

  // ------------------------------------------------------------ remote keys
  var KEY = {
    LEFT: 37, UP: 38, RIGHT: 39, DOWN: 40, OK: 13, BACK: 8, EXIT: 27, PGUP: 33, PGDN: 34, MENU: 122,
    RED: 112, GREEN: 113, YELLOW: 114, BLUE: 115, INFO: 89, PLAY: 82, STOP: 83, REW: 66, FFWD: 70, CHUP: 9
  };

  // ----------------------------------------------------------------- player
  // box: a box API is there (MAG firmware, an emulator) – it names the MAC,
  // serial and model. mag: it can also play; an emulator whose gSTB has no
  // Play is identified by it but plays in the HTML video element.
  var STB = (function () {
    var g = window.gSTB, box = !!g, mag = !!(g && g.Play);
    var vid = document.getElementById('vid');
    var hls = null, onEnd = null, onStart = null, startAt = 0, held = false;
    // a live stream that ended or did not open is asked for again: later each
    // time, until it has played for STEADY or the viewer picks a channel
    var STEADY = 30000, live = null, again = null, steady = null, fails = 0;
    var scale = 1;

    function init() {
      if (mag) {
        try { g.InitPlayer(); } catch (e) { /* older firmware */ }
        try { if (g.SetTopWin) g.SetTopWin(0); } catch (e2) { /* ok */ }
        window.stbEvent = {
          event: 0,
          onEvent: function (ev) {
            ev = parseInt(ev, 10);
            if (ev === 1) ended(); // end of the media
            if (ev === 5) lost(); // the media did not open
            if (ev === 4) { started(); if (startAt > 0) { try { g.SetPosTime(startAt); } catch (e3) { /* ok */ } startAt = 0; } if (onStart) onStart(); }
          }
        };
      } else {
        vid.addEventListener('ended', ended);
        vid.addEventListener('error', function () { if (vid.getAttribute('src')) lost(); });
        vid.addEventListener('playing', function () { started(); if (onStart) onStart(); });
      }
    }
    function ended() { if (onEnd) onEnd(); else lost(); }
    function started() { if (live && !steady) steady = setTimeout(function () { fails = 0; }, STEADY); }
    function lost() {
      if (!live || again) return;
      var was = live;
      clearTimeout(steady); steady = null;
      again = setTimeout(function () {
        was.live(fails, function (url) { if (live === was) begin(url, was); });
      }, Math.min(15000, 3000 * ++fails));
    }
    function field(name, def) { try { return g[name] ? String(g[name]()) : def; } catch (e) { return def; } }
    // On a box "playing" goes on <html> as well as <body>: the root background
    // paints the whole canvas, so an opaque <html> hides the video plane. A
    // browser has no plane behind the page – a transparent <html> would show
    // the browser's white canvas – so there it is only on <body>.
    function playing(on) {
      var els = mag ? [document.documentElement, document.body] : [document.body];
      for (var i = 0; i < els.length; i++) {
        var c = els[i].className.replace(/(^|\s+)playing(?=\s|$)/g, '').replace(/^\s+/, '');
        els[i].className = on ? (c ? c + ' playing' : 'playing') : c;
      }
    }
    function stop() {
      playing(false);
      clearTimeout(again); clearTimeout(steady); live = again = steady = null; held = false;
      if (mag) { try { g.Stop(); } catch (e) { /* ok */ } return; }
      if (hls) { hls.destroy(); hls = null; }
      vid.pause(); vid.removeAttribute('src'); try { vid.load(); } catch (e2) { /* ok */ }
      vid.style.display = 'none';
    }
    // play starts what the viewer chose. opts.live (a channel): a function (n, go)
    // that calls go with the address for the nth try to get it back.
    function play(url, opts) { fails = 0; begin(url, opts || {}); }
    function begin(url, opts) {
      stop();
      onEnd = opts.onEnd || null;
      onStart = opts.onStart || null;
      startAt = opts.startAt || 0;
      if (opts.live) live = opts;
      playing(true);
      if (mag) { try { g.Play('ffmpeg ' + url); } catch (e) { /* ok */ } return; }
      vid.style.display = 'block';
      if (/\.m3u8(\?|$)/.test(url) && window.Hls && window.Hls.isSupported()) {
        hls = new window.Hls({ lowLatencyMode: !!opts.live, startPosition: opts.live ? -1 : 0 });
        hls.on(window.Hls.Events.ERROR, function (_, d) { if (d.fatal) lost(); });
        hls.loadSource(url);
        hls.attachMedia(vid);
      } else {
        vid.src = url;
      }
      if (startAt > 0) vid.addEventListener('loadedmetadata', function f() { vid.currentTime = startAt; vid.removeEventListener('loadedmetadata', f); });
      var p = vid.play(); if (p && p.catch) p.catch(function () { /* autoplay */ });
    }
    function rect(x, y, w, h) {
      if (mag) {
        try { g.SetViewport(Math.round(w * scale), Math.round(h * scale), Math.round(x * scale), Math.round(y * scale)); } catch (e) { /* ok */ }
        return;
      }
      vid.style.left = x + 'px'; vid.style.top = y + 'px'; vid.style.width = w + 'px'; vid.style.height = h + 'px';
    }
    function full() {
      if (mag) { try { g.SetPIG(1, -1, 0, 0); } catch (e) { /* ok */ } return; }
      rect(0, 0, 1280, 720);
    }
    return {
      mag: mag,
      init: init,
      mac: function () { return box ? field('GetDeviceMacAddress', '') : ''; },
      serial: function () { return box ? field('GetDeviceSerialNumber', '') : ''; },
      model: function () { return box ? field('GetDeviceModelExt', field('GetDeviceModel', 'MAG')) : 'Browser'; },
      // Hardware ID of the box (firmware with GetUID). A browser has none: an
      // ID it made up would bind the MAC to that browser and lock out the box.
      deviceId: function () { return box ? field('GetUID', '') : ''; },
      play: play, stop: stop, rect: rect, full: full,
      setScale: function (s) { scale = s; },
      pause: function () { held = true; if (mag) { try { g.Pause(); } catch (e) { /* ok */ } } else vid.pause(); },
      resume: function () { held = false; if (mag) { try { g.Continue(); } catch (e) { /* ok */ } } else vid.play(); },
      paused: function () { return mag ? held : vid.paused; },
      pos: function () { if (mag) { try { return g.GetPosTime(); } catch (e) { return 0; } } return vid.currentTime || 0; },
      len: function () { if (mag) { try { return g.GetMediaLen(); } catch (e) { return 0; } } return isFinite(vid.duration) ? vid.duration : 0; },
      seek: function (s) { if (mag) { try { g.SetPosTime(Math.max(0, s)); } catch (e) { /* ok */ } } else vid.currentTime = Math.max(0, s); }
    };
  })();

  // ------------------------------------------------------------- server API
  var A = {
    creds: null, info: null,
    base: function () { return A.creds.server; },
    api: function (action, params, cb) {
      authed(function (done) {
        var p = { username: A.creds.username, password: A.creds.password };
        if (action) p.action = action;
        for (var k in params) if (params.hasOwnProperty(k)) p[k] = params[k];
        xhr('GET', A.base() + '/player_api.php?' + qs(p), null, done);
      }, cb);
    },
    line: function (method, path, params, cb) {
      authed(function (done) {
        var p = { username: A.creds.username, password: A.creds.password };
        for (var k in params) if (params.hasOwnProperty(k)) p[k] = params[k];
        if (method === 'GET') xhr('GET', A.base() + '/api/line/' + path + '?' + qs(p), null, done);
        else xhr('POST', A.base() + '/api/line/' + path, p, done);
      }, cb);
    },
    // A box plays plain MPEG-TS (its ffmpeg cannot do LL-HLS); a browser gets HLS.
    // player=html: an emulator that names itself a MAG still plays in the page.
    liveURL: function (id) { var c = A.creds; return c.server + '/live/' + encodeURIComponent(c.username) + '/' + encodeURIComponent(c.password) + '/' + id + (STB.mag ? '.ts' : '.m3u8?player=html'); },
    playLive: function (id) { STB.play(A.liveURL(id), { live: function (n, go) { fresh(n > 1, function () { go(A.liveURL(id)); }); } }); },
    movieURL: function (id, ext) { var c = A.creds; return c.server + '/movie/' + encodeURIComponent(c.username) + '/' + encodeURIComponent(c.password) + '/' + id + '.' + (ext || 'mp4'); },
    episodeURL: function (id, ext) { var c = A.creds; return c.server + '/series/' + encodeURIComponent(c.username) + '/' + encodeURIComponent(c.password) + '/' + id + '.' + (ext || 'mp4'); },
    shiftURL: function (id, start, stop) {
      var c = A.creds;
      if (!STB.mag) return c.server + '/timeshift/' + encodeURIComponent(c.username) + '/' + encodeURIComponent(c.password) + '/' + Math.max(1, Math.ceil((stop - start) / 60)) + '/' + Math.floor(start) + '/' + id + '.m3u8?player=html';
      return c.server + '/streaming/timeshift.php?' + qs({ username: c.username, password: c.password, stream: id, start: Math.floor(start), duration: Math.max(1, Math.ceil((stop - start) / 60)) });
    }
  };

  // authed sends a request and, when the session ran out (box was in
  // standby, IP changed …), signs in again and repeats it once.
  function authed(send, cb) {
    send(function (err, data) {
      if (!err || err.status !== 401 || !A.creds) { cb(err, data); return; }
      relogin(function (e) { if (e) cb(err, data); else send(cb); });
    });
  }

  // fresh runs then with a valid session: ask makes sure of it first and signs
  // in again when it has ended (a box's own player does not say why it failed).
  function fresh(ask, then) {
    if (!ask) { then(); return; }
    ping(function (err) {
      if (err && err.status === 401) relogin(function (e) { if (!e) then(); });
      else then();
    });
  }
  function ping(cb) {
    var c = A.creds;
    xhr('GET', c.server + '/stb/api/ping?' + qs({ username: c.username, password: c.password, messages: 1 }), null, function (err, r) {
      if (!err && r && r.message) { messages.push(r.message); if (messages.length === 1) drawMessage(); }
      cb(err, r);
    });
  }

  // progress (continue watching) – synced with the panel per line
  var progress = {};
  var progressSent = {};
  function saveProgress(key, pos, len) {
    if (!key) return;
    if (len > 0 && pos > len - 90) { delete progress[key]; A.line('POST', 'progress', { key: key, pos: -1 }, function () {}); return; }
    if (pos < 30) return;
    progress[key] = { pos: pos, dur: len, at: Date.now() };
    var t = Date.now();
    if (t - (progressSent[key] || 0) < 15000) return;
    progressSent[key] = t;
    A.line('POST', 'progress', { key: key, pos: Math.round(pos), dur: Math.round(len) }, function () {});
  }

  // favourites – kept on the box per line
  function favs() { return store.get('fav.' + A.creds.username, []); }
  function toggleFav(id) {
    var f = favs(), i = f.indexOf(id);
    if (i >= 0) f.splice(i, 1); else f.unshift(id);
    store.set('fav.' + A.creds.username, f);
    toast(T(i >= 0 ? 'removed' : 'added'));
  }

  // --------------------------------------------------------------- UI core
  var screens = [];
  function current() { return screens[screens.length - 1]; }
  function open(s) { if (current() && current().leave) current().leave(); screens.push(s); s.render(); }
  function back() {
    if (screens.length <= 1) return;
    var s = screens.pop();
    if (s.close) s.close();
    if (current().enter) current().enter();
    current().render();
  }
  function replace(s) { var o = screens.pop(); if (o && o.close) o.close(); screens.push(s); s.render(); }

  var toastTimer = null;
  function toast(msg) {
    var t = document.getElementById('toast');
    t.innerHTML = esc(msg); t.style.display = 'block';
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () { t.style.display = 'none'; }, 2500);
  }

  // Messages of the provider lie over whatever is shown, also over a picture,
  // until the viewer closes them; the panel hands each one out once.
  var messages = [];
  function drawMessage() {
    var el = document.getElementById('message'), m = messages[0];
    el.innerHTML = m ? '<div class="dialog"><h2>' + esc(T('message')) + '</h2><p id="messagetext">' + esc(m.text) + '</p><div class="btns"><span class="btn focus">' + esc(T('ok')) + '</span></div></div>' : '';
  }

  function header(title) {
    var brand = CFG.logo ? '<img src="' + esc(CFG.logo) + '" alt="">' : '';
    return '<div class="header">' + (title ? '<div class="crumb">' + esc(title) + '</div>' : '<div class="brand">' + brand + esc(CFG.name || 'IPTV') + '</div>') +
      '<div class="clock" id="clock">' + clock() + '</div></div>';
  }
  function clock() { var d = new Date(); return pad2(d.getHours()) + ':' + pad2(d.getMinutes()); }
  setInterval(function () { var c = document.getElementById('clock'); if (c) c.innerHTML = clock(); }, 15000);
  function hints(list) {
    var h = '<div class="hints">';
    for (var i = 0; i < list.length; i++) h += '<span><span class="key ' + (list[i][2] || '') + '">' + esc(list[i][0]) + '</span>' + esc(list[i][1]) + '</span>';
    return h + '</div>';
  }

  // List: virtualised vertical list rendered into an element.
  function List(id, rows) {
    this.id = id; this.items = []; this.index = 0; this.top = 0; this.rows = rows || 11; this.fmt = null; this.active = false; this.mark = null;
  }
  List.prototype.set = function (items) { this.items = items || []; this.index = Math.min(this.index, Math.max(0, this.items.length - 1)); this.top = 0; this.fix(); };
  List.prototype.fix = function () {
    if (this.index < this.top) this.top = this.index;
    if (this.index >= this.top + this.rows) this.top = this.index - this.rows + 1;
    if (this.top < 0) this.top = 0;
  };
  List.prototype.move = function (d) {
    if (!this.items.length) return false;
    var n = this.index + d;
    if (n < 0) n = d < -1 ? 0 : this.items.length - 1;
    if (n >= this.items.length) n = d > 1 ? this.items.length - 1 : 0;
    this.index = n; this.fix(); this.draw(); return true;
  };
  List.prototype.cur = function () { return this.items[this.index]; };
  List.prototype.draw = function () {
    var el = document.getElementById(this.id);
    if (!el) return;
    if (!this.items.length) { el.innerHTML = '<div class="empty">' + esc(T('empty')) + '</div>'; return; }
    var h = '';
    for (var i = this.top; i < Math.min(this.items.length, this.top + this.rows); i++) {
      var cls = 'row' + (i === this.index ? (this.active ? ' focus' : ' sel') : '') + (this.mark && this.mark(this.items[i]) ? ' playing' : '');
      h += '<div class="' + cls + '">' + this.fmt(this.items[i], i) + '</div>';
    }
    el.innerHTML = h;
  };

  // ------------------------------------------------------------- dialogs
  function Dialog(title, text, extra, onKey) {
    this.render = function () {
      app.innerHTML = '<div class="dialog"><h2>' + esc(title) + '</h2><p>' + esc(text) + '</p>' + (extra || '') + '</div>';
    };
    this.key = onKey || function (k) { if (k === KEY.BACK || k === KEY.OK || k === KEY.EXIT) back(); };
  }

  // A PIN has 4 to 8 digits: it is sent with OK, after a short pause, or
  // with its eighth digit.
  function PinDialog(onDone) {
    var pin = '', timer = null;
    var self = this;
    this.render = function () {
      var dots = ''; for (var i = 0; i < Math.max(4, pin.length); i++) dots += i < pin.length ? '•' : '_';
      app.innerHTML = '<div class="dialog"><h2>' + esc(T('pin_title')) + '</h2><p>' + esc(T('pin_text')) + '</p><div class="pin">' + dots + '</div></div>';
    };
    this.key = function (k) {
      if (k >= 48 && k <= 57 && pin.length < 8) {
        pin += String(k - 48); self.render();
        clearTimeout(timer);
        if (pin.length === 8) submit(); else if (pin.length >= 4) timer = setTimeout(submit, 1500);
        return;
      }
      if (k === KEY.OK && pin.length >= 4) { submit(); return; }
      if (k === KEY.BACK || k === KEY.EXIT) back();
    };
    this.close = function () { clearTimeout(timer); };
    function submit() {
      var sent = pin;
      clearTimeout(timer); pin = '';
      A.line('POST', 'adult/unlock', { pin: sent }, function (err) {
        if (current() !== self) return;
        if (err) { toast(err.code === 'error.adult_pin_wrong' ? T('wrongpin') : err.message); self.render(); return; }
        back(); onDone(); current().render();
      });
    }
  }

  // --------------------------------------------------------------- home
  function Home() {
    var tiles = [
      { id: 'live', ico: '📺', lbl: T('live') }, { id: 'movies', ico: '🎬', lbl: T('movies') },
      { id: 'series', ico: '🎞', lbl: T('series') }, { id: 'fav', ico: '★', lbl: T('favorites') }
    ];
    var i = store.get('home', 0) || 0;
    this.render = function () {
      STB.stop();
      var u = A.info.user_info || {};
      var h = header();
      var note = [];
      if (u.broadcast) note.push(esc(u.broadcast));
      if (u.expiry_warning && u.exp_date) note.push(esc(T('expiry')) + ' ' + new Date(u.exp_date * 1000).toLocaleDateString());
      if (note.length) h += '<div class="notice">' + note.join(' · ') + '</div>';
      h += '<div class="tiles">';
      for (var t = 0; t < tiles.length; t++) h += '<div class="tile' + (t === i ? ' focus' : '') + '"><div class="ico">' + tiles[t].ico + '</div><div class="lbl">' + esc(tiles[t].lbl) + '</div></div>';
      h += '</div><div class="account">' + esc(A.creds.username) + ' · ' + esc(T('expires')) + ': ' +
        (u.exp_date ? new Date(u.exp_date * 1000).toLocaleDateString() : esc(T('never'))) + ' · ' + esc(T('conns')) + ': ' + esc(u.active_cons) + '/' + (u.max_connections === '0' ? '∞' : esc(u.max_connections)) + '</div>';
      h += hints([['◀ ▶', ''], [T('ok'), T('play')]]);
      app.innerHTML = h;
    };
    this.key = function (k) {
      if (k === KEY.LEFT && i > 0) { i--; this.render(); }
      else if (k === KEY.RIGHT && i < tiles.length - 1) { i++; this.render(); }
      else if (k === KEY.OK) {
        store.set('home', i);
        var id = tiles[i].id;
        if (id === 'live') open(new Live(false));
        else if (id === 'fav') open(new Live(true));
        else open(new Vod(id === 'movies' ? 'movie' : 'series'));
      }
    };
  }

  // ------------------------------------------------------------------ live
  var liveData = { cats: null, streams: null, at: 0 };
  var LIVE_FOR = 600000; // a list older than this is loaded anew when Live TV is opened
  var adultUnlocked = false;
  function loadLive(cb) {
    if (liveData.streams) { cb(); return; }
    A.api('get_live_categories', {}, function (e1, cats) {
      A.api('get_live_streams', {}, function (e2, streams) {
        if (e1 || e2) { cb(e1 || e2); return; }
        liveData.cats = cats || []; liveData.streams = streams || []; liveData.at = Date.now();
        cb();
      });
    });
  }
  function adultLocked() { var u = A.info.user_info || {}; return u.adult_mode === 'pin' && !adultUnlocked; }
  // unlocked leaves the adult entries out while they are locked.
  function unlocked(list) {
    var out = [], lock = adultLocked();
    for (var i = 0; i < list.length; i++) if (!(lock && list[i].is_adult === '1')) out.push(list[i]);
    return out;
  }
  function visibleStreams() { return unlocked(liveData.streams || []); }
  function cleanName(n) { return String(n || '').replace(/^[A-Z]{2,3}\s*[:|]\s*/, ''); }

  function Live(favOnly) {
    var self = this;
    var cats = new List('cats', 13), chans = new List('chans', 13);
    var focus = 1, playing = null, epgTimer = null, numBuf = '', numTimer = null;
    if (Date.now() - liveData.at > LIVE_FOR) liveData.streams = null;
    cats.fmt = function (c) { return esc(c.name) + '<span class="badge">' + c.count + '</span>'; };
    chans.fmt = function (s) {
      return '<span class="num">' + esc(s.num) + '</span><span class="logo" style="background-image:url(\'' + cssUrl(s.stream_icon || '') + '\')"></span>' +
        esc(cleanName(s.name)) + (s.tv_archive === 1 ? '<span class="badge">⟲</span>' : '') + (favs().indexOf(s.stream_id) >= 0 ? '<span class="badge">★</span>' : '');
    };
    chans.mark = function (s) { return playing && s.stream_id === playing.stream_id; };

    function buildCats() {
      var streams = visibleStreams(), counts = {}, i, list = [];
      for (i = 0; i < streams.length; i++) counts[streams[i].category_id] = (counts[streams[i].category_id] || 0) + 1;
      list.push({ id: '*', name: T('all'), count: streams.length });
      list.push({ id: 'fav', name: '★ ' + T('favorites'), count: favs().length });
      for (i = 0; i < liveData.cats.length; i++) {
        var c = liveData.cats[i];
        if (counts[c.category_id]) list.push({ id: c.category_id, name: c.category_name, count: counts[c.category_id] });
      }
      cats.set(list);
      if (favOnly) cats.index = 1;
      var last = store.get('live.cat', null);
      if (!favOnly && last) for (i = 0; i < list.length; i++) if (list[i].id === last) cats.index = i;
      cats.fix();
    }
    function buildChans() {
      var c = cats.cur(), streams = visibleStreams(), out = [], i;
      if (!c) { chans.set([]); return; }
      if (c.id === 'fav') {
        var f = favs(), byId = {};
        for (i = 0; i < streams.length; i++) byId[streams[i].stream_id] = streams[i];
        for (i = 0; i < f.length; i++) if (byId[f[i]]) out.push(byId[f[i]]);
      } else {
        for (i = 0; i < streams.length; i++) if (c.id === '*' || streams[i].category_id === c.id) out.push(streams[i]);
      }
      chans.set(out);
    }
    function drawEPG() {
      var s = chans.cur(), el = document.getElementById('epg');
      if (!el) return;
      if (!s) { el.innerHTML = ''; return; }
      el.innerHTML = '<div class="ch">' + esc(cleanName(s.name)) + '</div><div class="next">' + esc(T('loading')) + '</div>';
      clearTimeout(epgTimer);
      epgTimer = setTimeout(function () {
        A.api('get_short_epg', { stream_id: s.stream_id, limit: 5 }, function (err, r) {
          if (chans.cur() !== s) return;
          var list = (r && r.epg_listings) || [], t = now(), h = '<div class="ch">' + esc(cleanName(s.name)) + '</div>';
          list = list.filter(function (e) { return Number(e.stop_timestamp) > t; });
          if (!list.length) { el.innerHTML = h + '<div class="next">' + esc(T('noepg')) + '</div>'; return; }
          var c = list[0], st = Number(c.start_timestamp), sp = Number(c.stop_timestamp), pct = Math.min(100, Math.max(0, (t - st) / (sp - st) * 100));
          h += '<div class="now"><span class="time">' + hhmm(st) + '–' + hhmm(sp) + '</span>' + esc(b64(c.title)) + '</div>';
          h += '<div class="bar"><div style="width:' + pct.toFixed(0) + '%"></div></div>';
          if (c.description) h += '<div class="desc">' + esc(b64(c.description)) + '</div>';
          for (var i = 1; i < list.length; i++) h += '<div class="next"><span class="time">' + hhmm(Number(list[i].start_timestamp)) + '</span>' + esc(b64(list[i].title)) + '</div>';
          el.innerHTML = h;
        });
      }, 350);
    }
    function preview() {
      STB.rect(760, 96, 480, 270);
    }
    function playChan(s) {
      playing = s;
      store.set('live.last', s.stream_id);
      A.playLive(s.stream_id);
      var pv = document.getElementById('pv'); if (pv) pv.innerHTML = '';
      preview();
      chans.draw();
    }
    function fullscreen() {
      open(new Player({ live: true, list: chans.items, index: chans.index, onBack: function (idx) { chans.index = idx; chans.fix(); playing = chans.cur(); } }));
    }
    this.render = function () {
      if (!liveData.streams) {
        app.innerHTML = header(T(favOnly ? 'favorites' : 'live')) + '<div class="spinner"></div>';
        loadLive(function (err) {
          if (err) { replace(new Dialog(T('error'), err.message)); return; }
          buildCats(); buildChans(); self.render();
        });
        return;
      }
      if (!cats.items.length) { buildCats(); buildChans(); }
      cats.active = focus === 0; chans.active = focus === 1;
      app.innerHTML = header(T(favOnly ? 'favorites' : 'live')) +
        '<div class="col" style="left:40px;width:250px"><div class="title">' + esc(T('categories')) + '</div><div class="list" id="cats"></div></div>' +
        '<div class="col" style="left:300px;width:440px"><div class="title">' + esc(T('channels')) + '</div><div class="list" id="chans"></div></div>' +
        '<div class="preview" id="pv">' + (playing ? '' : '<div class="ph">' + esc(T('ok')) + ': ' + esc(T('play')) + '</div>') + '</div>' +
        '<div class="epg" id="epg"></div>' +
        hints([[T('ok'), T('play')], ['★', T('fav'), 'k-red'], ['⟲', T('archive'), 'k-green']].concat(adultLocked() ? [['18+', T('unlock'), 'k-yellow']] : []).concat([[T('back'), '']]));
      cats.draw(); chans.draw(); drawEPG();
      if (playing) preview();
    };
    this.enter = function () { if (playing) { A.playLive(playing.stream_id); } };
    this.leave = function () { clearTimeout(numTimer); numBuf = ''; };
    this.close = function () { this.leave(); STB.stop(); };
    this.key = function (k) {
      if (k >= 48 && k <= 57) { numBuf += String(k - 48); toast(T('zap') + ' ' + numBuf); clearTimeout(numTimer); numTimer = setTimeout(jump, 1500); return; }
      if (k === KEY.LEFT) { if (focus === 1) { focus = 0; cats.active = true; chans.active = false; cats.draw(); chans.draw(); } return; }
      if (k === KEY.RIGHT) { if (focus === 0) { focus = 1; cats.active = false; chans.active = true; cats.draw(); chans.draw(); } return; }
      var list = focus === 0 ? cats : chans;
      if (k === KEY.UP) { list.move(-1); if (focus === 0) { buildChans(); store.set('live.cat', cats.cur().id); chans.draw(); } drawEPG(); return; }
      if (k === KEY.DOWN) { list.move(1); if (focus === 0) { buildChans(); store.set('live.cat', cats.cur().id); chans.draw(); } drawEPG(); return; }
      if (k === KEY.PGUP) { list.move(-list.rows); if (focus === 0) { buildChans(); chans.draw(); } drawEPG(); return; }
      if (k === KEY.PGDN) { list.move(list.rows); if (focus === 0) { buildChans(); chans.draw(); } drawEPG(); return; }
      if (k === KEY.OK) {
        if (focus === 0) { focus = 1; self.render(); return; }
        var s = chans.cur(); if (!s) return;
        if (playing && playing.stream_id === s.stream_id) fullscreen(); else playChan(s);
        return;
      }
      if (k === KEY.RED) { var c = chans.cur(); if (c) { toggleFav(c.stream_id); buildCats(); chans.draw(); } return; }
      if (k === KEY.GREEN) { var a = chans.cur(); if (a) { if (a.tv_archive === 1) open(new Archive(a)); else toast(T('noarchive')); } return; }
      if (k === KEY.YELLOW && adultLocked()) { open(new PinDialog(function () { adultUnlocked = true; cats.items = []; })); return; }
      if (k === KEY.BACK || k === KEY.EXIT) back();
    };
    function jump() {
      var n = numBuf; numBuf = '';
      var items = chans.items;
      for (var i = 0; i < items.length; i++) if (String(items[i].num) === n) { chans.index = i; chans.fix(); chans.draw(); drawEPG(); playChan(items[i]); return; }
    }
  }

  // --------------------------------------------------- archive (catch-up)
  function Archive(s) {
    var list = new List('arch', 13), self = this, loaded = false;
    list.active = true;
    list.fmt = function (e) {
      var d = new Date(e.start * 1000);
      return '<span class="num" style="width:150px">' + esc(d.toLocaleDateString().slice(0, 5)) + ' ' + hhmm(e.start) + '</span>' + esc(e.title);
    };
    this.render = function () {
      app.innerHTML = header(T('archive_title') + ' · ' + cleanName(s.name)) + '<div class="col" style="left:40px;right:40px"><div class="title">' + esc(T('archive')) + '</div><div class="list" id="arch"></div></div>' +
        hints([[T('ok'), T('play')], [T('back'), '']]);
      if (loaded) { list.draw(); return; }
      document.getElementById('arch').innerHTML = '<div class="empty">' + esc(T('loading')) + '</div>';
      A.api('get_simple_data_table', { stream_id: s.stream_id }, function (err, r) {
        var t = now(), out = [], all = (r && r.epg_listings) || [];
        for (var i = all.length - 1; i >= 0; i--) {
          var e = all[i];
          if (e.has_archive === 1 && Number(e.start_timestamp) < t) out.push({ start: Number(e.start_timestamp), stop: Math.min(Number(e.stop_timestamp), t), title: b64(e.title) });
        }
        loaded = true; list.set(out); list.draw();
      });
    };
    this.key = function (k) {
      if (k === KEY.UP) list.move(-1); else if (k === KEY.DOWN) list.move(1);
      else if (k === KEY.PGUP) list.move(-list.rows); else if (k === KEY.PGDN) list.move(list.rows);
      // The archive comes as one stream without a known length: no seeking.
      else if (k === KEY.OK && list.cur()) { var e = list.cur(); open(new Player({ url: A.shiftURL(s.stream_id, e.start, e.stop), title: e.title, sub: cleanName(s.name), noseek: true })); }
      else if (k === KEY.BACK || k === KEY.EXIT) back();
    };
  }

  // ---------------------------------------------------------- fullscreen
  // opts: live + list/index (zapping) | url/title/sub/key/startAt/onEnded (files)
  function Player(opts) {
    var self = this, osdTimer = null, osd = true, tick = null, numBuf = '', numTimer = null;
    var list = opts.list || null, index = opts.index || 0;
    function cur() { return list ? list[index] : null; }
    function start() {
      if (opts.live) A.playLive(cur().stream_id);
      else STB.play(opts.url, { startAt: opts.startAt || 0, onEnd: function () { if (opts.key) saveProgress(opts.key, STB.len(), STB.len()); if (opts.onEnded) opts.onEnded(); else back(); } });
      STB.full();
      show();
    }
    function show() { osd = true; self.render(); clearTimeout(osdTimer); osdTimer = setTimeout(function () { osd = false; self.render(); }, 5000); }
    this.render = function () {
      if (!osd) { app.innerHTML = numBuf ? '<div class="numinput">' + esc(numBuf) + '</div>' : ''; return; }
      if (opts.live) {
        var s = cur(), h = '<div class="osd"><div class="ch"><span class="num">' + esc(s.num) + '</span>' + esc(cleanName(s.name)) + ' <span class="key" style="background:#c0392b">' + esc(T('live_badge')) + '</span></div><div class="prog" id="osdepg">…</div></div>';
        app.innerHTML = h + (numBuf ? '<div class="numinput">' + esc(numBuf) + '</div>' : '');
        A.api('get_short_epg', { stream_id: s.stream_id, limit: 2 }, function (err, r) {
          var el = document.getElementById('osdepg'); if (!el || cur() !== s) return;
          var l = (r && r.epg_listings) || [], t = now();
          l = l.filter(function (e) { return Number(e.stop_timestamp) > t; });
          if (!l.length) { el.innerHTML = esc(T('noepg')); return; }
          var st = Number(l[0].start_timestamp), sp = Number(l[0].stop_timestamp);
          el.innerHTML = '<span class="time">' + hhmm(st) + '–' + hhmm(sp) + '</span> ' + esc(b64(l[0].title)) +
            '<div class="bar"><div style="width:' + Math.min(100, (t - st) / (sp - st) * 100).toFixed(0) + '%"></div></div>' +
            (l[1] ? '<div class="meta">' + esc(T('next')) + ': ' + hhmm(Number(l[1].start_timestamp)) + ' ' + esc(b64(l[1].title)) + '</div>' : '');
        });
        return;
      }
      var p = STB.pos(), len = STB.len(), pct = len > 0 ? p / len * 100 : 0;
      app.innerHTML = '<div class="osd"><div class="ch">' + esc(opts.title || '') + '</div><div class="meta">' + esc(opts.sub || '') + (STB.paused() ? ' · ' + esc(T('paused')) : '') + '</div>' +
        (opts.noseek ? '' : '<div class="bar"><div style="width:' + pct.toFixed(1) + '%"></div></div><div class="meta">' + dur(p) + ' / ' + dur(len) + '</div>') + '</div>';
    };
    this.leave = function () { clearInterval(tick); };
    this.enter = function () { start(); };
    this.close = function () {
      clearInterval(tick); clearTimeout(osdTimer); clearTimeout(numTimer);
      if (!opts.live && opts.key) saveProgress(opts.key, STB.pos(), STB.len());
      STB.stop();
      if (opts.onBack) opts.onBack(index);
    };
    this.key = function (k) {
      if (opts.live) {
        if (k === KEY.UP || k === KEY.PGUP || k === KEY.CHUP) { index = (index + 1) % list.length; start(); return; }
        if (k === KEY.DOWN || k === KEY.PGDN) { index = (index - 1 + list.length) % list.length; start(); return; }
        if (k >= 48 && k <= 57) { numBuf += String(k - 48); show(); clearTimeout(numTimer); numTimer = setTimeout(jump, 1500); return; }
        if (k === KEY.OK || k === KEY.INFO) { show(); return; }
      } else {
        if (k === KEY.OK || k === KEY.PLAY) { if (STB.paused()) STB.resume(); else STB.pause(); show(); return; }
        if (opts.noseek && (k === KEY.LEFT || k === KEY.REW || k === KEY.RIGHT || k === KEY.FFWD || k === KEY.PGUP || k === KEY.PGDN)) { show(); return; }
        if (k === KEY.LEFT || k === KEY.REW) { STB.seek(STB.pos() - 30); show(); return; }
        if (k === KEY.RIGHT || k === KEY.FFWD) { STB.seek(STB.pos() + 30); show(); return; }
        if (k === KEY.PGUP) { STB.seek(STB.pos() + 300); show(); return; }
        if (k === KEY.PGDN) { STB.seek(STB.pos() - 300); show(); return; }
        if (k === KEY.INFO || k === KEY.UP || k === KEY.DOWN) { show(); return; }
        if (k === KEY.STOP) { back(); return; }
      }
      if (k === KEY.BACK || k === KEY.EXIT) back();
    };
    function jump() {
      var n = numBuf; numBuf = '';
      for (var i = 0; i < list.length; i++) if (String(list[i].num) === n) { index = i; start(); return; }
      self.render();
    }
    start();
    if (!opts.live) tick = setInterval(function () { if (opts.key) saveProgress(opts.key, STB.pos(), STB.len()); if (osd) self.render(); }, 1000);
  }

  // ------------------------------------------------------- movies / series
  function Vod(kind) {
    var self = this, cats = new List('vcats', 13), focus = 0, items = [], idx = 0, topRow = 0, cache = {};
    var COLS = 5, ROWS = 2;
    cats.fmt = function (c) { return esc(c.name); };
    function loadCats(cb) {
      A.api(kind === 'movie' ? 'get_vod_categories' : 'get_series_categories', {}, function (err, list) {
        var out = [{ id: 'cont', name: '▶ ' + T('cont') }];
        list = list || [];
        for (var i = 0; i < list.length; i++) out.push({ id: list[i].category_id, name: list[i].category_name });
        cats.set(out); cats.index = out.length > 1 ? 1 : 0; cb();
      });
    }
    function itemOf(x) {
      return kind === 'movie'
        ? { id: x.stream_id, name: x.title || x.name, poster: x.stream_icon, ext: x.container_extension, key: 'movie:' + x.stream_id }
        : { id: x.series_id, name: x.name, poster: x.cover, key: 'series:' + x.series_id };
    }
    function loadItems() {
      var c = cats.cur(); if (!c) return;
      idx = 0; topRow = 0;
      if (cache[c.id]) { items = cache[c.id]; drawGrid(); return; }
      items = null; drawGrid();
      if (c.id === 'cont') { loadContinue(); return; }
      A.api(kind === 'movie' ? 'get_vod_streams' : 'get_series', { category_id: c.id }, function (err, list) {
        var out = [], shown = unlocked(list || []);
        for (var i = 0; i < shown.length; i++) out.push(itemOf(shown[i]));
        out.locked = !shown.length && !!list && list.length > 0;
        cache[c.id] = out; if (cats.cur() === c) { items = out; drawGrid(); }
      });
    }
    function loadContinue() {
      var keys = [], k;
      for (k in progress) if (progress.hasOwnProperty(k) && k.indexOf(kind === 'movie' ? 'movie:' : 'series:') === 0) keys.push(k);
      keys.sort(function (a, b) { return progress[b].at - progress[a].at; });
      keys = keys.slice(0, 15);
      var out = [], left = keys.length;
      if (!left) { cache.cont = []; items = []; drawGrid(); return; }
      keys.forEach(function (key, n) {
        var id = key.split(':')[1];
        A.api(kind === 'movie' ? 'get_vod_info' : 'get_series_info', kind === 'movie' ? { vod_id: id } : { series_id: id }, function (err, r) {
          if (r && r.info && !(adultLocked() && (r.movie_data || r.info).is_adult === '1')) {
            out[n] = kind === 'movie'
              ? { id: Number(id), name: (r.movie_data && r.movie_data.name) || r.info.name, poster: r.info.cover_big || r.info.movie_image, ext: r.movie_data && r.movie_data.container_extension, key: key }
              : { id: Number(id), name: r.info.name, poster: r.info.cover, key: key };
          }
          if (--left === 0) { cache.cont = out.filter(function (x) { return !!x; }); if (cats.cur().id === 'cont') { items = cache.cont; drawGrid(); } }
        });
      });
    }
    function drawGrid() {
      var el = document.getElementById('grid'); if (!el) return;
      if (items === null) { el.innerHTML = '<div class="empty">' + esc(T('loading')) + '</div>'; return; }
      if (!items.length) { el.innerHTML = '<div class="empty">' + esc(T(items.locked ? 'pin_text' : 'empty')) + '</div>'; return; }
      var row = Math.floor(idx / COLS);
      if (row < topRow) topRow = row;
      if (row >= topRow + ROWS) topRow = row - ROWS + 1;
      var h = '';
      for (var i = topRow * COLS; i < Math.min(items.length, (topRow + ROWS) * COLS); i++) {
        var it = items[i], pr = progress[it.key];
        h += '<div class="card' + (focus === 1 && i === idx ? ' focus' : '') + '"><div class="poster" style="background-image:url(\'' + cssUrl(it.poster || '') + '\')"></div>' +
          (pr && pr.dur > 0 ? '<div class="prog" style="width:' + Math.min(100, pr.pos / pr.dur * 100).toFixed(0) + '%"></div>' : '') +
          '<div class="name">' + esc(it.name) + '</div></div>';
      }
      el.innerHTML = h;
    }
    this.render = function () {
      app.innerHTML = header(T(kind === 'movie' ? 'movies' : 'series')) +
        '<div class="col" style="left:40px;width:260px"><div class="title">' + esc(T('categories')) + '</div><div class="list" id="vcats"></div></div>' +
        '<div class="grid" id="grid"></div>' + hints([[T('ok'), T('play')]].concat(adultLocked() ? [['18+', T('unlock'), 'k-yellow']] : []).concat([[T('back'), '']]));
      cats.active = focus === 0;
      if (!cats.items.length) { document.getElementById('vcats').innerHTML = '<div class="empty">' + esc(T('loading')) + '</div>'; loadCats(function () { cats.draw(); loadItems(); }); return; }
      cats.draw(); drawGrid();
    };
    this.enter = function () { if (cats.cur() && cats.cur().id === 'cont') delete cache.cont; };
    this.key = function (k) {
      if (k === KEY.YELLOW && adultLocked()) { open(new PinDialog(function () { adultUnlocked = true; cache = {}; loadItems(); })); return; }
      if (focus === 0) {
        if (k === KEY.UP) { cats.move(-1); loadItems(); }
        else if (k === KEY.DOWN) { cats.move(1); loadItems(); }
        else if (k === KEY.PGUP) { cats.move(-cats.rows); loadItems(); }
        else if (k === KEY.PGDN) { cats.move(cats.rows); loadItems(); }
        else if ((k === KEY.RIGHT || k === KEY.OK) && items && items.length) { focus = 1; cats.active = false; cats.draw(); drawGrid(); }
        else if (k === KEY.BACK || k === KEY.EXIT) back();
        return;
      }
      if (k === KEY.LEFT) { if (idx % COLS === 0) { focus = 0; cats.active = true; cats.draw(); } else idx--; drawGrid(); }
      else if (k === KEY.RIGHT) { if (idx < items.length - 1) idx++; drawGrid(); }
      else if (k === KEY.UP) { if (idx >= COLS) idx -= COLS; drawGrid(); }
      else if (k === KEY.DOWN) { idx = Math.min(items.length - 1, idx + COLS); drawGrid(); }
      else if (k === KEY.PGDN) { idx = Math.min(items.length - 1, idx + COLS * ROWS); drawGrid(); }
      else if (k === KEY.PGUP) { idx = Math.max(0, idx - COLS * ROWS); drawGrid(); }
      else if (k === KEY.OK && items[idx]) open(kind === 'movie' ? new Movie(items[idx]) : new Show(items[idx]));
      else if (k === KEY.BACK || k === KEY.EXIT) { focus = 0; cats.active = true; cats.draw(); drawGrid(); }
    };
  }

  function Movie(it) {
    var self = this, info = null, btn = 0;
    function buttons() { var pr = progress[it.key]; return pr ? [['resume', T('resume') + ' ' + dur(pr.pos)], ['start', T('fromstart')]] : [['start', T('play')]]; }
    this.render = function () {
      if (!info) {
        app.innerHTML = header(it.name) + '<div class="spinner"></div>';
        A.api('get_vod_info', { vod_id: it.id }, function (err, r) { info = (r && r.info) || {}; if (r && r.movie_data) it.ext = r.movie_data.container_extension || it.ext; self.render(); });
        return;
      }
      var b = buttons(), h = '';
      if (info.backdrop_path && info.backdrop_path[0]) h += '<div class="backdrop" style="background-image:url(\'' + cssUrl(info.backdrop_path[0]) + '\')"></div>';
      h += header() + '<div class="details"><div class="poster" style="background-image:url(\'' + cssUrl(info.cover_big || it.poster || '') + '\')"></div><div class="info">' +
        '<h1>' + esc(info.name || it.name) + '</h1><div class="meta">' + esc([info.releasedate && String(info.releasedate).slice(0, 4), info.genre, info.duration, info.rating && ('★ ' + info.rating)].filter(function (x) { return !!x; }).join(' · ')) + '</div>' +
        '<div class="plot">' + esc(info.plot || info.description || '') + '</div><div class="btns">';
      for (var i = 0; i < b.length; i++) h += '<span class="btn' + (i === btn ? ' focus' : '') + '">' + esc(b[i][1]) + '</span>';
      h += '</div></div></div>' + hints([['◀ ▶', ''], [T('ok'), T('play')], [T('back'), '']]);
      app.innerHTML = h;
    };
    this.key = function (k) {
      var b = buttons();
      if (k === KEY.LEFT && btn > 0) { btn--; self.render(); }
      else if (k === KEY.RIGHT && btn < b.length - 1) { btn++; self.render(); }
      else if (k === KEY.OK) {
        var pr = progress[it.key];
        open(new Player({ url: A.movieURL(it.id, it.ext), title: info.name || it.name, key: it.key, startAt: b[btn][0] === 'resume' && pr ? pr.pos : 0 }));
      } else if (k === KEY.BACK || k === KEY.EXIT) back();
    };
    this.enter = function () { btn = 0; };
  }

  function Show(it) {
    var self = this, data = null, seasons = new List('seasons', 9), eps = new List('eps', 9), focus = 1;
    seasons.fmt = function (s) { return esc(T('season')) + ' ' + esc(s); };
    eps.fmt = function (e) {
      var pr = progress['episode:' + e.id];
      return '<span class="num">' + esc(e.episode_num) + '</span>' + esc(e.title || '') + (pr ? '<span class="badge">' + dur(pr.pos) + '</span>' : '');
    };
    function fillEps() { var s = seasons.cur(); eps.set((data.episodes && data.episodes[s]) || []); }
    this.render = function () {
      if (!data) {
        app.innerHTML = header(it.name) + '<div class="spinner"></div>';
        A.api('get_series_info', { series_id: it.id }, function (err, r) {
          data = r || { info: {}, episodes: {} };
          var keys = []; for (var s in data.episodes) if (data.episodes.hasOwnProperty(s)) keys.push(s);
          keys.sort(function (a, b) { return Number(a) - Number(b); });
          seasons.set(keys); fillEps(); self.render();
        });
        return;
      }
      var inf = data.info || {}, h = '';
      if (inf.backdrop_path && inf.backdrop_path[0]) h += '<div class="backdrop" style="background-image:url(\'' + cssUrl(inf.backdrop_path[0]) + '\')"></div>';
      h += header() + '<div class="details"><div class="poster" style="background-image:url(\'' + cssUrl(inf.cover || it.poster || '') + '\')"></div><div class="info" style="bottom:auto;height:220px">' +
        '<h1>' + esc(inf.name || it.name) + '</h1><div class="meta">' + esc([inf.releaseDate && String(inf.releaseDate).slice(0, 4), inf.genre, inf.rating && ('★ ' + inf.rating)].filter(function (x) { return !!x; }).join(' · ')) + '</div>' +
        '<div class="plot" style="max-height:100px">' + esc(inf.plot || '') + '</div></div>' +
        '<div class="col seasons" style="top:230px"><div class="list" id="seasons" style="top:0"></div></div>' +
        '<div class="col episodes" style="top:230px"><div class="list" id="eps" style="top:0"></div></div></div>' +
        hints([['◀ ▶', ''], [T('ok'), T('play')], [T('back'), '']]);
      app.innerHTML = h;
      seasons.active = focus === 0; eps.active = focus === 1;
      seasons.draw(); eps.draw();
    };
    function playEp(i) {
      eps.index = i; eps.fix();
      var e = eps.cur(), key = 'episode:' + e.id, pr = progress[key];
      saveProgress('series:' + it.id, 31, 0);
      open(new Player({
        url: A.episodeURL(e.id, e.container_extension), title: (data.info && data.info.name) || it.name,
        sub: 'S' + pad2(Number(seasons.cur())) + 'E' + pad2(Number(e.episode_num)) + ' · ' + (e.title || ''), key: key, startAt: pr ? pr.pos : 0,
        onEnded: function () { back(); if (eps.index < eps.items.length - 1) playEp(eps.index + 1); }
      }));
    }
    this.key = function (k) {
      if (k === KEY.LEFT && focus === 1) { focus = 0; self.render(); return; }
      if (k === KEY.RIGHT && focus === 0) { focus = 1; self.render(); return; }
      var l = focus === 0 ? seasons : eps;
      if (k === KEY.UP) { l.move(-1); if (focus === 0) { fillEps(); eps.draw(); } }
      else if (k === KEY.DOWN) { l.move(1); if (focus === 0) { fillEps(); eps.draw(); } }
      else if (k === KEY.OK) { if (focus === 0) { focus = 1; self.render(); } else if (eps.cur()) playEp(eps.index); }
      else if (k === KEY.BACK || k === KEY.EXIT) back();
    };
  }

  // ---------------------------------------------------------------- start
  function fit() {
    var w = window.innerWidth || 1280, h = window.innerHeight || 720, s = Math.min(w / 1280, h / 720);
    var t = 'scale(' + s + ')';
    stage.style.webkitTransform = t; stage.style.transform = t;
    STB.setScale(s);
  }

  // boxMAC is the device's MAC, in this order: the box API, the "mac" cookie
  // MAG firmware and emulators send (read by the panel into CFG.mac, or from
  // document.cookie), ?mac= of a browser, the MAC a browser used before.
  function boxMAC() {
    return STB.mac() || cookieMAC() || browserMAC();
  }

  function cookieMAC() {
    if (CFG.mac) return CFG.mac;
    var m = /(?:^|;\s*)mac=([^;]*)/.exec(document.cookie || '');
    if (!m) return '';
    var v = m[1];
    try { v = decodeURIComponent(v); } catch (e) { /* as is */ }
    return /^[0-9A-Fa-f]{2}([:.-]?[0-9A-Fa-f]{2}){5}$/.test(v) ? v : '';
  }

  function browserMAC() {
    var m = /[?&]mac=([0-9A-Fa-f:.-]{12,17})/.exec(location.search);
    if (m) { store.set('mac', m[1]); return m[1]; }
    return store.get('mac', '');
  }

  // portalBase is the address the portal was loaded from, including the
  // line's own /s/<token> when there is one: the sign-in must go through the
  // same portal URL as the page.
  function portalBase() {
    var m = /^(\/s\/[0-9A-Za-z]+)\//.exec(location.pathname);
    return location.protocol + '//' + location.host + (m ? m[1] : '');
  }

  // signIn signs the box in; token is the session it had, so that a box
  // whose address changed is recognised and not taken for a clone.
  function signIn(mac, token, cb) {
    xhr('POST', portalBase() + '/stb/api/login?lang=' + LANG,
      { mac: mac, sn: STB.serial(), model: STB.model(), device_id: STB.deviceId(), token: token || '' }, cb);
  }

  // relogin renews the session in the background (same box, same binding).
  var relogging = null;
  function relogin(cb) {
    if (relogging) { relogging.push(cb); return; }
    relogging = [cb];
    signIn(boxMAC(), A.creds ? A.creds.password : '', function (err, r) {
      if (!err && r && r.token) {
        A.creds.password = r.token;
        if (r.username) A.creds.username = r.username; // the line may have been renamed (follows the MAC)
      }
      var list = relogging; relogging = null;
      for (var i = 0; i < list.length; i++) list[i](err);
      if (err) login(); // e.g. unbound or in use: show why
    });
  }

  function login() {
    var mac = boxMAC();
    if (CFG.shared_closed) {
      // The shared /c/ while every line has its own portal URL.
      screens = [new Dialog(T('error'), T('portal_invalid'), mac ? '<div class="mac">' + esc(String(mac).toUpperCase()) + '</div>' : '', function () {})];
      current().render(); return;
    }
    if (!mac) {
      screens = [new Dialog(T('unknown_title'), T('unknown_text'), '<div class="mac">?</div><p>Browser: …/c/?mac=00:1A:79:XX:XX:XX</p>', function () {})];
      current().render(); return;
    }
    STB.stop();
    app.innerHTML = '<div class="spinner"></div>';
    signIn(mac, '', function (err, r) {
      if (err) {
        var unknown = err.status === 401;
        screens = [new Dialog(unknown ? T('unknown_title') : T('error'), unknown ? T('unknown_text') : err.message,
          '<div class="mac">' + esc(String(mac).toUpperCase()) + '</div><p>' + esc(T('retry')) + '</p>',
          function (k) { if (k === KEY.OK) login(); })];
        current().render(); return;
      }
      // Always talk to the address the portal was loaded from (same origin;
      // the box may use an IP while the panel knows its domain).
      A.creds = { username: r.username, password: r.token, server: location.protocol + '//' + location.host };
      if (r.portal) { if (r.portal.name) CFG.name = r.portal.name; if (r.portal.logo) CFG.logo = r.portal.logo; }
      A.api('', {}, function (e2, info) {
        if (e2 || !info || !info.user_info || info.user_info.auth === 0) { screens = [new Dialog(T('error'), (info && info.user_info && info.user_info.message) || (e2 && e2.message) || '', '', function (k) { if (k === KEY.OK) login(); })]; current().render(); return; }
        A.info = info;
        setLang(info.user_info.lang || CFG.lang);
        A.line('GET', 'progress', {}, function (e3, p) { progress = p || {}; });
        screens = [new Home()];
        current().render();
        ping(function () {}); // a message that waited for the box
      });
    });
  }

  document.addEventListener('keydown', function (e) {
    var k = e.keyCode || e.which;
    if (k === 9 && e.shiftKey) k = KEY.PGDN; // channel − on some remotes
    var s = current();
    if (!s) return;
    if (messages.length) {
      e.preventDefault();
      if (k === KEY.OK || k === KEY.BACK || k === KEY.EXIT) { messages.shift(); drawMessage(); }
      else if (k === KEY.UP || k === KEY.DOWN) document.getElementById('messagetext').scrollTop += k === KEY.UP ? -150 : 150; // a long one
      return;
    }
    if (k === KEY.BACK || (k >= 112 && k <= 123) || k === 33 || k === 34 || (k >= 37 && k <= 40)) e.preventDefault();
    s.key(k);
  }, false);

  // Keep the session alive while the box is on (also during playback).
  setInterval(function () {
    if (!A.creds || relogging) return;
    ping(function (err) {
      if (err && err.status === 401) relogin(function () {});
    });
  }, 60000);

  window.addEventListener('resize', fit);
  setLang(CFG.lang);
  STB.init();
  fit();
  login();
})();
