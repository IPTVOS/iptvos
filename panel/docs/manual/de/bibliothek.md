---
description: "Eigene Filme und Serien in IPTV OS (BETA): Bibliotheken auf deinen Servern, Filme und Serien, Anfragen."
---

# Bibliothek: Filme und Serien (BETA)

Die **Bibliothek** ist dein eigener Bestand an Filmen und Serien. Die Dateien
liegen auf deinen Stream-Servern. Das Panel ordnet sie Titeln zu, holt Poster
und Beschreibungen und zeigt sie in den Apps unter Filme und Serien. Die
Dateien bringst du selbst mit: Das Panel sucht und lädt keine Titel herunter.

Dieses Kapitel zeigt die Einrichtung und den Alltag. Das durchgehende Beispiel
ist eine Film-Bibliothek „Filme DE“ mit dem Film „Der Musterfall“ und eine
Serien-Bibliothek mit der Serie „Die Musterdetektive“.

> **BETA:** Alle Menüpunkte unter **Bibliothek** tragen das Kennzeichen
> **Beta** („funktioniert, noch nicht voll erprobt“). Prüfe neue Einstellungen
> zuerst mit wenigen Titeln.

Filme und Folgen aus Provider-Playlists sind **nicht** Teil der Bibliothek. Sie
sind VOD-Streams und stehen im Kapitel
[VOD & eigene Kanäle](./vod-und-eigene-kanaele.md).

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **Bibliothek** | Filme **oder** Serien in einer Sprache, z. B. „Filme DE“. Ihre Titel sind Links (URLs), auch zu Dateien auf deinen Stream-Servern. |
| **Anfrage** | Ein Titelwunsch von einer Line oder einem Reseller, den du genehmigst oder ablehnst. |
| **TMDB** | The Movie Database: liefert Titel, Poster, Beschreibungen und Folgenlisten. |

Die Kurzform:

> **Deine Datei → Import auf einem Stream-Server → Bibliothek → Apps.**

---

## 2. Was du brauchst

Die Bibliothek baut auf drei Teilen auf. Die Seite **Bibliothek › VOD OS**
prüft sie für dich (Abschnitt 3). In dieser Reihenfolge richtest du sie ein:

| Schritt | Wo | Wofür |
|---|---|---|
| 1. TMDB-Key | **Einstellungen › Integrationen** (Kapitel [Einstellungen](./einstellungen.md)) | Poster und Beschreibungen |
| 2. Stream-Server | **Überwachung › Server** (Kapitel [Server](./server.md)) und die Karte **Dateien auf den Stream-Servern** auf der Seite **Bibliotheken** (Abschnitt 4.6) | Speicherplatz und Auslieferung der Dateien |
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
| **Bibliotheken** | es noch keine Bibliothek gibt | eine aktive Bibliothek keinen Ordner auf einem Server hat |
| **Speicherplatz** | eine Platte zu 95 % voll ist | eine Platte zu 85 % voll ist |

### 3.2 Zahlen und Vorschläge

Die Kacheln darunter zählen **Filme**, **Serien**, **Folgen**, die **Größe**
und die offenen **Anfragen**. Ein Klick öffnet die passende Seite. Dazu kommen
ein Diagramm **In den letzten 30 Tagen hinzugefügt** und die Verteilung nach
**Qualität**.

Die Karte **Vorschläge** sagt, was besser ginge, z. B.:

- Filme haben mehr als eine Datei,
- Dateien sind keinem Titel zugeordnet,
- eine Bibliothek wird zu oft gescannt.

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

### 4.2 Bibliotheken mit URLs

Jeder Film und jede Folge einer Bibliothek ist ein Link. Die Links kommen aus
einem Playlist-Import, einem Umzug aus einem anderen Panel, der API oder den
Dateien, die auf den Stream-Servern importiert wurden (Abschnitt 4.6). Ein
Formular, um Links von Hand
einzutragen, gibt es nicht.

Unter **Wiedergabe** wählst du:

- **Direkt (bisherige Einstellung)** — Das Panel überträgt externe Dateien in beiden Modi und zählt die Verbindungen. Der Player erhält einen Wiedergabelink, der die Anbieteradresse verbirgt.
- **Über das Panel**: Das Panel holt den Link und reicht ihn an den Player
  weiter. Das braucht man für Quellen, die nur die Adresse des Panels zulassen.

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
  wird ein Titel in einer Bibliothek mit der Quelle „URLs“ (Abschnitt 4.2). Ihre Angaben kommen von TMDB.
- Zuschauer spielen den Film von einem Stream-Server; andere Server holen ihn
  beim ersten Abruf vom Heimserver oder Spiegel und behalten eine Kopie.

Oben auf der Karte steht „Heimserver: {homes}. Caches: {caches}.“ mit dem
freien Platz jedes Heimservers. Hinweise erscheinen, wenn etwas fehlt, z. B.:

- „{server} hat noch keine VOD-Bibliothek. Er bekommt sie mit dem nächsten
  Agent-Update.“
- „Die VOD-Disk von {server} ist fast voll ({free} frei). Neue Dateien gehen auf
  Server mit mehr Platz.“
- „Auf {server} fehlt FFmpeg, daher warten seine Importe. Ein Agent-Update
  installiert es.“
- „Noch keine Bibliothek mit der Quelle „URLs“. Legen Sie unter Bibliotheken
  eine an: Die Titel kommen dorthin.“

#### Eine Datei importieren

1. **Datei importieren**.
2. **Bibliothek**: eine Bibliothek mit der Quelle „URLs“ für Filme oder
   Serien. Seriendateien brauchen Staffel und Folge im Namen, z. B.
   `Muster Serie S01E02.mkv`.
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
| **Titel** | Titel oder Dateiname, darunter woher sie kommt: **von einer URL**, **vom Server**, **hochgeladen** oder **Watch Folder** |
| **Status** | Siehe unten; darunter der Schritt („Schritt: …“) oder der Fehler |
| **Server** | Der Heimserver, „Weg, zuletzt gesehen {time}“, wenn er nicht erreichbar ist, und „Spiegel: {names}“ |
| **Größe**, **Hinzugefügt** | |

| Status | Bedeutung |
|---|---|
| **In der Warteschlange** | Wartet auf den Import oder wird gerade heruntergeladen. |
| **Wird importiert** | Der Heimserver prüft und bereitet die Datei vor. |
| **Fertig** | Spielbar und ein Titel ihrer Bibliothek. |
| **Fehlgeschlagen** | Der Grund steht darunter, z. B. „Die Datei ist größer als die Grenze für Importe.“ oder „Der Server hat keinen Platz für diese Datei.“ |
| **Duplikat** | Dieselbe Datei gibt es schon; sie wird nicht noch einmal importiert. |
| **Wird verschoben** | Die Datei zieht auf einen anderen Server um (siehe „Auf einen anderen Server verschieben“). |
| **Wird gelöscht** | Die Datei wird auf ihrem Heimserver gelöscht. |

Das Menü **Dateiaktionen**:

- **Erneut importieren** (bei **Fehlgeschlagen**),
- **Auf einen anderen Server verschieben…** und **Verschieben stoppen**
  (siehe „Auf einen anderen Server verschieben“),
- **Löschen…**: „Der Titel verlässt seine Bibliothek, und die Datei wird auf
  ihrem Heimserver gelöscht (ist der Server weg, sobald er zurück ist).“ Eine
  gelöschte Datei nimmt das Panel nicht noch einmal auf.

#### Einstellungen

**Einstellungen** öffnet zwei Felder:

| Feld | Wirkung |
|---|---|
| **Größte Datei (GB)** | „Größere Dateien werden abgelehnt, bevor sie gesendet werden. Standard: 100 GB.“ Gilt für Uploads und für Dateien, die die Server herunterladen. |
| **Dateien eines abwesenden Servers verschieben (Tage)** | Ist ein Heimserver so viele Tage weg, bekommt jede seiner Dateien einen neuen Heimserver, kopiert von ihrem Spiegel. Die Dateien eines entfernten Servers ziehen sofort um. 0: nie von selbst. Standard: 3. |

#### Auf einen anderen Server verschieben

„Nutzen Sie das, wenn der Server der Datei endgültig weg ist oder sie nicht mehr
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

---

## 5. Filme und Serien

**Bibliothek › Filme** und **Bibliothek › Serien** zeigen alle Titel deiner
Bibliotheken an einem Ort, egal woher sie kommen. Zwischen den Quellen wird
nichts verschoben: Ein Abzeichen an jedem Titel zeigt, woher er kommt. Es gibt
zwei:

| Abzeichen | Woher der Titel kommt |
|---|---|
| **Auf dem Server** (grün, mit Festplatte) | Dateien auf den Festplatten deiner Server (eine VOD-OS-Bibliothek mit Ordnern). Player streamen sie von deinen Servern. |
| **M3U** | Alles andere: Player werden zu einer URL anderswo geleitet. Mit der Maus über dem Abzeichen siehst du die genaue Quelle: **Remote** (eine Bibliothek mit URLs, z. B. Serien aus einem Playlist-Import, Abschnitt 4.2, oder von Hand angelegte Titel), **XUI-Import** (Kapitel [Umzug von XUI](./umzug-von-xui.md)), den Namen des Anbieters (ein VOD-Stream einer Anbieter-Line, **Streams › Provider**) oder **M3U** (ein VOD-Stream aus einer Playlist ohne Anbieter-Line oder von Hand angelegt). |

Der Filter **Alle Quellen** hat dieselben zwei Möglichkeiten: **Auf dem Server** und **M3U**.

