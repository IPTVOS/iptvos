---
description: "Eigene Filme und Serien in IPTV OS (BETA): Bibliotheken auf deinen Servern, Filme und Serien, Anfragen."
---

# Bibliothek: Filme und Serien (BETA)

Die **Bibliothek** enthält alle Filme und Serien des Panels: eigene Dateien auf
deinen Stream-Servern und Links aus den Playlists deiner Provider. Das Panel
ordnet sie Titeln zu, holt Poster und Beschreibungen und zeigt sie in den Apps
unter Filme und Serien. Das Panel sucht und lädt keine Titel herunter.

Dieses Kapitel zeigt die Einrichtung und den Alltag. Das durchgehende Beispiel
ist eine Film-Bibliothek „Filme DE“ mit dem Film „Der Musterfall“ und eine
Serien-Bibliothek mit der Serie „Die Musterdetektive“.

> **BETA:** Alle Menüpunkte unter **Bibliothek** tragen das Kennzeichen
> **Beta** („funktioniert, noch nicht voll erprobt“). Prüfe neue Einstellungen
> zuerst mit wenigen Titeln.

Filme und Folgen einer Playlist werden von selbst Titel der Bibliothek. Die
wenigen, bei denen das nicht geht, stehen im Kapitel
[VOD & eigene Kanäle](./vod-und-eigene-kanaele.md).

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **Bibliothek** | Filme **oder** Serien in einer Sprache, z. B. „Filme DE“. Ihre Titel sind Links (URLs), auch zu Dateien auf deinen Stream-Servern. |
| **Link** | Die Adresse, von der ein Titel gespielt wird, meist bei deinem Provider. Ein Titel kann mehrere Links und Dateien haben. |
| **Anfrage** | Ein Titelwunsch von einer Line oder einem Reseller, den du genehmigst oder ablehnst. |
| **TMDB** | The Movie Database: liefert Titel, Poster, Beschreibungen und Folgenlisten. |

Die Kurzform:

> **Deine Datei oder eine Playlist → Bibliothek → Stream-Server → Apps.**

---

## 2. Was du brauchst

Die Bibliothek baut auf drei Teilen auf. Die Seite **Bibliothek › VOD OS**
prüft sie für dich (Abschnitt 3). In dieser Reihenfolge richtest du sie ein:

| Schritt | Wo | Wofür |
|---|---|---|
| 1. TMDB-Key | **Einstellungen › Integrationen** (Kapitel [Einstellungen](./einstellungen.md)) | Poster und Beschreibungen |
| 2. Stream-Server | **Überwachung › Server** (Kapitel [Server](./server.md)) und die Karte **Dateien auf den Stream-Servern** auf der Seite **Bibliotheken** (Abschnitt 4.6) | Auslieferung der Titel, Speicherplatz für eigene Dateien |
| 3. Bibliothek | **Bibliothek › Bibliotheken** (Abschnitt 4) | Welche Titel zu welcher Bibliothek gehören, Kategorien in den Apps |

---

## 3. VOD OS: die Übersicht

**Bibliothek › VOD OS** zeigt Filme und Serien zusammen: ob alles eingerichtet
ist, was die Bibliotheken enthalten und was besser ginge. Die Seite lädt sich
alle 30 Sekunden neu.

### 3.1 Die Einrichtungs-Checkliste

Oben steht **Alles ist eingerichtet** oder **{n} Punkte brauchen
Aufmerksamkeit**. Darunter steht eine Kachel pro Teil. Bei einem Problem führt
**Einrichten** zur passenden Seite.

| Kachel | Rot, wenn … | Gelb, wenn … |
|---|---|---|
| **Metadaten (TMDB)** | kein TMDB-Key gespeichert ist | – |
| **Bibliotheken** | es noch keine Bibliothek gibt | – |
| **Server für eigene Dateien** | – | ein Server gerade keine Dateien annimmt (er wird genannt) |
| **Speicherplatz** | eine Platte keinen Platz für neue Dateien hat | eine Platte nur noch wenig Platz hat |

Links aus Playlists brauchen keinen Server, der Dateien aufbewahrt: Ohne einen
solchen steht dort „Kein verbundener Stream-Server bewahrt Dateien auf. Titel aus
einer Playlist spielen auch ohne.“, und **Speicherplatz** fehlt.

### 3.2 Zahlen und Vorschläge

Die Kacheln darunter zählen **Filme**, **Serien**, **Folgen**, die **Größe**
und die offenen **Anfragen**. Ein Klick öffnet die passende Seite. Dazu kommen
ein Diagramm **In den letzten 30 Tagen hinzugefügt** und die Verteilung nach
**Qualität**.

Die Karte **Vorschläge** sagt, was besser ginge, z. B.:

- Titel sind nicht mit TMDB zugeordnet,
- der Provider führt einen Film oder Folgen einer Serie nicht mehr
  (Abschnitt 5.4),
- ein Film oder eine Folge hat eine fehlerhafte Datei (Abschnitt 4.6),
- Titel spielen nicht, weil ihr Provider ausgeschaltet ist,
- Filme haben mehr als eine Datei auf deinen Servern,
- eine Platte ist fast voll.

Jeder Vorschlag hat **Öffnen**.

---

## 4. Bibliotheken

**Bibliothek › Bibliotheken** zeigt pro Bibliothek eine
Karte mit Anzahl der Titel und Links. Unten steht die Karte **Dateien auf den
Stream-Servern** (Abschnitt 4.6).

### 4.1 Eine Bibliothek anlegen

Das Beispiel: die Film-Bibliothek „Filme DE“.

1. Klicke auf **Bibliothek hinzufügen**.
2. **Name**: „Filme DE“.
3. **Typ**: **Filme** oder **Serien**. Der Typ lässt sich später nicht ändern.
   Für Filme und Serien brauchst du also zwei Bibliotheken.
4. **Sprache der Metadaten**: In dieser Sprache holt das Panel Titel und
   Beschreibungen von TMDB. Vorgabe ist Deutsch.
   Eine Film- oder Serienkategorie kann ihre eigene **Inhaltssprache** haben
   (Kapitel [Bouquets und Kategorien](./bouquets-und-kategorien.md)); ihre Titel
   kommen dann in dieser Sprache.
5. **Präfix**: steht vor den Kategorien in den Apps, z. B. DE → „DE | Action“.
   Er folgt der Sprache, du kannst ihn ändern.
6. **Bouquets**: Lines mit einem dieser Bouquets sehen die Bibliothek
   (Abschnitt 4.3).
7. Die Einstellungen zu den Kategorien (Abschnitt 4.4) kannst du erst einmal so
   lassen.
8. **Aktiviert** lassen und speichern.

Jede neue Bibliothek ist eine Bibliothek aus Links (URLs).

### 4.2 Woher die Titel kommen und von wo sie spielen

Die Titel einer Bibliothek kommen aus einem Playlist-Import, einem Umzug aus
einem anderen Panel, der API oder den Dateien, die auf den Stream-Servern
importiert wurden (Abschnitt 4.6).

**Von wo ein Link spielt**, legst du pro Titel fest, nicht pro Bibliothek:

- Ein Film oder eine Folge spielt von den Stream-Servern, die dafür gewählt sind.
  Du wählst sie im Import (Kapitel
  [M3U-Import & Provider](./import-und-provider.md)), auf der Seite des Titels
  oder für viele Titel auf einmal (Abschnitte 5.2 und 5.3).
- Ist kein Server gewählt, spielt der Titel von Main.
- Kann keiner der gewählten Server einen Zuschauer aufnehmen, reicht Main den
  Titel weiter.

Der gewählte Server baut die Verbindung zum Provider auf. Lässt der Provider nur
bestimmte IP-Adressen zu, muss die Adresse dieses Servers dazugehören.
User-Agent, Referer und der Proxy des Providers gelten auch dort. Der Player
sieht nur eine Adresse deines Panels oder deines Servers, nie die des Providers.

**Das Verbindungslimit des Providers** gilt für Filme und Folgen zusammen mit den
Kanälen, wenn der Provider ein Limit hat und **Verbindungslimit durchsetzen** an
ist. Jeder Zuschauer eines Titels belegt eine Verbindung. Ist keine frei, bekommt
er einen Fehler. Beim Spulen bleibt die Verbindung bestehen. Etwa 10 Sekunden
nachdem der Player aufhört zu lesen, ist sie wieder frei: Ein pausierter Film
gibt seinen Platz also ab und braucht zum Weiterspielen eine freie Verbindung.

**Eigene Dateien** spielen von dem Server, der sie hat, oder von einem mit
VOD-Cache (Abschnitt 4.6).

**Wie schnell ein Titel gesendet wird**, legst du für das ganze Panel unter
**Einstellungen › Streaming › Auslieferungstempo von Filmen und Folgen** fest
(Kapitel [Einstellungen](./einstellungen.md), Abschnitt 6.1). Es steht auf **So
schnell, wie der Player liest**, bis du es änderst: Ein Player, der eine ganze
Datei anfordert, bekommt sie so schnell, wie das Netz es hergibt. Mit einem
Vielfachen der Bitrate füllt ein Programm, das ganze Dateien herunterlädt, nicht
mehr die Netzwerkleitung deiner Server, und das Kopieren der Bibliothek kostet
für jeden Film einen Teil seiner Laufzeit. Ein Zuschauer merkt nichts:

- Die ersten drei Minuten eines Films gehen sofort raus: Er startet, und der
  Player füllt seinen Puffer wie bisher. Nach einer Pause bekommt der Player
  wieder bis zu drei Minuten auf einmal.
- Danach kommt der Film mit dem gewählten Vielfachen seiner eigenen Bitrate. Ein
  Player, der abspielt, liest weniger, auch mit doppelter Geschwindigkeit. Einen
  Zwei-Stunden-Film ganz abzuholen dauert bei **5 × Bitrate** etwa 24 Minuten.
- Jede neue Anfrage des Players startet sofort, und ein Sprung bekommt 6 Sekunden
  Film auf einmal, sechzigmal hintereinander und danach einmal pro Sekunde. Durch
  einen Film zu springen ist so schnell wie bisher.
- Kurze Antworten werden nie gebremst: der Index am Ende einer Datei, Playlists,
  Untertitel und Bilder.
- Das Tempo gehört zum Zuschauer eines Titels, das ist die Line an ihrer Adresse
  (bei IPv6 ihr /64-Netz). Ein Player, der mehrere Verbindungen öffnet oder den
  Titel noch einmal anfordert, bekommt nicht mehr. Zwei Zuschauer einer Line an
  derselben Adresse, die denselben Film sehen, bekommen zusammen das doppelte
  Tempo.

**Welche Titel gebremst werden.** Nur eine Datei, deren Bitrate das Panel sicher
kennt: eine in deine Bibliothek importierte Datei (Watch Folder, Adresse oder
Upload, Abschnitt 4.6), deren Länge der Stream-Server gemessen hat. Nicht
gebremst werden, egal was du einstellst:

- Titel, die von einem Provider durchgereicht werden. Ihre Länge stammt vom
  Provider oder aus Metadaten und kann weit von der der Datei abweichen, und ein
  Film, der nach einer falschen Länge gesendet wird, würde stocken;
