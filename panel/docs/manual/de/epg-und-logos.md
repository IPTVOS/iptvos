---
description: "EPG-Quellen in IPTV OS anlegen, Kanäle mit dem Programmführer verknüpfen und Logos aus der Logo-Bibliothek zuweisen."
---

# EPG und Logos

Der **EPG** (elektronischer Programmführer, im Panel auch „Guide“) zeigt deinen
Zuschauern, was gerade läuft und was als Nächstes kommt. **Logos** sind die
Senderbilder in der Kanalliste der Apps. Dieses Kapitel zeigt, wie du
EPG-Quellen anlegst, Kanäle mit dem Guide verknüpfst und Logos aus der
Logo-Bibliothek zuweist – mit einem durchgehenden Beispiel „DE: Muster Sport 1
HD“.

Im Menü findest du den EPG unter **Streams › EPG**, die Logo-Bibliothek unter
**Einstellungen › Logos**. Pro Kanal stellst du beides im Kanal-Editor ein
(Kapitel [Live-Streams](./live-streams.md)).

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **EPG-Quelle** | Eine XMLTV-Datei (`.xml` oder `.xml.gz`) im Internet oder eine, die du hochlädst, aus der das Panel das Programm vieler Sender holt. |
| **Guide-Kanal** | Ein Sender in einer EPG-Quelle, mit eigener ID, z. B. `MusterSport.de`. |
| **EPG-Kanal-ID** (tvg-id) | Die ID des Guide-Kanals, die bei einem deiner Kanäle eingetragen ist. Darüber findet das Panel dessen Programm. |
| **Priorität** | Entscheidet, welche Quelle gewinnt, wenn mehrere Quellen dieselbe ID kennen. Niedriger gewinnt. |
| **Zeitversatz** | Verschiebt das Programm einer Quelle oder eines einzelnen Kanals. |
| **Logo-Bibliothek** | Rund 11.000 Senderlogos, die dein Panel selbst ausliefert. |

Die Kurzform:

> **Quelle anlegen, Kanäle zuordnen, fertig. Die Apps holen sich den Guide
> danach selbst.**

---

## 2. Die EPG-Seite

Unter **Streams › EPG** stehen oben drei Kacheln:

| Kachel | Bedeutung |
|---|---|
| **Live-Kanäle mit Guide** | Wie viele deiner Live-Kanäle eine EPG-Kanal-ID haben, die eine aktivierte Quelle auch kennt. Diese Kanäle zeigen in den Apps ein Programm. |
| **Kanäle mit EPG-ID** | Wie viele Kanäle überhaupt eine ID haben, auch IDs aus der Provider-Playlist, die keine deiner Quellen kennt. |
| **Guide für Player** | Die Adresse, unter der Apps den Guide laden (`/xmltv.php?username=…&password=…`). |

Ist die erste Zahl deutlich kleiner als die zweite, tragen viele Kanäle eine ID,
zu der es kein Programm gibt. Dann hilft **Kanäle automatisch zuordnen**
(Abschnitt 4).

Darunter stehen deine Quellen mit **Priorität**, **Daten** (wie viele Kanäle
und Sendungen die Quelle geliefert hat) und **Status**: wann sie zuletzt
abgerufen wurde und wie oft („alle 12 h“), **Noch nicht abgerufen** oder der
letzte Fehler in Rot mit dem Alter des Guides, den die Quelle weiter nutzt. Während ein von dir gestartetes **Jetzt importieren**
läuft, zeigt die Zeile **Importiere…**.

Im Menü einer Quelle (drei Punkte) stehen **Jetzt importieren**, **Bearbeiten**
und **Löschen**.

---

## 3. Eine EPG-Quelle anlegen

Das Beispiel: Deine Kanäle sind deutsche Sender, und du hast die XMLTV-URL
eines deutschen Guides (eines kostenlosen oder den deines Anbieters bzw. eines
kostenpflichtigen Guide-Dienstes).

1. Öffne **Streams › EPG** und klicke auf **Eigene XMLTV-Quelle**.
2. Trage unter **Name** einen Namen und unter **XMLTV-URL** die Adresse ein
   (Zugangsdaten in der URL sind erlaubt).
3. Lass **Priorität** auf 100 und **Aktualisieren alle** auf 12 Stunden,
   **Speichern**.

