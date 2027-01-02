---
description: "Live-Kanäle in IPTV OS anlegen, starten und prüfen, mit Backup-Quellen absichern und jeden Kanal im Kanal-Editor einstellen."
---

# Live-Streams

Ein **Live-Stream** (im Panel meist „Kanal“) ist ein Sender, den dein Server von
einer Quelle holt und an deine Zuschauer weitergibt. Dieses Kapitel zeigt die
Kanalliste, wie du Kanäle startest, stoppst und prüfst, und den Kanal-Editor
Abschnitt für Abschnitt – mit einem durchgehenden Beispiel „Muster Sport 1 HD“.

Im Menü findest du alles unter **Streams › Live-Streams**.

Die meisten Kanäle legst du nicht von Hand an, sondern übernimmst sie aus der
Playlist eines Providers. Wie das geht, steht im Kapitel
[M3U-Import & Provider](./import-und-provider.md).

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **Quelle** | Die Adresse, von der der Server den Kanal holt, meist ein Eintrag aus der Playlist eines Providers. |
| **Hauptquelle / Backup** | Zeile 1 der Quellen ist die Hauptquelle, bis zu 10 weitere Zeilen sind Backups. Fällt eine Quelle aus, wechselt der Kanal zur nächsten. |
| **Provider** | Ein Lieferant von Kanälen mit begrenzten Verbindungen (Kapitel [M3U-Import & Provider](./import-und-provider.md)). |
| **Ingest** | Das Einlesen der Quelle durch deinen Server. |
| **Slug** | Die feste Kurz-ID des Kanals in Stream-Adressen, z. B. `muster-sport-1-hd`. |

Die Kurzform:

> **Ein Live-Kanal läuft ständig, ein Kanal auf Abruf läuft, solange jemand
> schaut, ein gestoppter läuft nicht.**

---

## 2. Wann läuft ein Kanal?

Jeder Kanal hat einen **Modus**, das erste Feld auf seiner Seite:

| Modus | Was er tut | Wofür |
|---|---|---|
| **Live** | „Läuft ständig, auch ohne Zuschauer. Belegt eine Provider-Verbindung.“ Der erste Zuschauer bekommt das Bild sofort. | Deine wichtigsten Kanäle. |
| **Auf Abruf** | „Startet mit dem ersten Zuschauer.“ Er stoppt 60 Sekunden nach dem letzten und belegt eine Provider-Verbindung also nur, solange jemand schaut. Die Vorgabe für neue Kanäle. | Alle anderen. |
| **Gestoppt** | „Läuft nicht, auch nicht für einen Zuschauer.“ **Live** oder **Auf Abruf** startet ihn wieder. | Ein Kanal, der eine Weile ruhen soll. |

Ein Live-Kanal kommt nach allem, was ihn beendet, von selbst wieder: nach einer
Quelle, die ausfällt, nach einem Neustart oder Update seines Servers. Catch-up
braucht er dafür nicht. Ein Kanal **mit Catch-up** (Abschnitt 5.6) oder einer,
der **an andere Plattformen gesendet** wird, ist immer Live, denn dafür muss er
ständig laufen.

---

---

## 3. Die Liste

### Zählerleiste

Oben stehen Zähler: **Gesamt**, **Läuft** (mit „… mit Zuschauern“),
**Startet…** (nur wenn gerade Kanäle hochfahren), **Im Leerlauf** (auf Abruf,
niemand schaut), **Ausgefallen**, **Keine freie Verbindung** und **Agent des
Servers aktualisieren** (nur wenn es welche gibt), **Probleme**, **Gestoppt**
(nur wenn es welche gibt) und **Deaktiviert**. Ein Klick filtert die Liste, ein zweiter Klick hebt den
Filter wieder auf. **Zuschauer** und **Eingang** (die Bitrate aller laufenden
Kanäle) sortieren nach Zuschauern bzw. Bitrate.

Ist kein Stream-Server verbunden, steht das oben auf der Seite: Dann läuft kein
Kanal, und die Liste zeigt sie als **Ausgefallen**.

### Der Status eines Kanals

| Status | Bedeutung |
|---|---|
| **Live** / **Auf Abruf, läuft** | Läuft, mit seinem Modus. Dahinter die Laufzeit, gegebenenfalls **Backup-Quelle** (läuft gerade über ein Backup) und z. B. „3× abgebrochen / 24 h“. |
| **Startet…** | Der Server fährt den Kanal gerade hoch. |
| **Ausgefallen** | Der Kanal sollte laufen und läuft nicht: Seine Quellen scheitern, während jemand schaut, ein Live-Kanal läuft nicht, kein Server kann ihn abspielen oder sein Provider ist deaktiviert. Teammitglieder sehen daneben direkt **Neu starten**, wenn das helfen kann. |
| **Keine freie Verbindung** | Ein Live-Kanal, dessen Provider keine Verbindung mehr frei hat. Er wird erneut versucht und startet von selbst, sobald eine frei ist. |
| **Agent des Servers aktualisieren** | Ein Live-Kanal, dessen Server einen Agenten hat, der zu alt ist, um einen Kanal am Laufen zu halten. Bis du ihn aktualisierst (**Server → Agent aktualisieren**), startet der Kanal mit seinem ersten Zuschauer. |
| **Auf Abruf** | Er wartet auf seinen ersten Zuschauer („lief zuletzt …“ oder „noch nicht geschaut“). Ein Live-Kanal mit Uhrzeiten steht außerhalb davon auch so da. |
| **Quelle instabil** / **Quelle ausgefallen** | Ein Kanal auf Abruf, dessen Quelle bei den Prüfungen zuletzt Probleme hatte. |
| **Gestoppt** | Im Panel gestoppt; dahinter, seit wann. Er startet nicht, auch nicht für einen Zuschauer, bis du **Starten** oder **Neu starten** drückst. |
| **Deaktiviert** | Für alle Nutzer ausgeblendet. |

Fährt der Mauszeiger über den Status, siehst du den Grund, warum ein Start
fehlschlug, pro Server.

Der Status kommt aus den Meldungen der Stream-Server (alle 5 Sekunden). Läuft ein
Kanal auf irgendeinem Server, gilt er als laufend. Editor, Filter und die Zahlen
über der Liste nutzen denselben Status. Bei **Ausgefallen** steht der Grund
dabei; bei **Kompakte Zeilen** auf einem kleinen Bildschirm siehst du ihn, wenn
der Mauszeiger darüber fährt:

| Grund | Bedeutung |
|---|---|
| „Die Quelle funktioniert nicht“ | Die Quelle antwortet nicht oder liefert nichts. |
| „Alle Quellen sind ausgefallen; der nächste Versuch folgt in Kürze“ | Jede Quelle ist mehrmals gescheitert und wird eine Weile geschont (30 Minuten, danach 60). Schaut jemand, versucht der Server alle 30 Sekunden die Quelle, die am ehesten wieder frei ist; nimmt der Kanal nur auf, alle 2 Minuten. |
| „Sein Provider ist deaktiviert“ | Jede Quelle des Kanals gehört zu einem Provider, den du deaktiviert hast. |
| „Er ist Live und läuft nicht“ | Der Kanal sollte ständig laufen, gerade führt ihn aber kein Server aus. |
| „Kein Server kann ihn abspielen“ | Kein Server des Kanals kann Zuschauer annehmen (nicht verbunden, wird geleert oder Agent zu alt). |
| „Der Agent seines Servers ist für diese Quelle zu alt (Server → Agent aktualisieren)“ | Ein Server des Kanals ist verbunden, aber sein Agent kann diese Art von Quelle noch nicht lesen (zum Beispiel MPEG-DASH). Aktualisiere ihn unter **Server → Agent aktualisieren**. |

**Zuschauer** zählt dann die Zuschauer aller Stream-Server. Die Spalte
**Quellserver** zeigt, welcher Server die Quelle des Kanals gerade holt. Sie
erscheint auf breiten Bildschirmen (ab 1536 Pixel).

### Live-Bilder

Die Spalte **Bild** zeigt ein kleines Standbild jedes laufenden Kanals und sein
Alter; so siehst du auf einen Blick, was läuft. Hat die Liste keinen Platz für die
Spalte, steht das Bild neben dem Kanalnamen anstelle des Logos; zeig darauf, um
sein Alter zu sehen. Unter **Spalten › Bild** blendest du die Bilder aus. Der Kanal-Editor zeigt dasselbe Bild größer
unter **Status**.

Einer der Server, auf denen der Kanal läuft, macht das Bild aus dem, was er
ohnehin gerade abspielt, etwa alle 45 Sekunden. Dafür wird keine
Provider-Verbindung geöffnet und kein Kanal gestartet. Bilder bekommen nur wenig
Rechenzeit: Mit vielen Kanälen auf einem Server, oder wenn er stark ausgelastet
ist, werden sie seltener erneuert (bei 500 Kanälen auf zwei Kernen etwa alle acht
Minuten). Das Panel behält von jedem
Kanal nur das neueste Bild und verwirft es etwa fünf Minuten, nachdem der Kanal
zuletzt lief.

Kein Bild („Kein Live-Bild“) gibt es, solange ein Kanal nicht läuft, bei
Erwachsenenkanälen, bei Kanälen mit der Auslieferung **Direkter Stream** (die
Server reichen nur die Daten weiter), bei verschlüsseltem Video und wenn auf dem
Server FFmpeg fehlt. Alle Bilder schaltest du unter **Einstellungen › Streaming ›
Live-Bilder** ab.

### Qualitätsprobleme

Die Spalte **Qualität** zeigt Symbole, sobald ein laufender Kanal auffällt:

| Problem | Bedeutung |
|---|---|
| **Standbild** | Das Bild hat sich länger nicht verändert. |
| **Kein Ton** | Die Quelle liefert keinen Ton oder nur Stille. |
| **Schleife** | Derselbe Inhalt wiederholt sich, statt des Live-Programms. |
| **Transcoding zu langsam** | Der Server wandelt den Kanal langsamer um, als er läuft (Abschnitt 5.6, Transcoding). Wähle ein kleineres Profil, schalte das Transcoding anderer Kanäle aus oder nimm einen schnelleren Server. |
| **Beschädigte Eingangsdaten** | Die Quelle liefert beschädigte Daten: In 3 oder mehr der letzten 60 Sekunden fehlten Pakete oder waren defekt. Zuschauer sehen Klötzchen oder hören Aussetzer. Der Tooltip und der Kanal-Editor (**Quelldaten**) nennen, wie viele Pakete fehlten, als beschädigt verworfen oder von der Quelle als defekt markiert wurden und wie oft der Server seinen Platz in den Daten neu finden musste. Ein einzelner Aussetzer wird nicht angezeigt. |
| **Niedrige Bitrate** | Die Quelle sendet weniger als 200 kbit/s, zu wenig für ein Bild. Nur ein Hinweis. |

Standbild, Kein Ton, Schleife, zu langsames Transcoding und beschädigte Eingangsdaten zählen zu **Probleme**, zusammen mit
ausgefallenen Kanälen und Quellen mit Problemen. Bei Bild und Ton gilt: Prüfe
die Quelle oder nimm eine andere (Abschnitt 5.1).

### Filtern und suchen

In der Werkzeugleiste:

- den Modus: **Alle / Live / Auf Abruf / Gestoppt** (ohne die deaktivierten Kanäle;
  nach dem Zustand filtern die Zähler darüber),
- **Alle Kategorien** oder eine Kategorie,
- **Alle Provider**, **Eigene Quellen (kein Provider)** oder ein Provider,
- **Fernsehen und Radio**, **Nur Fernsehen** oder **Nur Radio**, sobald die
  Liste einen Radiosender hat,
- der Problemfilter: **Irgendein Problem**, **Standbild**, **Kein Ton**,
  **Schleife**, **Beschädigte Eingangsdaten**, **Niedrige Bitrate**, **Quelle
  fällt aus**, **Kein EPG** oder **Kein Server**. **Irgendein Problem** findet
  ausfallende Quellen, Standbilder, fehlenden Ton, Schleifen, beschädigte
  Eingangsdaten und Kanäle ohne Server.

Das Suchfeld findet Name, Slug, Quell-URL und EPG-ID; `#123` sucht nach der ID.
Die Taste `/` springt ins Suchfeld.

Alle Filter stehen in der Adresse der Seite. Ein Lesezeichen auf
„Ausgefallen“ oder „Kein EPG“ öffnet die Liste später genauso gefiltert.

**Ansichten** merkt sich Filter, Suche und Sortierung unter einem Namen: Wähle
**Diese Ansicht speichern** und öffne sie später im selben Menü. Mit **Ansichten
verwalten** benennst du sie um oder löschst sie. Jedes Konto hat seine eigenen
Ansichten, bis zu 12 je Liste, in dem Browser, in dem sie gespeichert wurden.

### Ansicht anpassen

- **Spalten**: Spalten ein- und ausblenden, **Standardspalten** stellt den
  Anfang wieder her. Standardmäßig ausgeblendet sind **EPG**, **Catch-up**,
  **Auto-Neustart** und **Erstellt**.
- **Kompakte Zeilen** / **Bequeme Zeilen**.
- **Zeilen pro Seite**: 25 bis 500.

Diese Einstellungen merkt sich dein Browser.

### Wer schaut gerade?

Ist die Zahl in **Zuschauer** größer als 0, öffnet ein Klick darauf die Liste
„Schaut gerade: …“ mit den Lines, die den Kanal sehen. Dort kannst du einzelne
Zuschauer **Trennen**; **Kanal mit Fingerprint markieren** markiert den ganzen
Kanal (siehe Abschnitt 4).

---

## 4. Kanäle starten, stoppen, prüfen

Jede Zeile hat rechts ihre Aktionen:

| Aktion | Was passiert |
|---|---|
| **Starten** / **Stoppen** | **Starten** startet einen Live-Kanal oder einen gestoppten; **Stoppen** beendet einen Kanal und setzt seinen Modus auf **Gestoppt**. |
| **Testen** | Kanäle auf Abruf: spielt den Kanal kurz, um die Quelle zu prüfen; danach wartet er wieder auf Zuschauer. |
| **Neu starten** | Der Kanal liest seine Quellen neu, beginnend mit der Hauptquelle. Zuschauer sehen einen kurzen Aussetzer. |
| **Vorschau** | Spielt den Kanal im Browser ab. |
| **Bearbeiten** | Öffnet den Kanal-Editor (Abschnitt 5). Ein Klick auf die Zeile tut dasselbe. |

Im Menü **Aktionen** (drei Punkte) stehen außerdem:

- **Quelle prüfen**: Das Panel öffnet die Quelle für ein paar Sekunden und
  meldet Video, Ton und Bitrate oder den Fehler. Ein laufender Kanal wird nicht
  geprüft („läuft gerade, keine Prüfung nötig“).
- **Quelle aus Providern ersetzen…**: Öffnet die Suche in den Playlists deiner
  Provider (Abschnitt 5.1). Die gewählte Quelle wird sofort gespeichert.
- **Fingerprint**: Markiert den Kanal. Jeder, der ihn gerade schaut, sieht für
  kurze Zeit seinen eigenen Benutzernamen (oder seine Line-ID oder einen eigenen
  Text) im Bild. Taucht der Kanal irgendwo als Restream auf, zeigt der Name
  darin, welche Line ihn weitergibt. Mehr im Kapitel
  [Dashboard & Statistiken](./dashboard-und-statistiken.md), Abschnitt 3.4.
- **Slug kopieren**, **Quell-URL kopieren**.
- **Löschen**: Der Kanal verschwindet für alle Nutzer. Das lässt sich nicht
  rückgängig machen.

Schauen gerade Zuschauer, fragt das Panel vor **Stoppen** und **Neu starten**
nach und nennt die Zahl. Ein gestoppter Kanal bleibt gestoppt: Er steht auf
**Gestoppt** und startet nicht wieder, weder für einen Zuschauer noch für eine
Vorschau oder einen automatischen Neustart, bis du **Starten** oder **Neu
starten** drückst. In den Playlists deiner Lines bleibt er. Seine
Catch-up-Aufnahme pausiert, solange er gestoppt ist; was vorher aufgenommen
wurde, läuft weiter, und Catch-up-Zuschauer werden nicht getrennt. **Stoppen** gibt es auch für
einen Live-Kanal, der ausgefallen ist.

Was die Knöpfe auf den Stream-Servern tun:

| Aktion | Was passiert |
|---|---|
| **Starten** | Der Kanal startet auf seinem Quellserver (sonst auf dem ersten Server, der Zuschauer annehmen kann). Ein Kanal auf Abruf stoppt nach 60 Sekunden wieder, wenn niemand schaut. |
| **Neu starten** | Jeder Server, auf dem der Kanal läuft, liest die Quellen neu, beginnend mit der Hauptquelle. Die Zuschauer bleiben verbunden; nur wenn sich seine erweiterten Einstellungen seit dem Start geändert haben, verbinden sie sich neu. Läuft der Kanal nirgends, wird er gestartet. |
| **Stoppen** | Der Kanal wird auf allen Servern angehalten, seine Live-Zuschauer werden getrennt, und er bleibt **Gestoppt** wie oben. |

**Starten**, **Stoppen**, **Neu starten**, **Fingerprint** und **Quell-URL
kopieren** sehen nur Teammitglieder. Wer nur Leserechte hat, sieht die Liste
ohne Bearbeiten.

### Mehrere Kanäle auf einmal

Hake Zeilen an, dann erscheint unten eine Leiste. Sie zeigt nur, was für die
Auswahl etwas ändert:

- **Starten** (höchstens 50 auf einmal), **Stoppen**, **Neu starten**,
- **Aktivieren**, **Deaktivieren**,
- **Kategorien**, **Bouquets**,
- **Server** (nur solange die Stream-Engine 2.0 läuft, Abschnitt 5.7),
- unter **Mehr**: **Provider**, **Titel-Abgleich**, **Zeitversatz**,
  **Automatischer Neustart**, **Catch-up (TV-Archiv)**,
  **User-Agent der Hauptquelle**, **Referer der Hauptquelle**,
- **Löschen**.

Weitere Massenänderungen, z. B. eine Quell-URL in vielen Kanälen ersetzen, gibt
es unter **Massenbearbeitung** (eigenes Kapitel).

---

## 5. Der Kanal-Editor

**Neuer Kanal** öffnet einen leeren Editor, ein Klick auf eine Zeile den
vorhandenen Kanal. Oben steht eine feste Leiste mit Name, Status, Slug und ID,
den Pfeilen **Vorheriger Kanal** / **Nächster Kanal** und den Knöpfen
**Starten** / **Stoppen**, **Neu starten**, **Vorschau**, **Prüfen** und
**Löschen**. Darunter springst du direkt zu einem Abschnitt.

Der Editor beginnt mit dem Kanal selbst: dem Logo, dem **Kanalname** und direkt
daneben **Kategorien** und **Bouquets**; darunter **Aktiviert** und **Mehr**
(Abschnitt 5.2). Darunter stehen links die **Quellen** und oben in der rechten
Spalte die **Server**, danach **Status**, **Logo & Darstellung** und **Info**;
EPG, Catch-up und **Erweitert** folgen links. Auf einem schmalen Bildschirm
kommt die rechte Spalte nach den Quellen.

Gespeichert wird alles zusammen mit **Speichern** (bei neuen Kanälen
**Erstellen**) unten in der Leiste, oder mit `Strg`+`S` (Mac: `⌘`+`S`). Verlässt
du den Kanal mit ungespeicherten Änderungen (Menü, Zurück, **Abbrechen** oder ein
anderer Kanal), fragt das Panel „Ohne Speichern verlassen?“.

### 5.1 Quellen

Das Beispiel: „Muster Sport 1 HD“ kommt vom „Muster-Provider“, als Ersatz
gibt es denselben Sender beim „Zweit-Provider“.

1. **Zeile 1** ist die **Hauptquelle**. Trage die URL ein oder klicke auf
   **Aus Providern wählen** (Antennen-Symbol) und suche den Sender in den
   Playlists deiner Provider.
2. Wähle rechts den **Provider** der Zeile. Jede Zeile kann einen anderen
   Provider haben; die Verbindung zählt bei diesem Provider.
3. **Zeile hinzufügen** oder **Provider** legt ein **Backup** an, hier den
   Eintrag vom „Zweit-Provider“. Bis zu 10 Backups sind möglich, in
   Failover-Reihenfolge von oben nach unten.
4. **Speichern**.
5. **Alle scannen**: Das Panel prüft jede gespeicherte Zeile nacheinander und
   zeigt in **Stream-Info** Auflösung, Video, Ton und Bitrate oder den Fehler.
   **Nach Qualität sortieren** setzt die beste funktionierende Quelle nach oben.

Statt einer Adresse kann Zeile 1 dein **eigener Encoder** sein: Wähle unter
**Art der Quelle** **Eigener Encoder (SRT)** oder **Eigener Encoder (RTMP)** und
sende den Stream aus OBS, von einem Hardware-Encoder oder mit FFmpeg an den
Stream-Server. Das Kapitel [Eigener Encoder](./eigener-encoder.md) hat die
Schritte und die Einstellungen für den Encoder.

Erlaubt sind Adressen mit `http(s)://`, `rtsp(s)://`, `rtmp(s)://`, `srt://`,
`udp://` und `rtp://`. Eine Adresse, die die Stream-Server nicht lesen können, lehnt das
Panel beim Speichern mit dem Grund ab. Gescannt werden nur gespeicherte Zeilen;
jeder Scan belegt für ein paar Sekunden eine Provider-Verbindung.

**Was die Stream-Server lesen:**