- eine Datei, deren Größe und Länge weniger als 1 Mbit/s oder mehr als
  150 Mbit/s ergeben;
- die Fassung einer Datei für ältere Player und die HLS-Form einer Datei, die
  eine solche Fassung hat;
- die Vorschau im Panel, Lines der Art Restream und Kopien von Dateien zwischen
  deinen Stream-Servern.

Ein Stream-Server mit älterem Agenten sendet so schnell, wie der Player liest,
bis du ihn aktualisierst (Kapitel [Server](./server.md)).

> **Hinweis:** Ein Film mit Minuten weit über dem Dreifachen seiner
> durchschnittlichen Bitrate könnte bei **3 × Bitrate** warten, sobald die drei
> Minuten Reserve verbraucht sind. Stockt ein eigener Film mit der Einstellung
> und läuft ohne sie, wähle ein höheres Vielfaches.

Eine Line, die weit mehr aus der Bibliothek abholt, als sie ansehen kann, steht
im **Restream-Verdacht** (Kapitel
[Vorfälle & Restream](./vorfaelle-und-restream.md), Abschnitt 3.1).

### 4.3 Welche Lines eine Bibliothek sehen

Es gilt dieselbe Regel wie bei Kanälen (Kapitel
[Bouquets & Kategorien](./bouquets-und-kategorien.md)):

- Eine Line **ohne** Bouquets sieht alle aktiven Bibliotheken.
- Eine Line **mit** Bouquets sieht nur die Bibliotheken in diesen Bouquets.

Steht eine Bibliothek in keinem Bouquet, warnt die Karte: „In keinem Bouquet:
Lines mit Bouquets sehen diese Bibliothek nicht – nur Lines ohne Bouquets.“ Mit
**Bouquet dafür anlegen** oder **Einem Bouquet hinzufügen** behebst du das.

**Aktiviert** aus blendet die Bibliothek in allen Apps aus.

### 4.4 Kategorien in den Apps

Unter **Kategorien in den Apps** legst du fest, wie die Apps die Titel ordnen.
Die fertigen Vorlagen:

| Vorlage | Ergebnis |
|---|---|
| **Streaming-Stil** (Vorgabe) | Genres und Reihen oben, wie bei Streamingdiensten |
| **Einfache Genres** | nur Genres |
| **Nach Jahr** | Kategorien nach Jahresbereichen |
| **Eine Liste** | eine einzige Kategorie mit allen Titeln |

Oder du stellst es selbst ein: **Nach Genre**, **Nach Jahr**, **Genre + Jahr**
oder **Eine Liste**, dazu **Genres pro Titel**, **Kleinstes Genre** (kleinere
Genres bekommen keine eigene Kategorie) und **Jahresbereiche**. Unter **Reihen
oben (ein Titel kann in mehreren sein)** schaltest du zusätzliche Kategorien
ein: **Neu hinzugefügt** (letzte 14 Tage), **Neu in diesem Jahr**,
**Bestbewertet** (TMDB-Wertung ab 7,5), **4K UHD**, **Familie & Kinder**,
**Dokumentationen** und **Klassiker**.

Das Panel legt diese Kategorien selbst an und hält sie aktuell. Löschen kannst
du sie nicht. Wie das Ergebnis in den Apps aussieht, zeigt **So zeigen es die
Player** (Abschnitt 7).

### 4.5 Bibliothek löschen

Titel und Dateiindex verschwinden aus dem Panel. Die Dateien auf den Servern bleiben.

### 4.6 Dateien auf den Stream-Servern

Die Karte **Dateien auf den Stream-Servern** unten auf der Seite
**Bibliotheken**: „Auf den Stream-Servern importierte Dateien. Eine Datei wird
ein Titel ihrer Bibliothek, sobald sie fertig ist; vorher sehen Player nichts.“
Sie erscheint nur, solange die Stream-Engine 2.0 auf deinem Panel läuft
(Kapitel [Server](./server.md)).

#### Wie es funktioniert

- Jede Datei hat einen **Heimserver**: den Server mit VOD-Bibliothek, der sie
  importiert und aufbewahrt. Jeder Server bekommt seine Bibliothek bei der
  Installation oder beim nächsten Agent-Update, auf der Festplatte mit dem
  meisten freien Platz.
- Beim Import wird die Datei geprüft und, wenn nötig, einmal umgewandelt: Am
  Ende ist sie eine MP4-Datei. Video in H.264 oder HEVC und Ton in AAC, MP3,
  AC-3 oder E-AC-3 bleiben unverändert; alles andere wird einmal umgewandelt
  (Video zu H.264, Ton zu AAC). Die Auflösung bleibt.
- Ist sie fertig, kommt sie auf einen **Spiegel**, einen zweiten Server, und
  wird ein Titel ihrer Bibliothek. Ihre Angaben kommen von TMDB.
- Zuschauer spielen den Film von einem Stream-Server; andere Server holen ihn
  beim ersten Abruf vom Heimserver oder Spiegel und behalten eine Kopie.

Oben auf der Karte steht „Heimserver: {homes}. Caches: {caches}.“ mit dem
freien Platz jedes Heimservers. Hinweise erscheinen, wenn etwas fehlt, z. B.:

- „{server} hat noch keine VOD-Bibliothek. Er bekommt sie mit dem nächsten
  Agent-Update.“
- „Die VOD-Disk von {server} ist fast voll ({free} frei). Neue Dateien gehen auf
  Server mit mehr Platz.“
- „Die Disk der Bibliothek auf {server} ist nicht da. …“ (Abschnitt „Die Disk
  ist nicht da“ weiter unten)
- „Importe auf {server} warten: Die Disk ist so voll, dass Catch-up-Aufnahmen
  gelöscht werden, …“: Aufnahmen und Filme teilen sich eine Disk. Ein Import
  würde weiteres Catch-up kosten, darum gehen Importe und Downloads erst weiter,
  wenn wieder Platz ist. Neue Dateien gehen auf einen anderen Server mit Platz.
- „Auf {server} fehlt FFmpeg, daher warten seine Importe. Ein Agent-Update
  installiert es.“
- „Noch keine Bibliothek mit der Quelle „URLs“. Leg unter Bibliotheken
  eine an: Die Titel kommen dorthin.“

#### Eine Datei importieren

1. **Datei importieren**.
2. **Bibliothek**: eine Bibliothek mit der Quelle „URLs“ für Filme oder
   Serien. Seriendateien brauchen Staffel und Folge im Namen, z. B.
   `Muster Serie S01E02.mkv`. `Muster Serie E02.mkv` ist Staffel 1. Eine Datei
   mit zwei Folgen (`Muster Serie S01E01E02.mkv`) spielt bei beiden. Mit
   `{tmdb-12345}` im Namen nimmt das Panel genau diesen Titel aus TMDB, bei
   Filmen und Serien. `{imdb-tt1234567}` und bei Serien `{tvdb-12345}` wirken
   genauso: Das Panel fragt TMDB, welcher Titel diese IMDb- oder TVDB-Nummer
   hat, und sucht nur dann nach dem Namen, wenn TMDB keinen kennt. Bei IMDb oder
   TVDB selbst wird nichts abgefragt.
   Eine Serie, deren Dateien über alle Staffeln durchnummeriert sind
   (`Muster Serie E137.mkv` oder `Muster Serie S01E137.mkv`), wird als Staffel 1
   mit diesen Nummern gespeichert. Führt TMDB die Serie in mehreren Staffeln
   und ist eine Nummer höher, als seine Staffel 1 reicht, bekommt jede Folge
   die Details der Folge, die TMDB an dieser Stelle hat: nach der absoluten
   Reihenfolge der Serie, wo TMDB eine hat, sonst nach seinen Staffeln in der
   Reihenfolge der Ausstrahlung, ohne Specials. Die Folgen behalten in den Apps
   ihre Nummern. Eine Serie, die du selbst in Staffeln führst, wird nicht
   angefasst.
3. **Heimserver**: **Automatisch** (der Server mit VOD-Bibliothek und dem
   meisten freien Platz) oder ein bestimmter Server.
4. **Quelle**:
   - **Von einer URL**: http oder https; der Heimserver lädt die Datei.
   - **Eine Datei auf dem Server (Watch Folder)**: ein absoluter Pfad in
     einem der Watch Folder des Servers. Die Installation und jedes
     Agent-Update legen auf jedem Server zwei an, neben seiner Bibliothek:
     `…/watch/movies` für Filme und `…/watch/series` für Serien, also
     `/var/lib/iptvos/agent/vod/watch/movies` oder
     `<Festplatte>/iptvos-vod/watch/movies`, wenn die Bibliothek auf einer
     anderen Festplatte liegt.
   - **Von diesem Computer hochladen**: Die Datei geht zuerst an das Panel,
     der Heimserver holt sie dort ab; die Kopie des Panels wird danach
     gelöscht. Das Feld nennt die Grenze: „Bis {limit} pro Datei.“
5. **Importieren**. Es erscheint „Import eingereiht.“

Eine Datei, die größer ist als die Grenze, oder für die auf dem Heimserver
(etwa das Doppelte der Datei) oder beim Hochladen auf dem Panel kein Platz ist,
lehnt das Panel ab, bevor sie gesendet wird, und sagt warum.

#### Die Liste

| Spalte | Inhalt |
|---|---|
| **Titel** | Titel oder Dateiname, darunter woher sie kommt: **von einer URL**, **vom Server**, **hochgeladen**, **Watch Folder** oder **aus einer Aufnahme** |
| **Status** | Siehe unten; darunter der Schritt („Schritt: …“) oder der Fehler |
| **Server** | Der Heimserver, „Weg, zuletzt gesehen {time}“, wenn er nicht erreichbar ist, und „Spiegel: {names}“ |
| **Größe**, **Hinzugefügt** | |

| Status | Bedeutung |
|---|---|
| **In der Warteschlange** | Wartet auf den Import oder wird gerade heruntergeladen. |
| **Wird importiert** | Der Heimserver prüft und bereitet die Datei vor. |
| **Fertig** | Spielbar und ein Titel ihrer Bibliothek. |
| **Datei fehlerhaft** | Die Datei ist als Titel da, aber etwas stimmt nicht mit ihr (siehe „Fehlerhafte Dateien“). |
| **Fehlgeschlagen** | Der Grund steht darunter, z. B. „Die Datei ist größer als die Grenze für Importe.“ oder „Der Server hat keinen Platz für diese Datei.“ |
| **Duplikat** | Dieselbe Datei gibt es schon; sie wird nicht noch einmal importiert. |
| **Wird verschoben** | Die Datei zieht auf einen anderen Server um (siehe „Auf einen anderen Server verschieben“). |
| **Wird gelöscht** | Die Datei wird auf ihrem Heimserver gelöscht. |

Das Menü **Dateiaktionen**:

- **Erneut importieren** (bei **Fehlgeschlagen**),
- **Datei ersetzen** (siehe „Fehlerhafte Dateien“),
- **Auf einen anderen Server verschieben…** und **Verschieben stoppen**
  (siehe „Auf einen anderen Server verschieben“),