Der erste Import läuft sofort im Hintergrund. Nach kurzer Zeit zeigt die Zeile
unter **Daten**, wie viele Kanäle und Sendungen die Quelle hat.

Hast du den Guide als Datei statt als Adresse? Dann wähle **Datei** und such sie aus.

Die Felder im Überblick:

| Feld | Wirkung |
|---|---|
| **Name** | Nur für dich, bis 100 Zeichen. |
| **Von einer URL** / **Datei** | Woher der Guide kommt: von einer Adresse oder aus einer Datei, die du hochlädst. |
| **XMLTV-URL** | Adresse der Datei, `http://` oder `https://`, unkomprimiert oder gzip. |
| **XMLTV-Datei auswählen …** | Die Datei, unkomprimiert oder gzip, bis 256 MB. Andere Archive (`.xz`, `.zip`) musst du vorher entpacken. |
| **Priorität** | 0 bis 1000, Vorgabe 100 (IPTV OS EPG: 200). Niedriger gewinnt (Abschnitt 3.1). |
| **Aktualisieren alle** | 1 bis 168 Stunden, Vorgabe 12. |
| **Zeitversatz** | Verschiebt alle Sendungen dieser Quelle, z. B. wenn der Guide in der falschen Zeitzone ist. Gilt sofort, ohne neuen Import. |
| **Aktiviert** | Aus = die Quelle wird nicht mehr importiert und nicht mehr für das Programm genutzt. |

Gut zu wissen:

- Das Panel behält das Programm von 7 Tagen zurück bis 8 Tage voraus. Die
  Apps bekommen 7 Tage voraus und bei einem Kanal mit Catch-up so viele Tage
  zurück, wie sein Catch-up reicht, höchstens 7. Bei anderen Kanälen bekommen sie
  die letzten 12 Stunden.
- Solange der benutzte Guide noch Sendungen vor sich hat, ersetzt ihn keine Datei,
  die leer ist, mittendrin abbricht oder keine Sendungen ab jetzt enthält: Der
  alte bleibt, und der Status zeigt den Fehler. Eine nur leicht beschädigte Datei,
  z. B. ohne ihre letzte Zeile, wird benutzt, wenn sie so weit reicht wie der alte
  Guide. Ist der alte abgelaufen, nimmt das Panel, was es lesen kann.
- Was ein Kanal vor der ersten Sendung der neuen Datei hatte, bleibt 7 Tage. So
  behält Catch-up seinen Guide, auch wenn die Datei erst heute beginnt.
- UTF-8 und die gängigen älteren Zeichensätze (z. B. ISO-8859-1, Windows-1254)
  werden gelesen.
- Zeiten gelten in der Zeitzone, die die Datei nennt: als `+0200`, mit dem
  üblichen Kürzel, z. B. `CET`, oder als Ort, z. B. `Europe/Berlin`. Eine Zeit ohne
  Zone gilt als UTC. Kennt das Panel die Zone nicht, liest es die Zeiten als UTC
  und sagt das bei der Quelle; du korrigierst sie mit **Zeitversatz**.
- Vor Version 2.0.4 las das Panel nur die Form `+0200` und hielt jede andere Zone
  für UTC. Hast du dagegen einen **Zeitversatz** eingestellt, zählen die Stunden
  jetzt doppelt. Nach dem nächsten Import zeigt die Quelle einen Hinweis: Stell
  **Zeitversatz** auf **Keiner** und prüfe eine Sendung. Hast du den Zeitversatz
  bei einzelnen Kanälen eingestellt, nennt der Hinweis das, und du änderst ihn
  dort. Er verschwindet, wenn du die Quelle speicherst.
- Änderst du die **XMLTV-URL** einer vorhandenen Quelle, holt das Panel die
  neue Datei erst beim nächsten planmäßigen Abruf. Willst du sie sofort,
  wähle **Jetzt importieren**.
- Eine hochgeladene Datei behält das Panel und liest sie bei jeder Aktualisierung
  neu. So kommen die späteren Tage eines langen Guides von selbst dazu. Ist ihr
  Programm zu Ende, zeigt die Quelle einen Fehler: Öffne sie, wähle eine neue
  Datei und speichere. Die neue ersetzt die alte und wird sofort importiert. Mit
  der Quelle wird auch ihre Datei gelöscht.