| Quelle | Beispiel | Hinweis |
|---|---|---|
| MPEG-TS über HTTP(S) | `http://quelle.example.com/live/123.ts` | Der Normalfall. |
| HLS | `https://quelle.example.com/live/123.m3u8` | Bei einer Master-Playlist nimmt der Server die Variante mit der höchsten Bandbreite, oder die höchste bis **Max. HLS-Bandbreite** (unten). Eine eigene Tonspur der Playlist wird mitgelesen, AES-128 wird entschlüsselt. Die Segmente dürfen MPEG-TS, fMP4/CMAF (H.264 oder HEVC mit AAC, AC-3, E-AC-3 oder MP3) oder reine Audio-Segmente (z. B. `.aac`) sein. Nicht gelesen werden mit SAMPLE-AES oder DRM verschlüsselte Segmente und andere Codecs in fMP4: Die Quelle gilt dann als ausgefallen, mit dem Grund. |
| MPEG-DASH | `https://quelle.example.com/live/123/manifest.mpd` | Nur ohne Verschlüsselung. Der Server nimmt die Bildqualität mit der höchsten Bandbreite, oder die höchste bis **Max. DASH-Bandbreite** (unten), und die Haupttonspur und bleibt bei beiden, solange der Kanal läuft. Die Segmente sind fMP4/CMAF (H.264 oder HEVC mit AAC, AC-3, E-AC-3 oder MP3). Nicht gelesen werden verschlüsselte Streams (DRM, ClearKey), WebM und andere Codecs, Untertitel und Live-Streams, die pro Qualität eine einzige Datei nennen: Die Quelle gilt dann als ausgefallen, mit dem Grund. Das Bild liegt drei Segmente hinter der Quelle, oder so weit, wie das Manifest es verlangt (höchstens 30 Sekunden). Endet ein Live-Stream (sein Manifest sagt das), spielt der Kanal den Rest und wechselt zu seiner nächsten Quelle; die Aufzeichnung, die das Manifest danach nennt, wird nicht gespielt, und die Quelle gilt als ausgefallen, bis sie wieder live ist. Ein Manifest, das von Anfang an eine fertige Aufzeichnung ist, wird von vorn bis zum Ende gespielt; danach wechselt der Kanal zu seiner nächsten Quelle, und jedes Mal, wenn er zur Aufzeichnung zurückkommt (sofort, wenn keine andere Quelle läuft), spielt er sie wieder von vorn. Cookies und deine eigenen Anfrage-Header gehen an den Host der Adresse, die du eingetragen hast; Segmente auf einem anderen Host bekommen nur User-Agent und Referer. Aktualisiere dafür deine Stream-Server (**Server → Agent aktualisieren**). |
| UDP, RTP | `udp://239.1.1.1:5000`, `rtp://239.1.1.1:5000` | Multicast oder Unicast, bei beiden Adressen pur oder in RTP. Die Adresse muss eine IP sein; `?iface=eth1` wählt die Netzwerkkarte für Multicast. |
| RTSP, RTSPS | `rtsp://kamera.example.com/stream` | Erste Video- (H.264 oder H.265) und erste Tonspur. |
| RTMP(S), SRT, Dateien über HTTP(S) | `srt://quelle.example.com:9000` | Über FFmpeg, nur umverpackt, nie neu codiert. Dateien enden auf `.mp4`, `.m4v`, `.mov` oder `.flv` und laufen in Echtzeit. |

Bei einer HLS-Zeile (Adresse auf `.m3u8`) steht unter der URL das Feld **Max.
HLS-Bandbreite** in kbit/s: „Die Stream-Server nehmen die höchste Variante bis
zu dieser Bandbreite (die niedrigste, wenn alle darüber liegen). Leer: die
höchste Variante.“ Das Feld zieht mit, wenn du die Zeile verschiebst.

Bei einer DASH-Zeile (Adresse auf `.mpd`) steht an derselben Stelle das Feld
**Max. DASH-Bandbreite**: „Für ein DASH-Manifest: Die Stream-Server nehmen die
höchste Bildqualität bis zu dieser Bandbreite (die niedrigste, wenn alle
darüber liegen). Leer: die höchste Qualität.“ Ein Scan einer solchen Zeile
zeigt, was das Manifest nennt (Video, Ton, Auflösung und Bandbreite der
höchsten Qualität), und lädt ein Segment. Bei einem verschlüsselten Stream
schlägt der Scan fehl mit „Der DASH-Stream ist verschlüsselt (DRM).
Verschlüsselte Quellen werden nicht unterstützt.“

Pro Zeile gibt es: **Scannen**, **Aus Providern wählen**, **Als primär
festlegen** (die Zeile wird Hauptquelle, die alte Hauptquelle erstes Backup),
**Zeile entfernen** und Pfeile zum Verschieben.

**So funktioniert der Failover:** Liefert eine Quelle nichts mehr, wechselt der
Kanal zur nächsten Zeile. Läuft er gerade über ein Backup, zeigt der Editor das
an, die laufende Zeile ist als **Aktiv** markiert. Zur Hauptquelle kehrt der
Kanal von selbst zurück.

Im Einzelnen: Antwortet eine Quelle mit
„nicht gefunden“ (404 oder 410), geht der Kanal sofort zur nächsten Zeile; bei
anderen Fehlern versucht er dieselbe Quelle noch einmal, dann die nächste.
Eine MPEG-TS-Quelle, die 1,5 Sekunden lang nichts liefert, während jemand
schaut, gilt als hängend. Manche Anbieter senden mehrere Sekunden auf einmal
und machen dann eine Pause: Sie ist kein Fehler, solange das Gesendete noch
läuft. Für die ersten Daten hat eine Quelle 4 Sekunden, ohne weitere Quelle im
Kanal 10. Startet ein Kanal und seine Hauptquelle sendet 1,2 Sekunden lang
nichts, wird das erste Backup daneben geöffnet, und das erste Bild läuft
(**Einstellungen › Streaming › Backup früh öffnen**; nur mit einer freien
Verbindung beim Anbieter). Läuft der Kanal über ein Backup, prüft der Server alle 5 Minuten die
Hauptquelle und wechselt zurück, sobald sie ein Bild liefert, ohne dass das
laufende Bild abreißt. Die Zuschauer bleiben bei jedem Wechsel verbunden.

Eine Quelle kann auch weiter senden, während ihr Bild steht oder ihr Ton fehlt.
Nach etwa einer halben Minute öffnet der Server die nächste Quelle daneben und
wechselt nur dann, wenn sich deren Bild bewegt und sie Ton hat. Zeigt der Sender
selbst ein Standbild, bleibt alles, wie es ist, und der Server prüft nach
10 Minuten erneut. Die Hauptquelle kommt erst zurück, wenn sie wieder in Ordnung
ist. Abschalten kannst du das unter **Einstellungen › Streaming › Quelle
wechseln, wenn das Bild steht**. Nötig ist eine freie Verbindung beim Anbieter.
Kanäle, die nie Ton hatten, gelten nicht als gestört; **Direct Source** hat keine
Backups.

Dieselbe Einstellung gilt für eine Quelle, die dauernd beschädigte Daten liefert:
Fehlten in 10 der letzten 60 Sekunden Pakete oder waren defekt, und das weitere
20 Sekunden lang, liest der Server die nächste Quelle 20 Sekunden daneben und
wechselt nur, wenn diese höchstens halb so viele Sekunden mit Fehlern hatte. Eine
Quelle, die genauso schlecht oder schlechter ist, übernimmt nie, und die
verlassene Quelle wird 10 Minuten lang nicht wieder geprüft.

Ein Kanal, den niemand schaut, stoppt. Hat seine Hauptquelle kurz zuvor nichts
geliefert, beginnt sein nächster Start sofort mit dem Backup, bis 5 Minuten nach
dem Ausfall. **Starten** und **Neu starten** versuchen immer zuerst die Hauptquelle.

Für diese Prüfung braucht der Server eine eigene Verbindung beim Provider der
Hauptquelle, neben der des laufenden Backups. Ist dort keine frei, läuft das
Backup weiter, der Server versucht es 5 Minuten später wieder, und endet das
Backup, kommt zuerst die Hauptquelle dran. **Neu starten** versucht sie sofort.

**Quellen eines laufenden Kanals ändern:** Backups hinzufügen, verschieben oder
entfernen unterbricht ihn nicht; die neue Liste gilt ab dem nächsten Wechsel.
Auch ein geänderter User-Agent, Referer oder Header unterbricht ihn nicht; er
wird ab der nächsten Verbindung zur Quelle gesendet. Entfernst du nur die Zeile,
die der Kanal gerade abspielt, läuft er mit der ersten der übrigen weiter, die
Zuschauer sehen einen kurzen Aussetzer. Neu startet der Kanal nur, und seine
Zuschauer verbinden sich neu, wenn diese Zeile eine andere URL oder eine andere
**Max. HLS-Bandbreite** bekommt. Der Editor fragt vor dem Speichern einer
solchen Änderung nach.

**Deaktivierst du einen Provider**, werden seine Zeilen nicht mehr abgespielt:
Der Kanal läuft mit den Zeilen anderer Provider weiter. Ein Kanal ohne solche
Zeile startet nicht; die Liste zeigt ihn als **Ausgefallen** mit dem Grund „Sein
Provider ist deaktiviert“.

Unter der Tabelle:

| Feld | Wirkung |
|---|---|
| **User-Agent der Hauptquelle** | Wird statt des User-Agents des Providers gesendet. Der Import trägt ihn ein, wenn die Playlist einen nennt. Leer = der des Providers. Backups werden mit dem User-Agent ihres eigenen Providers gelesen. |
| **Referer der Hauptquelle** | Für Quellen, die nur mit diesem Referer antworten. Wird für Backups nicht gesendet. |

Beide gehören zur Hauptquelle. Wird eine andere Zeile zur Hauptquelle, wechseln
sie mit: Eine aus einem Provider gewählte Quelle bringt mit, was ihre Playlist
nennt.

Oben rechts steht der Schalter **Namen mit dem Provider abgleichen**: Benennt
der Provider den Sender um, zieht der Kanalname nach. Dafür braucht der Kanal
einen Provider. Jede Änderung landet im **Namensverlauf** des Kanals und lässt
sich dort mit **Wiederherstellen** zurückholen (dabei wird der Abgleich für den
Kanal ausgeschaltet). Wie oft das Panel die Namen prüft (Vorgabe: stündlich), stellst du unter
**Einstellungen › Streaming › Titel-Abgleich** ein.

### 5.2 Details

#### Modus

**Live**, **Auf Abruf** oder **Gestoppt** (Abschnitt 2). Bei **Live** wählst du
unter **Wann** zwischen **Den ganzen Tag** und **Zwischen zwei Uhrzeiten**: jeden
Tag **Von** … **Bis**, in der Zeitzone des Panels (**Einstellungen ›
Allgemein**). Das Ende darf nach Mitternacht liegen, zum Beispiel von 18:00 bis
02:00. Außerhalb dieser Zeit ist der Kanal auf Abruf.

Gut zu wissen über **Live**:

- Rechne diese Kanäle zu den Verbindungen, die dein Provider dir gibt. Der
  Zuschauer eines anderen Kanals verdrängt einen Live-Kanal nicht: Sind alle
  Verbindungen belegt, bekommt dieser Zuschauer dieselbe Antwort wie bei einem
  ausgelasteten Provider.
- Mehr Live-Kanäle als Verbindungen: Die überzähligen zeigen **Keine freie
  Verbindung** und starten, sobald eine frei ist.
- Auf einem Server mit vielen solchen Kanälen starten sie nacheinander, nicht
  alle auf einmal. Ein Zuschauer wartet darauf nie.
- **Auf Abruf** lässt sich nicht wählen, solange der Kanal Catch-up hat oder an
  andere Plattformen gesendet wird; das steht dann dabei. **Live** lässt sich
  nicht mit **Direkter Stream** wählen: Dort hat jeder Zuschauer eine eigene
  Provider-Verbindung.