- **Löschen…**: „Der Titel verlässt seine Bibliothek, und die Datei wird auf
  ihrem Heimserver gelöscht (ist der Server weg, sobald er zurück ist).“ Eine
  gelöschte Datei nimmt das Panel nicht noch einmal auf.

#### Fehlerhafte Dateien

Ein Film auf deinen eigenen Servern hat keine zweite Quelle. Deshalb prüft jeder
Heimserver seine Dateien von selbst, und das Panel sagt dir, wenn eine fehlerhaft
ist:

- jede Stunde: ist die Datei da und so groß wie vorher,
- einmal pro Woche: ist ihr Inhalt noch der importierte (Anfang und Ende),
- einmal nach dem Import: kurze Stücke aus der ganzen Datei werden dekodiert.

Eine Datei, die ein Zuschauer nicht bekommen konnte, wird sofort geprüft. Die
Prüfung löscht nie etwas und hält keinen Titel vom Spielen ab.

| Anzeige | Was tun |
|---|---|
| „Die Datei liegt nicht mehr auf der Disk des Servers.“ | Ersetzen oder löschen. |
| „Der Server kann die Datei nicht lesen. Womöglich ist seine Disk defekt.“ | Sieh zuerst nach der Festplatte des Servers, dann ersetze die Datei. |
| „Die Datei ist nicht mehr die importierte: Ihr Inhalt hat sich geändert.“ | Ersetzen. |
| „Die Datei endet zu früh: Sie spielt {got} von {want}.“ | Vermutlich war der Download unvollständig. Lade sie neu aus ihrer Quelle und ersetze sie. |
| „Die Datei enthält kein Bild.“ | Ersetzen. |
| „Teile der Datei sind beschädigt: Bild oder Ton können stocken oder zerfallen.“ | Ersetzen. |

Du siehst das auf der Seite des Titels, auf dem Poster und in der Liste der
Dateien. Der Reiter **Datei fehlerhaft** unter **Filme** und **Serien** zeigt
alle, VOD OS zählt sie, und ein Server mit fehlerhaften Dateien löst einen Vorfall
aus.

Auf der Seite des Titels hat die Datei diese Aktionen:

- **Datei ersetzen**: Wähle eine URL, eine Datei auf dem Server oder einen Upload
  wie bei einem Import. „Die neue Datei wird zuerst importiert. Sobald sie bereit
  ist, übernimmt sie den Titel, und die alte Datei wird gelöscht. Poster,
  Kategorien, Favoriten und die Stelle, an der Zuschauer aufgehört haben,
  bleiben.“ Der Name der neuen Datei spielt keine Rolle.
  Bevor sie übernimmt, prüft der Server auch die neue Datei. Stimmt etwas nicht
  mit ihr, bleibt die alte: **Neue Datei löschen** und eine andere importieren,
  oder sie mit **Neue Datei verwenden** trotzdem nehmen.
- **Datei löschen**: Ein Film oder eine Folge ohne weitere Datei verlässt die
  Bibliothek.
- **Erneut prüfen**: Der Heimserver prüft die Datei sofort, z. B. nachdem du die
  richtige Datei zurückgelegt hast.

Für viele Titel auf einmal markierst du sie im Reiter **Datei fehlerhaft**
(Abschnitt 5.3).

**Erneut prüfen** und **Datei löschen** brauchen die Berechtigung für **Filme &
Serien**. **Datei ersetzen** ist ein Import und braucht die Berechtigung für die
Server.

Beim Dekodieren werden Stichproben geprüft. Ein Schaden zwischen zwei Stichproben
fällt nicht auf. Ob eine Datei kürzer ist, als ihre Quelle angab, entscheiden Bild
und Ton; Untertitel, die länger laufen, zählen nicht. Die Server prüfen ihre
Dateien nach ihrem nächsten Agent-Update.

#### Die Disk ist nicht da

Jede Bibliothek hat eine kleine versteckte Datei, `.iptvos-library`, an der ihr
Server die Disk erkennt. Ist eine Disk nicht eingehängt, z. B. nach einem
Neustart, sieht der Server, dass die Bibliothek fehlt. Bis die Disk zurück ist:

- werden ihre Dateien nicht als fehlerhaft markiert,
- wird dort nichts importiert und nichts gelöscht; laufende Importe warten,
- nennt die Karte den Server.

Was tun: Häng die Disk wieder ein. Innerhalb einer Minute merkt der Server das,
macht mit seinen Importen weiter und prüft die vorher markierten Dateien. Nennt die
Karte den Server nach ein paar Minuten noch immer, starte seinen Agent neu:
`systemctl restart iptvos-agent`.

Bibliothek umgezogen oder wiederhergestellt? Kopiere den ganzen Ordner samt der
versteckten Datei. Ohne sie nimmt der Server den Ordner trotzdem als seine
Bibliothek, wenn die meisten Dateien da sind.

Ist die Disk verloren und soll die Bibliothek leer neu beginnen? Führ das auf dem
Server aus, mit dem Ordner der Bibliothek (`<disk>/iptvos-vod/library` oder
`/var/lib/iptvos/agent/vod/library`):

```bash
mkdir -p <disk>/iptvos-vod/library
touch <disk>/iptvos-vod/library/.iptvos-library
chown -R iptvos: <disk>/iptvos-vod
```

Eine leere Datei mit diesem Namen heißt: Das ist jetzt die Bibliothek. Die
verlorenen Dateien werden dann als fehlerhaft markiert, und du kannst sie löschen
oder ersetzen. Lagen auch die eigenen Daten des Agenten (`state`, neben der
Bibliothek) auf der verlorenen Platte, kennt der Server die Dateien nicht mehr:
Dann werden sie nicht markiert. Lösche diese Titel und importiere sie neu.

#### Einstellungen

**Einstellungen** öffnet zwei Felder:

| Feld | Wirkung |
|---|---|
| **Größte Datei (GB)** | „Größere Dateien werden abgelehnt, bevor sie gesendet werden. Standard: 100 GB.“ Gilt für Uploads und für Dateien, die die Server herunterladen. |
| **Dateien eines abwesenden Servers verschieben (Tage)** | Ist ein Heimserver so viele Tage weg, bekommt jede seiner Dateien einen neuen Heimserver, kopiert von ihrem Spiegel. Die Dateien eines entfernten Servers ziehen sofort um. 0: nie von selbst. Standard: 3. |

#### Auf einen anderen Server verschieben

„Nutze das, wenn der Server der Datei endgültig weg ist oder sie nicht mehr
behalten soll.“

1. **Dateiaktionen › Auf einen anderen Server verschieben…**
2. **Neuer Server**: **Automatisch** (ein Spiegel der Datei, wenn er sie
   übernehmen kann, sonst der Server mit dem meisten freien Platz) oder ein
   Server.
3. **Verschieben**.

Der neue Server kopiert die Datei von einem Server, der sie hat, mit ihren
Untertiteln, und wird ihr Heimserver. Zuschauer schauen währenddessen weiter.
Unter dem Status steht der Schritt, z. B. „Nach {server}: Datei wird kopiert“.
Die alte Kopie wird gelöscht, sobald ihr Server wieder da ist. Nach mehreren
fehlgeschlagenen Kopien gibt das Panel auf: „Das Verschieben wurde nach
mehreren fehlgeschlagenen Kopien aufgegeben. Mit Verschieben erneut versuchen.“

#### Ältere Geräte: der VOD-Modus einer Line

Ältere Set-Top-Boxen spielen HEVC oder manchen Ton nicht. Jede Line hat dafür
im Line-Formular das Feld **Filme und Serien auf den Stream-Servern** (nur für
das Team):

| Wert | Wirkung |
|---|---|
| **Automatisch** (Vorgabe) | MAG-Lines bekommen die Kopie für ältere Geräte, alle anderen die Datei, wie sie ist. |
| **Die Datei, wie sie ist** | Das Gerät spielt die Originaldatei. |
| **Eine Kopie für ältere Geräte** | Eine Datei, die ältere Geräte nicht abspielen, wird beim ersten Abruf einmal in eine Kopie mit H.264 und Stereoton umgewandelt. Bis sie fertig ist, erfährt das Gerät, dass sie vorbereitet wird. |

#### Untertitel

Der Import liest Textuntertitel einer Datei als WebVTT aus und bietet sie
Playern, die einen Film als HLS (`.m3u8`) abrufen, als Untertitelspuren an.
Bildbasierte Untertitel werden übersprungen. Die Installation und jedes
Agent-Update schalten das ein, zusammen mit der HLS-Fassung jedes Films und
einem Posterbild; ein Server, in dessen Agent-Konfiguration sie bewusst
ausgeschaltet sind, behält das. Beim Verschieben (siehe „Auf einen anderen
Server verschieben“) ziehen vorhandene Untertitel mit.

Untertiteldateien, die auf dem Server neben einem Film oder einer Folge liegen,
werden ebenfalls übernommen, `.srt` und `.vtt`:

| Datei | Wird zu |
| --- | --- |
| `Film.srt` | Untertitel ohne Sprachangabe |
| `Film.de.srt`, `Film.ger.srt`, `Film.deutsch.srt` | Deutsche Untertitel |
| `Film.de.forced.srt` | Deutsche Untertitel nur für fremdsprachige Stellen |
| `Subs/German.srt` | Deutsche Untertitel, wenn der Film das einzige Video in seinem Ordner ist |

Der Name davor muss der des Videos sein. Die Dateien müssen da sein, **wenn das
Video importiert wird**: Kopiere sie vorher oder zusammen mit ihm. Eine später
hinzugefügte wird nicht übernommen. Am besten ist UTF-8; eine ältere Datei in
einer anderen Kodierung wird nach der Sprache in ihrem Namen umgewandelt.
Dateien über 2 MB, solche ohne lesbare Zeiten und mehr als 32 je Film bleiben
weg; der Film wird trotzdem importiert.

Untertitel lassen sich einem Titel auch **nach** dem Import hinzufügen, per
Upload oder von OpenSubtitles: Abschnitt 5.2, „Untertitel“.

### 4.7 Watch Folder

Ein **Watch Folder** ist ein Verzeichnis auf einem Stream-Server, das der
Server nach neuen Filmen und Serien durchsucht. Was du hineinkopierst, wird von
selbst ein Titel einer Bibliothek. Die Karte **Watch Folder** steht unten auf
der Seite **Bibliotheken**, unter **Dateien auf den Stream-Servern**:
„Verzeichnisse auf den Stream-Servern, die nach neuen Filmen und Serien
durchsucht werden. Ein Server liest sie nur; einen Ordner hier zu entfernen
löscht keine Datei und keinen Titel.“

Ein Server liest einen Watch Folder nur. Er schreibt, verschiebt und löscht
dort nie etwas: Der Import legt seine eigene Kopie in der Bibliothek des
Servers an.

#### Einen Ordner hinzufügen

1. **Watch Folder hinzufügen**.
2. **Stream-Server**: „Server, die verbunden sind und eine VOD-Bibliothek
   haben.“
