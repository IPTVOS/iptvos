---
description: "Einen Provider in IPTV OS anlegen, seine M3U-Playlist mit M3U importieren übernehmen und später einzelne Quellen ersetzen."
---

# M3U-Import & Provider

Ein **Provider** ist die Line eines Lieferanten, von der du Kanäle beziehst –
eine M3U-Playlist mit begrenzten Verbindungen. Dieses Kapitel zeigt, wie du
einen Provider anlegst, seine Playlist mit **M3U importieren** übernimmst und
später einzelne Quellen ersetzt – mit einem durchgehenden Beispiel
„Muster-Provider“.

Im Menü findest du Provider unter **Streams › Provider**, den Import unter
**Streams › Live-Streams › M3U importieren**.

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **Provider** | Eine M3U-Line, aus der du Streams beziehst, mit URL und Verbindungslimit. |
| **Playlist** | Die Liste aller Einträge des Providers (Kanäle, Filme, Folgen), in **Gruppen** sortiert. |
| **Gruppe** | Eine Gruppe der Playlist, z. B. „DE \| Sport“. Der Import macht daraus eine Kategorie. |
| **Eintrag** | Ein einzelner Stream der Playlist. Im Panel wird er zur Quelle eines Kanals. |
| **Verbindung** | Ein gleichzeitig geöffneter Stream beim Provider. Laufende Kanäle und Prüfungen verbrauchen Verbindungen, das Herunterladen der Playlist nicht. |
| **Duplikat** | Ein Eintrag, zu dem es schon einen Kanal gibt (gleiche Quelle, gleicher Stream, gleiche EPG-ID oder gleicher Name). |

Die Kurzform:

> **Erst den Provider anlegen, dann seine Playlist importieren. Nichts wird
> importiert, bevor du bestätigst.**

---

## 2. Einen Provider anlegen

1. **Streams › Provider › Provider hinzufügen**.
2. **Name**: `Muster-Provider`.
3. **M3U-URL**: der m3u_plus-Link deiner Line, z. B.
   `https://provider.example.com/playlist/USER/PASS/m3u_plus` (neues Format)
   oder `https://provider.example.com/get.php?username=…&password=…&type=m3u_plus`
   (Legacy). URL und Proxy werden verschlüsselt gespeichert.
4. **Max. Verbindungen**: wie viele Streams die Line gleichzeitig öffnen darf,
   0 = unbegrenzt. Prüfungen zählen mit.
   Ist es eine Xtream-Codes-Line, steht dort stattdessen **vom Provider**: Das
   Panel liest das Limit alle 5 Minuten selbst aus und zieht Verbindungen ab,
   die die Line anderswo offen hat.
5. **Verbindungslimit durchsetzen**: an (empfohlen). Ein Kanal startet dann nur,
   wenn eine Verbindung frei ist. Sonst bekommen Zuschauer einen Fehler, statt
   dass der Provider deine Line wegen zu vieler Verbindungen sperrt. Filme und
   Folgen des Providers zählen mit, egal welcher Server sie abspielt: Jeder
   Zuschauer belegt eine Verbindung, solange der Titel läuft.
6. **Aktiviert**: an. Ist ein Provider deaktiviert, werden seine Quellen weder
   abgespielt noch geprüft; auch seine Filme und Folgen spielen nicht. Kanäle
   laufen mit ihren Backups bei anderen Providern weiter; ein Kanal ohne solches
   Backup startet nicht.