- Schlägt ein Import fehl, versucht das Panel es nach einer Stunde wieder. Das
  Dashboard meldet dann „EPG-Quelle … konnte nicht
  importiert werden“.
- Alle Quellen auf einmal aktualisierst du unter **Wartung › Werkzeuge** mit
  **EPG jetzt aktualisieren**.

**Löschen** entfernt die Programmdaten der Quelle. Deine Kanäle behalten ihre
EPG-Kanal-ID und nutzen eine andere Quelle, wenn eine sie kennt.

### 3.1 Mehrere Quellen und die Priorität

Du kannst beliebig viele Quellen anlegen, z. B. einen kostenpflichtigen Guide
mit Priorität 1 und einen kostenlosen mit 100. Kennen mehrere Quellen dieselbe
EPG-Kanal-ID, kommt das ganze Programm dieses Senders aus der Quelle mit der
niedrigsten Zahl. Nach deren letzter Sendung, oder wenn sie für den Sender nichts
hat, geht es mit der nächsten Quelle weiter, die die ID kennt. Für dieselbe Zeit
werden zwei Quellen nie gemischt: Eine Lücke zwischen zwei Sendungen der ersten
Quelle bleibt. Bei gleicher Zahl gewinnt die Quelle, die zuerst angelegt wurde.

IPTV OS EPG wird mit Priorität 200 angelegt, also nach deinen eigenen Quellen: Es
füllt die Kanäle, die deine Quellen nicht kennen, macht weiter, wo deren Programm
endet, und ändert sonst nichts. Soll es
vorgehen, gib seiner Quelle eine niedrigere Zahl als deinen eigenen, z. B. 50.
Vor 2.0.4 angelegte IPTV-OS-EPG-Quellen behalten ihre Zahl (100).

### 3.2 Guide aus der Playlist übernehmen

Nennt die Playlist eines Providers selbst einen TV-Guide, bietet der
**M3U importieren**-Assistent **Als EPG-Quelle hinzufügen** an (Kapitel
[M3U-Import & Provider](./import-und-provider.md)). Die neue Quelle heißt dann
„Playlist-Guide · …“ und bekommt die Vorgaben (Priorität 100, alle 12 h).


### 3.3 IPTV OS EPG

IPTV OS EPG bietet Panels, die mit einem IPTV-OS-Konto verbunden sind, täglich
aktualisierte Guides nach Land. Eigene XMLTV-Quellen kannst du ohne Konto
hinzufügen.

Der Bereich **IPTV OS EPG** unter **Streams › EPG** zeigt, was gilt:

| Der Bereich zeigt | Bedeutung |
|---|---|
| **Mit deinem IPTV-OS-Konto verbinden** | Das Panel ist nicht verbunden. Der Knopf öffnet **Einstellungen › IPTV-OS-Konto**. |
| **N Tage kostenlos testen** | Das Panel ist verbunden, und der kostenlose Test ist für es offen. Der Knopf startet den Test nach einer Bestätigung auf diesem Panel; er endet von selbst, es wird nichts berechnet. Kann er nicht starten, nennt der Bereich den Grund. |
| **IPTV-OS-Store öffnen** | Das Panel ist verbunden, aber IPTV OS EPG läuft nicht. Der Text darunter sagt, warum, z. B. dass es zurzeit keinen kostenlosen Test gibt. Der Knopf öffnet **Einstellungen › IPTV-OS-Store**. |
| **Kostenloser Test: noch N Tage, bis …** oder **Aktiv** | Das Modul läuft. Unter **Pakete** und **Länder** fügst du Guides hinzu. |

Einen Guide hinzufügen: Klicke unter **Länder** auf ein Land; die Quelle „IPTV
OS EPG · Deutschland“ wird mit Priorität 200 und Aktualisierung alle 12 Stunden
angelegt. Unter **Pakete** legt **Hinzufügen** neben einem Paket die Guides
mehrerer Länder in eine Quelle: **Ganze Welt** ist jedes Land, eine Region wie
**Europa** nur ihre eigenen. Ein Land, das IPTV OS EPG später bekommt, gehört
von selbst zu seinem Paket. Ein Paket ist groß: Nimm eine Region statt der
ganzen Welt, wenn deine Kanäle aus einer stammen. Kann ein Land nicht gelesen
werden oder ist seine Datei beschädigt, bleibt sein bisheriger Guide, während die
anderen aktualisiert werden. Der Schalter neben der Suche
sortiert die Länder: **Meiste Sender**, **A–Z** oder **Nach Region**.