3. **Pfad**: „Ein Verzeichnis unter einem der auf diesem Server erlaubten
   Verzeichnisse (watch_roots in seiner Konfigurationsdatei). Wähle es unten
   aus oder tippe es ein.“ Die Liste unter dem Feld zeigt die erlaubten
   Verzeichnisse des Servers und, einen Klick weiter, die Verzeichnisse darin.
   Sie zeigt nur Namen von Verzeichnissen, nie Dateien, und höchstens 200 je
   Verzeichnis.
4. **Enthält**: **Filme** oder **Serien**. Seriendateien brauchen Staffel und
   Folge im Namen (`Sample Show S01E02.mkv`), wie bei jedem Import.
5. **Bibliothek**: „Neue Titel aus diesem Ordner kommen in diese Bibliothek.“
   Eine Bibliothek mit der Quelle „URLs“ derselben Art.
6. **Kategorien** (optional): „Neue Titel kommen zusätzlich in diese eigenen
   Kategorien. Die erste ist ihre primäre Kategorie.“ Wähle eine oder mehrere;
   **Als primär festlegen** an einer gewählten setzt sie an die erste Stelle.
   Eine Datei, die zu einem Titel gehört, den du schon in eine Kategorie gelegt
   hast, lässt diesen Titel, wo er ist.
7. **Bouquets** (optional, nur mit Kategorie): „Die Kategorien bleiben in diesen
   Bouquets, damit Lines mit ihnen die neuen Titel sehen.“ Ein Bouquet enthält
   Kategorien, keine einzelnen Titel; deshalb braucht das Feld eine Kategorie.
8. **Inhaltssprache** (optional): „Die Sprache neuer Titel: Ihre Details werden
   in ihr geladen, und ein Titel, den es in einer anderen Sprache gibt, bekommt
   eine Version in dieser.“ Ohne sie gilt die Sprache der Bibliothek. Ein Ordner
   mit den deutschen und einer mit den englischen Dateien derselben Filme
   ergeben so einen Film in zwei Versionen (Abschnitt 5.5).
9. **Watch Folder hinzufügen**. Der Server prüft den Pfad selbst und durchsucht
   den Ordner sofort.

Ein Server nimmt bis zu 200 Watch Folder an. Server, Pfad und Art eines Ordners
lassen sich später nicht ändern: Entferne den Ordner und füge ihn neu hinzu. **Bearbeiten…** ändert Bibliothek,
Kategorie, Bouquets und Sprache. Sie gelten für Titel, die ab dann
hereinkommen; Titel, die schon in der Bibliothek sind, bleiben, wie sie sind.

#### Welche Verzeichnisse erlaubt sind

Das Panel nennt einem Server einen Pfad auf dessen Disk. Deshalb entscheidet
der Server selbst, was er annimmt, egal was das Panel schickt:

- nur Verzeichnisse unter einem seiner **erlaubten Verzeichnisse**. Sie werden
  auf dem Server gesetzt, in `/etc/iptvos/agent.json`, und lassen sich im Panel
  nicht setzen:

  ```json
  "vod": { "watch_roots": ["/srv/media", "/mnt/nas"] }
  ```

  Starte nach einer Änderung den Agent neu: `systemctl restart iptvos-agent`.
  Ohne `watch_roots` ist nur das Verzeichnis `watch` neben der Bibliothek
  erlaubt, die die Installation angelegt hat
  (`/var/lib/iptvos/agent/vod/watch` oder `<Disk>/iptvos-vod/watch`).
  `"watch_roots": []` erlaubt keines, und ein Server, dessen Konfiguration
  `"watch_folders": []` sagt, hat von sich aus auch keines. Für einen Pfad
  außerhalb der erlaubten Verzeichnisse gibt der Server immer dieselbe
  Antwort, ob dort etwas liegt oder nicht.
- kein `..` im Pfad und kein Link, der aus einem erlaubten Verzeichnis
  hinausführt. Auch ein Scan folgt in einem Ordner keinen Links.
- nichts in den Verzeichnissen des Systems (`/etc`, `/usr`, `/root`, `/boot`,
  `/var/log` und ähnliche) und nicht die eigene Bibliothek, der Cache, die
  Aufnahmen des Servers oder die eigenen Daten des Agents
  (`/var/lib/iptvos/agent`; das Verzeichnis `watch` darin ist erlaubt).
- kein Ordner in einem anderen Watch Folder, auch nicht unter einer anderen
  Schreibweise desselben Verzeichnisses.
- Groß- und Kleinschreibung zählen: `/srv/Media` ist nicht `/srv/media`.

Ein Ordner, den der Server nicht annimmt, steht als **Vom Server abgelehnt**
in der Liste, mit dem Grund; darin wird nichts gelesen. Der Agent läuft ohne
Zugriff auf `/home`, ein Verzeichnis dort kann also kein Watch Folder sein.

#### Die Liste

| Spalte | Inhalt |
|---|---|
| **Ordner** | Der Pfad, darunter Server, Art und Bibliothek, oder **Server-Konfiguration** bei einem Ordner aus der Konfigurationsdatei des Servers |
| **Status** | Siehe unten |
| **Letzter Scan** | Wann, und „{found} gefunden · {new} neu · {skipped} übersprungen“ |

| Status | Bedeutung |
|---|---|
| **Wird überwacht** | Der Server durchsucht den Ordner. |
| **Aus** | Hier ausgeschaltet: Der Server durchsucht ihn nicht. |
| **Wird gesendet…** | Der Server hat den Ordner noch nicht bestätigt. Dauert wenige Sekunden. |
| **Vom Server abgelehnt** | Der Server nimmt den Pfad nicht an; der Grund steht darunter. |
| **Letzter Scan fehlgeschlagen** | Der Ordner ließ sich nicht lesen; der Grund steht darunter, z. B. „Das Verzeichnis ist nicht da. Ist das Laufwerk eingehängt?“ |
| **Server nicht verbunden** | Der Server des Ordners ist weg. Er durchsucht weiter, was er zuletzt kannte, und das Panel übernimmt die Ergebnisse, sobald er zurück ist. |
| **Keine VOD-Bibliothek** | Der Server hat keine Bibliothek (Kapitel [Server](./server.md)). |
| **Diesen Stream-Server aktualisieren** | Sein Agent ist zu alt für Watch Folder im Panel: **Server → Agent aktualisieren**. Ordner aus seiner Konfigurationsdatei laufen weiter. |

Das Menü **Ordneraktionen** eines Ordners:

- **Jetzt scannen**: „Der Scan wurde gestartet.“ Das Ergebnis steht kurz darauf
  in der Liste.
- **Probelauf…**: „Was ein Scan jetzt importieren würde und unter welchem
  Titel. Importiert wird nichts.“ Nutze ihn, bevor du einen großen Ordner
  einschaltest, oder um zu sehen, wie das Panel deine Dateinamen liest. „Aus
  diesem Namen lässt sich kein Titel lesen“ markiert eine Seriendatei ohne
  Staffel und Folge.
- **Letztes Ergebnis…**: die Zahlen des letzten Scans und seine Dateien.
- **Bearbeiten…**, **Ausschalten** / **Einschalten**.
- **Entfernen…**: „Der Server durchsucht dieses Verzeichnis nicht mehr. Seine
  Dateien, die Dateien der Bibliothek und die Titel bleiben.“
- **Im Panel verwalten…** (nur Ordner aus der Konfiguration des Servers, siehe
  unten).

#### Das Ergebnis eines Scans

| Zeile | Bedeutung |
|---|---|
| **Gescannt**, **Dauer** | Wann der Scan endete und wie lange er dauerte |
| **Gefundene Videodateien** | Alle Videodateien im Ordner |
| **Neu, werden importiert** (Probelauf: **Würden importiert**) | Dateien, die dieser Scan genommen hat. Sie erscheinen in der Karte **Dateien auf den Stream-Servern**. |
| **Bereits importiert** | Dateien, die der Server kennt |
| **Wird noch geschrieben** | Die Datei hat sich geändert, seit der Server zuletzt hingesehen hat, oder ist ein unfertiger Download (`.part`, `.tmp`, `.crdownload`, `.!qb`). Sie wird genommen, sobald sie gleich bleibt. |
| **Nicht lesbar** | Der Server darf die Datei nicht lesen. Prüfe ihre Berechtigungen. |
| **Keine Videodatei** | Andere Dateien. Untertitel, Bilder und Info-Dateien neben einem Video werden nicht gezählt. |
| **Früher im Panel gelöscht** | Du hast diese Datei aus der Bibliothek gelöscht. Ein Watch Folder bringt sie nicht zurück, auch nicht unter einem anderen Namen: Der Server erkennt die Datei an ihrem Inhalt. Eine geänderte Datei gilt als neue. Willst du sie wieder haben, importiere sie selbst: **Datei importieren**, **Eine Datei auf dem Server (Watch Folder)**, Abschnitt 4.6. |
| **Duplikat einer Bibliotheksdatei** | Derselbe Inhalt ist schon in der Bibliothek. |
| **Import früher fehlgeschlagen** | Der Import dieser Datei ist gescheitert; **Erneut importieren** steht in der Karte **Dateien auf den Stream-Servern**. |
| **Ein Link, wird nicht verfolgt** | Ein Link auf eine Datei oder ein Verzeichnis. |
| **Vollständig, kommt im nächsten Durchgang** | Ein Scan nimmt höchstens 500 neue Dateien auf einmal. Der Rest folgt von selbst, jeweils zwei Sekunden später, und die Zahl sinkt. |

Unter den Zahlen führt das Ergebnis bis zu 200 Dateien mit Namen auf und was
aus jeder wurde: „Nur die ersten Dateien sind aufgeführt.“

#### Dateien, die noch kopiert werden, Netzlaufwerke, große Ordner

- Eine Datei wird erst genommen, wenn Größe und Zeit zwischen zweimal Hinsehen
  gleich geblieben sind. Ein regelmäßiger Scan vergleicht mit dem Scan davor;
  **Jetzt scannen** und der erste Scan eines Ordners, den du gerade
  hinzugefügt hast, sehen neue Dateien nach zehn Sekunden ein zweites Mal an.
  Eine Datei, in die so lange niemand geschrieben hat, wie die beiden Blicke
  auseinanderliegen, ist vollständig und wird beim ersten Hinsehen genommen.
  Eine Kopie, die länger stockt und dann weiterläuft, kann trotzdem zu früh
  genommen werden: Kopiere unter einem Namen, der auf `.part` endet, und
  benenne am Ende um, wie es die meisten Download-Programme tun.
- Der Import nimmt nur gewöhnliche Dateien. Einem Link oder einer Pipe, die
  nach dem Scan an die Stelle einer Datei gesetzt wird, folgt er nicht und
  liest sie nicht.
- Der Server wartet nicht auf Änderungsmeldungen des Dateisystems. Er sieht
  jeden Ordner alle fünf Minuten durch (`watch_interval` in der Konfiguration
  des Agents); Ordner auf NFS- oder SMB-Laufwerken funktionieren deshalb wie
  lokale.
- Ein Scan liest nur Namen, Größen und Zeiten. Eine Datei, die der Server
  kennt, wird nicht noch einmal geöffnet. Nach je 256 Einträgen ruht der Scan
  so lange, wie sie gedauert haben; er nutzt damit höchstens etwa die halbe
  Zeit einer Disk. Das Einreihen der neuen Dateien ruht genauso nach jeder
  Datei, und ein Durchgang reiht höchstens 500 ein; ein Ordner mit mehr läuft
  von selbst weiter. Die Importe selbst laufen nacheinander in der
  Import-Warteschlange des Servers, hinter den Zuschauern.