- **Stoppen** in der Liste und auf der Seite des Kanals ist der Modus
  **Gestoppt**; **Starten** bringt den Modus von vorher zurück.
- Aktualisiere dafür deine Stream-Server (**Server → Agent aktualisieren**).
- Für viele Kanäle auf einmal: **Modus setzen** in der Aktionsleiste der Liste
  und unter **Massenbearbeitung** (Kapitel
  [Massenbearbeitung und Werkzeuge](./massenbearbeitung-und-werkzeuge.md),
  Abschnitt 3).

#### Die übrigen Felder

Der Block ganz oben. Ein Klick auf das Logo öffnet **Logo wählen oder
hochladen**.

| Feld | Wirkung |
|---|---|
| **Kanalname** | Was Zuschauer in der App sehen. |
| **Kategorien**, **Bouquets** | Direkt neben dem Namen (Abschnitt 5.3). Das (i) daneben erklärt sie. |
| **Aktiviert** | Aus = für alle Nutzer ausgeblendet. Erscheint erst nach dem Anlegen. |
| **Radiosender** | Der Kanal ist Ton ohne Bild (Abschnitt 5.9). |
| **Mehr** | Klappt „Slug, Sortierreihenfolge, Notizen“ auf. Bei einem neuen Kanal von selbst offen. |
| **Slug (URL-ID)** | Unter **Mehr**. Buchstaben, Ziffern, `-` und `_`. Wird aus dem Namen vorgeschlagen und ist nach dem Anlegen nicht mehr änderbar. |
| **Typ** | Unter **Mehr**. **Live** oder **Film (VOD)**. Nur beim Anlegen wählbar. |
| **Sortierreihenfolge** | Unter **Mehr**. Niedrigere Zahlen stehen innerhalb einer Kategorie weiter oben. |
| **Notizen** | Unter **Mehr**. Nur intern, z. B. „Backup am Wochenende prüfen“. |

### 5.3 Kategorien & Bouquets

Beide stehen neben dem Kanalnamen. Ein Kanal kann in mehreren Kategorien sein;
die markierte ist die **primäre Kategorie**. Unter **Bouquets** wählst du
Bouquets, die den Kanal direkt enthalten. Bouquets mit Schloss enthalten ihn
schon über eine seiner Kategorien – das änderst du im Bouquet. Alles dazu im
Kapitel [Bouquets & Kategorien](./bouquets-und-kategorien.md).

### 5.4 EPG

Unter **EPG-Kanal-ID** trägst du die XMLTV-ID (tvg-id) ein, deren Programm die
Apps für diesen Kanal zeigen. Die Suche **Guide-Kanäle suchen…** findet sie in
deinen EPG-Quellen, darunter siehst du das Programm der nächsten Stunden.
**Zeitversatz** verschiebt das Programm, z. B. um +1:00 h für einen +1-Kanal,
der das Programm des Originals nutzt.

EPG-Quellen selbst legst du unter **Streams › EPG** an (Kapitel
[EPG und Logos](./epg-und-logos.md)).

### 5.5 Logo & Darstellung

**Logo wählen oder hochladen** oder eine **Logo-URL** eintragen. **Eigenes
hochladen** nimmt ein PNG oder JPEG bis 4 MB an; das Panel speichert es,
verkleinert es auf höchstens 512 Pixel Breite oder Höhe und liefert es von
deinem Server aus. Das Logo zeigen die Apps in der Kanalliste. Viele Kanäle auf einmal versorgst du in der
Liste mit **Logos zuweisen**.

### 5.6 Catch-up

**Catch-up (TV-Archiv)** zeichnet den Kanal rund um die Uhr auf, damit Kunden
vergangene Sendungen über den EPG ansehen können. Unter **Aufnahmen behalten
für** wählst du **Aus** oder 1 bis 30 Tage.

Beachte:

- Die Aufnahme läuft dauerhaft und belegt eine Provider-Verbindung, auch wenn
  niemand zuschaut.
- Läuft der Kanal, schätzt das Panel den Speicherbedarf pro Tag.
- Hat der Kanal mehrere Server, nimmt nur einer auf (**Aufgenommen auf**).

#### Wo Catch-up aufgenommen wird

Der **Timeshift-Server** des Kanals nimmt auf. Unter **Aufgenommen auf** steht,
welcher es ist:

- „{name}, der unter Server › Erweitert des Kanals gewählte Timeshift-Server.“ Du hast
  ihn unter **Erweitert** in der Karte **Server** gewählt (Abschnitt 5.7).
- „{name}, automatisch gewählt: der Quell-Server des Kanals, solange er
  aufnehmen kann.“ Das Panel bleibt bei diesem Server, auch wenn sich die Last
  verschiebt, damit die Aufnahme nicht wandert.
- Rot: „{name} kann gerade nicht aufnehmen (offline oder sein Agent ist zu
  alt): …“ oder „Kein Stream-Server kann diesen Kanal gerade aufnehmen: …“.

Wo die Aufnahmen liegen: im Aufnahmeverzeichnis des Timeshift-Servers, in
Stücken von 10 Minuten. Die Installation und jedes Agent-Update legen es neben
der Filmbibliothek des Servers an, auf der Festplatte mit dem meisten freien
Platz: `/var/lib/iptvos/agent/record` oder `<Festplatte>/iptvos-record` auf
einer anderen Festplatte. Wird diese Festplatte voll, werden die ältesten
Aufnahmen zuerst gelöscht. Ohne Aufnahmeverzeichnis (`record.dir`, etwa auf
einem Server, dessen Agent noch nicht aktualisiert wurde) nimmt der Server
nicht auf, und das Panel meldet „{channel} wird auf {server} nicht
aufgenommen: …“.

Was du wissen solltest:

- **Wechselt der Timeshift-Server**, nimmt ab dann der neue Server auf. Die
  alten Aufnahmen bleiben auf dem bisherigen Server und werden dort weiter
  abgespielt, bis sie nach den eingestellten Tagen ablaufen. Ein Abruf geht an
  den Server, dessen Aufnahme den Anfang der Sendung enthält. Ist dieser Server
  gerade nicht erreichbar, fehlt sein Zeitraum.
- **Ältere Aufnahmen** löscht der Server in ganzen Stücken, sobald sie älter
  sind als **Aufnahmen behalten für**. Schaltest du Catch-up aus, bleiben die
  bisherigen Aufnahmen und laufen genauso ab.
- **Lücken**: Fehlen der Aufnahme mehr als 3 Sekunden (Quelle weg, Server
  neu gestartet), entsteht eine Lücke. Player, die Lücken in HLS kennen,
  springen darüber; andere bekommen für dieses Stück einen Fehler und spielen
  danach weiter. Beginnt ein Abruf mitten in einer Lücke, bekommt der Player
  einen Fehler.
- **Festplatte**: Der Server prüft sie alle 10 Sekunden.

| Belegt | Was passiert | Meldung |
|---|---|---|
| ab 85 % | Warnung | „Die Aufnahme-Disk von {server} ist zu {used} % voll ({free} GB frei).“ |
| ab 92 % oder weniger als 5 GB frei | Die ältesten Aufnahmen, egal welches Kanals, werden gelöscht, bis wieder Platz ist. Importe von Filmen auf dieselbe Disk warten so lange. Bringt das Löschen nichts, weil etwas anderes die Disk füllt, setzt es aus | „… Das älteste Catch-up wird gelöscht.“ |
| ab 97 % | Die Aufnahme hält an; sie geht weiter, sobald wieder Platz ist. Live-Zuschauer schauen weiter. | „Die Aufnahme-Disk von {server} ist voll …: Die Aufnahme ist angehalten.“ |

Diese Meldungen gehen an deine Benachrichtigungen (Kapitel
[Einstellungen](./einstellungen.md)), jede einmal, wenn der Zustand 30 Sekunden
anhält, und wieder, wenn er vorbei ist. Dasselbe gilt für einen Kanal, der
nicht aufgenommen wird.

#### Sendung behalten

Eine Aufnahme wird nach den eingestellten Tagen gelöscht. Soll eine Sendung auf
Dauer bleiben, klicke in der Karte **Catch-up** auf **Sendung behalten**: Ein Teil
der Aufnahme wird ein Titel deiner Bibliothek, wie eine importierte Datei.

1. Wähle unter **Sendung** eine, die die Aufnahme von Anfang bis Ende enthält,
   oder lass **Zeit selbst wählen** stehen und trage **Von** und **Bis** ein
   (höchstens 12 Stunden). Sendungen beginnen oft später oder dauern länger: Lass
   davor und danach ein paar Minuten Platz.
2. Wähle die **Bibliothek**. Angeboten werden nur Bibliotheken mit der Quelle
   „URLs“.
3. Prüfe den **Titel**; mit dem **Jahr** finden sich die richtigen Angaben bei
   TMDB. In einer Bibliothek für Serien trägst du auch **Staffel** und **Folge**
   ein.
4. Klicke auf **Behalten**.

Der Server, der aufgenommen hat, kopiert den Teil und importiert ihn. Er braucht
also eine Bibliothek und währenddessen zweimal Platz für den Teil. Der Titel
erscheint, sobald er fertig ist; wie weit er ist, steht unter **Bibliotheken** in
der Liste der Dateien auf den Stream-Servern, mit **aus einer Aufnahme**. Lücken der Aufnahme
fehlen auch im Titel: Die Minuten stehen hinter der Sendung, und ein Teil, dem
mehr als ein Zehntel fehlt, lässt sich nicht behalten. Wird der Anfang gelöscht,
bevor die Kopie gemacht ist, schlägt der Import fehl, statt eine halbe Sendung zu
behalten. Jeder behaltene Film ist ein eigener Titel, auch bei gleichem Namen. Die Aufnahme selbst bleibt, bis sie abläuft. Ist der Knopf
ausgegraut, steht darunter, warum. Prüfe, ob du die Sendung behalten und wieder
anbieten darfst: Ein Recht auf Catch-up gilt oft nur für ein paar Tage.

#### Aufnahme planen

**Sendung behalten** arbeitet mit dem, was schon aufgenommen ist. Eine Sendung,
die noch nicht begonnen hat, planst du unter **Streams → Aufnahmen**: Der Kanal
wird für diese Zeit gestartet und aufgenommen, auch ohne Zuschauer und auch ohne
Catch-up, und der Teil wird ein Titel deiner Bibliothek. Danach ist der Kanal
wieder wie zuvor. **Aufnahme planen** in der Karte **Catch-up** des Kanals öffnet
dasselbe Formular für diesen Kanal.

1. Klicke auf **Aufnahme planen** und wähle den **Kanal**.
2. Wähle unter **Sendung** eine aus dem Guide des Kanals, oder lass **Zeit selbst
   wählen** stehen und trage **Von** und **Bis** ein (höchstens 12 Stunden,
   zusammen mit den Minuten davor und danach).
3. **Minuten davor** und **Minuten danach** stehen auf 2 und 10: Sendungen
   beginnen oft früher oder überziehen.
4. Wähle die **Bibliothek** und prüfe den **Titel**; in einer Bibliothek für
   Serien trägst du auch **Staffel** und **Folge** ein. Sie sind ausgefüllt, wenn
   der Guide sie nennt.