7. Optional unter **Verbindung**:
   - **User-Agent**: **FFmpeg (Standard)**, **VLC**, **TiviMate**,
     **IPTV Smarters** oder **Benutzerdefiniert**. Manche Provider akzeptieren
     nur bestimmte Player. Gilt für Playlist-Downloads, Prüfungen und wenn die
     Stream-Server die Quellen dieses Providers lesen. Ein eigener User-Agent des
     Kanals geht vor. Ein geänderter User-Agent unterbricht laufende Kanäle
     nicht; sie senden ihn ab ihrer nächsten Verbindung zum Provider.
   - **Ausgehender Proxy**: **Keiner (direkt)**, einer deiner Proxys oder eine
     Gruppe (siehe [Proxys](#proxys)). Playlist-Downloads, Konto- und
     Quellenprüfungen und die Quellen selbst gehen darüber hinaus, sodass der
     Provider die Adresse des Proxys statt der deiner Server sieht.
8. **Notizen** (nur im Panel sichtbar), dann speichern.

Beim Bearbeiten bleibt das Feld **M3U-URL** leer: Leer lassen behält die
aktuelle URL. Laufende Kanäle nutzen einen geänderten Proxy ab ihrer nächsten
Verbindung zur Quelle.

---

## 3. Die Provider-Liste

| Spalte | Inhalt |
|---|---|
| **Name** | Mit Host und Kennzeichen: **Deaktiviert**, **Proxy** (er nutzt einen Proxy oder eine Gruppe), „… neu“ (neue, noch nicht importierte Einträge seit dem letzten Neuladen), „… Quellen weg“ (Kanäle, deren Eintrag aus der Playlist verschwunden ist). |
| **Verbindungen** | Belegte / erlaubte Verbindungen, darunter die Kanäle, die sie gerade belegen, oder „inaktiv“. |
| **Provider-Konto** | Bei Xtream-Codes-Lines: Status, Ablaufdatum und „… / … live“ (offene Verbindungen der Line insgesamt). Sonst „reines M3U (keine Kontoinfos)“. |
| **Einträge** | Anzahl der Einträge der Playlist und wann sie geladen wurde. |
| **Live-Streams** | Wie viele Kanäle diesen Provider nutzen. |

Rechts: **Durchsuchen** (öffnet die Provider-Seite), **Playlist neu laden**,
**Bearbeiten** und im Menü **Löschen**.

Löschst du einen Provider, behalten seine Kanäle ihre Quell-URL, sind aber nicht
mehr mit ihm verknüpft.

### Proxys

Unter **Streams › Provider › Proxys** stehen deine eigenen Proxys zum Lesen der
Quellen. Ein Provider nutzt dann **Keiner (direkt)**, einen Proxy oder eine
Gruppe (**Ausgehender Proxy** in seinem Formular). Das Panel holt Proxys
nirgendwoher: Du trägst die ein, die du betreibst oder mietest.

**Neuer Proxy**:

1. **Name**: leer übernimmt die Adresse.
2. **Art**: **HTTP**, **HTTPS** (die Verbindung zum Proxy selbst ist
   verschlüsselt) oder **SOCKS5 (der Proxy löst Namen auf)**.
3. **Adresse** und **Port**, dazu **Benutzer** und **Passwort**, falls der Proxy
   sie verlangt. Das Passwort wird verschlüsselt gespeichert und nie wieder
   angezeigt. Für eine andere Adresse oder einen anderen Port musst du es neu
   eingeben.
4. **Land**: deine eigene Notiz, zwei Buchstaben.
5. **Verbindungen höchstens**: 0 = keine Grenze. Die über den Proxy gelesenen
   Quellen werden über alle Server und das Panel zusammen gezählt. Ein Server
   ohne Verbindung zum Panel zählt zwei Minuten lang mit dem, was er zuletzt
   hatte; einer, der noch nicht aktualisiert wurde, wird mitgezählt, aber nicht
   an die Grenze gebunden.
   Eine Verbindung, die ein Server nicht mehr braucht, kann ein anderer erst
   nach rund zehn Sekunden nutzen. Eine HLS-Quelle kann mehrere Verbindungen
   zum Proxy gleichzeitig öffnen, und schweigt eine Quelle eine Sekunde lang,
   wird kurz geprüft, ob der Proxy noch antwortet: Lass für beides Platz, wenn
   der Proxy selbst streng begrenzt.
6. **Aktiviert**: Solange er aus ist, läuft nichts über ihn. Ein Provider, der
   nur diesen Proxy nutzt, wird dann nicht gelesen.

**Liste einfügen** nimmt einen Proxy pro Zeile: `host:port`,
`host:port:benutzer:passwort`, `benutzer:passwort@host:port` oder mit der Art
davor (`socks5://…`). Zeilen, die ihre Art nicht nennen, bekommen die, die du
über der Liste wählst. Nicht lesbare Zeilen werden mit ihrer Nummer genannt und
bleiben im Feld stehen, die anderen werden eingetragen. Ein Proxy, den es schon
gibt, wird nicht doppelt eingetragen.

| Spalte | Inhalt |
|---|---|
| **Proxy** | Name, Art, deine Länder-Notiz, Adresse und Benutzer. |
| **Zustand** | **Funktioniert**, **Noch nicht genutzt**, **Aus** oder **Zurückgestellt** mit dem Server, der ihn zurückgestellt hat, seit wann und warum. Ein Proxy, der funktioniert, aber manche Quellen nicht erreicht, nennt die Zahl der Adressen, für die er übergangen wird. Jeder Stream-Server und das Panel beurteilen einen Proxy von dort, wo sie stehen. |
| **Letzte Prüfung** | Ob das Panel ihn erreicht hat, wie lange das dauerte und über welche Adresse und welches Land er herauskommt. |
| **Verbindungen** | Gerade über ihn gelesene Quellen / die höchstens erlaubten. |
| **Genutzt von** | Die Provider und Gruppen, die ihn nutzen. |

**Prüfen** prüft einen Proxy sofort; das Panel prüft außerdem alle zehn Minuten
jeden aktivierten Proxy, außer einen, dessen Verbindungen alle belegt sind. Eine
Prüfung ist für einen Moment eine weitere Verbindung zum Proxy. Um zu sehen, wo ein Proxy herauskommt, ruft das Panel
über ihn seine eigene Adresse auf. Dafür muss die Adresse des Panels
(`PUBLIC_URL` oder **Panel-URL** in den Einstellungen) vom Proxy aus erreichbar
sein; sonst meldet die Prüfung „erreichbar, Ausgangsadresse nicht gesehen“.

**Gruppen** sind für mehr als einen Proxy pro Provider. **Neue Gruppe**: ein
**Name**, die **Reihenfolge** (**Der Reihe nach**: Der erste funktionierende
Proxy wird genutzt, die nächsten nur, wenn er ausfällt; **Gleichmäßig
verteilt**: Eine neue Quelle geht an den Proxy mit den wenigsten Verbindungen)
und die Proxys in der Reihenfolge, die du ihnen gibst.

- Lässt sich eine Quelle wegen des Proxys nicht öffnen (er ist nicht
  erreichbar, antwortet nicht oder lehnt die Anmeldung ab), wird sofort der
  nächste Proxy der Gruppe genutzt und der ausgefallene für 5 Minuten
  **Zurückgestellt**. Ein Proxy, der die Verbindung annimmt und dann schweigt,
  fällt nach drei Sekunden auf. Das hält nur den ersten Start auf, die nächsten
  gehen an ihm vorbei. Nach den 5 Minuten wird er neben den laufenden Kanälen
  geprüft und wieder genutzt, sobald er funktioniert.
- Ein Proxy, der funktioniert, aber eine Quelle nicht erreicht oder die
  Verbindung dorthin ablehnt, wird nur für die Adresse dieser Quelle 5 Minuten
  lang übergangen. Alle anderen Kanäle laufen weiter über ihn.
- Ein Fehler der Quelle selbst, etwa 403 oder 404, wird dem Proxy nicht
  angelastet, eine langsam antwortende Quelle auch nicht.
- Ein laufender Stream wird nicht verlegt, nur weil sein Proxy langsam ist.
- Ein Kanal geht wieder zu dem Proxy, den er zuletzt genutzt hat, und eine
  Playlist bleibt mit ihren Segmenten und Schlüsseln auf einem Proxy, weil viele
  Provider einen Link an die Adresse binden, von der er geöffnet wurde.
- Sind alle Proxys einer Gruppe zurückgestellt, wird der am längsten
  zurückgestellte versucht. **Direkt lesen, wenn kein Proxy funktioniert**
  ändert das: Die Quelle wird dann ohne Proxy gelesen, und der Provider sieht
  die Adressen deiner Server. Es ist aus, solange du es nicht einschaltest. Es
  gilt nur, wenn für diesen Server alle Proxys der Gruppe ausgefallen sind,
  nicht wenn eine Quelle abgelehnt wird, eine Grenze erreicht ist oder ein Proxy
  in einem Netz liegt, in das das Panel nicht geht. Vorher werden die Proxys
  noch einmal geprüft, das kann bis zu zwei Sekunden dauern. Ein direkt gestarteter
  Stream bleibt so, bis er endet.
- Ein Proxy, dessen Verbindungen alle belegt sind, wird übersprungen; gilt das
  für alle, wird die Quelle nicht geöffnet.

Das Löschen eines Proxys oder einer Gruppe, die ein Provider nutzt, fragt
vorher nach und nennt die Provider. Ein Provider, der seinen einzigen Proxy
oder seine Gruppe verliert, hat danach keinen Proxy mehr: Seine Quellen werden
dann direkt gelesen.

Das Panel geht nicht zu Proxys im eigenen oder einem anderen privaten Netz, wie
bei allen Adressen, die du einträgst. Mit `ALLOW_PRIVATE_SOURCES=1` in der
`.env` des Panels tut es das. Stream-Server nutzen solche Proxys immer.

Das EPG des Providers geht denselben Weg wie seine Playlist: ein EPG auf dem
Host des Providers und eines, das seine Playlist nennt.

Quellen über SRT, RTMP, RTSP, UDP und RTP können nicht über einen Proxy laufen
und werden direkt gelesen. Eine Dateiadresse, die FFmpeg liest, läuft nur über
HTTP-Proxys, innerhalb einer Gruppe auch vom einen zum nächsten, und wird nicht
gelesen, wenn der Provider keinen hat. Ein
Stream-Server, der noch nicht aktualisiert wurde, nutzt den ersten Proxy der
Auswahl, wenn er ein HTTP-Proxy ist, ohne den Wechsel innerhalb der Gruppe;
steht eine andere Art vorn, liest er die Quellen des Providers erst nach dem
Update.

Ein Proxy, der vor dieser Version bei einem Provider eingetragen war, steht
hier unter dem Namen des Providers, und der Provider nutzt ihn wie zuvor.

---

## 4. Die Playlist importieren

**Streams › Live-Streams › M3U importieren** führt dich in drei Schritten durch
den Import. Bis zum letzten Klick wird nichts gespeichert.

### Schritt 1 – Quelle wählen

Wähle oben:

- **Provider**: einen angelegten Provider, hier `Muster-Provider`.
- **URL**: eine Playlist-URL ohne Provider. Der Server lädt sie einmal herunter,
  es wird kein Stream geöffnet.
- **Datei**: eine `.m3u`- / `.m3u8`-Datei von deinem Computer, bis 256 MB. Sie
  bleibt eine Stunde auf dem Server, lange genug für Prüfung und Import.

Zeichen, die nicht in UTF-8 vorliegen, liest das Panel als Windows-1252, die
Kodierung älterer westeuropäischer Playlists.

Die Gruppe kommt aus `group-title` oder, wenn das fehlt, aus einer Zeile
`#EXTGRP`. Filme sind Einträge mit `/movie/` oder `/series/` in der Adresse, mit
`tvg-type="movie"` oder `"series"`, oder deren Adresse auf `.mkv`, `.mp4`,
`.avi` oder `.m4v` endet (nicht bei `tvg-type="live"`). Alles andere, auch
`.ts`, ist ein Kanal.

Klicke **Vorschau laden**. Eine große Playlist kann einige Minuten dauern. Danach
zeigt das Panel Hinweise, wenn nötig:

- Einträge, die ausgelassen wurden (zu lange Zeilen, Adressen, die kein Stream
  sind),
- „Kategorien, Bouquets und Adult-Markierungen deines letzten Imports von diesem
  Provider wurden auf … Gruppen übernommen“ – bei einem erneuten Import,
- **Die Playlist nennt einen TV-Guide**: Mit **Als EPG-Quelle hinzufügen**
  bekommen die importierten Kanäle gleich ihr Programm.

### Schritt 2 – pro Gruppe entscheiden

Links stehen alle Gruppen der Playlist, rechts die gerade gewählte Gruppe.

**Die Gruppenliste**

- Ein Haken pro Gruppe: wird importiert oder nicht. **Alle auswählen** und
  **Auswahl aufheben** wirken auf die angezeigten Gruppen; **nur ausgewählte**
  blendet den Rest aus.
- Unter dem Gruppennamen steht die Kategorie und das Bouquet. **Grün** = gefunden
  (vorhandene Kategorie, Bouquet am Namen erkannt oder vom letzten Import),
  **orange** = neue Kategorie bzw. Bouquet nicht erkannt.
- **Gruppen zeigen** filtert nach **Bouquet nicht erkannt**, **Bouquet erkannt**,
  **Neue Kategorie** oder **Vorhandene Kategorie**.
- **Bouquet für nicht erkannte Gruppen**: Gruppen, deren Name kein Bouquet
  ergibt, kommen in dieses Bouquet. Vorgabe ist `Sonstige`; leer = kein Bouquet.
  Gruppen mit Erwachseneninhalten kommen nie hierher.

Gruppen mit Erwachseneninhalten (z. B. „XXX“, „Adult“ oder „18+“ im Namen) sind
anfangs nicht angehakt und als **18+** markiert.

**Die gewählte Gruppe**

Im Beispiel `DE | Sport`:

| Feld | Wirkung |
|---|---|
| **Importieren** | Dasselbe wie der Haken links. |
| **In Kategorie** | **Neue Kategorie** oder eine vorhandene. Gibt es schon eine Kategorie mit gleichem Namen, ist sie vorausgewählt – ein erneuter Import landet also in derselben Kategorie. |
| **Kategoriename** und **Typ** | Bei einer neuen Kategorie: Name (Vorschlag: der Gruppenname) und **TV-Kanal** oder **Film (VOD)**. |
| **Zu Bouquets hinzufügen** | Vorhandene Bouquets. Das Panel schlägt passende nach dem Gruppennamen vor, z. B. `Deutschland`. |
| **Neues Bouquet** | Legt beim Import ein Bouquet an. Bei Gruppen mit Präfix („DE \| …“) steht ein Vorschlag daneben. |
| **Als Serien importieren** | Nur bei VOD-Gruppen mit Folgen: Folgen kommen nach Serien und Staffeln geordnet in die Serienbibliothek. Einträge ohne Folgenangabe bleiben VOD-Streams. |
| **Erwachseneninhalte (18+)** | Die Kategorie bekommt die Adult-Markierung. |
| **Eigene Auslieferung** | Aus: Es gelten die Vorgaben aus Schritt 3. An: eigene Einstellungen für diese Gruppe. |

Unten in der Gruppe stehen ihre **Kanäle**, mit den Filtern **Alle**, **Neu**,
**Duplikate** und **Geändert**:

- Neue Kanäle hakst du einzeln an oder ab (**Neue Kanäle: Alle auswählen /
  Auswahl aufheben**).
- Mit dem Stift (**Kanal bearbeiten**) änderst du vor dem Import Name, Logo-URL,
  EPG-ID (tvg-id) und Kategorie eines Kanals. **Zurücksetzen** nimmt das zurück.

Mit **Bouquet pro Präfix** in der unteren Leiste bekommen alle ausgewählten
Gruppen mit gleichem Präfix ein gemeinsames neues Bouquet.

### Duplikate

Gibt es zu einem Eintrag schon einen Kanal, zeigt die Spalte **Vorhandener
Kanal** ihn an, mit dem Grund: **gleiche Quelle**, **gleicher Stream** (derselbe
Stream des Providers unter neuer Adresse, typisch nach neuem Host oder neuen
Zugangsdaten), **gleiche EPG-ID** oder **gleicher Name**.

Pro Duplikat wählst du:

| Aktion | Was passiert |
|---|---|
| **Überspringen** | Nichts. Der vorhandene Kanal bleibt, wie er ist. |
| **Vorhandenen aktualisieren** | Der vorhandene Kanal bekommt die Quelle aus der Playlist und das Logo, wenn sie eines nennt. Eine leere EPG-ID wird gefüllt. Alles andere bleibt: Name, Kategorie, Bouquets, Stream-Server, Catch-up, eine vorhandene EPG-ID und seine Backups. Eine EPG-ID, die du selbst gewählt hast, bleibt auch dann, wenn der Import EPG-IDs ersetzt. Name oder EPG-ID änderst du, indem du den Eintrag hier bearbeitest. |
| **Als Backup-Quelle hinzufügen** | Nur für Live-Kanäle. Der vorhandene Kanal behält alles und bekommt den Eintrag als nächstes Backup, höchstens 10. Eine Quelle, die er schon hat, wird ausgelassen. |
| **Neu anlegen** | Ein zweiter Kanal entsteht. |

Ohne eigene Wahl gilt **Je Treffer**: gleiche Quelle → überspringen, alle
anderen Treffer → aktualisieren. Für eine ganze Gruppe stellst du unter
**Duplikate** um: **Alle überspringen**, **Alle vorhandenen Kanäle
aktualisieren**, **Alle als Backup-Quellen hinzufügen** oder **Alle als neue
Kanäle hinzufügen**. Jeder vorhandene Kanal
wird pro Import höchstens einmal aktualisiert.

**Alle als Backup-Quellen hinzufügen** gibt einem Kanal nur die Einträge eines
Landes: Passen „DE: Newsline“ und „UK: Newsline“ beide zum Kanal „Newsline“,
kommt der erste dazu und der andere wird ausgelassen. Wie viele das sind, steht
in der unteren Leiste. Willst du einen trotzdem, öffne ihn und wähle **Als
Backup-Quelle hinzufügen**.

> **Tipp:** Hat dein Provider den Host oder die Zugangsdaten geändert, importiere
> die Playlist erneut und lass die Duplikate aktualisieren. Deine Kanäle behalten
> ID, Kategorien, Bouquets, Server und Catch-up, nur die Quelle wechselt.

### Schritt 3 – Vorgaben und Start

Die untere Leiste zählt mit: Gruppen, neue Kanäle, Aktualisierungen,
übersprungene Duplikate, neue Kategorien und Bouquets. Klicke
**… Kanäle importieren**.

Aktualisiert der Import vorhandene Live-Kanäle, fragt der Dialog zuerst, was sie
außer der Quelle übernehmen. Alle drei Schalter sind aus, die Kanäle behalten
also, was sie haben:

- **Ihnen die unten gewählten Server geben**
- **Ihnen das Catch-up geben, das für ihre Gruppe gewählt ist**: auch wenn es
  **Aus** ist
- **Ihre EPG-IDs durch die der Playlist ersetzen**: auch IDs, die du selbst
  gewählt hast

Dann legst du die Auslieferung der neuen Kanäle fest:

| Feld | Wirkung |
|---|---|
| **Stream-Server** | Die Server, auf denen die neuen Kanäle laufen, mindestens einer, wenn der Import Live-Kanäle anlegt. Erscheint, sobald mehr als ein Server zur Wahl steht. Auch Filme und Folgen spielen von den angehakten Servern; enthält die Playlist nur solche, darfst du keinen anhaken: Dann spielen sie von Main. Kann keiner der angehakten Server einen Zuschauer aufnehmen, reicht Main den Titel weiter. Der gewählte Server baut die Verbindung zum Provider auf: Lässt der Provider nur bestimmte IP-Adressen zu, muss die Adresse dieses Servers dazugehören. Titel, die es schon gibt, behalten ihre Server, wenn du keinen anhakst. |
| **Modus neuer Kanäle** | **Live**, **Auf Abruf** (die Vorgabe) oder **Gestoppt** (Kapitel [Live-Streams](./live-streams.md), Abschnitt 2). Kanäle, die es schon gibt, behalten ihren. Jeder Live-Kanal belegt ständig eine Verbindung des Providers. |
| **Catch-up (TV-Archiv)** | **Aus**, 1–30 Tage oder **Wie in der Playlist** (wenn die Playlist Catch-up angibt). Jede Aufnahme belegt dauerhaft eine Provider-Verbindung. Ein Kanal mit Catch-up ist immer Live. |
| **Serienbibliothek** | Wenn Gruppen als Serien importiert werden. Gibt es noch keine, legt der Import eine an. |
| **Inhaltssprache neuer Film- und Serienkategorien** | Nur wenn Filme oder Serien importiert werden. Die Sprache, in der Poster und Beschreibungen von TMDB kommen. **Automatisch (aus dem Namen)**: das Sprachkürzel jeder Gruppe (`DE Movies` → Deutsch, `TR Filmler` → Türkçe), sonst **Einstellungen › Standard-Inhaltssprache**. Bestehende Kategorien behalten ihre. |

Gruppen mit **Eigene Auslieferung** behalten ihre eigenen Einstellungen. Alles
lässt sich später pro Kanal oder per Massenbearbeitung ändern.

**Import starten**. Am Ende zeigt das Panel, wie viele Kanäle erstellt,
aktualisiert und übersprungen wurden und welche Kategorien und Bouquets neu
sind. Von dort geht es zu **Live-Streams**, **VOD-Streams** oder mit **Weitere
importieren** zurück zum Anfang.

---

## 5. Die Provider-Seite

Ein Klick auf einen Provider (oder **Durchsuchen**) öffnet seine Seite. Oben
stehen **Titel jetzt abgleichen** und **Playlist neu laden**.

### Übersicht

- Kacheln: **Verbindungen**, **Einträge**, **Live-Streams**, **Playlist
  geladen** (mit „Limit wird durchgesetzt“ oder nicht).
- **Provider-Konto** (nur Xtream-Codes-Lines): Status, Ablauf, **Verbindungen
  beim Provider** („… durch dieses Panel“) und wann zuletzt geprüft wurde. Das
  Panel prüft das alle 5 Minuten, ohne eine Stream-Verbindung zu belegen;
  **Jetzt prüfen** prüft sofort. Warnungen wie „läuft innerhalb von 7 Tagen ab“
  oder „alle Verbindungen belegt“ stehen darunter.
- **… Quellen beim Provider verschwunden**: Kanäle, deren Eintrag nicht mehr in
  der Playlist steht. Gelöscht wird nichts – ersetze die Quelle (siehe unten)
  oder prüfe den Kanal. Eine Playlist ohne Einträge gilt als fehlgeschlagener
  Download; enthält sie weniger als die Hälfte der bekannten Links, zählen nur
  die, die auch im nächsten Download fehlen. **Diese Kanäle entfernen** löscht
  die aufgelisteten Kanäle nach einer Rückfrage.
- **Letztes Neuladen**: was sich seit der vorherigen Playlist geändert hat –
  **neu**, **weg**, **umbenannt**, **URL geändert**. Ein Klick zeigt die Namen.
  **Ungenutzte Einträge zeigen** filtert die Liste auf neue Einträge.

### Automatisch ergänzen

Ist **Neue Einträge hinzufügen** an, sucht das Panel einmal am Tag nach neuen
Kanälen, Filmen und Folgen in der Playlist und fügt sie hinzu.

- Beachtet werden nur Gruppen, aus denen du schon etwas importiert hast. Ein
  neuer Eintrag kommt in die Kategorie, in der die meisten Einträge seiner Gruppe
  **jetzt** liegen, mit denselben Servern, demselben Catch-up und demselben
  Titelabgleich. Hast du die Kategorie geändert oder umbenannt, gilt das.
- Hinzugefügt wird nur, was nach dem Einschalten dazukommt. Was du beim Import
  weglässt oder später löschst, kommt nicht zurück.
- Ein neuer Eintrag, dessen Namen oder EPG-ID schon ein Kanal oder Film hat, etwa
  eine andere Qualität desselben Kanals, wird nicht hinzugefügt. Die Karte nennt
  die Anzahl; importiere sie selbst, wenn du sie willst.
- **Modus neuer Kanäle**: **Auf Abruf**, wenn du nicht **Live** oder **Gestoppt**
  wählst (Kapitel [Live-Streams](./live-streams.md), Abschnitt 2).
- **Nachfragen ab mehr als** (Standard 200): Sind auf einmal mehr Einträge neu,
  wird keiner hinzugefügt. Die Karte zeigt, wie viele warten: **Alle …
  hinzufügen** übernimmt sie, **Weglassen** verwirft sie dauerhaft. Was nach der
  Frage dazukam, kommt bei der nächsten Prüfung dran. Du bekommst
  auch eine Benachrichtigung.
- **Neue Gruppen in der Playlist** nennt Gruppen, aus denen du noch nichts
  importiert hast. Importiere eine Gruppe einmal, danach werden auch ihre neuen
  Einträge ergänzt.
- Entfernt wird nie etwas automatisch. Kanäle ohne Eintrag stehen unter
  „… Quellen beim Provider verschwunden“.

**Jetzt prüfen** sucht sofort. Schlägt eine Prüfung fehl, wird sie stündlich
wiederholt.

### Die Einträge

Die Tabelle zeigt alle Einträge der Playlist. Filtern kannst du nach Suche,
Gruppe und **Alle**, **Nicht verwendet**, **In Verwendung** oder **Gleicher
Name** (ein Kanal heißt gleich, nutzt aber eine andere Quelle).

Pro Eintrag:

- **Prüfen**: öffnet den Stream kurz und zeigt Video, Ton und Bitrate. Prüfungen
  laufen nacheinander mit kurzer Pause und nur, solange der Provider eine freie
  Verbindung hat – so wird deine Line nicht wegen zu vieler Verbindungen
  gesperrt.
- **Als neuen Kanal hinzufügen**: Name, Kategorien und **Modus** wählen, dann **Kanal
  hinzufügen**.
- **Quelle eines Kanals ersetzen**: siehe nächster Abschnitt.

**Mehrere auf einmal:** Hake die Einträge an (auch über Seiten und Gruppen
hinweg) und klicke unten in der Leiste auf **N als Kanäle hinzufügen**. Wähle die
**Kategorie** (wie ihre Anbieter-Gruppe, bei Bedarf angelegt; eine bestehende;
oder eine neue), die **Bouquets**, die sie bekommen, die **Stream-Server**, optional den
**Titel-Sync**. Einträge, deren
Quelle schon ein Kanal ist, werden übersprungen; Filme kommen wie beim Import in
die Bibliothek.

### Die Quelle eines Kanals ersetzen

Fällt „Muster Sport 1 HD“ aus und der Provider hat den Sender unter neuer
Adresse:

1. Suche den Eintrag auf der Provider-Seite, z. B. mit dem Filter **Gleicher
   Name**.
2. **Quelle eines Kanals ersetzen**.
3. **Jetzt prüfen** – die Prüfung öffnet für einige Sekunden genau eine
   Verbindung. Schlägt sie fehl, kannst du den Eintrag trotzdem nehmen, er wird
   aber wahrscheinlich nicht abspielen.
4. **Kanal**: Bei gleichem Namen ist der Kanal schon gewählt, sonst suche ihn.
5. Optional **Logo des Providers übernehmen**.
6. **Laufenden Kanal jetzt umschalten**: an = ein laufender Kanal liest die neue
   Quelle sofort, auch wenn er gerade über ein Backup läuft (kurzer Aussetzer).
   Aus = ein Kanal auf einem Backup bleibt dort, bis seine Hauptquelle wieder
   versucht wird, höchstens 5 Minuten. Lief der Kanal über die alte Quelle,
   startet er in beiden Fällen mit der neuen neu.
7. **Quelle ersetzen**.

Der Kanal behält Name, Kategorien, Bouquets und ID. User-Agent und Referer der
alten Quelle fallen weg; die neue bringt mit, was ihre Playlist nennt. Die
Adresse des Kanals in den Apps deiner Zuschauer bleibt gleich.

Dasselbe geht aus der Kanalliste mit **Quelle aus Providern ersetzen…** und im
Kanal-Editor mit **Aus Providern wählen** – dort kannst du den Eintrag auch als
Backup hinzufügen.

---

## 6. Häufige Fragen

**Verbraucht der Import Verbindungen meines Providers?**
Nein. Das Herunterladen der Playlist öffnet keinen Stream. Verbindungen kosten
nur laufende Kanäle und Prüfungen.

**Ich importiere dieselbe Playlist noch einmal. Entstehen doppelte Kanäle?**
Nein, solange du es nicht willst. Einträge mit gleicher Quelle werden
übersprungen, andere Treffer aktualisiert. Importierst du von einem Provider,
übernimmt das Panel außerdem deine Entscheidungen vom letzten Import dieses
Providers (Kategorien, Bouquets, 18+).

**Mein Provider hat Kanäle umbenannt.**
Schalte in den Kanälen **Namen mit dem Provider abgleichen** ein (Kapitel
[Live-Streams](./live-streams.md)). Das Panel gleicht die Namen dann regelmäßig
ab (Vorgabe: stündlich); **Titel jetzt abgleichen** auf der Provider-Seite tut es sofort. Das kostet
nur einen Playlist-Download, keine Stream-Verbindung.

**Warum stehen auf der Provider-Seite „Quellen weg“?**
Der Provider hat Einträge aus seiner Playlist genommen. Deine Kanäle bleiben,
starten aber wahrscheinlich nicht mehr. Ersetze ihre Quelle oder gib ihnen ein
Backup.

**Zuschauer bekommen einen Fehler, obwohl der Kanal funktioniert.**
Sieh unter **Verbindungen** nach. Sind alle belegt und das Limit wird
durchgesetzt, startet kein weiterer Kanal. Verteile Kanäle über
Backups auf einen zweiten Provider.