#### Wenn ein Laufwerk nicht eingehängt ist

Ein Ordner, der plötzlich weg oder leer ist, heißt meist: Sein Laufwerk ist
nicht eingehängt. Deiner Bibliothek passiert dann nichts:

- ein Watch Folder bringt nur Dateien herein. Kein Titel und keine Datei der
  Bibliothek wird entfernt oder als fehlend markiert, weil ihre Quelldatei weg
  ist;
- das Ergebnis sagt es: **Letzter Scan fehlgeschlagen** mit „Das Verzeichnis
  ist nicht da. Ist das Laufwerk eingehängt?“ oder, einen Tag lang, „Der Ordner war leer, obwohl
  er vorher Dateien hatte. Ist das Laufwerk eingehängt?“, beide mit „Deshalb
  wurde kein Titel und keine Bibliotheksdatei entfernt oder als fehlend
  markiert.“;
- sobald das Laufwerk zurück ist, macht der nächste Scan weiter. Dateien, die
  er kennt, werden nicht doppelt importiert.

Die Disk der Bibliothek selbst ist etwas anderes: siehe „Die Disk ist nicht
da“ in Abschnitt 4.6.

#### Ordner aus der Konfigurationsdatei des Servers

Ein Server kann Watch Folder in seiner Konfigurationsdatei haben
(`watch_folders` in `/etc/iptvos/agent.json`); die Installation gibt jedem
Server zwei, `…/watch/movies` und `…/watch/series`. Sie laufen genau wie
bisher weiter und stehen mit **Server-Konfiguration** in der Liste. Ihre
Dateien kommen in die erste Bibliothek ihrer Art. Du kannst sie scannen, einen
Probelauf machen und ihr Ergebnis ansehen, aber hier nicht ändern.

Um einen im Panel zu verwalten: **Im Panel verwalten…**, die Bibliothek wählen
und was seine Titel sonst bekommen, **Übernehmen**. „Ab jetzt gelten für ihn
die Einstellungen des Panels; bereits importierte Dateien werden nicht noch
einmal importiert. Entfernst du ihn später hier, gilt wieder die
Konfigurationsdatei.“ Auf dem Server muss nichts geändert werden. Um einen
Ordner aus der Konfiguration ganz stillzulegen, übernimm ihn und schalte ihn
aus, oder lösche ihn aus der Konfigurationsdatei.

Ein Server, der noch nicht aktualisiert ist, durchsucht seine Ordner aus der
Konfiguration weiter; das Panel zeigt **Diesen Stream-Server aktualisieren**
an Stelle der Funktionen.

---

## 5. Filme und Serien

**Bibliothek › Filme** und **Bibliothek › Serien** zeigen alle Titel deiner
Bibliotheken an einem Ort, egal woher sie kommen. Zwischen den Quellen wird
nichts verschoben: Ein Abzeichen an jedem Titel zeigt, woher er kommt. Es gibt
zwei:

| Abzeichen | Woher der Titel kommt |
|---|---|
| **Auf dem Server** (grün, mit Festplatte) | Dateien auf deinen Stream-Servern (Abschnitt 4.6). |
| **M3U** | Ein Link: aus einem Playlist-Import, dem XUI-Importer (Kapitel [Umzug von XUI](./umzug-von-xui.md)) oder einer Provider-Line (**Streams › Provider**). Mit der Maus über dem Abzeichen siehst du die genaue Quelle. |

Der Filter **Alle Quellen** hat dieselben zwei Möglichkeiten: **Auf dem Server** und **M3U**.

VOD-Streams werden von selbst Bibliothekstitel (Kapitel
[VOD und eigene Kanäle](./vod-und-eigene-kanaele.md), Abschnitt 2.4). Die wenigen,
die VOD-Streams bleiben, stehen und zählen hier ebenfalls; ein Klick öffnet die
Stream-Seite. Ihre eigene Liste mit den Sammelaktionen (Anbieter) öffnet
die Schaltfläche **VOD-Streams** oben auf **Bibliothek › Filme**.

**Metadaten (TMDB).** Jeder neue Titel bekommt Poster, Beschreibung und
Bewertung einmal von selbst von TMDB, egal ob er von den Stream-Servern, aus einer
Playlist, von einem Anbieter oder aus dem XUI-Importer kommt. Er kommt in der
Inhaltssprache der Kategorie, sonst in der der Bibliothek. Was TMDB nicht hat,
z. B. ein Poster, bleibt, wie die Playlist es geliefert hat. Spätere Abrufe
startest du selbst. Die Schaltfläche **TMDB** oben bietet **Fehlende Metadaten
holen** (Titel ohne Treffer, Poster oder Beschreibung) und **Alle Metadaten neu
holen**. Solange Titel warten, zeigt eine Zeile, wie viele übrig sind und wie
schnell sie geholt werden; **Anhalten** beendet den Abruf (neue Titel bekommen
ihre trotzdem). Das Tempo (Vorgabe 10 Anfragen pro Sekunde) und eine optionale
Erneuerung alle N Tage stellst du auf der TMDB-Karte unter **Einstellungen ›
Integrationen** ein.

### 5.1 Die Liste

- Die Ansicht wechselst du zwischen **Poster** und **Tabelle**.
- Die Reiter filtern nach Zustand: **Alle**, **Datei fehlerhaft**
  (Abschnitt 4.6), **Nicht mehr gelistet** (Abschnitt
  5.4) und **Nicht zugeordnet**. Bei Serien zusätzlich **Ohne Dateien**.
- Dazu kommen die Suche, Filter nach Quelle (mit der Zahl der Titel je
  Quelle), Bibliothek und Qualität und die Sortierung. **Unbekannte Qualität**
  findet Links, deren Name sie nicht nennt.
- VOD-Streams haben keine Bibliothek: Sie erscheinen nur unter **Alle**
  Bibliotheken. Für die Sammelaktionen aus Abschnitt 5.3 lassen sie sich nicht
  markieren.

Ein Poster zeigt, wie viele gerade schauen und ob es offene Anfragen gibt. In
der Tabelle siehst du auch die Kategorien, die Bouquets und die Server, von
denen ein Titel spielt. **Kein Bouquet** heißt:
Nur Lines ohne Bouquets sehen den Titel.

Ohne Titel bietet die Seite **M3U importieren** und **Bibliotheken** an: Fehlt
eine Bibliothek, legt der Import sie an.

**Vom Provider auswählen.** Um einen einzelnen Film oder eine einzelne Serie
hinzuzufügen, ohne eine ganze Gruppe zu importieren, klickst du über der Liste
**Filme** oder **Serien** auf **Vom Provider auswählen**. Gib einen Namen ein,
gern mit Jahr, und wähle **Alle Provider** oder einen davon. Das Panel
durchsucht die Playlists, die es bereits geladen hat: Für die Suche wird nichts
heruntergeladen, und ein Provider ohne geladene Playlist wird über den
Ergebnissen genannt (**Playlist neu laden** auf seiner Seite lädt sie). Jedes
Ergebnis zeigt sein Cover, den Provider und die Gruppe, aus der es stammt, die
Qualität und Sprache, die sein Name oder seine Gruppe nennt, und **In der
Bibliothek**, wenn du es schon hast; eine Serie zeigt ihre Staffeln und Folgen.
Es werden höchstens 50 Ergebnisse gezeigt: Gib mehr vom Namen ein, um
einzugrenzen. Hake die Titel an, wähle die **Kategorie**, in der die Apps sie
listen, und die **Bibliothek** (**Wie ein Import** ist die Bibliothek, die der
Playlist-Import verwendet), und klicke dann auf die Schaltfläche, die nennt,
wie viele du angehakt hast (**3 hinzufügen**). Die Titel
kommen so herein, wie ein Import sie hinzufügt: eine Serie mit allen Folgen,
die die Playlist für sie hat, die Details von TMDB gleich danach. Was schon in
der Bibliothek ist, wird nicht noch einmal hinzugefügt. Ein Film, den du in eine
Kategorie für Erwachsene legst oder dessen Adresse einen User-Agent oder Referer
braucht, bleibt ein VOD-Stream, wie nach einem Import: Die Meldung sagt es, und
**In der Bibliothek** zählt ihn mit. Eine Serie, die du schon hast und aus einer
anderen Gruppe auswählst, bekommt die Folgen dieser Gruppe und ist zusätzlich in
der gewählten Kategorie. Ein Mitarbeiterkonto braucht zum
Hinzufügen die Rechte **Filme & Serien** und **Kanäle**. Ist für den Provider **Automatisch
ergänzen** an, werden neue Einträge einer Gruppe, aus der du ausgewählt hast,
von da an ergänzt, wie nach einem Import.

### 5.2 Die Seite eines Titels

Ein Klick auf einen Titel öffnet seine Seite, auch bei Titeln, die TMDB nicht
kennt. Oben stehen Poster, Beschreibung und Bewertung, bei einem Film auch
**Abspielen**: Damit läuft er im Browser. Kann der Browser das Format nicht,
können es die Player trotzdem.

Das Menü **Aktionen**:

| Aktion | Wirkung |
|---|---|
| **Zuordnung korrigieren…** | Den richtigen Titel aus TMDB wählen. Suche nach dem Titel, gib die TMDB-Nummer ein oder füge den Link von themoviedb.org ein. |
| **Details bearbeiten…** | Die Details selbst eintragen, siehe „Details von Hand“ unten. |
| **Metadaten neu laden** | Holt Poster und Texte neu von TMDB. Felder, die du selbst eingetragen hast, bleiben. |
| **In andere Bibliothek verschieben…** | „Der Titel behält seine Links, Server und seine Kategorie. Automatische Kategorien und Bouquets richten sich nach der neuen Bibliothek.“ Erscheint, wenn es eine weitere Bibliothek derselben Art gibt. |
| **Nach Sprache trennen…** | Siehe unten. Erscheint, wenn der Titel mehr als einen Link hat. |
| **Titel löschen…** | „Der Titel und seine Links verschwinden, auch in den Apps, und eigene Kanäle verlieren ihn. Dateien auf deinen Streamservern bleiben dort. Ein neuer Import der Playlist legt den Titel wieder an.“ |

**Links und Dateien** (bei einer Serie unter jeder Folge) zeigt jeden Link und
jede Datei mit Qualität, Provider, dem Namen in der Playlist und **Spielt von**.
Jeder Eintrag lässt sich abspielen. Bei einem Link enthält das Menü:

- **Link bearbeiten…**: die Adresse, **User-Agent** und **Referer**. Ein Link mit
  geänderter Adresse trägt **Von Hand bearbeitet**: Downloads und Importe der
  Playlist aktualisieren ihn nicht mehr. Mit einem anderen Host gehört er auch
  nicht mehr zum Provider.
- **Link der Playlist verwenden**: bei einem von Hand bearbeiteten Link. Er
  bekommt die Adresse, die er in der Playlist hat, und folgt ihr wieder.
  **User-Agent** und **Referer** sind dann ebenfalls die der Playlist.