Das Panel holt die Dateien mit einer Adresse, die IPTV OS nur für dieses Panel
signiert; sie gilt wenige Stunden und nie über das Ende deines Tests oder
Abos hinaus. Endet der Test oder das Abo, oder wird das Modul auf ein anderes
Panel verschoben, zeigt der Bereich **IPTV OS EPG wird nicht mehr
aktualisiert**, und der **Status** der Quellen nennt den Grund: Die
IPTV-OS-EPG-Quellen werden nicht mehr aktualisiert, die schon importierten
Guides bleiben, bis ihre Sendungen abgelaufen sind, und nichts wird gelöscht.
Läuft das Modul wieder, klicke auf **Erneut prüfen**: Die Quellen werden in der
nächsten Runde importiert.

**N Tage kostenlos testen**, **IPTV-OS-Store öffnen** und **Erneut prüfen** sieht der
Inhaber des Panels. **Erneut prüfen** tut dasselbe wie **Jetzt
melden** unter **Einstellungen › IPTV-OS-Konto**.

---

## 4. Kanäle zuordnen

Ein Kanal zeigt ein Programm, wenn seine **EPG-Kanal-ID** zu einem Guide-Kanal
einer aktivierten Quelle passt. Die ID kommt auf drei Wegen in den Kanal.

### 4.1 Automatisch bei neuen Kanälen

Unter **Einstellungen › Allgemein** steht **Neue Kanäle automatisch mit dem
Guide verknüpfen** (Vorgabe: an). Nach jedem EPG- und jedem Kanal-Import bekommen
Kanäle **ohne** ID und Kanäle, deren ID keine deiner Quellen kennt (z. B. aus einer
Provider-Playlist), eine passende anhand von Name und Land. Eine ID, die du selbst
gewählt hast, und eine ID, die eine Quelle kennt, werden nie geändert. Auch eine
abgeschaltete Quelle kennt ihre IDs noch.

### 4.2 Viele Kanäle auf einmal: Kanäle automatisch zuordnen

Provider-Playlists bringen oft eigene IDs mit, und manche davon sind falsch.
Dafür gibt es auf der EPG-Seite **Kanäle automatisch zuordnen**:

1. Klicke auf **Kanäle automatisch zuordnen**.
2. Klicke auf **Vorschau**. Noch ändert sich nichts.
3. Das Panel zeigt vier Zahlen:

   | Zahl | Bedeutung |
   |---|---|
   | **Neu** | Kanäle, die eine ID bekommen. |
   | **Korrigiert (falsche ID)** | Kanäle, deren bisherige ID durch eine passendere ersetzt wird. |
   | **Bereits korrekt** | Bleiben, wie sie sind. |
   | **Kein Treffer** | Kein passender Guide-Kanal gefunden. |

   Darunter siehst du Beispiele: Kanal, alte ID (durchgestrichen), neue ID und
   Quelle.
4. Passt die Vorschau, klicke auf **{n} Änderungen übernehmen**.

So ordnet das Panel zu:

- Es nimmt das **Länderpräfix** aus dem Kanalnamen („DE:“ oder „DE |“) und das
  Land aus der Guide-ID (`MusterSport.de` → de).
- Es vergleicht die Namen ohne Groß-/Kleinschreibung, Akzente, Sonderzeichen und
  Qualitätsangaben wie HD, FHD, SD oder RAW. „DE: Muster Sport 1 HD“ passt also
  zu „Muster Sport 1“ im deutschen Guide.
- Nennt der Kanalname kein Land, zählt das der eigenen ID des Kanals
  (`sport1.fr` → fr). Nach einem Import bekommt so ein Kanal nie den Guide eines
  anderen Landes.
- UHD- und 4K-Kanäle bleiben getrennt von der HD-Fassung.
- Kennen mehrere Quellen den Sender, gewinnt die mit der niedrigsten Priorität;
  die nächste macht nach ihrer letzten Sendung weiter.

> **Hinweis:** Eine ID, die du selbst im Kanal-Editor gewählt hast, bleibt. Bei IDs
> von vor 2.0.4 weiß das Panel nicht, wer sie gesetzt hat: Sieh dir die Beispiele
> in der Vorschau an, bevor du übernimmst. Kanäle ohne Namenstreffer behalten ihre
> ID.

