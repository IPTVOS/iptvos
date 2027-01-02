---
description: "Filme und Folgen aus Provider-Playlists als VOD-Streams in IPTV OS und eigene 24/7-Kanäle aus deinen Filmen und Serien."
---

# VOD-Streams und eigene Kanäle

**VOD-Streams** sind Filme und Folgen aus den Playlists deiner Provider, die
Kunden jederzeit abrufen. **Eigene Kanäle** sind 24/7-Kanäle, die du selbst aus
Filmen und Serien zusammenstellst und die wie ein Fernsehsender endlos laufen.
Dieses Kapitel zeigt beides – mit den Beispielen „Muster-Film“ und dem Kanal
„Musterdetektive 24/7“.

VOD-Streams stehen mit allen anderen Filmen unter **Bibliothek › Filme**
(Abzeichen **M3U**). Ihre eigene Liste mit den
Sammelaktionen öffnet die Schaltfläche **VOD-Streams** oben auf **Bibliothek ›
Filme**. Eigene Kanäle stehen unter **Streams › Eigene Kanäle**.

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **VOD-Stream** | Ein einzelner Film oder eine Folge aus einer Provider-Playlist, ohne weitere Infos wie Handlung oder Bewertung. |
| **Serienbibliothek** | Serien mit Staffeln und Folgen im Bereich **Bibliothek** (BETA). Dort erscheinen sie in den Apps unter Serien. |
| **Eigener Kanal** (24/7-Kanal) | Ein Kanal, der eine Liste von Filmen und Folgen in einer Endlosschleife spielt, mit automatisch erzeugtem Programm. |

Die Kurzform:

> **VOD-Streams kommen vom Provider. Eigene Kanäle machst du aus deiner
> Bibliothek.**

---

## 2. VOD-Streams

### 2.1 Wie VOD-Streams ins Panel kommen

Fast immer über den Import: Beim **M3U importieren** wählst du für eine Gruppe
den Typ **Film (VOD)**. Gruppen mit Folgen kannst du gleich mit **Als Serien
importieren** in die Serienbibliothek schicken. Alles dazu im Kapitel
[M3U-Import & Provider](./import-und-provider.md).

Einzeln legst du einen VOD-Stream mit **Neuer VOD-Stream** an. Der Editor ist
derselbe wie bei Live-Streams (Kapitel [Live-Streams](./live-streams.md)), mit
diesen Unterschieden:

- **Typ** steht auf **Film (VOD)**. Der Typ lässt sich nach dem Anlegen nicht
  mehr ändern.
- Es fehlen Catch-up und die Karte **Server**.

### 2.2 Die Liste

Die Liste **VOD-Streams** funktioniert wie die der
Live-Streams. Für VOD gibt es zusätzlich:

- die Reiter **Alle / Filme / Serien**: **Serien** zeigt die Einträge, deren
  Name nach einer Folge aussieht (z. B. „S01E02“).

Filter nach Server und Problemen gibt es hier nicht. Ein VOD-Stream ist
**Online**, solange ihn jemand abspielt, sonst **Bereit** oder **Deaktiviert**.

### 2.3 Von wo sie spielen

Ein VOD-Stream spielt über Main: Das Panel holt die Datei mit User-Agent und Proxy
des Providers und reicht sie weiter. Plane pro Zuschauer Bandbreite auf Main ein.
Die Titel der Bibliothek spielen von den Stream-Servern, die für sie gewählt sind
(Kapitel [Bibliothek](./bibliothek.md), Abschnitt 4.2). Der Player sieht die
Adresse des Providers nie. Spulen geht, wenn der Provider Bereichsanfragen
beantwortet.

### 2.4 VOD-Streams werden von selbst Bibliothekstitel

VOD-Streams bekommen keine Poster, Beschreibungen oder Bewertungen. Das Panel
macht sie deshalb von selbst zu Bibliothekstiteln, egal wie sie ins Panel
gekommen sind (Playlist- oder XUI-Import, Anbieter, von Hand angelegt). Klicken
musst du dafür nichts: Etwa eine Minute nachdem neue VOD-Streams angekommen
sind, stehen sie unter **Bibliothek › Filme** und **Bibliothek › Serien** (BETA,
Kapitel [Bibliothek](./bibliothek.md)), mit Postern und Beschreibungen von TMDB in
der Inhaltssprache ihrer Kategorie (Kapitel
[Bouquets und Kategorien](./bouquets-und-kategorien.md)).