5. **Diese Aufnahme behält ihre Verbindung** ist aus: Der Kanal eines Zuschauers
   geht vor. Gehen dem Provider die Verbindungen aus, pausiert die Aufnahme für
   ihn, und was sie verpasst, fehlt im Titel. Eingeschaltet behält die Aufnahme
   ihre Provider-Verbindung, und der Kanal eines Zuschauers startet erst, wenn
   eine frei ist.
6. Klicke auf **Planen**.

Was du wissen solltest:

- **Der Guide verschiebt die Sendung**: Unter den Zeiten steht im Formular
  **Folgt dem Guide** oder **Feste Zeiten**. Ein Plan, dessen Zeiten die einer
  Sendung im Guide sind, folgt ihr, bis zu 6 Stunden, bis die Aufnahme beginnt;
  während sie läuft, wird ein späteres Ende übernommen. Sobald du **Von** oder
  **Bis** von Hand änderst, hat der Plan feste Zeiten, und der Guide verschiebt
  ihn nicht mehr; wähle die Sendung erneut, um dem Guide zu folgen. Zeiten sind
  Zeitpunkte, eine Zeitumstellung (Sommerzeit) verschiebt also nichts.
- **Ein Kanal ohne Catch-up** wird nur für den Plan aufgenommen. Der Server
  löscht diese Aufnahme etwa zwei Stunden nach dem Ende der Aufnahme wieder, und
  Zuschauer erhalten daraus kein Catch-up. Ein Kanal mit Catch-up wird ohnehin
  aufgenommen; für ihn ändert sich nichts.
- **Wo**: Der Timeshift-Server des Kanals nimmt auf; ohne einen nimmt das Panel
  einen Server, der den Kanal führt. Dieser Server braucht eine Bibliothek für
  Filme und Serien und Platz für die Aufnahme und für den Titel.
- **Zwei Pläne auf einem Kanal** zur selben Zeit teilen sich die Aufnahme; jeder
  Titel ist vollständig.
- **Was schiefgehen kann**, steht im Formular, bevor du speicherst, und in der
  Liste unter dem Status des Plans:

| Meldung | Was sie bedeutet |
|---|---|
| „{server} ist nicht verbunden. Solange er weg ist, wird nichts aufgenommen.“ | Der Stream-Server ist weg. Kommt er während der Zeit zurück, geht die Aufnahme ab dann weiter. |
| „Aktualisiere diesen Stream-Server: Der Agent auf {server} ist zu alt für geplante Aufnahmen (Server → Agent aktualisieren).“ | Aktualisiere den Agent vor der Zeit; bis dahin nimmt der Plan nicht auf. |
| „Die Disk reicht vielleicht nicht: Die Aufnahme braucht etwa {need} GB, frei sind {free} GB.“ | Geschätzt aus der Bitrate des Kanals, oder mit 8 Mbit/s, solange er nicht läuft. |
| „Der Provider erlaubt {n} Verbindungen, und zu dieser Zeit sollen mehr seiner Kanäle aufgenommen werden.“ | Einer davon bekommt vielleicht keine Verbindung. |
| „Der Server nimmt zu dieser Zeit schon {n} Kanäle für Pläne auf; das ist das Limit.“ | Der Plan über dem Limit beginnt nicht. Das Limit ist **Aufnahmen gleichzeitig pro Server** unten auf der Seite (10). |
| „Der Kanal ist deaktiviert oder gestoppt: Solange wird er nicht aufgenommen.“ | Aktiviere den Kanal vor der Zeit. |

Die Liste zeigt **Kommend**, **Laufend**, **Fertig** und **Fehlgeschlagen**,
jede Aufnahme mit ihrem Kanal und dem Server, der sie aufnimmt.

- Eine Aufnahme mit **Geplant** oder **Nimmt auf** lässt sich bearbeiten (während
  sie läuft, nur ihr Ende und die **Minuten danach**) und mit **Aufnahme
  abbrechen** abbrechen. Von einer abgebrochenen Aufnahme bleibt nichts.
- **Fertig**: Der Titel ist in der Bibliothek; sein Name öffnet ihn. Ist die
  Quelle ausgefallen, hat der Server neu gestartet oder hat die Aufnahme für
  einen Zuschauer pausiert, fehlt der Teil im Titel, und in der Liste steht „Im
  Titel fehlen etwa {n} Min.“
- **Fehlgeschlagen**: Die Zeile sagt, warum, zum Beispiel „Von dieser Zeit wurde
  nichts aufgenommen.“ Eine Benachrichtigung geht raus: „Die geplante Aufnahme
  „{title}“ auf {channel} ist fehlgeschlagen. Unter Aufnahmen steht, warum.“;
  schlagen mehrere innerhalb von zehn Minuten fehl, eine für alle: „{n} geplante
  Aufnahmen sind fehlgeschlagen. Unter Aufnahmen steht, warum.“ Solange der
  Server die Aufnahme noch hat (so lange wie das Catch-up des Kanals, oder etwa
  zwei Stunden ohne), macht **Erneut versuchen** daraus den Titel.
- Ein Plan, der nicht beginnen kann (der Kanal ist deaktiviert, das Limit ist
  erreicht), wird nicht aufgegeben: Er bleibt **Geplant**, sagt, warum, und
  beginnt, sobald er kann, bis zu seinem Ende. Er nimmt dann auf, was übrig ist.
- Startet das Panel während einer Aufnahme neu, nimmt der Stream-Server weiter
  auf, und der Plan macht dort weiter, wo er war. Lief das Panel während der
  ganzen Zeit nicht, entsteht der Titel aus dem, was der Server davon hat: bei
  einem Kanal mit Catch-up alles. Startet der Stream-Server neu, fehlt die Zeit,
  in der er weg war.
- Meldet sich der Server am Ende einer Aufnahme nicht, wartet der Plan bis zu
  110 Minuten auf ihn: „Ihre Zeit ist vorbei; es wird auf die Meldung von
  {server} gewartet, der die Aufnahme hat.“ Erst dann schlägt er fehl.
- Hat jemand anderes eine Aufnahme oder eine Regel geändert, während du ihr
  Formular offen hattest, antwortet das Speichern: „Das wurde inzwischen von
  jemandem geändert. Laden Sie die Liste neu und versuchen Sie es erneut.“
- Fertige, fehlgeschlagene und abgebrochene Aufnahmen verlassen die Liste nach
  30 Tagen. Die Titel bleiben in ihrer Bibliothek.

**Jede Folge.** **Jede Folge aufnehmen** legt eine Regel an: Jede Sendung mit
diesem **Titel im Guide** auf dem Kanal wird aufgenommen.

1. Wähle den **Kanal** und den **Titel im Guide**.
2. Optional: **Tage** sowie **Beginnt ab** und **Beginnt bis** nach der Uhr des
   Panels. Ein Fenster über Mitternacht gehört zu dem Abend, an dem es beginnt:
   Montag, 23:00 bis 01:00, nimmt, was um 00:30 in der Nacht auf Dienstag
   beginnt.
3. **Nur neue Folgen** lässt Wiederholungen aus, die der Guide kennzeichnet, und
   eine Folge, die die Regel schon aufgenommen hat. Kennzeichnet der Guide des
   Kanals keine Wiederholungen, sagt das Formular es.
4. Wähle die **Bibliothek**. In einer Bibliothek für Serien bekommen die Folgen
   Staffel und Nummer aus dem Guide, oder die **Staffel** des Formulars und die
   nächste freie Nummer; eine Folgennummer, die die Regel schon hat, wird
   ausgelassen. In einer Filmbibliothek ist jede Aufnahme ein eigener Titel,
   benannt mit dem Folgentitel oder mit Tag und Uhrzeit.
5. **Behalten**: **Für immer**, **Eine Anzahl Tage** oder **Die letzten Folgen**.
   Gelöscht wird nur, was diese Regel aufnimmt, nachdem du das eingestellt hast,
   und nur solange der Titel noch so in dieser Bibliothek liegt, wie die Regel
   ihn gespeichert hat. Alles andere bleibt, bis du es selbst löschst: was vorher
   aufgenommen wurde und was du verschoben, umbenannt oder bearbeitet hast.
   Änderst du **Behalten** und fielen ältere Folgen darunter, fragt das Formular
   „{n} ältere Folgen würden gelöscht“: Wähle **Behalten** oder **Diese {n}
   löschen**. Jede Löschung steht mit dem Titel im Audit-Log.
6. Die Liste **In den nächsten 7 Tagen** zeigt, was die Regel nimmt und was bei
   jeder Folge schiefgehen kann, bevor du auf **Speichern** klickst.

Die Regel liest den Guide jede Minute und plant, was er für die nächsten 7 Tage
nennt. Eine Folge, die du abbrichst, bleibt abgebrochen, und eine, die du von
Hand geändert hast, bleibt bei einer Änderung der Regel, wie du sie eingestellt
hast; die Regel macht mit den nächsten weiter. Löschst du die Regel, werden ihre Aufnahmen entfernt, die noch
nicht begonnen haben; was sie aufgenommen hat, bleibt.

Geplante Aufnahmen gehören zum Recht **Server**, wie **Sendung behalten**.
Reseller und Kunden können keine Aufnahmen planen. Jede Änderung steht im
Audit-Log. Prüfe, ob du die Sendung aufnehmen und wieder anbieten darfst.

#### Minute Delay

Mit **Minute Delay** läuft der Kanal live so viele Minuten versetzt, aus der
Aufnahme auf seinem Timeshift-Server, z. B. für Zuschauer in einer anderen
Zeitzone. Das Feld erscheint nur, wenn Catch-up an ist.

1. **Catch-up**: **Aufnahmen behalten für** mindestens 1 Tag.
2. **Minute Delay**: z. B. `60` Min. 0 heißt aus; höchstens die Catch-up-Tage
   mal 1440 minus 1.
3. **Wenn die Aufnahme nicht verfügbar ist**:
   - **Live zeigen**: „Zuschauer sehen das Live-Bild ohne Versatz, und ein Alarm
     geht raus.“
   - **Kanal anhalten**: „Zuschauer sehen kein Bild, bis die Aufnahme wieder da
     ist, und ein Alarm geht raus.“
4. **Speichern**.

Zuschauer eines versetzten Kanals gehen nur an den Timeshift-Server. Die
Aufnahme muss erst so weit zurückreichen: Bis dahin, und wenn 30 Sekunden lang
nichts in der Aufnahme ankommt, gilt die gewählte Ausweichlösung. Ist der
Timeshift-Server nicht erreichbar, meldet das Panel „Der Timeshift-Server von
{channel} ist nicht erreichbar: …“, und „{channel} läuft wieder mit seinem
Minute Delay.“, wenn es vorbei ist.

#### An andere Plattformen senden

Ein Kanal lässt sich über RTMP weitersenden, zum Beispiel an YouTube, Twitch oder
den Server eines Partners. Die Karte **An andere Plattformen senden** steht unter
**Catch-up**, auch bei eigenen Kanälen.

1. Klicke auf **Plattform hinzufügen** und trage einen **Namen** ein.
2. **Server-URL**: wie die Plattform sie anzeigt, ohne den Stream-Schlüssel. Sie
   beginnt mit `rtmp://` oder `rtmps://`.
3. **Stream-Schlüssel**: wird verschlüsselt gespeichert und nicht mehr angezeigt.
   Lass ihn beim Bearbeiten leer, um den jetzigen zu behalten; eine neue
   Server-URL braucht ihn noch einmal.