VOD-Streams werden von selbst Bibliothekstitel (Kapitel
[VOD und eigene Kanäle](./vod-und-eigene-kanaele.md), Abschnitt 2.4). Die wenigen,
die VOD-Streams bleiben, stehen und zählen hier ebenfalls; ein Klick öffnet die
Stream-Seite. Ihre eigene Liste mit den Sammelaktionen (Anbieter) öffnet
die Schaltfläche **VOD-Streams** oben auf **Bibliothek › Filme**.

**Metadaten (TMDB).** Jeder neue Titel bekommt Poster, Beschreibung und
Bewertung einmal von selbst von TMDB, egal ob er von den Stream-Servern, aus einer
Playlist, von einem Anbieter oder aus dem XUI-Importer kommt. Er kommt in der
Inhaltssprache der Kategorie, sonst in der der Bibliothek. Spätere Abrufe
startest du selbst. Die Schaltfläche **TMDB** oben bietet **Fehlende Metadaten
holen** (Titel ohne Treffer, Poster oder Beschreibung) und **Alle Metadaten neu
holen**. Solange Titel warten, zeigt eine Zeile, wie viele übrig sind und wie
schnell sie geholt werden; **Anhalten** beendet den Abruf (neue Titel bekommen
ihre trotzdem). Das Tempo (Vorgabe 10 Anfragen pro Sekunde) und eine optionale
Erneuerung alle N Tage stellst du auf der TMDB-Karte unter **Einstellungen ›
Integrationen** ein.

### 5.1 Die Liste

- Die Ansicht wechselst du zwischen **Poster** und **Tabelle**.
- Die Reiter filtern nach Zustand: **Alle**, **In der Bibliothek** und
  **Nicht zugeordnet**. Bei Serien zusätzlich **Ohne Dateien**.
- Dazu kommen die Suche, Filter nach Quelle (mit der Zahl der Titel je
  Quelle), Bibliothek und Qualität und die Sortierung.
- VOD-Streams haben keine Bibliothek: Sie erscheinen nur unter **Alle**
  Bibliotheken. Ihre Qualität ist nicht bekannt, der Qualitätsfilter lässt sie
  weg. Für die Sammelaktionen aus Abschnitt 5.3 lassen sie sich nicht
  markieren.

Ein Poster zeigt, wie viele gerade schauen und ob es offene Anfragen gibt. In
der Tabelle siehst du auch die Kategorien und Bouquets. **Kein Bouquet** heißt:
Nur Lines ohne Bouquets sehen den Titel.

Gibt es noch keine Bibliothek dieser Art, zeigt die Seite **Noch keine
Film-Bibliothek** mit einem Link zu **Bibliotheken** (bei Filmen nur, wenn es
auch keine VOD-Streams gibt).

### 5.2 Die Seite eines Titels

Oben stehen Poster, Beschreibung, Bewertung und die Knöpfe:

| Knopf | Wirkung |
|---|---|
| **Abspielen** | Spielt die Datei im Browser ab. Kann der Browser das Format nicht, können es die Player trotzdem. |
| **Bibliotheksdetails** | Dateien und Technik des Eintrags in der Bibliothek |

Darunter:

- **Dateien**: die Dateien mit Abspielen.
- **In den Apps**: in welchen Kategorien und Bouquets der Titel steht.
- **Ordner**: wo die Dateien des Titels liegen.

### 5.3 Viele Titel auf einmal

Markierst du Titel in der Liste, erscheint eine Leiste mit **Metadaten
aktualisieren**: Sie holt die Angaben neu von TMDB.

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
  besorgt den Titel nicht: Du legst die Datei selbst in eine Bibliothek
  (Abschnitt 4.6). Ist der Titel in der Bibliothek, wechseln die Anfragen auf
  **Verfügbar**.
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

---

## 8. Wer darf was?

| Rolle | Bibliothek |
|---|---|
| **Owner**, **Admin** | alles |
| **Mitarbeiter** | nach der Berechtigung für **Filme & Serien**: lesen oder auch ändern. **Anfragen** hängen an der Berechtigung **Anfragen & Meldungen**. |
| **Betrachter** | alles sehen, nichts ändern. |
| **Reseller** | nur **Anfragen**: eigene Anfragen stellen und sehen (Kapitel [Das Reseller-Panel](./reseller-panel.md)) |

Genehmigen und Ablehnen zeigt das Panel nur dem Owner und Admins.

---

## 9. Häufige Fragen

**Ein Film ist in der Bibliothek, aber nicht in der App.**
Sieh in die Karte **In den Apps** auf der Seite des Titels oder in die
**Player-Vorschau** mit dieser Line. Meist steht die Bibliothek in keinem
Bouquet der Line (Abschnitt 4.3).

**Kann das Panel einen fehlenden Titel für mich herunterladen?**
Nein. Das Panel spielt nur Dateien ab, die du selbst mitbringst. Importiere sie
auf den Stream-Servern (Abschnitt 4.6); eine Anfrage für den Titel wechselt auf
**Verfügbar**, sobald er in der Bibliothek ist.