Was dabei passiert:

- Folgen kommen nach Serie und Staffel geordnet in die Serienbibliothek. Als
  Folge erkennt das Panel Namen wie „S01E02“, „S1 E2“, „S01 EP02“, „T01E02“,
  „Staffel 1 Folge 2“ oder „1. Staffel 2. Folge“, in einer Seriengruppe auch
  „1x02“ und „E02“ (Staffel 1). Ein Eintrag mit mehreren Folgen („S01E01E02“,
  „S01E01-E02“) spielt bei jeder von ihnen. Ein Film, den eine frühere Version aus so einem Eintrag gemacht hat,
  wird zur Folge, wenn du die Gruppe erneut als Serien importierst.
  Gibt es noch keine Serienbibliothek, legt das Panel eine an („Series“). Die
  Serien landen in Serien-Kategorien mit dem Namen ihrer bisherigen
  VOD-Kategorie und in denselben Bouquets.
- Die übrigen Filme kommen in die Bibliothek „Movies“. Das Panel nimmt eine
  Filmbibliothek nur, wenn sie in keinem Bouquet ist, und legt sonst eine an. Die
  Titel bleiben in ihren Kategorien, also in denselben Bouquets, und spielen von
  den Stream-Servern, die im Import gewählt wurden; keiner gewählt = Main.
- Das Logo ist das Poster, bis das von TMDB kommt.
- Alte Links funktionieren weiter: Ein Player, der die alte Stream-Nummer
  anfragt, bekommt den Film. Favoriten und „Weiterschauen“ dieser Filme beginnen
  in den Playern neu.
- Ein Film, dessen Link schon in der Bibliothek ist, kommt zu diesem Titel statt
  ein zweiter zu werden; eine erneut importierte Playlist überspringt Filme, die
  in der Bibliothek sind.
- Die Anbieter-Line bleibt beim Titel (sichtbar mit der Maus über dem
  **M3U**-Abzeichen).
- Die VOD-Streams werden gelöscht, sobald ihr Titel gespeichert ist.
- Übernommen wird nur, was ein Bibliothekstitel vollständig übernimmt.
  VOD-Streams bleiben: Erwachsenen- und deaktivierte Filme, Filme mit eigenem
  User-Agent oder Referer, Filme in keiner oder mehreren Kategorien (ein Titel
  hat eine, Lines sehen ihn darüber), Filme, die einzeln in einem Bouquet sind,
  und Filme mit Ersatzquellen. Sie stehen
  und zählen trotzdem unter **Bibliothek › Filme**; die Schaltfläche
  **VOD-Streams** dort öffnet sie.

Findet TMDB zu einem Titel nichts, bekommt er das Abzeichen **Nicht zugeordnet**. Das gilt
auch, wenn TMDB nur Filme nennt, die weder zum Titel noch zum Jahr passen (ein
Jahr Abweichung ist erlaubt). Das
Menü zeigt neben **Filme** und **Serien**, wie viele es sind, und die Liste zeigt
einen Hinweis mit **Anzeigen**. Nur diese Titel brauchen Handarbeit: einen
öffnen und den richtigen Titel wählen (Kapitel [Bibliothek](./bibliothek.md)).

### 2.5 Was die Apps sehen

Apps mit Xtream-Codes-Login zeigen VOD-Streams unter Filme, sortiert nach
ihren VOD-Kategorien. Jede Line sieht nur die VOD-Streams aus ihren Bouquets
(Kapitel [Bouquets & Kategorien](./bouquets-und-kategorien.md)). Unter Serien
erscheinen nur Serien aus der Serienbibliothek.

---

## 3. Eigene Kanäle (24/7)

Ein eigener Kanal spielt Filme und Folgen in einer festen Reihenfolge, endlos.
Die Apps zeigen ihn wie einen normalen Live-Kanal, mit einem Programm im
TV-Guide, das das Panel selbst erzeugt.

Die Titel kommen aus dem Bereich **Bibliothek** (BETA, Kapitel
[Bibliothek](./bibliothek.md)), also aus Filmen und
Serien mit Dateien auf deinen Stream-Servern. VOD-Streams aus Provider-Playlists
kannst du nicht verwenden.

### 3.1 Einen Kanal anlegen

Das Beispiel: Ein Kanal „Musterdetektive 24/7“ soll alle Folgen der Serie „Die
Musterdetektive“ zeigen.