4. Speichere. Ist **Aktiviert** an, geht es sofort los.

Einer der Stream-Server des Kanals sendet ihn: normalerweise der Quellserver, ein
anderer, wenn dieser geleert wird oder etwa eine Minute weg ist; nie zwei zugleich.
Die Liste zeigt, von welchem, wie viel schon
gesendet wurde und wie es steht: **Startet**, **Sendet**, **Fehlgeschlagen, neuer
Versuch folgt** mit dem Grund, oder **Kein Server kann senden**. Nach einem Fehler
wird es spätestens nach einer Minute wieder versucht. Dauert der Fehler länger als
30 Sekunden, kommt eine Benachrichtigung, und eine weitere, wenn es seit zwei Minuten
wieder geht.

- Ein gesendeter Kanal läuft ständig und belegt eine Verbindung seines Providers.
- Das Bild wird unverändert weitergegeben. Die Plattform muss es also annehmen,
  meist H.264. Der Ton wird zu AAC stereo.
- Bis zu fünf Plattformen pro Kanal. **Ausschalten** im Menü hält eine an, ohne sie
  zu löschen; ein gestoppter Kanal wird nicht gesendet.
- Nicht für Kanäle mit **Direkte Quelle** oder **Direkter Stream**: Die Stream-Server
  lesen sie nicht.
- Die Stream-Server brauchen den aktuellen Agenten (**Server → Agent aktualisieren**).

Sende nur, woran du die Rechte hast: Plattformen sperren Konten schnell.

#### Transcoding

Normalerweise geben deine Server Bild und Ton so weiter, wie sie kommen. Mit
einem **Transcoding-Profil** (Karte **Erweitert**, **Ausgabe**) wandelt
der Server, der die Quelle liest, den Kanal um. Die drei eingebauten Profile
machen das Bild zu H.264, höchstens **1080p**, **720p** oder **480p** hoch, und
den Ton zu AAC-Stereo; deine eigenen Profile (unten) machen, was du einstellst.
Das hilft, wenn

- eine Quelle HEVC (H.265), 4K, MPEG-2 oder ein Tonformat sendet, das Geräte
  deiner Zuschauer nicht abspielen,
- alle Zuschauer eines Kanals eine langsame Verbindung haben und mit einem kleineren
  Bild besser fahren. Nur für einen Teil nimm **Niedrigere Qualitäten** (unten).

Gut zu wissen:

- Transcoding braucht **viel Prozessorleistung**, anders als alles andere, was
  die Stream-Server tun. Fang mit einem Kanal an, sieh ihn dir an und prüfe die
  Last auf der Seite des Servers, bevor du mehr einschaltest. Nur der
  Quellserver des Kanals wandelt um; die Server darunter geben das Ergebnis
  weiter.
- Kommt der Server nicht nach, zeigt der Kanal **Transcoding zu langsam**
  (Abschnitt 3).
- Der Kanal startet etwas später, weil sein Bild erst umgewandelt wird. Das
  Backup wird beim Start nicht früh geöffnet (**Backup früh öffnen**).
- Eine **Schleife** wird bei einem umgewandelten Kanal erkannt wie bei jedem
  anderen.
- Scheitert die Umwandlung selbst (der Speicher des Servers, ein fehlender
  Encoder, eine Grafikkarte, die verschwunden ist), ist das kein Fehler der
  Quelle: Der Kanal wechselt nicht auf sein Backup. Er läuft weiter wie unten
  unter „Wenn es nicht so läuft, wie das Profil sagt“ beschrieben.
- Ein kleineres Bild wird nicht vergrößert. Aus Halbbildern werden Vollbilder.
  HDR wird nicht umgerechnet: Die Farben wirken blass.
- Ein umgewandelter Kanal trägt keine DVB-Untertitel und keinen Videotext: Was
  die Quelle davon sendet, entfällt, auch mit **Alle Codecs streamen**. Mit
  **Alle Codecs streamen** wird jede Tonspur umgewandelt, sonst die erste.
- Alle bekommen den umgewandelten Kanal, auch beim Catch-up. Eine Änderung gilt
  ab dem nächsten Start des Kanals, mit **Neustart beim Bearbeiten** sofort.
- Nicht mit **Direkte Quelle** oder **Direkter Stream**.
- Aktualisiere dafür deine Stream-Server (**Server → Agent aktualisieren**); ein
  älterer Agent gibt den Kanal unverändert weiter.

**Eigene Profile** liegen unter **Einstellungen → Transcoding**. Die Liste
zeigt die eingebauten Profile (**Eingebaut**) und deine, jeweils mit
**Ausgabe**, **Encoder** und der Zahl der Kanäle, die es nutzen. **Neues
Profil** legt eins an; **Kopieren** im Menü einer Zeile geht von einem
vorhandenen aus, auch von einem eingebauten, das sich selbst nicht ändern
lässt. Jeder Wert ist eine Zahl oder eine Auswahl aus einer Liste:

| Feld | Bedeutung |
|---|---|
| **Name** | Bis 60 Zeichen; zwei Profile können nicht gleich heißen. |
| **Bild-Codec** | **H.264** läuft auf jedem Player und jeder Box. **H.265** liefert das gleiche Bild bei etwa halber Bitrate, aber ältere Boxen und Browser spielen es nicht ab, und es braucht mehr Prozessor. |
| **Bildgröße** | **Wie die Quelle** oder höchstens 2160p bis 240p. Eine kleinere Quelle wird nie vergrößert. |
| **Bilder pro Sekunde** | **Wie die Quelle** oder 24, 25, 30, 50 oder 60. |
| **Höchste Bitrate** | 200 bis 50000 kbit/s. Mehr braucht das Bild nie. |
| **Qualität** | 16 (das beste Bild, die meisten Daten) bis 35; 23 ist ein guter Anfang. Quick-Sync- und VAAPI-Karten richten sich nur nach der höchsten Bitrate. |
| **Keyframe alle** | 1 bis 10 Sekunden. Ein Player startet an einem Keyframe: kürzer heißt schnellerer Start und etwas mehr Daten. |
| **Deinterlacing** | Bilder im Zeilensprung werden progressiv; andere bleiben unberührt. Ist die **Bildgröße** nicht **Wie die Quelle**, geschieht das immer: Ein Bild im Zeilensprung lässt sich nicht sauber skalieren. |
| **Ton-Codec** | **AAC** läuft überall, **MP2** ist für alte Boxen (Mono oder Stereo), **AC-3** für Receiver und Heimkino. |
| **Tonkanäle**, **Ton-Bitrate** | **Mono**, **Stereo** oder **5.1** und eine Bitrate, die der Codec daraus machen kann. AC-3 in 5.1 braucht mindestens 192 kbit/s. |
| **Lautstärke angleichen** | Leise Stellen werden lauter, laute leiser, damit Kanäle ähnlich klingen. Der Server schaut dafür eine halbe Sekunde voraus und hält den Ton etwa eine Viertelsekunde zurück; Bild und Ton bleiben synchron, und das erste Bild kommt so schnell wie ohne. |
| **Wer das Bild umwandelt** | **Automatisch**: die Grafikkarte des Servers, wenn sie den Codec kann und eine Sitzung frei hat, sonst der Prozessor. **Grafikkarte**: dasselbe, und der Kanal meldet es, wenn er den Prozessor nehmen musste, weil der Server keine Karte hat. **Prozessor**: immer der Prozessor. |

**Logo im Bild**: **Hochladen** nimmt ein PNG (die Transparenz bleibt erhalten)
oder ein JPEG, 16 bis 4000 Pixel je Seite und höchstens 4 MB; das Panel
schreibt es neu und verkleinert große Bilder. **Ecke**, **Größe**, **Abstand
zum Rand** (beide in Prozent der Bildbreite) und **Deckkraft** legen fest, wo
es sitzt. Das Logo wird auf jeden Kanal des Profils gezeichnet; ein Radiokanal
bekommt keins. Kanäle mit verschiedenen Logos brauchen je ein Profil:
**Kopieren** legt schnell eins an.

**Was herauskommt** am Ende des Fensters sagt in einfachen Sätzen, was die
Werte bedeuten und wie viele Daten ein Zuschauer pro Stunde höchstens braucht.

Ein Profil, das Kanäle nutzen, zeigt „{n} Kanäle nutzen dieses Profil“ mit
ihren Namen. Beim Speichern starten nur diese Kanäle neu, einer nach dem
anderen: Sie lesen ihre Quellen neu, ihre Zuschauer bleiben verbunden und sehen
eine kurze Pause. **Löschen** fragt bei einem Profil in Gebrauch zuerst, was
seine Kanäle **Stattdessen** bekommen: **Kein Transcoding**, ein eingebautes
Profil oder ein anderes von dir. Hat jemand anderes das Profil geändert,
während dein Fenster offen war, meldet **Speichern** das und speichert nichts:
Lade die Seite neu und nimm deine Änderung erneut vor.

Das **Transcoding-Profil** eines Kanals und von **Erweiterte Optionen** für
viele Kanäle (Kapitel
[Massenbearbeitung & Werkzeuge](./massenbearbeitung-und-werkzeuge.md)) bietet
deine Profile unter den eingebauten an.

**Wenn es nicht so läuft, wie das Profil sagt**, spielt der Kanal trotzdem, und
seine Karte **Status** (Zeile **Transcoding**) und die Seite des Servers sagen,
wer ihn umwandelt und warum:

| Anzeige | Bedeutung |
|---|---|
| **Prozessor**, **NVIDIA (NVENC)**, **Intel Quick Sync**, **VAAPI** | Wer den Kanal gerade umwandelt, mit seinem Anteil am Prozessor des Servers und dem Namen des Servers. |
| „Das Profil verlangt eine Grafikkarte, aber dieser Server hat keine, die den Codec kann. Der Prozessor wandelt um.“ | Wähle **Automatisch** oder gib dem Kanal einen Quellserver mit Karte. |
| „Alle Sitzungen der Grafikkarte sind belegt. Der Prozessor wandelt um.“ | Die Treiber mancher Karten erlauben nur wenige Kodierungen gleichzeitig. Der Kanal geht zurück auf die Karte, wenn er das nächste Mal startet und eine Sitzung frei ist. |
| „Der Encoder der Grafikkarte ist ausgefallen. Der Prozessor wandelt um.“ | Mit der letzten Zeile des Encoders. Sieh dir Karte und Treiber auf dem Server an. Ein einzelner Kanal, der scheitert, lässt die Karte den anderen und bleibt selbst fünf Minuten beim Prozessor. Scheitert innerhalb von zwei Minuten auch ein Kanal mit einem anderen Profil oder schafft die Karte ihr Testbild nicht mehr, lässt der Server die Karte fünf Minuten in Ruhe. |
| **Nicht umgewandelt**: „Das Transcoding-Limit des Servers ist erreicht. Der Kanal wird so weitergegeben, wie die Quelle ihn sendet.“ | Der Server wandelt so viele Kanäle um, wie seine Limits erlauben (Kapitel [Server](./server.md), Abschnitt 6.1). Erhöhe das Limit, nutze eine Grafikkarte oder einen anderen Quellserver. Ein Kanal, der startet, zählt mit einer Schätzung, bis der Server ihn gemessen hat. Brauchen die Umwandlungen eine halbe Minute lang mehr als den Anteil des Servers, wird der zuletzt gestartete Kanal weitergegeben, einer nach dem anderen. Er wird wieder umgewandelt, wenn er das nächste Mal startet und Platz ist. |
| **Nicht umgewandelt**: „Die Umwandlung ist fehlgeschlagen. Der Kanal wird so weitergegeben, wie die Quelle ihn sendet.“ | Weder Karte noch Prozessor konnten ihn umwandeln, mit der letzten Zeile des Encoders. Der Server versucht es wieder, wenn der Kanal das nächste Mal startet. |

