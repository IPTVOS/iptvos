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
  // Times are shown as the viewer chose (settings): in the box's time zone or
  // the provider's (TZ: its minutes east of UTC), on a 24- or 12-hour clock.
  var SET = {}, TZ = 0;
  function hm(ms) {
    var d = new Date(ms + (SET.zone === 'panel' ? (TZ + new Date(ms).getTimezoneOffset()) * 60000 : 0)), h = d.getHours();
    if (SET.clock !== '12') return pad2(h) + ':' + pad2(d.getMinutes());
    return (h % 12 || 12) + ':' + pad2(d.getMinutes()) + (h < 12 ? ' AM' : ' PM');
  }
  function hhmm(ts) { return hm(ts * 1000); }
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
      error: 'Error', retry: 'OK: try again', pin_title: 'Enter PIN', pin_text: 'Adult content is locked.', pin_age: 'Titles are locked by the age lock.', unlock_age: 'Unlock titles', wrongpin: 'Wrong PIN',
      added: 'Added to favourites', removed: 'Removed from favourites', archive_title: 'Watch again', noarchive: 'No archive for this channel',
      zap: 'Channel', next: 'Next', live_badge: 'LIVE', paused: 'Paused', expiry: 'Your subscription expires on', message: 'Message',
      portal_invalid: 'This portal address is not valid for your box. Enter the portal URL you got from your provider.',
      search: 'Search', settings: 'Settings', settings_sub: 'This box', results: 'Results', search_hint: 'Type two letters or more', nothing: 'Nothing found', space: 'Space',
      clear: 'Clear all', del: 'Delete', pin_ask: 'No PIN is set for this line yet. Ask your provider for one.', change: 'Change', def: 'Default', off: 'Off', options: 'Audio, subtitles, picture', audio: 'Audio', subs: 'Subtitles', s_lang: 'Language', s_audio: 'Preferred audio language',
      s_subs: 'Preferred subtitles', s_view: 'Channel list', s_clock: 'Clock', s_zone: 'Time zone', s_aspect: 'Picture', s_pin: 'PIN for locked content', view_normal: 'Normal',
      view_large: 'Large', h24: '24 hours', h12: '12 hours', zone_box: 'Of the box', zone_panel: 'Of the provider', a_fit: 'Fit', a_zoom: 'Zoom', a_optimal: 'Optimal', a_stretch: 'Stretch',
      pin_old: 'Enter the current PIN, then OK.', pin_new: 'Enter the new PIN (4 to 8 digits), then OK.', pin_again: 'Enter the new PIN again, then OK.', pin_differ: 'The two PINs differ',
      saved: 'Saved'
    },
    de: {
      live: 'Live-TV', movies: 'Filme', series: 'Serien', favorites: 'Favoriten', all: 'Alle Kanäle', cont: 'Weiterschauen',
      categories: 'Kategorien', channels: 'Kanäle', loading: 'Lädt…', empty: 'Hier ist nichts.', noepg: 'Keine Programminformation',
      ok: 'OK', back: 'Zurück', play: 'Abspielen', resume: 'Weiter bei', fromstart: 'Von vorn', fav: 'Favorit', archive: 'Archiv',
      unlock: '18+ entsperren', expires: 'Gültig bis', never: 'unbegrenzt', conns: 'Verbindungen', season: 'Staffel', episodes: 'Folgen',
      unknown_title: 'Gerät nicht freigeschaltet', unknown_text: 'Bitte lassen Sie diese Box bei Ihrem Anbieter freischalten. Geräte-MAC:',
      error: 'Fehler', retry: 'OK: erneut versuchen', pin_title: 'PIN eingeben', pin_text: 'Inhalte ab 18 sind gesperrt.', pin_age: 'Titel sind durch die Alterssperre gesperrt.', unlock_age: 'Titel entsperren', wrongpin: 'Falsche PIN',
      added: 'Zu Favoriten hinzugefügt', removed: 'Aus Favoriten entfernt', archive_title: 'Sendung nachschauen', noarchive: 'Kein Archiv für diesen Kanal',
      zap: 'Kanal', next: 'Danach', live_badge: 'LIVE', paused: 'Pause', expiry: 'Ihr Abo läuft ab am', message: 'Nachricht',
      portal_invalid: 'Diese Portal-Adresse gilt nicht für Ihre Box. Tragen Sie die Portal-URL Ihres Anbieters ein.',
      search: 'Suche', settings: 'Einstellungen', settings_sub: 'Diese Box', results: 'Ergebnisse', search_hint: 'Mindestens zwei Buchstaben eingeben', nothing: 'Nichts gefunden',
      space: 'Leer', clear: 'Alles löschen', del: 'Löschen', pin_ask: 'Für diesen Zugang ist noch keine PIN gesetzt. Bitte wenden Sie sich an Ihren Anbieter.', change: 'Ändern', def: 'Standard', off: 'Aus', options: 'Ton, Untertitel, Bild', audio: 'Ton', subs: 'Untertitel', s_lang: 'Sprache', s_audio: 'Bevorzugte Tonsprache',
      s_subs: 'Bevorzugte Untertitel', s_view: 'Kanalliste', s_clock: 'Uhr', s_zone: 'Zeitzone', s_aspect: 'Bild', s_pin: 'PIN für gesperrte Inhalte', view_normal: 'Normal', view_large: 'Groß',
      h24: '24 Stunden', h12: '12 Stunden', zone_box: 'Der Box', zone_panel: 'Des Anbieters', a_fit: 'Einpassen', a_zoom: 'Zoom', a_optimal: 'Optimal', a_stretch: 'Strecken',
      pin_old: 'Aktuelle PIN eingeben, dann OK.', pin_new: 'Neue PIN eingeben (4 bis 8 Ziffern), dann OK.', pin_again: 'Neue PIN noch einmal eingeben, dann OK.', pin_differ: 'Die beiden PINs sind verschieden',
      saved: 'Gespeichert'
    },
    tr: {
      live: 'Canlı TV', movies: 'Filmler', series: 'Diziler', favorites: 'Favoriler', all: 'Tüm kanallar', cont: 'İzlemeye devam et',
      categories: 'Kategoriler', channels: 'Kanallar', loading: 'Yükleniyor…', empty: 'Burada bir şey yok.', noepg: 'Program bilgisi yok',
      ok: 'Tamam', back: 'Geri', play: 'Oynat', resume: 'Devam et', fromstart: 'Baştan', fav: 'Favori', archive: 'Arşiv',
      unlock: '18+ kilidi aç', expires: 'Geçerlilik', never: 'sınırsız', conns: 'Bağlantılar', season: 'Sezon', episodes: 'Bölümler',
      unknown_title: 'Cihaz etkin değil', unknown_text: 'Lütfen bu cihazı sağlayıcınıza etkinleştirtin. Cihaz MAC:',
      error: 'Hata', retry: 'Tamam: tekrar dene', pin_title: 'PIN girin', pin_text: 'Yetişkin içeriği kilitli.', pin_age: 'Başlıklar yaş kilidiyle kilitli.', unlock_age: 'Başlıkların kilidini aç', wrongpin: 'Yanlış PIN',
      added: 'Favorilere eklendi', removed: 'Favorilerden çıkarıldı', archive_title: 'Tekrar izle', noarchive: 'Bu kanal için arşiv yok',
      zap: 'Kanal', next: 'Sonra', live_badge: 'CANLI', paused: 'Duraklatıldı', expiry: 'Aboneliğiniz şu tarihte bitiyor', message: 'Mesaj',
      portal_invalid: 'Bu portal adresi kutunuz için geçerli değil. Sağlayıcınızdan aldığınız portal adresini girin.',
      search: 'Arama', settings: 'Ayarlar', settings_sub: 'Bu kutu', results: 'Sonuçlar', search_hint: 'En az iki harf yazın', nothing: 'Sonuç bulunamadı', space: 'Boşluk',
      clear: 'Tümünü sil', del: 'Sil', pin_ask: 'Bu hat için henüz PIN belirlenmemiş. Lütfen sağlayıcınıza başvurun.', change: 'Değiştir', def: 'Varsayılan', off: 'Kapalı', options: 'Ses, altyazı, görüntü', audio: 'Ses', subs: 'Altyazı', s_lang: 'Dil', s_audio: 'Tercih edilen ses dili',
      s_subs: 'Tercih edilen altyazı', s_view: 'Kanal listesi', s_clock: 'Saat', s_zone: 'Saat dilimi', s_aspect: 'Görüntü', s_pin: 'Kilitli içerik PIN’i', view_normal: 'Normal',
      view_large: 'Büyük', h24: '24 saat', h12: '12 saat', zone_box: 'Kutunun', zone_panel: 'Sağlayıcının', a_fit: 'Sığdır', a_zoom: 'Yakınlaştır', a_optimal: 'En uygun', a_stretch: 'Ger',
      pin_old: 'Geçerli PIN’i girin, sonra Tamam.', pin_new: 'Yeni PIN’i girin (4–8 rakam), sonra Tamam.', pin_again: 'Yeni PIN’i tekrar girin, sonra Tamam.', pin_differ: 'İki PIN birbirinden farklı',
      saved: 'Kaydedildi'
    },
    fr: {
      live: 'TV en direct', movies: 'Films', series: 'Séries', favorites: 'Favoris', all: 'Toutes les chaînes', cont: 'Continuer à regarder',
      categories: 'Catégories', channels: 'Chaînes', loading: 'Chargement…', empty: 'Rien ici.', noepg: 'Aucune information sur le programme',
      ok: 'OK', back: 'Retour', play: 'Lire', resume: 'Reprendre à', fromstart: 'Depuis le début', fav: 'Favori', archive: 'Archives',
      unlock: 'Déverrouiller 18+', expires: 'Valable jusqu’au', never: 'illimité', conns: 'Connexions', season: 'Saison', episodes: 'Épisodes',
      unknown_title: 'Appareil non activé', unknown_text: 'Demandez à votre fournisseur d’activer cet appareil. MAC de l’appareil :',
      error: 'Erreur', retry: 'OK : réessayer', pin_title: 'Saisir le code PIN', pin_text: 'Le contenu pour adultes est verrouillé.', pin_age: 'Des titres sont verrouillés par la limite d’âge.', unlock_age: 'Déverrouiller les titres', wrongpin: 'Code PIN incorrect',
      added: 'Ajouté aux favoris', removed: 'Retiré des favoris', archive_title: 'Revoir', noarchive: 'Pas d’archives pour cette chaîne',
      zap: 'Chaîne', next: 'Ensuite', live_badge: 'DIRECT', paused: 'En pause', expiry: 'Votre abonnement expire le', message: 'Message',
      portal_invalid: 'Cette adresse de portail n’est pas valable pour votre appareil. Saisissez l’URL du portail reçue de votre fournisseur.',
      search: 'Recherche', settings: 'Réglages', settings_sub: 'Cet appareil', results: 'Résultats', search_hint: 'Saisissez au moins deux lettres', nothing: 'Aucun résultat',
      space: 'Espace', clear: 'Tout effacer', del: 'Effacer', pin_ask: 'Aucun code PIN n’est encore défini pour cette ligne. Adressez-vous à votre fournisseur.', change: 'Modifier', def: 'Par défaut', off: 'Désactivé', options: 'Audio, sous-titres, image', audio: 'Audio', subs: 'Sous-titres',
      s_lang: 'Langue', s_audio: 'Langue audio préférée', s_subs: 'Sous-titres préférés', s_view: 'Liste des chaînes', s_clock: 'Horloge', s_zone: 'Fuseau horaire', s_aspect: 'Image',
      s_pin: 'Code PIN du contenu verrouillé', view_normal: 'Normale', view_large: 'Grande', h24: '24 heures', h12: '12 heures', zone_box: 'De l’appareil', zone_panel: 'Du fournisseur',
      a_fit: 'Ajuster', a_zoom: 'Zoom', a_optimal: 'Optimal', a_stretch: 'Étirer', pin_old: 'Saisissez le code PIN actuel, puis OK.', pin_new: 'Saisissez le nouveau code PIN (4 à 8 chiffres), puis OK.',
      pin_again: 'Saisissez de nouveau le nouveau code PIN, puis OK.', pin_differ: 'Les deux codes PIN sont différents', saved: 'Enregistré'
    },
    es: {
      live: 'TV en directo', movies: 'Películas', series: 'Series', favorites: 'Favoritos', all: 'Todos los canales', cont: 'Seguir viendo',
      categories: 'Categorías', channels: 'Canales', loading: 'Cargando…', empty: 'No hay nada aquí.', noepg: 'Sin información del programa',
      ok: 'OK', back: 'Atrás', play: 'Reproducir', resume: 'Continuar en', fromstart: 'Desde el principio', fav: 'Favorito', archive: 'Archivo',
      unlock: 'Desbloquear 18+', expires: 'Válido hasta', never: 'ilimitado', conns: 'Conexiones', season: 'Temporada', episodes: 'Episodios',
      unknown_title: 'Dispositivo no activado', unknown_text: 'Pida a su proveedor que active este dispositivo. MAC del dispositivo:',
      error: 'Error', retry: 'OK: reintentar', pin_title: 'Introduzca el PIN', pin_text: 'El contenido para adultos está bloqueado.', pin_age: 'Hay títulos bloqueados por el límite de edad.', unlock_age: 'Desbloquear títulos', wrongpin: 'PIN incorrecto',
      added: 'Añadido a favoritos', removed: 'Quitado de favoritos', archive_title: 'Volver a ver', noarchive: 'Este canal no tiene archivo',
      zap: 'Canal', next: 'Después', live_badge: 'EN DIRECTO', paused: 'En pausa', expiry: 'Su suscripción caduca el', message: 'Mensaje',
      portal_invalid: 'Esta dirección del portal no es válida para su dispositivo. Introduzca la URL del portal que le dio su proveedor.',
      search: 'Buscar', settings: 'Ajustes', settings_sub: 'Este dispositivo', results: 'Resultados', search_hint: 'Escriba al menos dos letras', nothing: 'Sin resultados',
      space: 'Espacio', clear: 'Borrar todo', del: 'Borrar', pin_ask: 'Esta línea aún no tiene PIN. Póngase en contacto con su proveedor.', change: 'Cambiar', def: 'Predeterminado', off: 'Desactivado', options: 'Audio, subtítulos, imagen', audio: 'Audio', subs: 'Subtítulos',
      s_lang: 'Idioma', s_audio: 'Idioma de audio preferido', s_subs: 'Subtítulos preferidos', s_view: 'Lista de canales', s_clock: 'Reloj', s_zone: 'Zona horaria', s_aspect: 'Imagen',
      s_pin: 'PIN del contenido bloqueado', view_normal: 'Normal', view_large: 'Grande', h24: '24 horas', h12: '12 horas', zone_box: 'Del dispositivo', zone_panel: 'Del proveedor',
      a_fit: 'Ajustar', a_zoom: 'Zoom', a_optimal: 'Óptimo', a_stretch: 'Estirar', pin_old: 'Introduzca el PIN actual y pulse OK.', pin_new: 'Introduzca el nuevo PIN (4 a 8 cifras) y pulse OK.',
      pin_again: 'Introduzca de nuevo el nuevo PIN y pulse OK.', pin_differ: 'Los dos PIN no coinciden', saved: 'Guardado'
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
    // the viewer's languages as the box's player names them, its picture modes
    // (the box API's SetAspect; in a page the video element's fit) and whether
    // the box shows subtitles
    var L3 = { en: ['eng', ''], de: ['deu', 'ger'], tr: ['tur', ''], fr: ['fra', 'fre'], es: ['spa', ''], it: ['ita', ''], nl: ['nld', 'dut'], pl: ['pol', ''], pt: ['por', ''], ru: ['rus', ''], ar: ['ara', ''] };
    var ASPECT = { stretch: 0x00, fit: 0x10, zoom: 0x40, optimal: 0x50 }, FIT = { stretch: 'fill', zoom: 'cover' };
    var want = { audio: '', subs: '' }, subsOn = false;

    // prefer sets the languages the player picks by itself ('' = as the stream
    // has it; subs 'off' = none).
    // Only what changed is told to the box, so a track the viewer picked by
    // hand stays; back to the default, the box forgets the language again.
    function prefer(audio, subs) {
      var was = want, a = L3[audio] || ['', ''], t = L3[subs] || ['', ''];
      want = { audio: audio || '', subs: subs || '' };
      if (!mag) return;
      try {
        if (want.audio !== was.audio) g.SetAudioLangs(a[0], a[1]);
        if (want.subs !== was.subs) {
          g.SetSubtitleLangs(t[0], t[1]);
          if (L3[subs]) { g.SetSubtitles(true); subsOn = true; }
          else if (subs === 'off' || L3[was.subs]) { g.SetSubtitles(false); subsOn = false; }
        }
      } catch (e) { /* older firmware */ }
    }
    function speaks(t, lang) {
      var l = String(t.lang || '').toLowerCase();
      return !!L3[lang] && (l.slice(0, 2) === lang || l === L3[lang][0] || l === L3[lang][1]);
    }
    // the same choice among the tracks of an HLS stream in a page
    function preferHls() {
      var i, a = hls.audioTracks || [], t = hls.subtitleTracks || [];
      for (i = 0; i < a.length; i++) if (speaks(a[i], want.audio)) { hls.audioTrack = i; break; }
      if (want.subs === 'off') hls.subtitleTrack = -1;
      for (i = 0; i < t.length; i++) if (speaks(t[i], want.subs)) { hls.subtitleTrack = i; break; }
    }
    function aspect(a) {
      if (mag) { if (ASPECT[a] !== undefined) { try { g.SetAspect(ASPECT[a]); } catch (e) { /* ok */ } } return; }
      vid.style.objectFit = FIT[a] || 'contain';
    }
    // The box lists its tracks as '[{pid:114, lang:["rus", "ru"]}, …]'.
    function pids(v) {
      var out = [], re = /pid\s*:\s*(\d+)\s*,\s*lang\s*:\s*\[\s*"([^"]*)"/g, m;
      while ((m = re.exec(String(v || '')))) out.push({ id: Number(m[1]), name: m[2] });
      return out;
    }
    // tracks: the audio ('audio') or subtitle ('subs') tracks of what plays,
    // [{id, name}], and the one that is on (cur; -1 = none). A box knows them
    // once its player has read the stream.
    function tracks(kind) {
      var list = [], cur = -1, i, t;
      try {
        if (mag) {
          list = pids(kind === 'audio' ? g.GetAudioPIDs() : g.GetSubtitlePIDs());
          cur = kind === 'audio' ? g.GetAudioPID() : (subsOn ? g.GetSubtitlePID() : -1);
        } else if (hls) {
          t = (kind === 'audio' ? hls.audioTracks : hls.subtitleTracks) || [];
          for (i = 0; i < t.length; i++) list.push({ id: i, name: t[i].name || t[i].lang || '' });
          cur = kind === 'audio' ? hls.audioTrack : hls.subtitleTrack;
        }
      } catch (e) { /* no tracks */ }
      return { list: list, cur: cur };
    }
    function track(kind, id) {
      try {
        if (mag) {
          if (kind === 'audio') g.SetAudioPID(id);
          else if (id < 0) { g.SetSubtitles(false); subsOn = false; }
          else { g.SetSubtitlePID(id); g.SetSubtitles(true); subsOn = true; }
        } else if (hls) {
          if (kind === 'audio') hls.audioTrack = id; else hls.subtitleTrack = id;
        }
      } catch (e) { /* ok */ }
    }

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
        hls.on(window.Hls.Events.MANIFEST_PARSED, preferHls);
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
      prefer: prefer, aspect: aspect, tracks: tracks, track: track,
      // restart: the box's own restart (the box API's ExecAction); an emulator or a browser has none
      canRestart: function () { return !!(g && g.ExecAction); },
      restart: function () { try { g.ExecAction('reboot'); } catch (e) { /* ok */ } },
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
        // locks: this portal asks for the PIN of the line's age lock itself, so it is given the locked titles
        var p = { username: A.creds.username, password: A.creds.password, locks: 1 };
        if (action) p.action = action;
        for (var k in params) if (params.hasOwnProperty(k)) p[k] = params[k];
        xhr('GET', A.base() + '/player_api.php?' + qs(p), null, done);
      }, cb);
    },
    line: function (method, path, params, cb) {
      authed(function (done) {
        var p = { username: A.creds.username, password: A.creds.password, locks: 1 };
        for (var k in params) if (params.hasOwnProperty(k)) p[k] = params[k];
        if (method === 'GET') xhr('GET', A.base() + '/api/line/' + path + '?' + qs(p), null, done);
        else xhr('POST', A.base() + '/api/line/' + path, p, done);
      }, cb);
    },
    // box: the portal's own calls (/stb/api/…), with the session
    box: function (method, path, params, cb) {
      authed(function (done) {
        var p = { username: A.creds.username, password: A.creds.password };
        for (var k in params) if (params.hasOwnProperty(k)) p[k] = params[k];
        if (method === 'GET') xhr('GET', A.base() + '/stb/api/' + path + '?' + qs(p), null, done);
        else xhr('POST', A.base() + '/stb/api/' + path, p, done);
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
    xhr('GET', c.server + '/stb/api/ping?' + qs({ username: c.username, password: c.password, messages: 1, commands: busy() ? 'wait' : 1 }), null, function (err, r) {
      if (!err && r && r.message) { messages.push(r.message); if (messages.length === 1) drawMessage(); }
      if (!err && r && r.command) runCommand(r.command);
      cb(err, r);
    });
  }

  // Commands of the provider: load the portal anew, restart the box, open a
  // channel. The panel hands each one out once; the box also remembers the
  // last one it ran (its number and when it was sent: a panel set up anew
  // counts from 1 again) and never runs it twice, but answers again what it
  // did. The panel is told before it is done (after a restart nobody is left
  // to tell). None is asked for while a message or a PIN entry is open.
  function busy() { return messages.length > 0 || !!(current() && current().pin); }
  function runCommand(c) {
    var last = store.get('cmd', null);
    function said(result, then) {
      store.set('cmd', { id: c.id, at: c.created, r: result });
      A.box('POST', 'command', { id: c.id, result: result }, function () { if (then) then(); });
    }
    if (last && last.id === c.id && last.at === c.created) { said(last.r); return; }
    if (c.kind === 'reload') said('done', function () { location.reload(true); });
    else if (c.kind === 'restart' && STB.canRestart()) said('done', STB.restart);
    else if (c.kind === 'channel') {
      loadLive(function (err) {
        var list = err ? [] : visibleStreams(), o = null;
        for (var i = 0; i < list.length; i++) if (list[i].stream_id === c.stream_id) o = { live: true, list: list, index: i, commanded: true };
        if (!o) { said('gone'); return; } // not in the list of this box, or locked by the PIN
        said('done');
        // instead of a channel the provider opened before; over anything else, so that Back leads there again
        if (current().commanded) replace(new Player(o)); else open(new Player(o));
      });
    } else said('unsupported');
  }

  // settings – what the viewer chose on this box, kept on the panel per box
  // k: the one that changed (none: all of them, at the start). Each touches
  // only its own: a new picture leaves the tracks alone.
  function applySettings(k) {
    if (!k || k === 'lang') setLang(SET.lang || (A.info && A.info.user_info.lang) || CFG.lang);
    if (!k || k === 'audio' || k === 'subs') STB.prefer(SET.audio, SET.subs);
    if (!k || k === 'aspect') STB.aspect(SET.aspect);
  }
  function saveSettings(k) {
    var p = {}, keys = ['lang', 'audio', 'subs', 'view', 'clock', 'zone', 'aspect'];
    for (var i = 0; i < keys.length; i++) p[keys[i]] = SET[keys[i]] || '';
    applySettings(k);
    A.box('POST', 'settings', p, function (err) { if (err) toast(err.message); });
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

  // A card of the provider (an announcement, the reminder that the line ends)
  // over the live picture: asked for a moment after a channel starts and then
  // once a minute, shown for its seconds at its place. The picture plays on
  // and the keys do what they always do.
  var cardAsk = null, cardHide = null, cardRun = 0;
  function cardsOff() {
    cardRun++; clearTimeout(cardAsk); clearTimeout(cardHide);
    document.getElementById('card').innerHTML = '';
  }
  function cardsFor(channel) {
    cardsOff();
    var run = cardRun;
    function ask() {
      cardAsk = setTimeout(ask, 60000);
      if (busy()) return; // a message or a PIN is on the screen: the card waits
      A.line('GET', 'cards', { channel: channel }, function (err, r) {
        var c = !err && r && r.card;
        if (!c || run !== cardRun) return;
        document.getElementById('card').innerHTML = '<div class="at-' + esc(c.position) + '"><div class="box"><p>' + esc(c.text) + '</p>' + (c.address ? '<p class="addr">' + esc(c.address) + '</p>' : '') + '</div></div>';
        clearTimeout(cardHide);
        cardHide = setTimeout(function () { document.getElementById('card').innerHTML = ''; }, Math.min(Math.max(Number(c.seconds) || 10, 5), 30) * 1000);
      });
    }
    cardAsk = setTimeout(ask, 8000);
  }

  function header(title) {
    var brand = CFG.logo ? '<img src="' + esc(CFG.logo) + '" alt="">' : '';
    return '<div class="header">' + (title ? '<div class="crumb">' + esc(title) + '</div>' : '<div class="brand">' + brand + esc(CFG.name || 'IPTV') + '</div>') +
      '<div class="clock" id="clock">' + clock() + '</div></div>';
  }
  function clock() { return hm(Date.now()); }
  setInterval(function () { var c = document.getElementById('clock'); if (c) c.innerHTML = clock(); }, 15000);
  // ico: a picture drawn with borders (style.css, .ic), in the colour and
  // size of the text around it: old boxes have no font with pictures.
  function ico(name) { return '<span class="ic ic-' + name + '"><i class="a"></i><i class="b"></i><i class="c"></i><i class="d"></i><i class="e"></i><i class="f"></i></span>'; }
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
  function PinDialog(onDone, text) {
    var pin = '', timer = null;
    var self = this;
    this.pin = true;
    this.render = function () {
      var dots = ''; for (var i = 0; i < Math.max(4, pin.length); i++) dots += i < pin.length ? '•' : '_';
      app.innerHTML = '<div class="dialog"><h2>' + esc(T('pin_title')) + '</h2><p>' + esc(T(text || 'pin_text')) + '</p><div class="pin">' + dots + '</div></div>';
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
      { id: 'live', ico: ico('tv'), lbl: T('live') }, { id: 'movies', ico: ico('film'), lbl: T('movies') },
      { id: 'series', ico: ico('series'), lbl: T('series') }, { id: 'fav', ico: '★', lbl: T('favorites') },
      { id: 'search', ico: ico('find'), lbl: T('search') }, { id: 'settings', ico: ico('set'), lbl: T('settings') }
    ];
    var i = store.get('home', 0) || 0;
    this.render = function () {
      STB.stop();
      var u = A.info.user_info || {};
      for (var n = 0, names = ['live', 'movies', 'series', 'favorites', 'search', 'settings']; n < tiles.length; n++) tiles[n].lbl = T(names[n]); // the language may have changed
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
        else if (id === 'search') open(new Search());
        else if (id === 'settings') open(new Settings());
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
  // The age lock of the line holds the titles marked age_lock (the same PIN, one unlock for both).
  function ageLocked() { var u = A.info.user_info || {}; return u.age_pin > 0 && !adultUnlocked; }
  // Whether a channel, a title or a version of one is kept behind the PIN now: it is in no list then.
  function behindPin(x) { return (x.is_adult === '1' && adultLocked()) || (x.age_lock === '1' && ageLocked()); }
  function pinText() { return adultLocked() ? 'pin_text' : 'pin_age'; }
  // unlocked leaves out what is behind the PIN.
  function unlocked(list) {
    var out = [];
    for (var i = 0; i < list.length; i++) if (!behindPin(list[i])) out.push(list[i]);
    return out;
  }
  function visibleStreams() { return unlocked(liveData.streams || []); }
  function cleanName(n) { return String(n || '').replace(/^[A-Z]{2,3}\s*[:|]\s*/, ''); }

  function Live(favOnly) {
    var self = this;
    var big = SET.view === 'large', cats = new List('cats', big ? 10 : 13), chans = new List('chans', big ? 10 : 13);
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
        '<div class="col' + (big ? ' big' : '') + '" style="left:40px;width:250px"><div class="title">' + esc(T('categories')) + '</div><div class="list" id="cats"></div></div>' +
        '<div class="col' + (big ? ' big' : '') + '" style="left:300px;width:440px"><div class="title">' + esc(T('channels')) + '</div><div class="list" id="chans"></div></div>' +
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
    var list = opts.list || null, index = opts.index || 0, menu = null;
    this.commanded = !!opts.commanded;
    var versionTimer = null;
    // What the viewer can choose while it plays: the language of a film that
    // is there in several (opts.versions, from "versions" of get_vod_info),
    // the audio track, the subtitles, the picture.
    function optionRows() {
      var a = STB.tracks('audio'), t = STB.tracks('subs'), rows = [
        { k: 'audio', label: T('audio'), list: a.list, cur: a.cur },
        { k: 'subs', label: T('subs'), list: [{ id: -1, name: T('off') }].concat(t.list), cur: t.cur },
        { k: 'aspect', label: T('s_aspect'), list: aspects(), cur: SET.aspect || '' }
      ];
      if (opts.versions && opts.versions.length > 1) rows.unshift({ k: 'version', label: T('s_lang'), list: opts.versions, cur: opts.version });
      return rows;
    }
    // The chosen language plays from the position of now. It waits a moment,
    // so that stepping through the languages does not start each of them.
    function version(id) {
      clearTimeout(versionTimer);
      versionTimer = setTimeout(function () {
        var v = null, p = STB.pos();
        for (var i = 0; i < opts.versions.length; i++) if (opts.versions[i].id === id) v = opts.versions[i];
        if (!v || id === opts.version || current() !== self) return;
        if (opts.key) saveProgress(opts.key, p, STB.len());
        opts.version = id; opts.url = v.url; opts.key = v.key; opts.startAt = p;
        if (opts.onVersion) opts.onVersion(id);
        start();
      }, 1000);
    }
    function drawMenu() {
      var h = '<div class="col" style="left:760px;width:480px;bottom:auto;height:' + (42 + menu.rows.length * 46 + 8) + 'px"><div class="title">' + esc(T('options')) + '</div>';
      for (var i = 0; i < menu.rows.length; i++) {
        var r = menu.rows[i], name = '–';
        for (var j = 0; j < r.list.length; j++) if (r.list[j].id === r.cur) name = r.list[j].name || String(j + 1);
        h += '<div class="row' + (i === menu.i ? ' focus' : '') + '">' + esc(r.label) + '<span class="val">' + (r.list.length > 1 ? '◀ ' + esc(name) + ' ▶' : esc(name)) + '</span></div>';
      }
      app.innerHTML = h + '</div>' + hints([['▲ ▼', ''], ['◀ ▶', T('change')], [T('back'), '']]);
    }
    function menuKey(k) {
      var r = menu.rows[menu.i];
      if (k === KEY.UP) menu.i = (menu.i + menu.rows.length - 1) % menu.rows.length;
      else if (k === KEY.DOWN) menu.i = (menu.i + 1) % menu.rows.length;
      else if ((k === KEY.LEFT || k === KEY.RIGHT || k === KEY.OK) && r.list.length > 1) {
        var at = 0;
        for (var j = 0; j < r.list.length; j++) if (r.list[j].id === r.cur) at = j;
        r.cur = r.list[(at + (k === KEY.LEFT ? r.list.length - 1 : 1)) % r.list.length].id;
        if (r.k === 'aspect') { SET.aspect = r.cur; saveSettings('aspect'); } else if (r.k === 'version') version(r.cur); else STB.track(r.k, r.cur);
      } else if (k === KEY.BACK || k === KEY.EXIT || k === KEY.BLUE || k === KEY.MENU) { menu = null; show(); return; }
      drawMenu();
    }
    function cur() { return list ? list[index] : null; }
    function start() {
      menu = null;
      if (opts.live) { A.playLive(cur().stream_id); cardsFor(cur().stream_id); }
      else STB.play(opts.url, { startAt: opts.startAt || 0, onEnd: function () { if (opts.key) saveProgress(opts.key, STB.len(), STB.len()); if (opts.onEnded) opts.onEnded(); else back(); } });
      STB.full();
      show();
    }
    function show() { osd = true; self.render(); clearTimeout(osdTimer); osdTimer = setTimeout(function () { osd = false; self.render(); }, 5000); }
    this.render = function () {
      if (menu) { drawMenu(); return; }
      if (!osd) { app.innerHTML = numBuf ? '<div class="numinput">' + esc(numBuf) + '</div>' : ''; return; }
      var more = '<div class="meta"><span class="key k-blue">&nbsp;</span>' + esc(T('options')) + '</div>';
      if (opts.live) {
        var s = cur(), h = '<div class="osd"><div class="ch">' + (s.num ? '<span class="num">' + esc(s.num) + '</span>' : '') + esc(cleanName(s.name)) + ' <span class="key" style="background:#c0392b">' + esc(T('live_badge')) + '</span></div><div class="prog" id="osdepg">…</div>' + more + '</div>';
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
        (opts.noseek ? '' : '<div class="bar"><div style="width:' + pct.toFixed(1) + '%"></div></div><div class="meta">' + dur(p) + ' / ' + dur(len) + '</div>') + more + '</div>';
    };
    // another screen over it (a channel the provider opens): a film goes on later where it was
    this.leave = function () {
      clearInterval(tick); clearTimeout(versionTimer); cardsOff();
      if (opts.live) return;
      var p = STB.pos();
      if (p > 0) { opts.startAt = p; if (opts.key) saveProgress(opts.key, p, STB.len()); }
    };
    this.enter = function () { start(); watch(); };
    this.close = function () {
      clearInterval(tick); clearTimeout(osdTimer); clearTimeout(numTimer); clearTimeout(versionTimer); cardsOff();
      if (!opts.live && opts.key) saveProgress(opts.key, STB.pos(), STB.len());
      STB.stop();
      if (opts.onBack) opts.onBack(index);
    };
    this.key = function (k) {
      if (menu) { menuKey(k); return; }
      if (k === KEY.BLUE || k === KEY.MENU) { clearTimeout(osdTimer); menu = { i: 0, rows: optionRows() }; drawMenu(); return; }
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
    function watch() {
      if (!opts.live) tick = setInterval(function () { if (opts.key) saveProgress(opts.key, STB.pos(), STB.len()); if (osd) self.render(); }, 1000);
    }
    start();
    watch();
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
          if (r && r.info && !behindPin(r.movie_data || r.info)) {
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
      if (!items.length) { el.innerHTML = '<div class="empty">' + esc(T(items.locked ? pinText() : 'empty')) + '</div>'; return; }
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
        '<div class="grid" id="grid"></div>' + hints([[T('ok'), T('play')]].concat(adultLocked() ? [['18+', T('unlock'), 'k-yellow']] : ageLocked() ? [['PIN', T('unlock_age'), 'k-yellow']] : []).concat([[T('back'), '']]));
      cats.active = focus === 0;
      if (!cats.items.length) { document.getElementById('vcats').innerHTML = '<div class="empty">' + esc(T('loading')) + '</div>'; loadCats(function () { cats.draw(); loadItems(); }); return; }
      cats.draw(); drawGrid();
    };
    this.enter = function () { if (cats.cur() && cats.cur().id === 'cont') delete cache.cont; };
    this.key = function (k) {
      if (k === KEY.YELLOW && (adultLocked() || ageLocked())) { open(new PinDialog(function () { adultUnlocked = true; cache = {}; loadItems(); }, pinText())); return; }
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

  // What a version of a film is called in the "Language" row: its languages
  // and its picture; its own title where two would read the same.
  function versionLangs(v) {
    var l = [];
    for (var i = 0; i < (v.languages || []).length; i++) l.push(LANGS[v.languages[i]] || String(v.languages[i]).toUpperCase());
    return l.join(' + ');
  }
  function versionName(v) {
    var q = v.quality || {};
    return (versionLangs(v) || '–') + (q.resolution ? ' · ' + q.resolution + 'p' : '') + (q.hdr ? ' HDR' : '');
  }
  function movieVersions(r) {
    var out = [], seen = {}, i, v = unlocked((r && r.versions) || []); // a version behind the PIN is no language to choose while it is locked
    for (i = 0; i < v.length; i++) if (v[i].stream_id) out.push({ id: v[i].stream_id, name: versionName(v[i]), title: v[i].name ? (versionLangs(v[i]) ? versionLangs(v[i]) + ' · ' : '') + v[i].name : '', def: !!v[i]['default'], url: A.movieURL(v[i].stream_id, v[i].container_extension), key: 'movie:' + v[i].stream_id });
    for (i = 0; i < out.length; i++) seen[out[i].name] = (seen[out[i].name] || 0) + 1;
    for (i = 0; i < out.length; i++) if (seen[out[i].name] > 1 && out[i].title) out[i].name = out[i].title;
    return out;
  }

  function Movie(it) {
    var self = this, info = null, btn = 0, vers = [], ver = 0, row = 1; // row 0: the language, 1: the buttons
    function at() { for (var i = 0; i < vers.length; i++) if (vers[i].id === ver) return i; return 0; }
    // the position of the film: of the version chosen, else the newest one of another
    function pos() {
      var pr = progress[vers.length ? vers[at()].key : it.key];
      if (pr) return pr;
      for (var i = 0; i < vers.length; i++) { var o = progress[vers[i].key]; if (o && (!pr || o.at > pr.at)) pr = o; }
      return pr;
    }
    function buttons() { var pr = pos(); return pr ? [['resume', T('resume') + ' ' + dur(pr.pos)], ['start', T('fromstart')]] : [['start', T('play')]]; }
    this.render = function () {
      if (!info) {
        app.innerHTML = header(it.name) + '<div class="spinner"></div>';
        A.api('get_vod_info', { vod_id: it.id }, function (err, r) {
          info = (r && r.info) || {}; if (r && r.movie_data) it.ext = r.movie_data.container_extension || it.ext;
          vers = movieVersions(r);
          if (vers.length < 2) vers = [];
          for (var i = 0; i < vers.length; i++) if (vers[i].def) ver = vers[i].id;
          if (vers.length && !ver) ver = vers[0].id;
          self.render();
        });
        return;
      }
      var b = buttons(), h = '';
      if (info.backdrop_path && info.backdrop_path[0]) h += '<div class="backdrop" style="background-image:url(\'' + cssUrl(info.backdrop_path[0]) + '\')"></div>';
      h += header() + '<div class="details"><div class="poster" style="background-image:url(\'' + cssUrl(info.cover_big || it.poster || '') + '\')"></div><div class="info">' +
        '<h1>' + esc(info.name || it.name) + '</h1><div class="meta">' + esc([info.releasedate && String(info.releasedate).slice(0, 4), info.genre, info.duration, info.rating && ('★ ' + info.rating), info.age && (info.age + '+')].filter(function (x) { return !!x; }).join(' · ')) + '</div>' +
        '<div class="plot">' + esc(info.plot || info.description || '') + '</div>';
      if (vers.length) h += '<div class="pick' + (row === 0 ? ' focus' : '') + '">' + esc(T('s_lang')) + '<span class="val">◀ ' + esc(vers[at()].name) + ' ▶</span></div>';
      h += '<div class="btns">';
      for (var i = 0; i < b.length; i++) h += '<span class="btn' + (row === 1 && i === btn ? ' focus' : '') + '">' + esc(b[i][1]) + '</span>';
      h += '</div></div></div>' + hints((vers.length ? [['▲ ▼', '']] : []).concat([['◀ ▶', row === 0 ? T('change') : ''], [T('ok'), T('play')], [T('back'), '']]));
      app.innerHTML = h;
    };
    this.key = function (k) {
      var b = buttons();
      if (vers.length && (k === KEY.UP || k === KEY.DOWN)) { row = k === KEY.UP ? 0 : 1; self.render(); }
      else if (row === 0 && (k === KEY.LEFT || k === KEY.RIGHT)) { ver = vers[(at() + (k === KEY.LEFT ? vers.length - 1 : 1)) % vers.length].id; btn = 0; self.render(); }
      else if (k === KEY.LEFT && btn > 0) { btn--; self.render(); }
      else if (k === KEY.RIGHT && btn < b.length - 1) { btn++; self.render(); }
      else if (k === KEY.OK) {
        var pr = pos(), v = vers.length ? vers[at()] : null;
        open(new Player({
          url: v ? v.url : A.movieURL(it.id, it.ext), title: info.name || it.name, key: v ? v.key : it.key, startAt: b[row === 1 ? btn : 0][0] === 'resume' && pr ? pr.pos : 0,
          versions: vers, version: ver, onVersion: function (id) { ver = id; }
        }));
      } else if (k === KEY.BACK || k === KEY.EXIT) back();
    };
    this.enter = function () { btn = 0; row = 1; };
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
        '<h1>' + esc(inf.name || it.name) + '</h1><div class="meta">' + esc([inf.releaseDate && String(inf.releaseDate).slice(0, 4), inf.genre, inf.rating && ('★ ' + inf.rating), inf.age && (inf.age + '+')].filter(function (x) { return !!x; }).join(' · ')) + '</div>' +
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

  // --------------------------------------------------------------- search
  // Channels, films and series by name. The box holds no list for it: the
  // panel searches and answers a few of each kind while the viewer types on
  // the keyboard on the screen (the remote's digits type, too; red deletes).
  var KEYS = ['ABCDEF', 'GHIJKL', 'MNOPQR', 'STUVWX', 'YZ0123', '456789'];
  function Search() {
    var self = this, q = '', kx = 0, ky = 0, focus = 0, found = new List('found', 11), timer = null, seq = 0, state = '';
    var ICON = { live: ico('tv'), movie: ico('film'), series: ico('series') };
    found.fmt = function (e) { return '<span class="num">' + ICON[e.kind] + '</span>' + esc(e.kind === 'live' ? cleanName(e.name) : e.name); };
    function ask() {
      clearTimeout(timer);
      var n = ++seq;
      if (q.replace(/\s+/g, '').length < 2) { state = ''; found.set([]); draw(); return; }
      state = 'loading'; draw();
      timer = setTimeout(function () {
        A.line('GET', 'search', { q: q, limit: 8, unlocked: ageLocked() ? 0 : 1 }, function (err, r) {
          if (n !== seq) return; // the viewer typed on
          var out = [], i;
          r = r || {};
          for (i = 0; i < (r.channels || []).length; i++) { r.channels[i].kind = 'live'; out.push(r.channels[i]); }
          for (i = 0; i < (r.movies || []).length; i++) out.push({ kind: 'movie', id: r.movies[i].stream_id, name: r.movies[i].title || r.movies[i].name, poster: r.movies[i].stream_icon, ext: r.movies[i].container_extension, key: 'movie:' + r.movies[i].stream_id });
          for (i = 0; i < (r.series || []).length; i++) out.push({ kind: 'series', id: r.series[i].series_id, name: r.series[i].name, poster: r.series[i].cover, key: 'series:' + r.series[i].series_id });
          state = err ? err.message : 'done';
          found.index = 0; found.set(out);
          if (!out.length) focus = 0;
          draw();
        });
      }, 400);
    }
    function type(c) { if (q.length < 40) { q += c; ask(); } }
    function draw() {
      var el = document.getElementById('query'); if (!el) return;
      el.innerHTML = q ? esc(q) + '_' : '<span class="ph">' + esc(T('search_hint')) + '</span>';
      var h = '', x, y;
      for (y = 0; y < KEYS.length; y++) for (x = 0; x < 6; x++) h += '<span class="kb' + (focus === 0 && kx === x && ky === y ? ' focus' : '') + '">' + KEYS[y].charAt(x) + '</span>';
      var wide = [T('space'), T('del'), T('clear')];
      for (x = 0; x < 3; x++) h += '<span class="kb wide' + (focus === 0 && ky === 6 && Math.floor(kx / 2) === x ? ' focus' : '') + '">' + esc(wide[x]) + '</span>';
      document.getElementById('keys').innerHTML = h;
      found.active = focus === 1;
      if (found.items.length) found.draw();
      else document.getElementById('found').innerHTML = '<div class="empty">' + esc(state === 'loading' ? T('loading') : state === 'done' ? T('nothing') : state || T('search_hint')) + '</div>';
    }
    this.render = function () {
      app.innerHTML = header(T('search')) + '<div class="query" id="query"></div><div class="keys" id="keys"></div>' +
        '<div class="col" style="left:590px;right:40px"><div class="title">' + esc(T('results')) + '</div><div class="list" id="found"></div></div>' +
        hints([[T('ok'), ''], ['\u00a0', T('del'), 'k-red'], [T('back'), '']]);
      draw();
    };
    this.close = function () { clearTimeout(timer); seq++; };
    function pick(e) {
      if (e.kind === 'movie') { open(new Movie(e)); return; }
      if (e.kind === 'series') { open(new Show(e)); return; }
      var chans = [], at = 0;
      for (var i = 0; i < found.items.length; i++) if (found.items[i].kind === 'live') { if (found.items[i] === e) at = chans.length; chans.push(found.items[i]); }
      open(new Player({ live: true, list: chans, index: at }));
    }
    this.key = function (k) {
      if (k >= 48 && k <= 57) { type(String(k - 48)); return; }
      if (k === KEY.RED) { q = q.slice(0, -1); ask(); return; }
      if (k === KEY.BACK || k === KEY.EXIT) { back(); return; }
      if (focus === 1) {
        if (k === KEY.UP) found.move(-1); else if (k === KEY.DOWN) found.move(1);
        else if (k === KEY.PGUP) found.move(-found.rows); else if (k === KEY.PGDN) found.move(found.rows);
        else if (k === KEY.LEFT) { focus = 0; draw(); }
        else if (k === KEY.OK && found.cur()) pick(found.cur());
        return;
      }
      if (k === KEY.LEFT) kx = (kx + 5) % 6;
      else if (k === KEY.RIGHT) { if (kx === 5 && found.items.length) focus = 1; else kx = (kx + 1) % 6; }
      else if (k === KEY.UP) ky = (ky + 6) % 7;
      else if (k === KEY.DOWN) ky = (ky + 1) % 7;
      else if (k === KEY.OK) {
        if (ky < 6) type(KEYS[ky].charAt(kx));
        else if (kx < 2) { if (q && q.charAt(q.length - 1) !== ' ') type(' '); }
        else if (kx < 4) { q = q.slice(0, -1); ask(); }
        else { q = ''; ask(); }
        return;
      } else return;
      draw();
    };
  }

  // ------------------------------------------------------------- settings
  // in Latin letters all of them: old boxes have no font for other scripts
  var LANGS = { en: 'English', de: 'Deutsch', tr: 'Türkçe', fr: 'Français', es: 'Español', it: 'Italiano', nl: 'Nederlands', pl: 'Polski', pt: 'Português', ru: 'Russian', ar: 'Arabic' };
  var TRACK_LANGS = ['en', 'de', 'tr', 'fr', 'es', 'it', 'nl', 'pl', 'pt', 'ru', 'ar'];
  function aspects() {
    return [{ id: '', name: T('def') }, { id: 'fit', name: T('a_fit') }, { id: 'zoom', name: T('a_zoom') }, { id: 'optimal', name: T('a_optimal') }, { id: 'stretch', name: T('a_stretch') }];
  }
  function Settings() {
    var self = this, list = new List('set', 11);
    list.active = true;
    function lang(v) { return v === 'off' ? T('off') : LANGS[v] || T('def'); }
    function rows() {
      var r = [
        { k: 'lang', v: ['', 'en', 'tr', 'de', 'fr', 'es'], name: lang },
        { k: 'audio', v: [''].concat(TRACK_LANGS), name: lang },
        { k: 'subs', v: ['', 'off'].concat(TRACK_LANGS), name: lang },
        { k: 'view', v: ['', 'large'], name: function (v) { return T(v ? 'view_large' : 'view_normal'); } },
        { k: 'clock', v: ['', '12'], name: function (v) { return T(v ? 'h12' : 'h24'); } },
        { k: 'zone', v: ['', 'panel'], name: function (v) { return T(v ? 'zone_panel' : 'zone_box'); } },
        { k: 'aspect', v: ['', 'fit', 'zoom', 'optimal', 'stretch'], name: function (v) { return T(v ? 'a_' + v : 'def'); } }
      ];
      if ((A.info.user_info || {}).adult_mode === 'pin' || (A.info.user_info || {}).age_pin > 0) r.push({ k: 'pin' });
      return r;
    }
    list.fmt = function (r) {
      return esc(T('s_' + r.k)) + '<span class="val">' + (r.v ? '◀ ' + esc(r.name(SET[r.k] || '')) + ' ▶' : esc(T('ok')) + ': ' + esc(T('change'))) + '</span>';
    };
    this.render = function () {
      app.innerHTML = header(T('settings')) + '<div class="col" style="left:40px;right:40px"><div class="title">' + esc(T('settings_sub')) + '</div><div class="list" id="set"></div></div>' +
        hints([['▲ ▼', ''], ['◀ ▶', T('change')], [T('back'), '']]);
      list.items = rows(); list.fix(); list.draw();
    };
    this.key = function (k) {
      var r = list.cur();
      if (k === KEY.UP) list.move(-1); else if (k === KEY.DOWN) list.move(1);
      else if (k === KEY.BACK || k === KEY.EXIT) back();
      else if (!r.v) {
        // a first PIN is the provider's to set: at the box anybody could
        if (k === KEY.OK) open(A.info.user_info.adult_pin_set ? new PinChange() : new Dialog(T('s_pin'), T('pin_ask')));
      }
      else if (k === KEY.LEFT || k === KEY.RIGHT || k === KEY.OK) {
        var at = Math.max(0, r.v.indexOf(SET[r.k] || ''));
        SET[r.k] = r.v[(at + (k === KEY.LEFT ? r.v.length - 1 : 1)) % r.v.length];
        saveSettings(r.k);
        self.render(); // the language of the page may be another now
      }
    };
  }

  // The PIN of the adult content: the current one, the new one, the new one
  // again. Each is 4 to 8 digits and ends with OK.
  function PinChange() {
    var self = this, step = 0, pins = ['', '', ''];
    this.pin = true;
    this.render = function () {
      var pin = pins[step], dots = '';
      for (var i = 0; i < Math.max(4, pin.length); i++) dots += i < pin.length ? '•' : '_';
      app.innerHTML = '<div class="dialog"><h2>' + esc(T('s_pin')) + '</h2><p>' + esc(T(['pin_old', 'pin_new', 'pin_again'][step])) + '</p><div class="pin">' + dots + '</div></div>';
    };
    function again(msg) { toast(msg); step = 0; pins = ['', '', '']; self.render(); }
    this.key = function (k) {
      if (k >= 48 && k <= 57 && pins[step].length < 8) { pins[step] += String(k - 48); self.render(); return; }
      if (k === KEY.BACK || k === KEY.EXIT) { back(); return; }
      if (k !== KEY.OK || pins[step].length < 4) return;
      if (step < 2) { step++; self.render(); return; }
      if (pins[1] !== pins[2]) { again(T('pin_differ')); return; }
      A.line('POST', 'adult/pin', { pin: pins[0], new_pin: pins[1] }, function (err) {
        if (current() !== self) return;
        if (err) { again(err.code === 'error.adult_pin_wrong' ? T('wrongpin') : err.message); return; }
        A.info.user_info.adult_pin_set = true;
        back(); toast(T('saved'));
      });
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
        A.line('GET', 'progress', {}, function (e3, p) { progress = p || {}; });
        // what the viewer chose on this box; a panel that does not answer leaves the line's language
        A.box('GET', 'settings', {}, function (e4, st) {
          SET = (st && st.settings) || {}; TZ = (st && st.tz_offset) || 0;
          applySettings();
          screens = [new Home()];
          current().render();
          ping(function () {}); // a message or a command that waited for the box
        });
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