1. Öffne **Streams › Eigene Kanäle** und klicke auf **Neuer 24/7-Kanal**.
2. Unter **Kanal**:
   - **Name**: „Musterdetektive 24/7“.
   - **Logo wählen**: aus der Logo-Bibliothek oder ein eigenes Bild (Kapitel
     [EPG und Logos](./epg-und-logos.md)). Erst möglich, wenn ein Name
     eingetragen ist.
   - **Kategorien**: leer lassen ergibt die Kategorie „24/7“.
   - **Bouquets**: Lines sehen den Kanal über diese Bouquets.
3. Unter **Programm** auf **Titel hinzufügen**, Bibliothek wählen und suchen.
   **Mehr anzeigen** am Ende der Liste lädt weitere Titel. Filme fügst
   du mit **Hinzufügen** einzeln hinzu. Bei Serien öffnest du
   **Episoden** und wählst **Alle Episoden hinzufügen** oder eine einzelne
   Staffel.
4. **Erstellen**.

Im Beispiel: „Die Musterdetektive“ suchen, **Episoden**, **Alle Episoden
hinzufügen**.

### 3.2 Das Programm

Die Titel laufen in der Reihenfolge der Liste und beginnen am Ende von vorn.
Oben steht, wie viele Titel es sind und wie lang eine Schleife dauert.

- **Nach oben** / **Nach unten** verschieben einen Eintrag, **Entfernen**
  löscht ihn. Bei Serien kannst du einzelne Folgen entfernen.
- **Mischen** ordnet die Einträge zufällig neu. Folgen einer Serie bleiben
  dabei zusammen und in ihrer Reihenfolge.
- Änderst du das Programm eines vorhandenen Kanals, erscheint **Schleife neu
  starten** (Vorgabe: an): Der erste Titel startet sofort. Aus = der laufende
  Titel läuft weiter, die neue Liste folgt danach. Ein Titel mit fester
  Sendezeit startet trotzdem pünktlich und beendet den Titel davor.

#### Ganze Ordner, Serien und Kategorien

**Titel hinzufügen** hat drei Reiter. **Titel** fügt Filme und Folgen einzeln
hinzu. Die beiden anderen fügen einen Teil der Liste hinzu, der sich selbst
füllt:

- **Ordner**: alle Titel eines **Watch Folder** eines Stream-Servers (Kapitel
  [Bibliothek](./bibliothek.md)) oder eines **Verzeichnisses** darin, mit oder
  ohne **Mit den Unterverzeichnissen**. Eine neue Datei kommt dazu, sobald ihr
  Titel in der Bibliothek steht, eine verschwundene fällt weg.
- **Kategorie**: alle Filme und Serien einer VOD-Kategorie. Eine Kategorie mit
  **18+** ist nur für einen Kanal, der selbst in einer Erwachsenen-Kategorie
  ist. In jedem anderen Kanal fallen Erwachsenen-Titel eines Ordners, einer
  Serie oder einer Kategorie weg, auch wenn sie es erst später wurden; der
  Eintrag sagt, wie viele.
- **Ganze Serie** (unter **Titel**, nach **Episoden**): alle Folgen in ihrer
  Reihenfolge; neue Folgen kommen von selbst dazu. **Alle Episoden hinzufügen**
  fügt die Folgen hinzu, die es jetzt gibt, und später nichts mehr.

**Reihenfolge** ist **Nach Name**, **Zufällig** oder **Neueste zuerst**; eine
Serie in einer Kategorie bleibt zusammen und in ihrer Reihenfolge. Das Panel
gleicht einmal pro Minute ab. Ändert sich die Liste, wird der laufende Titel
nie abgeschnitten, und der TV-Guide zieht nach. Ein solcher Eintrag wird als
Ganzes verschoben und entfernt. Eine Liste fasst höchstens 5000 Einträge; was
nicht mehr passt, wird am Eintrag gezählt. Löschst du die Kategorie oder den
Watch Folder, bleiben die Titel im Kanal, und neue kommen nicht mehr dazu; die
Rückfrage vor dem Löschen einer Kategorie nennt, wie viele Kanäle ihr folgen.

#### Titel mit fester Sendezeit

Die Uhr neben einem Eintrag setzt seine **Feste Sendezeit**: **Täglich um** oder
**An Wochentagen um** eine Uhrzeit, in der Zeitzone des Panels. Der Titel
startet dann auf die Minute genau.