- **Link entfernen…**: wenn der Titel einen weiteren Link oder eine Datei hat.

Bei einer Datei auf deinen Servern enthält es **Datei ersetzen**, **Erneut
prüfen** und **Datei löschen** (Abschnitt 4.6, „Fehlerhafte Dateien“).

**Spielt von** nennt die Server. **Server…** ändert sie für alle Links des
Titels: Server anhaken, oder keinen für Main (Abschnitt 4.2).

**Untertitel** listet die Untertitel eines Films; bei einer Serie öffnet die
Schaltfläche mit dem Untertitel-Symbol neben einer Episode dieselbe Liste für
diese Episode. Ein Untertitel, der mit der Datei kam (in ihr oder beim Import
als Datei daneben), zeigt **Aus der Datei** und lässt sich hier nicht ändern.
Die hinzugefügten zeigen **Hochgeladen** oder **OpenSubtitles**. Je Sprache hat
ein Titel höchstens einen hinzugefügten Untertitel mit dem ganzen Text und
einen mit **Erzwungen** (nur die fremdsprachigen Stellen); ein neuer derselben
Art ersetzt ihn. Ein Film oder eine Episode nimmt höchstens 32 hinzugefügte
Untertitel; darüber sagt das Panel „Dieser Titel hat bereits 32 hinzugefügte
Untertitel, mehr kann ein Titel nicht haben. Löschen Sie zuerst einen.“

- **Hochladen**: eine `.srt`- oder `.vtt`-Datei mit höchstens 1 MB, mit ihrer
  **Sprache**; hak **Nur die fremdsprachigen Stellen (erzwungen)** oder **Für
  Hörgeschädigte** an, wenn sie das ist. Das Panel liest UTF-8, UTF-16 und den
  älteren Zeichensatz der Sprache, behält fett, kursiv und unterstrichen und
  entfernt jedes andere Markup. Archive, HTML-Seiten und Dateien ohne lesbare
  Zeiten werden mit dem Grund abgelehnt.
- **Untertitel suchen**: braucht das OpenSubtitles-Konto (Kapitel
  [Einstellungen](./einstellungen.md), Abschnitt 4) und einen Titel mit TMDB-
  oder IMDb-Nummer. Wähle die **Sprache**; die Liste zeigt zu jeder Datei den
  Release-Namen, ihre Downloads und die Marken
  **Vertrauenswürdiger Uploader**, **Für Hörgeschädigte**, **Erzwungen** und
  **Maschinell übersetzt** (diese nur mit **Auch maschinelle Übersetzungen**).
  Suchen kostet nichts; **Nehmen** verbraucht einen Download deines Kontos. Das
  Fenster sagt, wie viele übrig sind. Sagt das Panel „OpenSubtitles hat den
  Download gezählt, aber die Datei kam nicht an“, versuch es ein paar Minuten
  später erneut: Das Panel liest zuerst denselben Link noch einmal, das kostet
  keinen Download.
- Im Menü eines Untertitels: **Durch Datei ersetzen**, **Anderen suchen** und
  **Löschen**.
- Bei einer Serie hat die Karte **Fehlende Untertitel holen**: Wähle die
  **Staffel**, und jede ihrer Episoden ohne Untertitel in einer der gewünschten
  Sprachen bekommt einen, eine nach der anderen, soweit die Downloads des
  Kontos reichen. Was noch nicht zu finden war, wird später wieder angefragt.

Wie ein hinzugefügter Untertitel zu den Zuschauern kommt:

| Der Titel spielt von | Was passiert |
|---|---|
| einer Datei auf deinen Stream-Servern | Die Datei bekommt den Untertitel innerhalb von etwa einer Minute, auf ihrem Server und danach auf jedem Server mit einer Kopie; der Film wird nicht neu konvertiert. Er bleibt bei **Datei ersetzen** und geht, wenn du ihn löschst. Die Karte sagt, welche Player ihn sehen: „Apps zeigen hinzugefügte Untertitel, wenn sie die HLS-Adresse (.m3u8) abspielen; die reine Dateiadresse (.mp4) trägt keine.“ Hat die Datei selbst einen Untertitel in derselben Sprache, steht der hinzugefügte mit einer Nummer dahinter („ger 2“); ein Player, der nach Sprache wählt, nimmt den aus der Datei, der Zuschauer kann den anderen wählen. |
| einem Link eines Providers | „Dieser Titel spielt von einem Link, nicht von einer Datei auf deinen Stream-Servern. Hinzugefügte Untertitel erscheinen nur im Web-Player; Apps und andere Player bekommen den Link, wie er ist, ohne sie.“ Der Web-Player zeigt sie auch, wenn er unter einer anderen Adresse läuft als das Panel. Für solche Titel holt das Panel von selbst nichts. |

Steht auf der Karte **Aktualisiere diesen Stream-Server**, läuft dieser Server
mit einer älteren Version; aktualisiere ihn (Kapitel [Server](./server.md)),
dann folgen die Untertitel. Titel aus Erwachsenen-Bibliotheken bekommen hier
keine Untertitel.

**In den Apps** zeigt die Kategorien und Bouquets. Unter **Kategorien in den
Apps** ordnest du den Titel von Hand einer oder mehreren Kategorien zu; in den
automatischen Kategorien seiner Bibliothek bleibt er ebenfalls. Die Kategorie mit
dem Stern ist die **Primäre Kategorie**: Apps, die nur eine Kategorie pro Titel
kennen (und Playlists), zeigen ihn dort; öffnet eine App eine seiner Kategorien,
steht er in jeder davon, und „Alle“ nennt ihn einmal. Ein Klick auf den Stern
einer anderen Kategorie macht diese zur primären. Eine Line, die den Titel über
eine Kategorie ihrer Bouquets hat, sieht ihn in denen deiner Kategorien, die in
ihren Bouquets sind, in den anderen nicht. Ohne gewählte Kategorie ist der
Titel nur in seinen automatischen. Ein späterer Import lässt von dir gesetzte
Kategorien unverändert. Hat jemand anders die Kategorien geändert, während du die
Seite offen hattest, wird deine Änderung nicht gespeichert: Die Seite sagt es und
zeigt die neuen, und du machst deine Änderung noch einmal.

**Titel in zwei Sprachen.** Derselbe Film oder dieselbe Serie aus einer deutschen
und einer englischen Gruppe sind zwei Titel, jeder mit eigener Kategorie und
eigenen Links. Ein Import einer früheren Version kann beide in einen Titel gelegt
haben. **Nach Sprache trennen…** zeigt dann die Sprachen, die in den Gruppen und
Namen der Playlist gefunden wurden, mit der Zahl der Links und Folgen; **Trennen**
gibt jeder Sprache einen eigenen Titel. Links mit unbekannter Sprache bleiben im
Titel. Von selbst trennt das Panel nie. Was du von Hand eingetragen hast (siehe
unten), geht mit: Bilder, Jahr, Datum, Genres, Besetzung, Regie, Land, Laufzeit,
Bewertung und Trailer bleiben auch im neuen Titel deine eigenen, und eine
Staffel behält ihren eigenen Namen, ihre Handlung und ihr Poster. Titel und
Handlung sind Texte einer Sprache: Der Titel, der seine Sprache behält, behält
deine; der neue bekommt seine von TMDB in seiner Sprache und zeigt deine nur bis
dahin. Dasselbe gilt für Titel und Handlung einer Folge.

**Versionen.** Die Karte **Versionen** listet die anderen Titel, die derselbe
Film oder dieselbe Serie sind, jeweils mit Bibliothek, Sprache und Qualität
(Abschnitt 5.5). **Gleicher Titel wie…** macht diesen Titel zu einer Version
eines anderen, den du suchst, **Trennen** nimmt ihn wieder heraus,
**Automatisch gruppieren** nimmt zurück, was du von Hand entschieden hast, und
**Zur Hauptversion machen** im Menü einer Version bestimmt die, die eine Line
bekommt, wenn nichts sagt, welche Sprache sie möchte.

**Details von Hand.** Für eigene Aufnahmen, Sport oder Titel, die TMDB nicht
kennt, öffnet **Details bearbeiten…** jedes Feld: **Titel**, **Jahr**,
**Erscheinungsdatum**, **Handlung**, **Genres**, **Besetzung**, **Regie**,
**Land**, **Laufzeit**, **Bewertung**, **Altersfreigabe**, **Trailer**, **Poster** und
**Hintergrundbild**. Für ein Bild trägst du eine Adresse (`https://…`) ein oder
klickst **Hochladen…** und wählst ein PNG oder JPEG mit höchstens 4 MB; das
Panel verkleinert große Bilder und liefert sie von deinem Server aus.
Ein hochgeladenes Bild, das kein Titel, keine Staffel und keine Folge mehr
verwendet, wird nach einem Tag vom Server entfernt.
**Trailer** nimmt die Adresse eines YouTube-Videos oder seinen Schlüssel.

**Altersfreigabe.** Mit seinen Details bekommt ein Film oder eine Serie die
Altersfreigabe eines Landes von TMDB: des Landes unter **Einstellungen ›
Allgemein › Land der Altersfreigaben**, und wo dieses Land den Titel nicht
eingestuft hat, des nächstbesten, das es getan hat. Das Panel speichert das
Alter, für das die Freigabe steht (0 bis 21), und die Freigabe selbst mit ihrem
Land, zum Beispiel „PG-13 (US)“; eine Freigabe, aus der sich kein Alter lesen
lässt, wird weggelassen. Die Seite des Titels zeigt beides. **Altersfreigabe**
in **Details bearbeiten…** nimmt ein Alter von Hand; leer heißt nicht
eingestuft. Wie jedes dort eingetragene Feld bleibt es deins, bis du es
zurückgibst. Lines nutzen das Alter für ihre Alterssperre (Kapitel
[Lines](./lines.md), Schritt 4), und der Web-Player und das Portal zeigen es auf
der Seite eines Titels.

Ein Titel hat seine Texte in einer Sprache: in der, in der seine Details
abgerufen werden (die seiner Kategorie, sonst die der Bibliothek). Das Fenster
nennt sie oben.

Ein Feld, das du änderst, wird dein eigenes und zeigt **Eigener Wert**.
**Metadaten neu laden**, die Erneuerung von selbst, **Zuordnung korrigieren…**
und ein neuer Import der Playlist ändern es nicht mehr; die anderen Felder
folgen weiter TMDB. **Gefundenen Wert verwenden** unter dem Feld gibt es
zurück: Es zeigt wieder, was TMDB gefunden hat, oder nichts, wenn nichts
gefunden wurde, und folgt ab dann wieder TMDB.

Bei einer Serie bearbeitet der Stift neben einer Folge auf dieselbe Weise ihren
**Titel**, ihre **Handlung**, ihr **Ausstrahlungsdatum** und ihr **Bild**.
**Staffel bearbeiten…** gibt der Staffel eigene Angaben: **Name**, **Handlung**
und **Poster**; leer nennen die Apps die Staffel nach ihrer Nummer und zeigen
das Poster der Serie.

