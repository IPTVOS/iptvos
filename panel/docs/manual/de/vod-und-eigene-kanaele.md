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
(Abzeichen **Anbieter** oder **M3U**). Ihre eigene Liste mit den
Sammelaktionen öffnet die Schaltfläche **VOD-Streams** oben auf **Bibliothek ›
Filme**. Eigene Kanäle stehen unter **Streams › Eigene Kanäle**.

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **VOD-Stream** | Ein einzelner Film oder eine Folge aus einer Provider-Playlist, ohne weitere Infos wie Handlung oder Bewertung. |
| **Direkt** | Das Panel überträgt externe Dateien in beiden Modi und zählt die Verbindungen. Der Player erhält einen Wiedergabelink, der die Anbieteradresse verbirgt. |
| **Über den Server** | Dein Server holt die Datei und gibt sie an den Player weiter. |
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
- Es gibt **Wiedergabe** mit **Direkt** und **Über den Server** (Abschnitt
  2.3).
- Es fehlen Catch-up und die Karte **Server**.

### 2.2 Die Liste

Die Liste **VOD-Streams** funktioniert wie die der
Live-Streams. Für VOD gibt es zusätzlich:

- die Reiter **Alle / Filme / Serien**: **Serien** zeigt die Einträge, deren
  Name nach einer Folge aussieht (z. B. „S01E02“),
- die Spalte **Wiedergabe** mit **Direkt** oder **Über den Server**,
- im Zeilenmenü **Über den Server abspielen** bzw. **Direktmodus verwenden**.

Filter nach Server und Problemen gibt es hier nicht. Ein VOD-Stream ist
**Online**, solange ihn jemand abspielt, sonst **Bereit** oder **Deaktiviert**.

### 2.3 Wiedergabe externer Dateien

Das Panel überträgt externe Dateien in beiden Modi und zählt die Verbindungen. Der Player erhält einen Wiedergabelink, der die Anbieteradresse verbirgt.

Der Schalter **Direktmodus für VOD beibehalten** erhält die Importeinstellung. Plane pro Zuschauer Bandbreite auf dem Panel ein. Spulen setzt Bereichsanfragen beim Anbieter voraus. Verwende eine öffentlich erreichbare HTTP- oder HTTPS-Mediendatei.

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
  Folge erkennt das Panel Namen wie „S01E02“, „S1 E2“ oder „Staffel 1 Folge 2“.
  Gibt es noch keine Serienbibliothek, legt das Panel eine an („Series“). Die
  Serien landen in Serien-Kategorien mit dem Namen ihrer bisherigen
  VOD-Kategorie und in denselben Bouquets.
- Die übrigen Filme kommen je nach Importeinstellung in „Movies (direct)“ oder „Movies“. Das Panel nimmt eine solche Bibliothek nur, wenn sie in keinem Bouquet ist, und
  legt sonst eine an. Die Titel bleiben in ihren Kategorien, also in denselben
  Bouquets.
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

Findet TMDB zu einem Titel nichts, bekommt er das Abzeichen **Nicht zugeordnet**. Das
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
   - **Logo wählen**: aus der Logo-Bibliothek (Kapitel
     [EPG und Logos](./epg-und-logos.md)). Erst möglich, wenn ein Name
     eingetragen ist.
   - **Kategorien**: leer lassen ergibt die Kategorie „24/7“.
   - **Bouquets**: Lines sehen den Kanal über diese Bouquets.
3. Unter **Programm** auf **Titel hinzufügen**, Bibliothek wählen und suchen.
   Filme fügst du mit **Hinzufügen** einzeln hinzu. Bei Serien öffnest du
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
  starten** (Vorgabe: an): Der erste Titel startet sofort. Aus = die Position in
  der Schleife bleibt, das laufende Programm kann aber springen.

Gespeichert wird mit **Speichern**. Läuft der Kanal gerade, startet er mit dem
neuen Programm neu.

### 3.3 Encoding

| Einstellung | Wirkung |
|---|---|
| **Auto** (Vorgabe, empfohlen) | Die Dateien laufen ohne Umwandlung, wenn das bei allen geht, sonst wird alles transkodiert. |
| **Kopieren** | Die Dateien laufen ohne Umwandlung, das kostet kaum CPU. Dateien, die Geräte nicht abspielen können (z. B. HEVC, 10-Bit), werden übersprungen, auch im TV-Guide. |
| **Transkodieren** | Jede Datei wird in H.264 mit fester Größe (16:9, 25 fps) umgewandelt. Spielt jede Datei ab, braucht aber CPU, solange jemand zuschaut. |
| **Ausgabeauflösung** | Bei **Auto** und **Transkodieren**: 576p, 720p (Vorgabe) oder 1080p. |
| **Audiosprache** | Welche Tonspur jede Datei spielt, z. B. Deutsch. Dateien ohne diese Sprache spielen ihre erste Spur. **Erste Spur jeder Datei** nimmt immer die erste. |