- Die übrigen Titel füllen die Zeit davor, in der Reihenfolge der Liste. Einer, der
  für den Rest zu lang ist, wird übergangen und kommt gleich danach an die Reihe.
- Passt keiner mehr, wird der nächste Titel abgeschnitten, sobald der Titel mit
  fester Sendezeit startet, und läuft später noch einmal von vorn. Ein Titel, der
  länger ist als die Zeit zwischen zwei festen Sendezeiten, läuft nie bis zum Ende.
- Ein kurzer Titel springt vor einer festen Sendezeit höchstens einmal ein.
- Eine feste Sendezeit schneidet auch einen Titel mit früherer Sendezeit ab, der
  noch läuft.
- Eine ganze Staffel um 20:15 zeigt jeden Abend eine Folge. Auch Einträge mit
  derselben Uhrzeit und denselben Tagen wechseln sich ab.
- Ein Titel für einzelne Tage geht zur selben Uhrzeit vor einem für jeden Tag.

Beispiel: die Nachrichten täglich um 20:00, die Krimiserie freitags um 20:15,
dazwischen Filme. Der TV-Guide zeigt dieselben Zeiten.

Die Stream-Server des Kanals brauchen dafür den aktuellen Agenten (**Server →
Agent aktualisieren**); bis dahin speichert das Panel keine feste Sendezeit. Änderst du die Zeitzone des
Panels, ziehen die Zeiten mit, sobald du die Liste wieder speicherst.

Gespeichert wird mit **Speichern**. Ein laufender Kanal macht nach dem
laufenden Titel mit dem neuen Programm weiter; mit **Schleife neu starten**
startet er neu.

### 3.3 Welche Titel laufen

Die Stream-Server spielen die Dateien unverändert ab; während ein Kanal läuft,
wird nichts umgewandelt. Ein Titel braucht eine fertige Kopie seiner Datei auf
dem Stream-Server, der den Kanal abspielt. Was er sonst braucht, bestimmt
**Format** in der Karte **Wiedergabe**:

- **Das des ersten Titels, andere weglassen** (Kanäle aus der Zeit vor dieser
  Einstellung): Die Datei braucht denselben Video-Codec und denselben Ton-Codec
  wie der erste Titel, der läuft. Ist der in HEVC, laufen danach nur Titel in
  HEVC.
- **Das häufigste, andere vorbereiten** oder ein Format aus der Liste wie
  „H.264 / AAC“: Ein Titel in einem anderen Format bekommt eine **vorbereitete
  Kopie** im Format des Kanals. Sein Server erstellt sie einmalig, im
  Hintergrund und eine nach der anderen, nach Importen und anderen
  Umwandlungen, die nächsten Titel zuerst. Bis sie fertig ist, fällt der Titel
  weg und zeigt **Wird vorbereitet** mit dem Fortschritt in Prozent; danach
  kommt er von selbst dazu. Änderst du Format oder Sprache eines laufenden
  Kanals, läuft er weiter wie bisher, bis ebenso viele Titel auf die neue Art
  laufen können; er fällt deshalb nie aus. Bei **Das häufigste** legt das
  Panel das Format fest, sobald es die Dateien kennt; Titel, die du später
  hinzufügst, ändern es also nie.

Unter dem Feld steht vor dem Speichern, wie viele Titel eine Kopie bekommen
und wie viel Platz sie auf dem Server etwa brauchen. Bildgröße, Bildrate,
Bitrate und die Zahl der Tonkanäle dürfen von Titel zu Titel verschieden sein;
dafür entsteht keine Kopie. Eine Kopie entsteht für einen anderen Video-Codec
(immer nach H.264) oder einen anderen Ton-Codec (nach AAC, AC-3 oder E-AC-3).
Kanäle mit demselben Format teilen sich eine Kopie; sie ist kein Titel deiner
Bibliothek. Kopien belegen höchstens ein Fünftel der Platte des Servers; unter
dem Feld steht, wie viel das ist und wie viel belegt ist. Ist es voll, gehen
zuerst Kopien, die kein Kanal mehr braucht; ein Titel, dessen Kopie keinen
Platz findet, fällt weg. HDR-Filme werden zu gewöhnlichen Bildern, Filme mit
Zeilensprung zu Vollbildern. Der Server braucht den aktuellen Agenten
(**Server → Agent aktualisieren**); mit einem älteren fallen Titel in einem
anderen Format weiterhin weg.