Fehlt eine ID einmal in ihrer Quelle, behält der Kanal sie. Von selbst sucht das
Panel erst einen anderen Guide, wenn die ID 3 Tage lang und in 3 Importen fehlt.

Den Zeitversatz der Kanäle ändert die Zuordnung nicht.

### 4.3 Einzeln im Kanal-Editor

Im Kanal-Editor unter **EPG** (Karte **Guide-Kanal**):

1. Unter **Guide-Kanäle suchen…** steht schon der Kanalname ohne Länderpräfix
   und Qualitätsangabe. Die Liste zeigt passende Guide-Kanäle aus deinen
   aktivierten Quellen mit ID und Quelle.
2. Klicke auf den richtigen Eintrag. Seine ID steht jetzt unter
   **EPG-Kanal-ID**. Du kannst sie auch von Hand eintragen; **Entfernen** leert
   das Feld.
3. Die Karte **Programm** zeigt die nächsten Sendungen, die laufende mit
   **Jetzt**. Steht dort **Keine Programmdaten**, hat keine aktive Quelle in
   den nächsten 48 Stunden Sendungen für diese ID.
4. **Speichern**.

**Zeitversatz** verschiebt das Programm nur dieses Kanals, z. B. um +1:00 h für
einen +1-Kanal, der das Programm des Originals nutzt. Er kommt zum Zeitversatz
der Quelle dazu. Wählbar sind −12 h bis +12 h, zwischen −2 h und +2 h in
Schritten von 15 Minuten. Viele Kanäle auf einmal verschiebst du in der
Kanalliste über die Massenaktion **Zeitversatz**.

**EPG verwalten** führt zurück zur EPG-Seite.

### 4.4 Kanäle ohne EPG finden

In der Kanalliste unter **Streams › Live-Streams** zeigt der Problemfilter
**Kein EPG** alle Kanäle ohne EPG-Kanal-ID. Die Spalte **EPG** (unter
**Spalten** einblenden) zeigt ein Häkchen, wenn eine ID eingetragen ist.

Beachte: Beides prüft nur, ob eine ID eingetragen ist, nicht, ob eine Quelle sie
kennt. Wie viele Kanäle wirklich ein Programm haben, zeigt die Kachel **Live-Kanäle mit
Guide** auf der EPG-Seite.

### 4.5 Eigene Kanäle

Eigene 24/7-Kanäle (**Streams › Eigene Kanäle**) brauchen keine Zuordnung: Ihr
Programm entsteht automatisch aus dem Ablaufplan. **Kanäle automatisch
zuordnen** und **Logos zuweisen** lassen sie aus.

### 4.6 Vorschläge: Zuordnungen, bei denen das Panel nicht sicher ist

Namen in Playlists werden auf viele Arten geschrieben. Wo der genaue Vergleich
aus 4.2 nichts findet, liest das Panel die Namen nach einigen Regeln:

- Qualitäts- und Codec-Wörter (HD, FHD, SD, HEVC, H.265, 50 fps und Ähnliches)
  und Füllwörter fallen weg; „one“ und „1“, „&“, „and“ und „und“ sind dasselbe,
  ebenso zusammen oder getrennt geschriebene Wörter.
- Eine Nummer gehört zum Namen: Ein Kanal, der auf 1 endet, bekommt nie den
  Guide des Kanals, der auf 2 endet.
- Ein Land wird nie überschritten: Ein Kanal mit „DE“ bekommt keinen Guide eines
  anderen Landes, und wo der Name und die eigene ID des Kanals zwei verschiedene
  Länder nennen, wird nichts vorgeschlagen.
- Bei lokalen Sendern aus den USA und Kanada zählt das Rufzeichen (vier
  Buchstaben, die mit K, W oder C beginnen, wie in „WZZQ-DT“). Eine Ziffer
  dahinter bezeichnet einen anderen Sender: „WZZQ-DT2“ ist nicht „WZZQ-DT“.
- Ein Wort vor einem Doppelpunkt, das kein Land, keine Sprache und kein
  Qualitätswort ist („VIP:“, ein eigener Bereich des Anbieters, eine Marke),
  kann zum Namen gehören. Ohne es wird ein Treffer nur vorgeschlagen.