Ohne Umwandlung laufen nur Dateien in H.264 mit 8 Bit. Die Stream-Server nutzen
**Encoding** und **Audiosprache** noch nicht (Abschnitt 3.8).

### 3.4 Dateiprüfung

Bei einem vorhandenen Kanal prüft das Panel jede Datei automatisch: Codec,
Profil, Auflösung und Tonspuren. Die Karte **Dateiprüfung** zählt, welche
Dateien OK sind, welche einen Hinweis haben (z. B. andere Auflösung, Sprache
fehlt) und welche übersprungen werden (z. B. keine Datei, nicht lesbar, im
Modus **Kopieren** nicht abspielbar). **Erneut prüfen** startet die Prüfung
noch einmal.

### 3.5 Das Programm im TV-Guide

Das Panel erzeugt den TV-Guide aus der Schleife selbst. Folgen erscheinen als
„S01E02 · Titel“, Filme als „Titel (Jahr)“. Die Karte **Programm (EPG)** zeigt,
was Lines als Nächstes im Guide sehen. Zuordnen musst du nichts.

### 3.6 Die Liste

Unter **Streams › Eigene Kanäle** siehst du pro Kanal den **Status**, was
**Jetzt** läuft und **Als Nächstes** kommt, das **Encoding** und die
**Dateien** (**Alle Dateien OK**, Hinweise oder übersprungene Dateien). Die
Reiter filtern nach Status, die Suche findet Kanäle oder Laufendes.

Pro Zeile gibt es **Vorschau**, **Fingerprint**, **Kanaleinstellungen** und das
Programm. **Kanaleinstellungen** öffnet den normalen Kanal-Editor: Dort
änderst du nach dem Anlegen Name, Logo, Kategorien und Bouquets, schaltest
den Kanal ab oder löschst ihn.

Eigene Kanäle stehen nicht in der Liste **Live-Streams**.

### 3.7 Wann ein eigener Kanal läuft

Ein eigener Kanal startet, wenn der erste Zuschauer einschaltet, und zwar an
der Stelle, an der das Programm gerade steht. Wer einschaltet, sieht also
dasselbe wie im TV-Guide. In der Liste steht ein Kanal ohne Zuschauer grau auf
**Ruht**; das ist normal.

### 3.8 Auf den Stream-Servern

Der Stream-Server spielt den Kanal aus den Dateien seiner VOD-Bibliothek
(Kapitel [Server](./server.md)), in der Reihenfolge des Programms und endlos:

- Ein Programmpunkt braucht eine fertige Datei auf den Stream-Servern
  (Kapitel [Bibliothek](./bibliothek.md), Abschnitt 4.6). Punkte ohne eine solche Datei
  lässt der Server aus; ein Kanal ganz ohne solche Dateien läuft dort nicht.
- Der Kanal läuft auf dem Server, auf dem die meisten seiner Dateien liegen.
  Dateien, die nur auf einem anderen
  Server liegen, überspringt er.
- Nichts wird beim Abspielen neu codiert. Jede Datei muss denselben Video-Codec
  und denselben ersten Ton-Codec haben wie die erste spielbare Datei der Liste;
  eine andere überspringt der Server und nennt den Grund. **Encoding** und
  **Audiosprache** gelten nicht; es läuft die erste Tonspur.
- Das Programm im TV-Guide rechnet noch mit den Längen der Bibliotheksdateien.
  Sind die Dateien auf den Stream-Servern kürzer oder länger, weicht der Kanal
  bis zum nächsten Start vom Guide ab.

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

**Was bedeutet Direkt für VOD?**
Das Panel überträgt externe Dateien in beiden Modi und zählt die Verbindungen. Der Player erhält einen Wiedergabelink, der die Anbieteradresse verbirgt.

**Kann ich einen eigenen Kanal aus VOD-Streams bauen?**
Nein. Eigene Kanäle nutzen nur Titel aus der **Bibliothek**.

**Im eigenen Kanal fehlen Folgen.**
Sieh in die **Dateiprüfung**: Übersprungene Dateien laufen nicht. Eine Datei
braucht außerdem eine fertige Kopie auf den Stream-Servern und dieselben Codecs
wie die erste Datei (Abschnitt 3.8).

**Wie viel CPU braucht ein eigener Kanal?**
Kaum welche. Die Stream-Server spielen die Dateien ohne Neucodierung ab
(Abschnitt 3.8).