Die Apps, das Portal und der Webplayer zeigen die geänderten Details sofort.
Jede Änderung steht im **Audit-Log**. Titel von Erwachsenen-Bibliotheken lassen
sich hier nicht bearbeiten.

### 5.3 Viele Titel auf einmal

Markierst du Titel in der Liste, erscheint eine Leiste:

| Knopf | Wirkung |
|---|---|
| **Metadaten aktualisieren** | Holt die Angaben neu von TMDB. |
| **Kategorie…** | **Zu dieser Kategorie hinzufügen**, **Aus dieser Kategorie entfernen**, **Ihre Kategorien durch diese ersetzen** (oder durch **Automatisch (Genre)**: aus allen von Hand gesetzten Kategorien heraus) oder **Diese zu ihrer primären Kategorie machen**. |
| **Server…** | Setzt die Server, von denen die Links spielen; keiner = Main. Titel mit nur eigenen Dateien bleiben unverändert, und das Panel nennt ihre Zahl. |
| **Bibliothek…** | Verschiebt die Titel in eine andere Bibliothek derselben Art. |
| **Dateien erneut prüfen** | Nur mit fehlerhaften Dateien in der Auswahl; die Zahl sagt, wie viele. Ihre Heimserver prüfen sie sofort. |
| **Fehlerhafte Dateien löschen** | Ebenfalls nur dann. Löscht diese Dateien von den Disks der Server, nach einer Frage, die nennt, wie viele Dateien gelöscht werden und wie viele Titel damit die Bibliothek verlassen. Intakte Dateien und Links bleiben, ebenso eine Datei, die gerade ersetzt wird. |
| **Löschen…** | Löscht die Titel und ihre Links. Dateien auf deinen Stream-Servern bleiben dort. |

Titel, bei denen eine Aktion nicht gelang, bleiben markiert, und das Panel nennt den
Grund.

### 5.4 Wenn der Provider etwas ändert

Nach jedem Download einer Playlist vergleicht das Panel die Links ihres Providers
damit:

- **Neuer Host oder neue Zugangsdaten**: Die Links bekommen die neue Adresse von
  selbst. Metadaten, Kategorie und Server der Titel bleiben. Von dir bearbeitete
  oder von Hand hinzugefügte Links bleiben, wie sie sind.
- **Die Adresse eines Films oder einer Folge gehört jetzt zu etwas anderem**: Das
  Panel erkennt das am Namen in der Playlist. Der alte Titel ist **Nicht mehr
  gelistet**, und sein Link bekommt die Markierung **Link gehört zu anderem
  Titel**: Er spielt nicht mehr, und Zuschauer sehen den Titel nur, wenn er noch
  einen anderen Link hat. Der nächste Import legt den neuen Film als eigenen Titel
  an. Bearbeite den Link des alten Titels oder lösche ihn. Hat der Provider dem
  Film nur einen anderen Namen gegeben, wähle im Menü des Links **Es ist derselbe
  Titel**; er spielt dann wieder. Andere Qualitäts- oder Sprachkürzel im Namen
  („4K“, „DE -“) ändern nichts. Ändern sich viele Namen auf einmal und spricht
  sonst nichts für andere Filme, hält das Panel die Playlist für umbenannt: Die
  Titel sind dann nur **Nicht mehr gelistet** und spielen weiter. Bei Titeln, die
  vor Version 2.0.4 importiert wurden, kennt das Panel den Namen aus der Playlist
  womöglich nicht. Dann schaltet es einen Link nur ab, wenn es zweifellos ein
  anderer Film ist: ein anderer Name und dazu ein Jahr, das nicht passt, oder der
  alte Film unter einer neuen Adresse.
- **Nicht mehr in der Playlist**: Der Titel trägt **Nicht mehr gelistet** und
  spielt womöglich bald nicht mehr. Gelöscht wird nichts. Die Markierung
  verschwindet, wenn der Provider ihn wieder führt. Der Reiter **Nicht mehr
  gelistet** zeigt alle, z. B. um sie zu löschen.
- **Eine leere oder viel kürzere Playlist**: Eine Playlist ohne Einträge gilt als
  fehlgeschlagener Download, und nichts ändert sich. Enthält sie weniger als die
  Hälfte der bekannten Links, werden die anderen erst markiert, wenn sie auch im
  nächsten Download fehlen.
- **Provider ausgeschaltet**: Seine Links spielen nicht. Der Titel zeigt
  **Provider aus**, und seine Seite nennt den Provider.
- **Neue Filme und Folgen** kommen mit dem nächsten Import der Playlist, nicht
  von selbst.

Eine Serie mit einer neuen Folge rückt in den Apps unter „Neu hinzugefügt“ nach
oben.

### 5.5 Ein Film, mehrere Sprachen

Derselbe Film aus einer deutschen und einer englischen Gruppe bleibt zwei Titel,
jeder mit eigenen Links, eigener Kategorie, eigenen Bouquets und eigener ID. Das
Panel merkt sich nur, dass es derselbe Film ist: Die Titel sind **Versionen**
davon. Nichts wird zusammengeführt, verschoben oder gelöscht, und jeder Link und
jeder Favorit, der vorher ging, geht weiter.

**Wie Titel zu Versionen werden**

- **Von selbst**: Titel derselben Art mit derselben TMDB-Nummer sind Versionen
  voneinander, über Bibliotheken hinweg, sobald ihre Metadaten geholt sind.
  **Zuordnung korrigieren…** bringt einen Titel zu den Versionen des Films, den
  du wählst. Titel ohne TMDB-Nummer bleiben allein, ebenso Titel aus
  Erwachsenenbibliotheken.
- **Für die Titel, die du schon hast**: **Wartung › Werkzeuge › Ein Titel pro
  Film** (Kapitel [Massenbearbeitung & Werkzeuge](./massenbearbeitung-und-werkzeuge.md),
  Abschnitt 9).
- **Von Hand** auf der Karte **Versionen** eines Titels: **Gleicher Titel wie…**
  und **Trennen**. Was du von Hand entscheidest, bleibt: Kein späteres Holen,
  kein **Zuordnung korrigieren…** und kein Lauf des Werkzeugs ändert es. Nur
  **Automatisch gruppieren** auf derselben Karte nimmt es zurück: „Was für
  diesen Titel von Hand entschieden wurde, wird zurückgenommen. Er gehört zu
  den anderen Titeln mit seiner TMDB-ID; ohne TMDB-ID steht er allein.“

Dass Titel Versionen werden, ändert nichts, was ein Zuschauer sieht. Solange
die Einstellung unten **Jede Sprache** ist, bleiben Listen, IDs, Positionen und
Verbindungen, wie sie waren; nur die Details eines Titels nennen auch seine
Versionen, und Apps, die sie nicht kennen, übergehen das.

**Nach Sprache trennen…** lässt die neuen Titel Versionen desselben Films
bleiben. Legt das Panel eine zweite Kopie eines Titels mit der ersten zusammen,
behält der Titel, der bleibt, den Platz der Kopie unter den Versionen.

**Was die Player listen**

**Einstellungen › Allgemein › Titel in mehreren Sprachen** entscheidet es für
alle Lines; eine Line kann ihre eigene Einstellung haben (Kapitel
[Lines](./lines.md)).

| Option | Wirkung |
|---|---|
| **Jede Sprache** | „Player listen jede Sprache eines Films oder einer Serie als eigenen Eintrag, wie bisher.“ Das ist der Standard, und die Listen sind dieselben wie ohne Versionen. |
| **Einmal pro Titel** | „Player listen einen Film oder eine Serie einmal, in der Sprache der Line. Die anderen Sprachen bleiben abspielbar und werden von Playern, die sie anzeigen, als Versionen angeboten.“ |

Mit **Einmal pro Titel** listen die Apps, die Playlist und das Portal einer Box
jeden Film und jede Serie einmal, unter der ID einer Version. Die anderen
Versionen stehen nicht in der Liste, spielen aber weiter und liefern weiter
ihre Details. Eine Serie zeigt die Folgen der gelisteten Version; eine Folge
oder Staffel, die nur eine andere Version hat, steht an ihrem Platz und spielt
in der Sprache jener Version.

**Unter welcher ID ein Film gelistet wird**, der erste Treffer gilt:

1. die **Inhaltssprache** der Line,
2. die **Inhaltssprache** ihrer Bouquets, in der Reihenfolge der Bouquets,
3. die **Hauptversion**, und wenn die Line sie nicht sehen darf, die älteste
   Version, die sie sehen darf.

Was ein Zuschauer ansieht und die Sprache eines Geräts ändern diese ID nicht,
und eine später importierte Version nimmt nie den Platz einer ein, die ebenso
gut passt. Die ID bleibt, bis du eines der drei für die Line änderst oder die
Line die Version verliert.

**Favoriten und die Einstellung.** Jede ID spielt und antwortet weiter, in
beiden Einstellungen. Ändern kann sich die Liste: Stellst du eine Line auf
**Einmal pro Titel** oder änderst ihre Inhaltssprache, die ihrer Bouquets oder
die Hauptversion, kann ein Film unter einer anderen ID gelistet sein als
vorher. Ein Favorit, den eine App unter der alten ID gespeichert hat, spielt
weiter. Eine App, die nur Favoriten zeigt, die sie in ihrer Liste findet, kann
ihn aus den Favoriten verlieren, bis der Zuschauer den Film wieder hinzufügt.
Zurück auf **Jede Sprache** ist jede ID wieder gelistet.

**Versionen zur Auswahl.** Apps, die Versionen kennen, zeigen jede Version, die
eine Line sehen darf, mit Sprache, Qualität und Untertiteln und öffnen eine
davon zuerst, der erste Treffer gilt: die Version, die der Zuschauer zuletzt
gesehen hat, die Inhaltssprache der Line, die ihrer Bouquets, die Sprache des
Players oder Geräts, wenn es sie nennt, die Sprache der Kategorie, aus der der
Titel geöffnet wurde, die Hauptversion. Eine Serie gilt als in der Version
gesehen, in der ein Player sie markiert hat; eine Folge, die der Serie in
dieser Sprache fehlt und in einer anderen gesehen wurde, ändert das nicht.

**Im Web-Player.** Auf einer Line mit **Einmal pro Titel** steht ein Film oder
eine Serie einmal in den Listen, unter **Weiterschauen**, unter **Favoriten**
und in der Suche, egal welche Version gesehen oder markiert wurde; die Suche
findet den Titel auch unter dem Namen, den eine andere Version trägt. Seine
Seite zeigt die Sprachen als Schaltflächen unter der Beschreibung: „Deutsch“,
„English“, und mit der Bildqualität, wo zwei dieselbe Sprache haben („English
(1080p)“, „English (4K)“). Die Seite öffnet mit der Version, die oben zuerst
genannt ist. Wo weder die Line noch ihre Bouquets eine Inhaltssprache haben,
zählt als Sprache des Players die, die der Zuschauer in diesem Browser zuletzt
gewählt hat, sonst die Sprache des Browsers. Was ein Zuschauer auf der Seite
eines Titels wählt, bleibt für diesen Titel in diesem Browser. Titel,
Beschreibung und Folgenliste folgen der gewählten Sprache.