- Ein Name, der nur eine Nummer ist („TV 1“, „One“), wird nach diesen Regeln
  nie übernommen: Zu viele Kanäle heißen so.

Ein Treffer, der sich nur in der Schreibweise unterscheidet, wird wie jeder
andere übernommen. Ein Treffer, der nur wahrscheinlich ist, wird **nicht**
übernommen, denn ein falscher Guide ist schlechter als keiner. Er erscheint als
Vorschlag in der Karte **Vorschläge** auf der EPG-Seite:

| Angezeigter Grund | Bedeutung |
|---|---|
| Anderer Feed | Einer der beiden ist eine zeitversetzte (+1) oder regionale (East, West) Fassung des anderen. |
| Nur einer ist UHD | Der Guide hat den Kanal, aber nicht in derselben Qualität. |
| Rufzeichen | Der Name enthält das Rufzeichen eines Senders, ohne es als solches zu kennzeichnen. |
| Kein Land | Die Namen sind gleich, aber einer nennt kein Land. |
| Nur einer hat eine Nummer | Die Namen sind bis auf eine Nummer gleich. |
| Nur eine Nummer | Der Name ist nichts als eine Nummer. |
| Ohne das erste Wort | Die Namen sind gleich, wenn das Wort vor dem Doppelpunkt wegfällt. |
| Anderswo gewählt | Du hast diesen Guide für einen Kanal gleichen Namens in einem anderen Land gewählt, oder nur einer der beiden nennt ein Land. |

Jede Zeile zeigt den Kanal, den vorgeschlagenen Guide-Kanal mit seiner Quelle
und was dort unter **Läuft jetzt** läuft, damit du es mit dem Kanal vergleichen
kannst.

- **Annehmen** verknüpft den Kanal mit dem vorgeschlagenen Guide.
- **Ablehnen** (Menü **Aktionen**) verwirft den Vorschlag. Das Panel schlägt
  diesen Guide für einen Kanal dieses Namens nicht noch einmal vor.
- **Anderen wählen…** (Menü **Aktionen**) öffnet eine Suche über deine
  Guide-Kanäle; der gewählte wird der Guide des Kanals, der vorgeschlagene wird
  abgelehnt.
- Hake mehrere Zeilen an, um sie gemeinsam mit **Annehmen** oder **Ablehnen** zu
  entscheiden.
- **Erneut suchen** geht alle Kanäle ohne Guide noch einmal durch. Nach jedem
  EPG-Import und jedem Kanal-Import macht das Panel das von selbst.

Was du annimmst, ablehnst oder wählst, merkt sich das Panel unter dem Namen und
dem Land des Kanals, ebenso einen Guide, den du im Kanal-Editor (4.3) setzt. Das
Land ist das, mit dem der Name beginnt, sonst das, auf das die eigene EPG-ID des
Kanals endet, sonst das, mit dem der Name seiner Kategorie beginnt. Wird eine
Playlist erneut importiert oder kommt derselbe Kanal von einem anderen Anbieter,
erhält er den gewählten Guide, und Abgelehntes wird nicht erneut vorgeschlagen.
Ein Kanal gleichen Namens aus einem anderen Land, oder einer, bei dem nur einer
der beiden ein Land nennt, bekommt deine Wahl nicht von selbst: Sie wird
vorgeschlagen.
Der Reiter **Entscheidungen** zeigt, was gemerkt ist; **Vergessen** entfernt
einzelne Einträge, **Alle vergessen** jeden. Vergessen ändert keinen Kanal: Das
Panel darf nur wieder vorschlagen.

### 4.7 Der Guide in mehreren Sprachen

Manche Guides liefern Titel und Beschreibung einer Sendung in mehreren Sprachen.
Ohne Einstellung behält das Panel wie bisher den ersten Titel jeder Sendung. So
behältst du mehr:

1. Wähle unter **Einstellungen › Allgemein** die Sprachen in **Guide-Sprachen**.
   Nur diese werden gespeichert; jede Sprache speichert die Texte solcher
   Sendungen ein weiteres Mal, hake also nur an, was deine Zuschauer brauchen.
2. Importiere den Guide erneut (**Jetzt importieren** im Menü der Quelle, oder
   warte auf den nächsten Import). Die Einstellung gilt ab dem nächsten Import.