#### Niedrigere Qualitäten

Ein Zuschauer mit schwacher Leitung sieht ein Bild, das stehen bleibt. Mit
**Niedrigere Qualitäten** (Karte **Erweitert**, **Ausgabe**) kann sein Player auf
ein kleineres Bild wechseln und von selbst zurück, sobald die Leitung es erlaubt.
Niemand muss etwas tun.

Wähle bis zu drei: **720p**, **480p**, **1080p** oder eigene Profile, die das Bild
kleiner machen. Der Kanal, wie er ankommt, bleibt die erste Wahl („Original“). Für
jeden Kanal aus, bis du eine wählst.

- Das gilt für Zuschauer, die über **HLS** schauen: der Web-Player, die
  Kanalvorschau und jede App, die die Adresse mit `.m3u8` abspielt und ihrer Liste
  der Qualitäten folgt. Nicht jede App tut das (siehe unten). **MPEG-TS-Zuschauer behalten das
  Original**: In MPEG-TS lässt sich die Qualität nicht wechseln.
- Die Quelle wird einmal gelesen, und das Original wird dafür nie umgewandelt. Jede
  niedrigere Qualität ist eine eigene Umwandlung auf **jedem Server mit
  HLS-Zuschauern des Kanals** und zählt bei dessen Limits mit (Kapitel
  [Server](./server.md), Abschnitt 6.1). Das kostet Prozessorleistung: Fang mit
  einem Kanal und ein oder zwei Qualitäten an.
- Sie starten mit dem ersten Zuschauer über HLS und enden etwa 20 Sekunden nach dem
  letzten. Niemand wartet auf sie, und das Umschalten bleibt so schnell wie ohne
  sie. **Niedrigere Qualitäten immer bereit** lässt sie laufen, solange der Kanal
  läuft, auch ohne Zuschauer über HLS. Der Kanal selbst läuft dadurch nicht weiter;
  das macht der Modus **Live**.
- **Ein Kanal in H.264** hat sie ab dem ersten Zuschauer: Bis eine niedrigere Qualität
  da ist, steht an ihrer Stelle das Original.
- **Ein Kanal in HEVC oder MPEG-2** kann diese Stelle nicht füllen, denn die
  niedrigeren Qualitäten sind H.264. Der Player, der den Kanal startet, bekommt deshalb
  nur das Original. Die niedrigeren Qualitäten findet er, wenn er den Kanal wieder
  öffnet, meist ab etwa zehn Sekunden nach dem Start des Kanals, und ebenso jeder, der
  später dazukommt. Mit **Niedrigere Qualitäten immer bereit** und dem Modus **Live**
  hat sie jeder. Endet eine niedrigere Qualität, werden ihre Zuschauer zum
  Original geschickt. Manche Apps wechseln nicht von selbst zwischen zwei Bildcodecs
  und bleiben beim Original. Ein Gerät, das HEVC nicht abspielen kann, zeigt die
  niedrigeren Qualitäten, aber nichts, solange keine von ihnen läuft.
- Apps, die mit FFmpeg lesen (zum Beispiel mpv und viele Player auf Boxen), können die
  Qualität beim Abspielen nicht wechseln. Der Server erkennt sie und gibt ihnen nur das
  Original, damit sie so schnell starten wie immer.
- Beim Wechsel springt nichts: Bild und Ton aller Qualitäten sind an denselben
  Stellen geschnitten. Der Ton ist in jeder Qualität der des Kanals.
- Aus einem Profil kommen die Größe, die höchste Bitrate, die **Qualität** und wer das
  Bild umwandelt. Der Codec ist immer H.264; Ton, Bildrate, Keyframes und Logo des
  Profils gelten hier nicht.
- Eine Qualität, die nicht kleiner ist als das Bild des Kanals, fällt weg.
- Eine Line zählt eine Verbindung, egal welche Qualität ihr Player nimmt.
- Catch-up, ein **Minute Delay**, Aufnahmen und **An andere Plattformen senden**
  nehmen das Original. Ebenso ein Zuschauer, dessen Line einen sichtbaren Fingerprint
  trägt. Radiokanäle haben keine niedrigeren Qualitäten. Nicht mit **Direkter Quelle**
  oder **Direktem Stream**.
- Ein Player liest die Liste der Qualitäten, wenn er den Kanal öffnet: Wer schon
  schaut, wenn du sie einschaltest, bekommt sie beim nächsten Mal. Schaltest du sie
  aus, geht es für die Zuschauer mit dem Original weiter.
- Sie brauchen Platz im Speicher des Servers für die HLS-Segmente (`/dev/shm`, meist die
  Hälfte des Arbeitsspeichers): drei Qualitäten bis zum 1,7-Fachen dessen, was das
  Original dort belegt, zusätzlich zu ihm. Wird der Platz knapp, fallen die niedrigeren
  Qualitäten weg, und die Kanäle behalten ihren.
- Aktualisiere dafür deine Stream-Server (**Server → Agent aktualisieren**); ein
  älterer Agent bietet nur das Original an, und die Karte **Status** des Kanals sagt
  das.

Die Karte **Status** eines laufenden Kanals zeigt unter **Niedrigere Qualitäten** jede
mit ihrem Server, ihrer Bitrate, dem, der sie umwandelt, und ihrem Anteil am
Prozessor; die Seite des Servers hat dasselbe in der Karte **Transcoding**. Die
**Live-Verbindungen** zeigen neben dem Kanal, welche niedrigere Qualität ein Zuschauer
bekommt. Eine Qualität, die nicht angeboten wird, nennt den Grund:

| Anzeige | Bedeutung |
|---|---|
| „Das Transcoding-Limit des Servers ist erreicht. Der Kanal wird ohne diese Qualität angeboten.“ | Erhöhe das Limit oder wähle weniger Qualitäten. Niedrigere Qualitäten gehen zuerst: Ein Kanal, der selbst umgewandelt werden muss, nimmt ihren Platz. Der Server versucht es alle zwei Minuten wieder. |
| „Der Server erzeugt diese Qualität langsamer, als sie läuft; der Kanal wird deshalb ohne sie angeboten. …“ | Wähle eine kleinere oder einen schnelleren Server. |
| „Die Umwandlung ist fehlgeschlagen. …“ | Mit der letzten Zeile des Encoders. |
| „Das Bild des Kanals hat keine vollständigen Keyframes …“ | Die Quelle erneuert ihr Bild Stück für Stück. Bitte den Anbieter um einen Stream mit Keyframes oder wandle den Kanal mit einem **Transcoding-Profil** um; die niedrigeren Qualitäten entstehen dann aus dem umgewandelten Bild. |
| „Im Speicher des Servers für die HLS-Segmente ist … kein Platz mehr. …“ | Wähle weniger oder kleinere Qualitäten oder einen Server mit mehr Arbeitsspeicher. Der Server versucht es alle zwei Minuten wieder. |
| „Das Bild des Kanals ist selbst nicht größer als diese Qualität, sie wird also nicht gebraucht.“ | Nichts zu tun. |
| „Die Software dieses Servers erzeugt noch keine niedrigeren Qualitäten und bietet nur das Original an. Aktualisiere den Server.“ | **Server → Agent aktualisieren**. |

#### Startpuffer

Viele Player auf Fernsehern, Boxen und Handys zeigen erst ein Bild, wenn sie
zwei oder drei Sekunden des Kanals haben. Schickt der Server nur, was gerade
live ist, brauchen diese Sekunden zwei oder drei Sekunden, bis sie da sind. Mit
einem **Startpuffer** beginnt ein neuer Zuschauer eines laufenden Kanals bei
einem Keyframe einige Sekunden zurück und bekommt alles ab dort in einem Stück:
Der Player hat seine Sekunden sofort, zeigt das Bild und behält sie als Reserve
für kleine Aussetzer der Verbindung.

Die Einstellung für alle Kanäle steht unter **Einstellungen › Streaming**
(**Startpuffer**), die eigene eines Kanals in der Karte **Erweitert**,
**Ausgabe**:

| Auswahl | Wirkung |
|---|---|
| **Wie unter Einstellungen › Streaming** | Der Kanal folgt der Einstellung des Panels. Nur im Kanal-Editor. |
| **Automatisch** | Die Vorgabe: 3 Sekunden. Player auf FFmpeg-Basis lesen bis zu fünf Sekunden, bevor sie ein Bild zeigen, und bekommen 5 (der User-Agent nennt Lavf oder mpv). VLC hält eine Sekunde vor und startet wie bei **Aus**. |
| **Aus** | Ein Zuschauer startet beim neuesten Keyframe, oder bei dem davor, solange der neueste jünger als eine Sekunde ist. |
| **2**, **3**, **5**, **8 Sekunden** | So viele Sekunden für jeden Player. |

Gut zu wissen:

- Der Zuschauer startet beim neuesten Keyframe, der mindestens so alt ist. Bei
  Keyframes alle 2 Sekunden und **3 Sekunden** bekommt er also 3 bis 5
  Sekunden. Das Bild bleibt danach so weit hinter dem Live-Bild. Liegen die
  Keyframes eines Kanals weit auseinander, startet niemand weiter zurück als
  das Doppelte der Einstellung (mindestens 5 Sekunden); der Zuschauer startet
  dann beim neuesten Keyframe.
- **Ein Kanal, der nicht läuft,** startet wie immer: Die Quelle wird geöffnet,
  das Backup daneben, wenn die Hauptquelle nichts sendet, und der erste
  Keyframe geht hinaus, sobald er da ist. Nichts wartet darauf, dass sich der
  Puffer füllt; die ersten Zuschauer eines Kanals bekommen einfach weniger.
  Im Modus **Live** bekommt auch der erste Zuschauer die Sekunden.
- Der Server hält diese Sekunden jedes laufenden Kanals im Speicher, innerhalb
  der üblichen Grenze des Kanals. Was nicht hineinpasst, ist weniger.
- **HLS:** Wer einen laufenden Kanal als Erster über HLS abruft, findet die
  ersten Segmente fertig vor und wartet nicht, bis eines geschrieben ist.
- Der Startpuffer ist nur für Player da. Die Line eines Restreamers, ein Load
  Balancer, der den Kanal von einem anderen Server holt, Aufnahmen, **Minute
  Delay** und eine Line mit sichtbarem Fingerprint starten wie bisher. Wer sich
  zweimal verbindet, ist beim zweiten Mal so weit zurück wie beim ersten.
- Eine Änderung gilt ab dem nächsten Zuschauer; der Kanal wird nicht neu
  gestartet. Nicht mit **Direkter Stream**: Dort hält der Server nichts vom
  Kanal vor.