Während ein Titel läuft, führt **Ton & Untertitel** unter **Ton** die Tonspuren
der Datei und die anderen Versionen in einer Liste. Eine Sprache, die die Datei
als Spur hat, steht kein zweites Mal darin, und eine Version mit anderer
Bildqualität nennt sie („Deutsch (1080p)“), weil sich das Bild mit ändert. Eine
andere Version läuft an derselben Stelle weiter; ist sie kürzer, höchstens zwei
Minuten vor ihrem Ende, und läuft sie rund 4 % schneller oder langsamer (25
statt 24 Bilder pro Sekunde), an der entsprechenden Stelle. Spielt sie nicht, kehrt der
Player zur Version davor zurück und sagt es: „Français ließ sich nicht
abspielen. Es geht in Deutsch weiter.“

Eine Serie behält ihre Sprache, auch für die nächste Folge. Eine Folge, die es
in dieser Sprache nicht gibt, läuft in einer anderen: Ihre Zeile nennt diese
Sprache, und der Player sagt „Diese Folge gibt es nicht in Deutsch. Sie läuft
in English.“ Während eine Folge läuft, führt die Liste die Versionen, die diese
Folge haben.

Auf einer Line mit **Jede Sprache** bleiben die Listen, wie sie sind: Jede
Sprache ist ein eigener Eintrag, mit eigener Position und eigenem Favoriten.
Die Seite eines Eintrags bietet die anderen Versionen trotzdem als
Schaltflächen an und beginnt mit der geöffneten; so wechselt ein Zuschauer die
Sprache, ohne den anderen Eintrag zu suchen.

**Die eigene Sprache des Kunden.** Im Kundenbereich, auf der Seite einer Line,
hat **Self-Service** für Lines mit **Einmal pro Titel** die
**Inhaltssprache**: eine der Inhaltssprachen oder **Vom Anbieter**. Es ist
derselbe Wert wie die **Inhaltssprache** der Line im Panel; wer zuletzt
speichert, bestimmt ihn. Mit **Vom Anbieter** hat die Line keine eigene, und
die Sprachen ihrer Bouquets zählen. Eine Line darf sie zwanzigmal am Tag
ändern, und jede Änderung steht im **Audit-Log** (`lines.vod_language`). Eine
Einstellung für eine bevorzugte Untertitelsprache gibt es nicht: Der Web-Player
merkt sich die zuletzt gewählten Untertitel pro Browser.

**Dieselbe Sprache doppelt.** Zwei Versionen in einer Sprache sind meist
derselbe Film in anderer Qualität (1080p und 4K) oder einer anderen
Schnittfassung. Apps, die Versionen kennen, bieten beide an, unterscheidbar an
Qualität und Name. Alle anderen Apps zeigen mit **Einmal pro Titel** eine
davon: die Hauptversion, sonst die ältere. Damit jede App beide listet, nutze
bei einer davon **Trennen**: Sie ist wieder ein eigener Film. **Details
bearbeiten…** gibt ihr einen Namen, an dem man sie erkennt.

Eine Datei mit mehreren Tonspuren zählt für jede ihrer Sprachen. Das Panel
liest die Sprachen der Ton- und Untertitelspuren aus den Dateien, die es
geprüft hat; für die Dateien, die du schon hast, läuft das nach dem Update im
Hintergrund.

**Rechte.** Eine Line sieht, bekommt angeboten und bekommt als Standard nur die
Versionen, die ihre Bouquets enthalten; die Regeln für Erwachseneninhalte gelten
für jede Version. Eine Line nur mit der englischen Bibliothek sieht die deutsche
Version nie, auch nicht als Auswahl.

Auf einer Line mit **Mit PIN sperren** bleiben eine Version, die als
Erwachseneninhalt gilt, und eine, die es nicht tut, zwei Einträge, auch mit
**Einmal pro Titel**: Keine nennt die andere, die Erwachsenenversion ist nie
der Standard der anderen, und ihre Position ist nicht die der anderen. Im
Web-Player und im Portal einer Box steht die Erwachsenenversion nicht zur
Auswahl, weder auf der Seite noch während der Titel läuft, bis die PIN
eingegeben ist. Jede Version in den
Details eines Titels sagt, ob sie Erwachseneninhalt ist (`is_adult`), für Apps
mit eigener Kindersicherung.

**Ansehen.** Mit **Jede Sprache** hat jede Version ihre eigene Position, wie
bisher, und aus **Weiterschauen** entfernen entfernt diese eine. Mit **Einmal
pro Titel** gilt eine Position für den Film, nicht für eine Sprache: Wer in
einer anderen Version weiterschaut, bekommt die neueste Position angeboten,
**Weiterschauen** zeigt den Film einmal, und entfernen entfernt den Film. Die
Einstellung umzustellen löscht keine Position; beide lesen, was gespeichert
ist.

**Verbindungen.** Eine andere Sprache ist ein anderer Titel; wer die Sprache
wechselt, wird also behandelt wie jemand, der den nächsten Film startet. Sind
alle Verbindungen einer Line belegt, nimmt die neue Version den Platz dessen
ein, was dieselbe Adresse vorher gespielt hat. Hat die Line noch Platz, kann
die verlassene Version noch kurze Zeit als Verbindung zählen, bis das Panel
sieht, dass niemand sie liest; mit **Einmal pro Titel** beendet es diese
Version wenige Sekunden nach dem Wechsel, wo es den Film selbst durchreicht.
Nichts, was jemand ansieht, wird dafür beendet: Zwei Zuschauer einer Line, die
denselben Film gleichzeitig sehen, zählen als zwei, in derselben Sprache oder
nicht.

---

## 6. Anfragen

Lines (aus den Apps) und Reseller (aus ihrem Panel) können Filme und Serien
anfragen. Auch das Team kann mit **Neue Anfrage** eine Anfrage anlegen. Jede
neue Anfrage löst eine Benachrichtigung aus; genehmigt wird nie automatisch.

Unter **Bibliothek › Anfragen** filterst du nach **Ausstehend**, **Genehmigt**,
**Verfügbar**, **Abgelehnt** und **Alle**. Fragen mehrere dasselbe an, steht
die Anzahl an der Zeile.

- **Genehmigen**: markiert die Anfrage als genehmigt. Alle offenen Anfragen für
  denselben Titel in derselben Sprache gelten damit als genehmigt. Das Panel
  besorgt den Titel nicht: Du fügst ihn selbst hinzu, als Datei (Abschnitt 4.6)
  oder mit einer Playlist. Ist ein Titel in der angefragten Sprache in der
  Bibliothek, wechseln die Anfragen auf **Verfügbar**.
- **Ablehnen**: optional mit **Antwort**. Die anderen offenen Anfragen für
  denselben Titel werden ebenfalls abgelehnt.

Der Knopf **Einstellungen** auf der Seite Anfragen (Inhaber und Admins)
enthält **Anfragen erlauben**, das Anfragen abschaltet, und **Anfragen pro
Anfragendem und Tag**, das sie begrenzt (Vorgabe 10, 0 = unbegrenzt). Abgelehnt wird eine Anfrage
auch, wenn es keine passende Bibliothek gibt, der Film schon in der Bibliothek
ist oder derselbe Anfragende ihn schon offen angefragt hat.

---

## 7. Player-Vorschau

**Bibliothek › Player-Vorschau** zeigt, was eine Line unter Filme und Serien
sieht: die Kategorien in ihrer Reihenfolge, mit ihren Titeln.

1. **Zeigen**: Filme oder Serien.
2. **Gesehen von**: **Einer Line** (dann die Line wählen), **Bouquets** (dann
   die Bouquets wählen) oder **Ohne Bouquets**.

Fehlt einer Line eine Bibliothek, nennt die Seite sie: „Von diesen Bouquets
nicht erreicht: …“. Jede Kategorie trägt **automatisch** (aus der
Kategorie-Einstellung der Bibliothek) oder **manuell**. Die Seite ändert
nichts.

Titel in mehreren Sprachen (Abschnitt 5.5) stehen so da, wie die Line sie
listet: auf einer Line mit **Einmal pro Titel** einmal, nach ihrer
Inhaltssprache, sonst jede Sprache. Unter einem solchen Titel stehen die
Sprachen, die seine Seite im Web-Player anbietet, die eigene zuerst
(„DE · EN“). Für **Bouquets** und **Ohne Bouquets** zählen die Einstellung des
Panels und die Sprachen der gewählten Bouquets.

---

## 8. Wer darf was?

| Rolle | Bibliothek |
|---|---|
| **Owner**, **Admin** | alles |
| **Mitarbeiter** | nach der Berechtigung für **Filme & Serien**: lesen oder auch ändern; dazu gehört, die Datei eines Titels zu prüfen und zu löschen und seine Untertitel hinzuzufügen oder zu löschen. Dateien importieren und ersetzen braucht die Berechtigung für **Server**. **Anfragen** hängen an der Berechtigung **Anfragen & Meldungen**. |
| **Betrachter** | alles sehen, nichts ändern. |

| **Mitarbeiter** | nach der Berechtigung für **Filme & Serien**: lesen oder auch ändern; dazu gehört, die Datei eines Titels zu prüfen und zu löschen. Dateien importieren und ersetzen braucht die Berechtigung für **Server**. Die Karte **Watch Folder** (Abschnitt 4.7) richtet sich allein nach **Filme & Serien**. **Anfragen** hängen an der Berechtigung **Anfragen & Meldungen**. |
| **Betrachter** | alles sehen, nichts ändern. Die Karte **Watch Folder** wird nicht gezeigt: Sie nennt Verzeichnisse auf deinen Servern. |
| **Reseller** | nur **Anfragen**: eigene Anfragen stellen und sehen (Kapitel [Das Reseller-Panel](./reseller-panel.md)) |

Genehmigen und Ablehnen zeigt das Panel nur dem Owner und Admins.

---

## 9. Häufige Fragen

**Ein Film ist in der Bibliothek, aber nicht in der App.**
Sieh in die Karte **In den Apps** auf der Seite des Titels oder in die
**Player-Vorschau** mit dieser Line. Meist steht die Bibliothek in keinem
Bouquet der Line (Abschnitt 4.3).

**Kann das Panel einen fehlenden Titel für mich herunterladen?**
Nein. Das Panel spielt nur ab, was du selbst mitbringst. Importiere Dateien auf
den Stream-Servern (Abschnitt 4.6) oder eine Playlist; eine Anfrage für den Titel wechselt auf
**Verfügbar**, sobald er in der Bibliothek ist.

**Ein Film spielt nicht.**
Öffne seine Seite. **Datei fehlerhaft** heißt: Mit der Datei auf deinem Server
stimmt etwas nicht (Abschnitt 4.6). **Provider aus** heißt: Der Provider ist unter **Streams ›
Provider** ausgeschaltet. **Nicht mehr gelistet** heißt: Der Provider hat ihn aus
seiner Playlist genommen. Sonst sieh unter **Spielt von** nach: Lässt der Provider
nur bestimmte IP-Adressen zu, muss die Adresse des gewählten Servers dazugehören.
Sind alle Verbindungen des Providers belegt, startet der Film erst, wenn eine frei
ist.