3. Wähle die **Guide-Sprache** für eine Live-Kategorie (**Streams ›
   Kategorien**) oder für einen einzelnen Kanal im Kanal-Editor unter **EPG**.
   Ein Kanal mit **Wie die Kategorie** folgt seiner Kategorie.

Was ein Zuschauer bekommt: Hat die Line eine eigene Inhaltssprache und die
Sendung hat sie unter den behaltenen Sprachen, dann diese; sonst die des Kanals,
sonst die der Kategorie, sonst den ersten Titel des Guides. Titel und
Beschreibung kommen immer aus derselben Sprache: Eine Sendung ohne Beschreibung
in dieser Sprache wird ohne gezeigt. Das gilt für
`xmltv.php`, den Kurz-Guide der Apps, Set-Top-Boxen, den Web-Player und die
Titel im Catch-up. Eine Sendung, die nur eine Sprache hat, wird in dieser
gezeigt.

Von einer Guide-Datei (`xmltv.php`) hält das Panel neben der Fassung für alle
zwei Fassungen in den eigenen Sprachen von Lines bereit. Eine Line mit einer
weiteren Sprache bekommt die Fassung für alle, in den Sprachen der Kanäle und
Kategorien.

### 4.8 Ein Platzhalter für Kanäle ohne Guide

Manche Apps zeigen eine leere Zeile oder blenden den Kanal in ihrem Guide aus,
wenn ein Kanal kein Programm hat. Für eine Live-Kategorie kannst du
**Platzhalter-Sendung** einschalten (**Streams › Kategorien**, standardmäßig
aus) und Blöcke von 1 bis 6 Stunden wählen. Ihre Kanäle zeigen dann überall, wo
der Guide nichts für sie hat, eine Sendung mit dem Kanalnamen. **Titel des
Platzhalters** setzt einen anderen Text; `{channel}` steht für den Kanalnamen.

Die Blöcke beginnen um Mitternacht in der Zeitzone des Panels und sind jeden
Tag dieselben; sie reichen zwei Tage voraus. Der Platzhalter entsteht in dem
Moment, in dem eine App fragt, und wird nie gespeichert. Die Seiten des Panels zeigen ihn nicht, und er wird nicht für
Aufnahmen oder für **Sendung behalten** verwendet.

---

## 5. Was die Apps bekommen

- Jede M3U-Playlist verlinkt den Guide im Kopf (`url-tvg`). Apps mit
  Xtream-Codes-Login laden ihn automatisch über `xmltv.php`.
- Jede Line bekommt nur das Programm ihrer eigenen Live-Kanäle, also der Kanäle
  in ihren Bouquets, und nur für Kanäle, zu denen es Sendungen gibt.
- Name und Logo im Guide kommen von deinem Kanal, nicht aus der EPG-Quelle.
- Wie weit der Guide zurück und voraus reicht, steht in Abschnitt 3.

---

## 6. Logos

### 6.1 Die Logo-Bibliothek

Unter **Einstellungen › Logos** steht die Karte **Logo-Bibliothek**. Die Logos
stammen aus der freien Sammlung github.com/tv-logo/tv-logos. Dein Panel lädt
jedes Logo bei der ersten Nutzung herunter und liefert es danach von deiner
eigenen Domain aus. Die Apps deiner Kunden und Reseller laden es also nicht
von GitHub.

| Anzeige / Button | Bedeutung |
|---|---|
| **Logos in der Bibliothek** | Wie viele Logos die Liste kennt. |
| **Auf diesem Server gespeichert** | Wie viele davon schon heruntergeladen sind und wie viel Platz sie belegen. |
| **Liste aktualisieren** | Holt die aktuelle Liste der Sammlung. Das passiert nicht automatisch. |
| **Alle herunterladen (≈210 MB)** | Lädt alle Logos im Hintergrund vorab herunter. Nötig ist das nicht. |

### 6.2 Ein Logo für einen Kanal

Im Kanal-Editor unter **Logo & Darstellung**:

1. Klicke auf **Logo wählen oder hochladen**.
2. Oben stehen bis zu 12 **Vorschläge für „…“** passend zum Kanalnamen. Findest du
   dort nichts, suche unter **Logos suchen…** und grenze mit dem Land ein
   (**Alle Länder**).