**Tonsprache**: Es läuft die Spur in dieser Sprache. Ein Titel ohne eine
solche spielt seine erste Spur und hat einen Hinweis in der Liste. **Zweite
Sprache** läuft als zweite Tonspur mit. Bei einem Titel ohne sie läuft dort auch
seine erste Spur, denn die Spuren eines Kanals müssen bei jedem Titel gleich
sein; die Karte nennt, bei wie vielen Titeln das so ist. Erzwungene Untertitel
werden nicht gezeigt: Sie müssten in das Bild jedes Titels eingebrannt werden.

**Jede Runde neu mischen** spielt in jeder Runde jeden Titel einmal, in einer
anderen Reihenfolge. Wo zwei Runden aufeinandertreffen, kann ein Titel früher
wiederkommen, aber mindestens ein Drittel der anderen läuft dazwischen. Die
Reihenfolge ist nach einem Neustart dieselbe, und der TV-Guide zeigt sie exakt. Titel mit fester
Sendezeit behalten sie.

Titel, die nicht laufen, fehlen im Kanal und im TV-Guide.

### 3.4 Dateiprüfung

Das Panel prüft die Liste, während du sie bearbeitest, also vor dem Speichern.
Ein Titel, der nicht läuft, nennt den Grund direkt in der Liste:

| Grund | Was du tun kannst |
|---|---|
| **Keine fertige Kopie auf einem Stream-Server** | Warte, bis die Datei fertig ist, oder füge eine hinzu (Kapitel [Bibliothek](./bibliothek.md), Abschnitt 4.6). |
| **Die einzige Kopie liegt auf einem anderen Server als dem, der den Kanal abspielt** | Wähle den Server mit den Dateien als Quellserver des Kanals, oder kopiere die Datei auf diesen Server. |
| **Andere Codecs als der erste Titel** | Wähle ein **Format** in der Karte **Wiedergabe**, entferne den Titel, oder nimm nur Titel mit einem Codec in den Kanal. |
| **Wird im Format des Kanals vorbereitet** | Warte: Der Titel kommt dazu, sobald seine Kopie fertig ist. |
| **Der Server prüft die Datei noch; sie kommt dazu, sobald ihre Codecs bekannt sind** | Warte. Bleibt es dabei, ist die Datei beschädigt oder ihr Server offline. |
| **Auf dem Server ist kein Platz für seine vorbereitete Kopie** | Wähle das Format, das die meisten Titel haben, nimm Titel heraus, oder gib dem Server eine größere Platte. |
| **Keine Tonspur in der zweiten Sprache – dort läuft auch die erste Spur des Kanals** | Nichts zu tun; der Titel läuft. |
| **Noch ohne Titel** | Der Ordner, die Serie oder die Kategorie ist leer. Titel kommen von selbst dazu. |
| **Die Kopie im Format des Kanals konnte nicht erstellt werden; der Server versucht es erneut** | Sieh auf dem Server nach: Ist die Platte voll, ist die Datei beschädigt? |
| **Die Codecs lassen sich nicht in das Format des Kanals umwandeln** | Wähle H.264 als Format des Kanals, oder entferne den Titel. |
| **Anderes Format als der Kanal, und der Agent des Servers ist zu alt, um eine Kopie vorzubereiten** | Aktualisiere den Agenten unter **Server → Agent aktualisieren**. |
| **Keine Videospur** | Die Datei hat kein Bild. Entferne den Titel. |

Über der Liste steht, wie viele Titel nicht laufen. Die Karte **Dateiprüfung**
zählt die Titel mit **OK**, die mit **Hinweis** (z. B. andere Auflösung: Die
Bildgröße wechselt bei diesem Titel) und die mit **Übersprungen**. Du kannst eine
Liste mit übersprungenen Titeln speichern; sie laufen, sobald der Grund weg ist.

### 3.5 Das Programm im TV-Guide

Das Panel erzeugt den TV-Guide aus der Schleife selbst. Folgen erscheinen als
„S01E02 · Titel“, Filme als „Titel (Jahr)“. Die Karte **Programm (EPG)** zeigt,
was Lines als Nächstes im Guide sehen. Zuordnen musst du nichts.

### 3.6 Die Liste