- Aktualisiere dafür deine Stream-Server (**Server → Agent aktualisieren**);
  ein älterer Agent startet Zuschauer beim neuesten Keyframe.

### 5.7 Server

Hier legst du fest, welche Stream-Server den Kanal führen und woher jeder ihn
bekommt (Kapitel [Server](./server.md)). Ein Live-Kanal braucht mindestens
einen: Ein neuer zeigt die Karte **Server** mit einem Kästchen pro Server (bei
einer Installation nur mit Main ist Main angehakt) und wird ohne keinen
gespeichert („Wähle mindestens einen Stream-Server: Ein Kanal ohne Server läuft
nicht.“); ein Kanal ohne zeigt „Kein Server: Dieser Kanal läuft nicht“. Ein gespeicherter Live-Kanal hat oben
in der rechten Spalte die Karte **Server**: „Der Quellserver holt vom Anbieter;
jeder Server darunter holt von dem Server, unter dem er hängt.“ Eigene
24/7-Kanäle haben sie nicht.

Oben in der Karte wählst du **Ein Quellserver** (Vorgabe: „Eine Verbindung zum
Anbieter; die anderen Server holen vom Quellserver.“) oder **Mehrere
Quellserver** („Jeder Server mit Zuschauern verbindet sich selbst mit dem
Anbieter: Prüfe das Verbindungslimit des Anbieters.“).

Darunter stehen die angehakten Server als Baum:

- Bei **Ein Quellserver** ist der erste der Quellserver und trägt das Etikett
  **Quelle**. Jeder andere Server hängt unter ihm oder unter einem anderen
  Server und holt den Kanal von dort. Der Baum ist höchstens 4 Ebenen tief, der
  Quellserver mitgezählt.
- Bei **Mehrere Quellserver** trägt jeder angehakte Server das Etikett
  **Quelle** und holt selbst vom Anbieter; nichts hängt unter einem anderen.
  Schaltest du zurück, ist der Baum wieder da.

Main trägt das Etikett **Main**, ein nicht verbundener Server **Nicht
verbunden**, einer, dessen Agent sich noch nicht angemeldet hat, **Wartet**.
Die nicht angehakten Server folgen unter **Nicht verwendet**; nicht verbundene
und wartende stehen ausgegraut unter **Nicht verbunden oder wartend**. Ist kein
Server angehakt, steht dort „Kein Server angehakt: Der Kanal läuft nicht. Hake
mindestens einen an.“ (Kapitel [Server](./server.md), Abschnitt 7.)

So stellst du den Kanal „Muster Sport 1 HD“ auf drei Server, wobei der dritte
ihn über den zweiten bekommt:

1. Hake „LB Frankfurt“, den zweiten und den dritten Server an. Ein neu
   angehakter Server hängt unter dem Quellserver.
2. Zieh einen Server auf einen anderen, um ihn darunter zu hängen, oder
   zwischen zwei, um die Reihenfolge zu ändern. Das Menü **…** jedes Servers
   kann dasselbe mit der Tastatur: **Zum Quellserver machen**, **Nach oben**,
   **Nach unten**, **Von {name} holen** (unter den Server darüber) und **Unter
   {name} herausnehmen**.
3. **Speichern** unten im Editor. Die Server werden mit dem übrigen Kanal
   gespeichert; **Verwerfen** nimmt auch eine Änderung in dieser Karte zurück.

Die Reihenfolge zählt: „Ist der Quellserver nicht verbunden, übernimmt der
nächste Server im Baum.“ Unter dem Baum steht eine Zeile: „Quelle zurzeit auf
{name} · Verbindungen zum Anbieter: {n}“. Liegt die Netzwerkkarte des
Quellservers über 90 %, kommt „Die Netzwerkkarte des Quellservers liegt über
90 %.“ dazu. Ist kein angehakter Server erreichbar, steht dort „Kein Server der
Liste ist erreichbar: Der Kanal startet nicht.“

Ist nur ein Server angehakt, bekommen alle Zuschauer den Kanal von ihm; die
anderen Server führen den Kanal dann nicht.

Darunter zeigt der Kasten **Zurzeit** den Plan, der gerade gilt („Wer vom
Anbieter liest und wer von wem holt, so wie das Panel es gerade geplant hat.“):
jeden Server, der den Kanal jetzt führt, jeweils unter dem Server, von dem er
holt. Der Quellserver trägt **Der Anbieter**, ein Server darunter nennt den
Server, von dem er holt, und einer, dessen Server nicht erreichbar ist, trägt
**Der Anbieter (sein Server ist nicht erreichbar)**: Er liest den Anbieter
selbst, bis das Panel neu plant, so schauen seine Zuschauer weiter. Der Server,
der den Kanal aufzeichnet, trägt **Zeichnet auf**.

Die Server vieler Live-Kanäle auf einmal änderst du mit **Server** in der
Massenbearbeitung (Kapitel
[Massenbearbeitung & Werkzeuge](./massenbearbeitung-und-werkzeuge.md)).

#### Erweitert

Ein Klick auf **Erweitert** klappt den Rest auf. Der Bereich ist von selbst
offen, wenn hier etwas nicht auf der Vorgabe steht:

| Feld | Wirkung |
|---|---|
| **Zuschauerverteilung** | **Wie unter Einstellungen › Streaming**, **Nach freier Kapazität** oder **Der Reihe nach** (Kapitel [Server](./server.md), Abschnitt 7). |
| **Timeshift-Server** | Wo Catch-up aufgenommen wird (Abschnitt 5.6): **Automatisch** oder ein angehakter Server. |
| **Vorschaubild-Server** | Welcher Server das Live-Bild des Kanals macht (Abschnitt 3), solange der Kanal auf ihm läuft: **Automatisch** oder ein angehakter Server. Läuft der Kanal nur auf anderen Servern, macht es einer von ihnen. Für das Bild wird der Kanal nie gestartet. |

### 5.8 Status und Info

Bei einem vorhandenen Kanal zeigt die rechte Spalte:

- **Status**: das Live-Bild (Abschnitt 3), Zuschauer, Laufzeit, Video- und Tonwerte, Traffic, Qualität,
  **Ausfälle**, warum der letzte Start auf welchem Server fehlschlug, und
  **Vorschau ansehen**.
- **Info**: ID (`stream_id`), Erstellt, Provider und die **Wiedergabe-URLs
  (XC)** des Kanals, z. B. `/live/USER/PASS/123.ts`.

> **Zur Vorschau:** Sie zählt nicht als Line-Verbindung. Ist der Kanal im
> Leerlauf, wird er gestartet und belegt eine Provider-Verbindung, solange du
> zusiehst. Manche Codecs kann der Browser nicht abspielen; die Apps der
> Zuschauer bekommen trotzdem jede Spur.

**Die Vorschau meldet „Dieses Panel läuft über HTTPS, die Wiedergabeadresse des
Stream-Servers ist aber einfaches HTTP …“.** Der Browser lädt kein HTTP-Video in
eine HTTPS-Seite, darum versucht es die Vorschau gar nicht erst. Klicke auf
**Wiedergabe-Domain festlegen**: Trage unter **Einstellungen › Streaming** in
der Karte **Wiedergabe-Zertifikat** eine **Wiedergabe-Domain** ein (Kapitel
[Einstellungen](./einstellungen.md), Abschnitt 6.3). Die Stream-Server bekommen dann ein
Zertifikat und spielen über HTTPS ab. Player und Apps sind davon nicht
betroffen.

### 5.9 Radiosender

Ein Live-Kanal kann ein Internet-Radiosender sein. Trage die Adresse des Senders
wie jede andere als Quelle ein:

- MP3- und AAC-Streams über HTTP oder HTTPS, wie Icecast- und Shoutcast-Server
  sie senden, auch von älteren Servern, die auf ihre eigene Art antworten, und
  über Weiterleitungen.
- Die Adresse einer `.m3u`- oder `.pls`-Datei, die den Stream nennt.
- HLS nur mit Ton.

Der Stream-Server gibt den Ton unverändert weiter, als MPEG-TS und HLS ohne
Bild. Titel, die ein Sender zwischen den Ton setzt, werden herausgenommen. Die
Regeln, die ein Bild beurteilen (**Standbild**, Warten auf ein erstes Bild),
gelten für einen Kanal ohne Bild nicht.

Ogg (Vorbis, Opus), FLAC und WAV lassen sich nicht unverändert weitergeben.
**Prüfen** sagt das bei einer solchen Adresse, und der Kanal spielt nicht.

Schalte in den Details des Kanals **Radiosender** ein, damit Player wissen, was
er ist:

- Apps mit Xtream-Codes-Login bekommen den Kanal in der Live-Liste wie jeden
  anderen. Mit **Radiosender den Apps als Radio melden** unter
  **Einstellungen › Playlist & API** (standardmäßig aus) bekommen sie ihn
  stattdessen mit dem Typ `radio_streams`: Apps mit einem Radio-Bereich zeigen
  ihn dort, Apps ohne einen führen ihn dann nicht mehr auf.
- M3U-Playlists kennzeichnen ihn mit `radio="true"`.
- Der Web-Player zeigt das Logo des Senders dort, wo sonst das Bild wäre.

Beim Import einer Playlist werden Einträge mit `radio="true"` oder
`tvg-type="radio"` von selbst zu Radiosendern. Der Titel, den ein Sender gerade
spielt, wird nicht angezeigt.

---

## 6. Häufige Fragen

**Ich habe einen Kanal gestoppt. Warum kommt er nicht wieder?**
**Stoppen** hält einen Kanal gestoppt, bis du **Starten** oder **Neu starten**
drückst, auch für Zuschauer. Suche in der Liste nach **Gestoppt**.

**Ein Kanal steht auf „Ausgefallen“.**
Fahre mit der Maus über den Status: Dort steht der Grund. Prüfe die Quelle
(**Quelle prüfen**), ersetze sie (**Quelle aus Providern ersetzen…**) oder gib
dem Kanal ein Backup.

**Kanäle starten nicht, obwohl die Quelle funktioniert.**
Oft sind die Verbindungen des Providers belegt. Sieh auf der Provider-Seite
nach, wie viele Verbindungen in Gebrauch sind.

**Warum ist „Scannen“ ausgegraut?**
Nur gespeicherte Zeilen lassen sich scannen. Speichere zuerst.

**Kann ich den Slug später ändern?**
Nein. Er ist Teil jeder Stream-Adresse. Brauchst du einen anderen, lege einen neuen Kanal an.

**Mein Kanal stoppt, wenn niemand schaut.**
Sein Modus ist **Auf Abruf**: Er startet mit seinem ersten Zuschauer und stoppt 60 Sekunden nach dem letzten. Wähle den Modus **Live**, damit er ständig läuft (Abschnitt 2).

**Catch-up ist an, aber es gibt keine Aufnahmen.**
Sieh unter **Catch-up** nach, was bei **Aufgenommen auf** steht, und in deinen
Benachrichtigungen, ob „… wird auf … nicht aufgenommen“ gemeldet wurde
(Abschnitt 5.6).

**Der Kanal läuft über ein Backup. Wie komme ich zurück zur Hauptquelle?**
Beim nächsten Start nimmt er wieder die Hauptquelle. Du kannst ihn dafür
**Neu starten**. Der Server prüft die Hauptquelle außerdem alle 5 Minuten und
kehrt von selbst zurück.