3. Klicke auf ein Logo, dann **Speichern**.

Unter **Logo-URL** steht danach eine Adresse, die mit `/logos/` beginnt,
darunter **Von deinem Panel gehostet.** Du kannst stattdessen auch jede andere
Bildadresse eintragen. Solche fremden Adressen gibt das Panel unverändert an die
Apps weiter. Fällt der fremde Server aus, fehlt das Logo.

Mit **Eigenes hochladen** im selben Fenster nimmst du ein eigenes PNG oder JPEG.

### 6.3 Logos für viele Kanäle: Logos zuweisen

Auf der Seite **Streams › Live-Streams** oben:

1. Klicke auf **Logos zuweisen**.
2. Wähle den Modus:

   | Modus | Wirkung |
   |---|---|
   | **Nur fehlende** (Vorgabe) | Nur Kanäle ohne Logo bekommen eines. |
   | **Alle ersetzen** | Auch Kanäle mit einer fremden Logo-Adresse (aus der Provider-Playlist oder von Hand eingetragen) bekommen das Bibliotheks-Logo, wenn es einen Treffer gibt. |

3. Die Vorschau zeigt, wie viele Kanäle ein Logo erhalten, und einige Beispiele.
4. Klicke auf **{n} Logos zuweisen**.

Gut zu wissen:

- Logos, die schon aus der Bibliothek kommen (`/logos/…`), ersetzt keiner der
  beiden Modi.
- Verlinkt ein Kanal ein Logo direkt auf GitHub, stellt das Panel ihn in
  beiden Modi auf die Kopie in deinem Panel um.
- Zugeordnet wird über den Namen und das Land. Das Land kommt aus dem
  Länderpräfix des Kanals oder, wenn der Name keines hat, aus dem Präfix seiner
  Kategorie (z. B. „DE | Sport“).

---

## 7. Wer darf was?

EPG und Logos gehören zum Bereich **Kanäle**. Mit Leserecht siehst du alles,
ändern kannst du nur mit Schreibrecht. **Einstellungen › Logos** und die
Einstellung **Neue Kanäle automatisch mit dem Guide verknüpfen** liegen in den
**Einstellungen**. Reseller sehen die EPG-Seite nicht.

---

## 8. Häufige Fragen

**Ein Kanal zeigt in der App kein Programm.**
Öffne den Kanal und sieh in **EPG** nach: Steht unter **Programm** „Keine
Programmdaten“, kennt keine aktive Quelle die ID. Such unter **Guide-Kanäle
suchen…** den richtigen Eintrag. Die Apps laden den Guide meist nur ein paarmal
am Tag; bis die Änderung dort ankommt, kann es dauern.

**Das Programm ist um eine Stunde verschoben.**
Liegt es an der ganzen Quelle, stell in der Quelle einen **Zeitversatz** ein.
Betrifft es nur einen Kanal (z. B. einen +1-Kanal), stell ihn im Kanal ein. Hat
die Quelle schon einen Zeitversatz von vor Version 2.0.4, entferne ihn
(Abschnitt 3).

**Eine Quelle zeigt eine Fehlermeldung.**
Der zuvor importierte Guide bleibt in Gebrauch, solange er noch Sendungen hat. Prüfe die **XMLTV-URL**, z. B. ob dein Zugang beim Guide-Anbieter noch gilt, und
klicke dann auf **Jetzt importieren**.

**„Kanäle automatisch zuordnen“ findet einen Kanal nicht.**
Die Zuordnung braucht einen Namen, der dem im Guide ähnelt, am besten mit
Länderpräfix („DE: …“). Benenne den Kanal um oder wähle den Guide-Kanal im
Kanal-Editor von Hand.

**Ich habe eine ID von Hand eingetragen. Ändert die Auto-Zuordnung sie?**
Nein. Eine ID, die du im Kanal-Editor gewählt hast, bleibt, bei der Einstellung für
neue Kanäle und bei **Kanäle automatisch zuordnen**. Nur IDs von vor 2.0.4 lassen
sich nicht von importierten unterscheiden; prüfe die Vorschau, bevor du übernimmst.

**Muss ich „Alle herunterladen“ drücken?**
Nein. Jedes Logo wird beim ersten Abruf gespeichert. Das Vorab-Laden spart nur
die kurze Wartezeit beim ersten Mal.