Unter **Streams › Eigene Kanäle** siehst du pro Kanal den **Status**, was
**Jetzt** läuft, **Als Nächstes** kommt und die
**Dateien** (**Alle Dateien OK**, Hinweise oder übersprungene Dateien). Der
Status ist der Modus des Kanals (Abschnitt 3.7); die Reiter filtern danach, die Suche findet Kanäle oder Laufendes.

Pro Zeile gibt es **Vorschau**, **Fingerprint**, **Kanaleinstellungen** und das
Programm. **Kanaleinstellungen** öffnet den normalen Kanal-Editor: Dort
änderst du nach dem Anlegen **Modus**, Name, Logo, Kategorien und Bouquets, schaltest
den Kanal ab oder löschst ihn.

Eigene Kanäle stehen nicht in der Liste **Live-Streams**.

### 3.7 Wann ein eigener Kanal läuft

Wie jeder Live-Kanal hat ein eigener Kanal einen **Modus**
(**Kanaleinstellungen**; Kapitel [Live-Streams](./live-streams.md), Abschnitt 2):

- **Auf Abruf**, die Vorgabe: Er startet, wenn der erste Zuschauer einschaltet,
  und zwar an der Stelle, an der das Programm gerade steht. In der Liste steht er
  ohne Zuschauer grau auf **Auf Abruf**; das ist normal.
- **Live**: Er läuft ständig, auch ohne Zuschauer, den ganzen Tag oder zwischen
  zwei Uhrzeiten. Eine Provider-Verbindung belegt er nicht.
- **Gestoppt**: Er läuft nicht, auch nicht für einen Zuschauer.

Wer einschaltet, sieht dasselbe wie im TV-Guide. Für viele Kanäle auf einmal gibt
es **Modus setzen** unter **Massenbearbeitung**.

### 3.8 Auf den Stream-Servern

Der Stream-Server spielt den Kanal aus den Dateien seiner VOD-Bibliothek
(Kapitel [Server](./server.md)), in der Reihenfolge des Programms und endlos:

- Der Kanal läuft auf einem Server: auf dem Quellserver, den du für ihn gewählt
  hast, sonst auf dem seiner Server, auf dem die meisten seiner Titel liegen.
  Titel, deren einzige Datei auf einem anderen Server liegt, fehlen (Abschnitt
  3.3); ein Kanal ganz ohne spielbaren Titel läuft nicht.
- Ist dieser Server länger als 30 Sekunden weg, spielt ein anderer Server des
  Kanals die Titel, die er selbst hat, und der Guide zeigt sie. Ist der Server
  wieder seit einer Minute da, spielt er weiter.
- Der TV-Guide entsteht aus derselben Liste und den genauen Längen dieser
  Dateien, deshalb bleiben Guide und Bild zusammen.
- Lässt sich eine Datei nicht abspielen, zeigt der Kanal stattdessen die Titel
  danach. Ist die Zeit des defekten Titels vorbei, geht das Programm weiter wie
  im Guide. Zuschauer bleiben verbunden.

---

## 4. Wer darf was?

**VOD-Streams** gehören zum Bereich **Kanäle**, **Eigene Kanäle** zum
Bereich **Filme & Serien**. Mit Leserecht siehst du alles, ändern kannst du
nur mit Schreibrecht. Für **Kanaleinstellungen** eines eigenen Kanals brauchst
du auch die Berechtigung für **Kanäle**. Reseller sehen beide Seiten nicht.

---

## 5. Häufige Fragen

**Meine Serienfolgen stehen in der App unter Filme.**
Das Panel verschiebt sie etwa eine Minute nach ihrer Ankunft von selbst in die
Serienbibliothek (Abschnitt 2.4). Bleiben sie unter Filme, werden ihre Namen nicht
als Folgen erkannt („S01E02“, „Staffel 1 Folge 2“), oder sie haben einen eigenen
User-Agent oder Referer. Importiere eine solche Gruppe künftig mit **Als Serien
importieren**.

**Kann ich einen eigenen Kanal aus VOD-Streams bauen?**
Nein. Eigene Kanäle nutzen nur Titel aus der **Bibliothek**.

**Im eigenen Kanal fehlen Folgen.**
Öffne das Programm: Jeder Titel, der nicht läuft, nennt den Grund (Abschnitt 3.4).

**Wie viel CPU braucht ein eigener Kanal?**
Kaum welche. Die Stream-Server spielen die Dateien ohne Neucodierung ab
(Abschnitt 3.8).
