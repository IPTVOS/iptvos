-- German for the seeded ticket categories and help articles. Only rows that
-- still carry the seeded English name are touched (an operator's own texts stay).

UPDATE ticket_categories SET translations = translations || jsonb_build_object('de', jsonb_build_object('name', x.n, 'description', x.d))
FROM (VALUES
  ('Channel not working', 'Kanal funktioniert nicht', 'Ein Kanal startet nicht, hängt oder zeigt einen Fehler.'),
  ('Cannot log in', 'Anmeldung klappt nicht', 'Die App meldet falsche Zugangsdaten, abgelaufen oder gesperrt.'),
  ('Renewal & payment', 'Verlängerung & Zahlung', 'Abo verlängern, Zahlungen, Rechnungen.'),
  ('TV guide (EPG)', 'TV-Programm (EPG)', 'Programmführer fehlt oder ist falsch.'),
  ('Movies & series', 'Filme & Serien', 'Fehlende Titel, Wünsche, Wiedergabe von Filmen und Serien.'),
  ('Device & app setup', 'Gerät & App einrichten', 'Hilfe beim Einrichten von Fernseher, Box oder App.'),
  ('Credits & billing', 'Credits & Abrechnung', 'Credits, Preise und Rechnungen zwischen Konten.'),
  ('Other', 'Sonstiges', '')
) AS x(en, n, d)
WHERE ticket_categories.name = x.en AND NOT (ticket_categories.translations ? 'de');

UPDATE kb_articles SET translations = translations || jsonb_build_object('de', jsonb_build_object('title', x.t, 'body', x.b))
FROM (VALUES
  ('IPTV Smarters / Smarters Player', 'IPTV Smarters / Smarters Player',
   E'1. Installieren Sie **IPTV Smarters Pro** (oder Smarters Player Lite) aus Ihrem App-Store.\n2. Öffnen Sie die App und wählen Sie **Login with Xtream Codes API**.\n3. Geben Sie ein:\n   - Einen beliebigen Namen, z. B. *Mein TV*\n   - Benutzername: `{username}`\n   - Passwort: Ihr Passwort\n   - URL: `{server}`\n4. Tippen Sie auf **Add user** und warten Sie, bis Kanäle, Filme und Serien geladen sind.\n\nTipp: Laden keine Kanäle, prüfen Sie die URL – sie muss mit http:// oder https:// beginnen.'),
  ('TiviMate', 'TiviMate',
   E'1. Installieren Sie **TiviMate** aus dem Google Play Store (Android TV, Fire TV).\n2. Wählen Sie **Playlist hinzufügen** → **Xtream Codes**.\n3. Serveradresse: `{server}`\n4. Benutzername: `{username}`, Passwort: Ihr Passwort.\n5. Bestätigen und abschließen – das TV-Programm (EPG) kommt automatisch mit.\n\nTipp: Unter Einstellungen → Playlists können Sie die Playlist nach Änderungen aktualisieren.'),
  ('MAG box / Formuler (portal)', 'MAG-Box / Formuler (Portal)',
   E'1. Öffnen Sie auf der Box **Settings** → **System settings** → **Servers** → **Portals**.\n2. Portal 1 Name: beliebig, Portal 1 URL: `{portal}`\n3. Speichern und die Box neu starten.\n\nDie Box wird an ihrer MAC-Adresse erkannt – es muss die für Ihre Line hinterlegte sein.'),
  ('Smart TV (Samsung / LG)', 'Smart TV (Samsung / LG)',
   E'1. Installieren Sie aus dem App-Store des Fernsehers einen IPTV-Player mit **Xtream Codes**-Anmeldung (z. B. IPTV Smarters, IBO Player).\n2. Wählen Sie Xtream Codes / Anmeldung mit Benutzername und Passwort.\n3. URL: `{server}`, Benutzername: `{username}`, Passwort: Ihr Passwort.\n\nManche Player nutzen stattdessen einen Geräteschlüssel auf ihrer Website – folgen Sie der Anleitung des Players und verwenden Sie dieselben Daten.'),
  ('A channel buffers or freezes', 'Ein Kanal puffert oder hängt',
   E'Meist liegt es an der Verbindung zwischen Ihnen und uns. Bitte versuchen Sie es in dieser Reihenfolge:\n\n1. App und Router neu starten.\n2. Wenn möglich ein Kabel statt WLAN verwenden.\n3. Andere Geräte schließen, die gleichzeitig streamen – jede Line erlaubt nur eine begrenzte Zahl an Verbindungen.\n4. Einen anderen Kanal testen: Puffern alle Kanäle, liegt es an der Verbindung; nur einer, dann nennen Sie uns bitte welchen.\n\nHält es an, stellen Sie eine Anfrage und nennen Sie den Kanal und Ihr Gerät.'),
  ('The app says wrong login or expired', 'Die App meldet falsche Anmeldung oder abgelaufen',
   E'- **Falscher Benutzername oder falsches Passwort**: Achten Sie auf Groß- und Kleinschreibung und kopieren Sie die Daten von Ihrer Zugangsseite.\n- **Abgelaufen**: Ihr Abo ist beendet – verlängern Sie es im Kundenbereich oder fragen Sie Ihren Anbieter.\n- **Zu viele Verbindungen**: Schließen Sie die App auf anderen Geräten und warten Sie eine Minute.\n- **Aus diesem Land / per VPN gesperrt**: Schalten Sie das VPN aus.')
) AS x(en, t, b)
WHERE kb_articles.title = x.en AND NOT (kb_articles.translations ? 'de');
