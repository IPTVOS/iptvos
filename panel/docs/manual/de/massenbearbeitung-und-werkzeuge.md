---
description: "Viele Streams, Lines oder Reseller in IPTV OS auf einmal ändern und mit Werkzeugen per Klick aufräumen."
---

# Massenbearbeitung und Werkzeuge

Mit der **Massenbearbeitung** änderst du viele Streams, Lines oder Reseller auf
einmal: Filter setzen, auswählen, Aktion anwenden. Die **Werkzeuge** sind
fertige Aufräum-Aufgaben mit einem Klick, z. B. abgelaufene Lines löschen. Das
durchgehende Beispiel: Dein Provider „Muster-IPTV“ zieht von
`alt.muster-iptv.example` auf `neu.muster-iptv.example` um, und alle Lines des
Pakets „Deutschland · 1 Monat“ sollen das Bouquet „Österreich“ bekommen.

Im Menü findest du die Seiten unter **Kunden & Verkauf › Massenbearbeitung**
und **Wartung › Werkzeuge**. Beide gibt es nur für das Team, nicht für
Reseller.

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **Massenbearbeitung** | Eine Seite mit Tabs, auf der du Einträge per Filter auswählst und gemeinsam änderst. |
| **Aktionsleiste** | Die Leiste mit den Aktionen, die unten erscheint, sobald etwas ausgewählt ist. Dieselbe Leiste gibt es in den Listen **Live-Streams**, **VOD-Streams** und **Lines**. |
| **Modus** | Bei Bouquets, Kategorien und Servern: **Hinzufügen**, **Entfernen** oder **Ersetzen**. |
| **Auftrag** | Eine Massenbearbeitung mit mehr als 1000 Einträgen. Sie läuft im Hintergrund weiter, auch wenn du das Fenster schließt. |
| **Werkzeug** | Eine feste Wartungsaufgabe auf **Wartung › Werkzeuge**, die vorher zeigt, wie viele Einträge sie betrifft. |

Die Kurzform:

> **Erst filtern, dann auswählen, dann anwenden. Rückgängig machen kann das
> Panel nichts davon.**

---

## 2. Die Seite Massenbearbeitung

Oben steht: „Wähle viele Streams, Lines oder Reseller per Filter aus und ändere
sie auf einmal.“ Darunter liegen fünf Tabs:

| Tab | Wofür | Erscheint, wenn du … darfst |
|---|---|---|
| **Streams** | Live-Streams, VOD-Streams und eigene Kanäle ändern | Kanäle schreiben |
| **Lines** | Lines ändern, verlängern, verschieben, löschen | Lines schreiben |
| **Reseller** | Reseller aktivieren, deaktivieren, Credits geben, löschen | Reseller schreiben |
| **URL ersetzen** | Text in den Quell-Adressen der Streams ersetzen | Kanäle schreiben |
| **Link prüfen** | Einen Stream-Link entschlüsseln und prüfen | Lines lesen |

Wechselst du den Tab, geht die Auswahl verloren.

### So wählst du aus

In den Tabs **Streams**, **Lines** und **Reseller** gilt dasselbe:

1. Setze oben die Filter. Die Zeile darüber zeigt „{n} passen zu den Filtern“.
2. Klicke auf **Alle {n} auswählen**. Das ersetzt die bisherige Auswahl durch
   alle gefilterten Zeilen. Einzelne Zeilen hakst du in der Tabelle an oder ab.
3. Die Aktionsleiste zeigt „{n} ausgewählt“. Wähle die Aktion.
4. Bei Aktionen mit Einstellungen öffnet sich ein Dialog („Gilt für {n}
   ausgewählte Einträge.“). Bestätige mit **Auf {n} anwenden**.

> **Achtung:** Änderst du danach die Filter, bleibt die Auswahl bestehen. In den
> Tabs **Streams** und **Lines** wirkt die Aktion auch auf ausgewählte Zeilen,
> die der neue Filter gerade ausblendet. Klicke vor einer neuen Auswahl auf
> **Auswahl aufheben**.

Das Ergebnis meldet das Panel als „{n} erledigt“ oder „{ok} erledigt, {failed}
fehlgeschlagen“. Einträge, die nicht geändert werden konnten, stehen mit
Grund in der Liste „{n} konnten nicht geändert werden“. Jeder Eintrag läuft
durch dieselben Prüfungen wie eine Einzeländerung, auch Berechtigungen und Credits.
Nur die Einträge, die sicher nicht geändert wurden, bleiben für einen neuen Versuch
ausgewählt. Beim Verlängern bleiben
Lines, die nie ablaufen, unverändert; das Ergebnis zählt sie. Brach eine Änderung
ab, sodass das Panel nicht weiß, ob sie gemacht wurde, steht sie getrennt im
Ergebnis („Bei {n} Lines unklar.“) und bleibt nicht ausgewählt: Prüfe sie, bevor du
die Aktion wiederholst. Kommt gar keine Antwort, weil die Verbindung abbrach, öffnet
sich **Keine Antwort vom Panel**: Die ganze Auswahl ist unklar und wird aufgehoben.

---

## 3. Tab Streams

### Filter

| Filter | Auswahl |
|---|---|
| Typ | **Alle Typen**, **Live-Streams**, **VOD-Streams – Filme**, **VOD-Streams – Serien**, **VOD-Streams** (beide), **Eigene Kanäle** |
| Kategorie | **Alle Kategorien** oder eine Kategorie des gewählten Typs |
| Provider | **Alle Provider**, **Eigene Quellen (kein Provider)** oder ein Provider |
| Status | **Alle**, **An**, **Deaktiviert** |
| Server | **Alle Server**, ein Stream-Server (die Live-Kanäle, in deren Serverliste er steht) oder **Kein Server**. Nur solange die Stream-Engine 2.0 läuft. |
| Suche | **Name enthält** und **Quell-URL enthält** |

### Aktionen

| Aktion | Wirkung |
|---|---|
| **Starten** | Startet gestoppte Kanäle, höchstens 50 auf einmal. |
| **Stoppen** / **Neu starten** | Mit Rückfrage. |
| **Modus setzen** | **Live**, **Auf Abruf** oder **Gestoppt** für Live-Kanäle. Siehe unten. |
| **Aktivieren** / **Deaktivieren** | Deaktivierte Kanäle sehen die Lines nicht mehr. |
| **Kategorien** | **Hinzufügen**, **Entfernen** oder **Ersetzen**. Die erste Kategorie ist die Hauptkategorie. |
| **Bouquets** | **Hinzufügen** oder **Entfernen**. Das betrifft nur Bouquets, in denen der Kanal einzeln steht, nicht die Bouquets seiner Kategorie. |
| **Server** | „Stream-Server der ausgewählten Live-Kanäle wählen“. Nur solange die Stream-Engine 2.0 läuft. Siehe unten. |
| **Mehr** | **Provider**, **Titel-Abgleich**, **Zeitversatz**, **Automatischer Neustart**, **Catch-up (TV-Archiv)** (wie viele Tage; ein Kanal, dessen Aufnahme unter **Erweitert** aus ist, bleibt, wie er ist, und wird genannt), **User-Agent der Hauptquelle**, **Referer der Hauptquelle** (leer = User-Agent des Providers, kein Referer), **Erweiterte Optionen** (siehe unten; nur solange die Stream-Engine 2.0 läuft). Die letzten vier gelten nur für Live-Kanäle mit eigener Quelle. |
| **Löschen** | Entfernt die Kanäle endgültig aus allen Bouquets und Kategorien. |

### Server

**Server** legt die Stream-Server vieler Live-Kanäle auf einmal fest, wie die
Karte **Server** im Kanal-Editor (Kapitel [Live-Streams](./live-streams.md),
Abschnitt 5.7). Derselbe Knopf steht in der Aktionsleiste von **Live-Streams**.

1. **Ändern**: **Hinzufügen**, **Entfernen** oder **Ersetzen**.
2. Hake die Server an. Bei **Ersetzen** baust du denselben Baum wie im
   Kanal-Editor: **Ein Quellserver** oder **Mehrere Quellserver**, und du ziehst
   einen Server unter einen anderen oder nimmst sein Menü **…**. Bei
   **Hinzufügen** stehen die angehakten Server oben in ihrer Reihenfolge
   (ziehen oder Menü **…**); bei **Entfernen** hakst du nur an.
3. **Auf {n} anwenden**. Ist kein Server angehakt, steht dort „Hake
   mindestens einen Server an.“

| Ändern | Wirkung |
|---|---|
| **Ersetzen** | „Die ausgewählten Live-Kanäle laufen genau mit diesem Baum: Der Quellserver holt die Quelle, jeder Server darunter holt von dem, unter dem er hängt.“ |
| **Hinzufügen** | „Die angehakten Server kommen ans Ende der Liste jedes Kanals. Ein Kanal ohne Liste bekommt sie als Liste und läuft wieder.“ |
| **Entfernen** | „Die angehakten Server werden aus jedem Kanal entfernt. Ein Kanal, dem kein Server bliebe, bleibt wie er ist.“ |

Das Ergebnis: „Server bei {changed} Kanälen geändert; {unchanged} waren schon
so.“ Wurden manche übersprungen, kommt „{n} unverändert: keine Live-Kanäle, oder
es bliebe kein Server.“ dazu.

### Modus setzen

**Modus setzen** gibt allen ausgewählten Live-Kanälen einen **Modus** (Kapitel
[Live-Streams](./live-streams.md), Abschnitt 2), bei **Live** für den ganzen Tag
oder zwischen zwei Uhrzeiten. Derselbe Knopf steht in der Aktionsleiste von
**Live-Streams**.

Vor dem Anwenden zählt das Panel die Kanäle, die sich ändern. Hätte ein Provider
danach mehr Live-Kanäle als Verbindungen, steht das da, zum Beispiel „42 Kanäle,
10 Verbindungen: 32 warten“. Kanäle, die den Modus nicht haben können, werden mit
dem Grund genannt: **Auf Abruf** bei einem Kanal mit Catch-up oder einem, der an
andere Plattformen gesendet wird, **Live** bei einem **Direkten Stream**.

### Erweiterte Optionen

**Mehr › Erweiterte Optionen** setzt die Optionen der Karte **Erweitert** des
Kanal-Editors für die ganze Auswahl: **Auslieferung**, **Transcoding-Profil**,
**Niedrigere Qualitäten** mit **Niedrigere Qualitäten immer bereit**, **Startpuffer**, **Alle Codecs streamen**, **Aufnahme erlauben**, **Minute Delay** mit **Wenn die
Aufnahme nicht verfügbar ist**, **Neustart bei
FPS-Abfall**, **FPS-Schwellwert**, **Low Latency On-Demand**, **Probe-Größe**,
**PTS erzeugen**, **Native Frames**, **Automatischer Neustart** und **Neustart beim
Bearbeiten** (Kapitel [Live-Streams](./live-streams.md), Abschnitt 5.6). Die
**Eigene Kanal-SID** gehört zu einem einzelnen Kanal und fehlt hier.

„Jede Option bleibt, wie der jeweilige Kanal sie hat, bis du sie hier änderst“:
Jedes Feld steht auf **Unverändert lassen**, bis du etwas anderes wählst.
Angewendet wird nur, was du geändert hast.

Unter den Feldern zählt das Panel, bevor etwas geändert wird: „{n} von {total}
Kanälen werden geändert.“ und gegebenenfalls „{n} haben diese Optionen schon.“
Kanäle, die die Änderung nicht übernehmen können, stehen mit dem Grund unter
„{n} können die Änderung nicht übernehmen und bleiben, wie sie sind:“, zum
Beispiel ein VOD-Stream oder eigener Kanal („Nur für Live-Kanäle mit eigener
Quelle.“) oder ein Kanal ohne Catch-up, wenn du ein **Minute Delay** setzt. Auf
der Schaltfläche steht **Auf {n} anwenden** mit der Zahl der Kanäle, die sich
ändern.

Es gelten dieselben Regeln wie im Kanal-Editor, für jeden Kanal einzeln:
**Direkte Quelle** und **Direkter Stream** schalten Transcoding, Aufnahme und
Catch-up aus, **Direkter Stream** auch den Modus **Live**. Ein Kanal,
der schon alles so hat, bleibt unberührt und wird gezählt („{n} waren schon
so.“).

Ein Kanal, der eine gewünschte Option nicht haben kann, wird gar nicht geändert
und mit dem Grund genannt: ein Transcoding-Profil oder niedrigere Qualitäten für einen Kanal mit **Direkte
Quelle** oder **Direkter Stream**. Ein
Kanal, den jemand anderes ändert, während die Massenbearbeitung läuft, wird
nicht überschrieben; er steht als fehlgeschlagen in der Liste mit „Das wurde
inzwischen von jemand anderem geändert.“; führe die Massenbearbeitung für ihn
erneut aus.

> **Für VOD-Streams nimm die Seite VOD-Streams (Schaltfläche oben auf Bibliothek › Filme).** Der Tab **Streams**
> zeigt immer die Aktionen für Live-Kanäle: **Kategorien** bietet dort nur
> Live-Kategorien an. Die
> Aktionsleiste der Seite **VOD-Streams** hat die passenden Aktionen (Kapitel
> [VOD & eigene Kanäle](./vod-und-eigene-kanaele.md)).

---

## 4. Tab Lines

### Filter

| Filter | Auswahl |
|---|---|
| Status | **Alle**, **Aktiv**, **Abgelaufen**, **Deaktiviert**, **Gesperrt** |
| Typ | **Alle Typen**, **Line**, **MAG** |
| Besitzer | **Alle Besitzer**, **Betreiber** (deine eigenen Lines) oder ein Reseller |
| Paket | **Alle Pakete** oder ein Paket |
| Ablauf | **Beliebiger Ablauf** oder **Läuft innerhalb von {n} Tagen ab** (1, 3, 7, 14, 30). Schon abgelaufene Lines zählen hier nicht mit. |
| Suche | Benutzername, Notizen, Kunden-E-Mail und MAG-Adressen |

### Aktionen

| Aktion | Wirkung |
|---|---|
| **Aktivieren** / **Deaktivieren** | Deaktivieren trennt laufende Verbindungen sofort. |
| **Verlängern** | Mit einem **Paket** oder, nur für das Team, mit **Tage (ohne Paket)**. Für das Team kostet das keine Credits. |
| **Verbindungen** | Setzt **Max. Verbindungen** (0 = unbegrenzt). |
| **Ablaufdatum** | „Jede ausgewählte Line läuft am Ende dieses Tages ab.“ |
| **Bouquets** | **Hinzufügen**, **Entfernen** oder **Ersetzen**. |
| **Zugriff einschränken** | Länder, Adressen, Apps, ISP-Sperre und VPN der Lines; für das Team auch ihre **Auslieferung**. Siehe unten. |
| **18+** | **Anzeigen**, **Mit PIN sperren** oder **Komplett ausblenden**. |
| **Inhaltssprache** | Für das Team: die Sprache, die die Lines zuerst bekommen, wenn es einen Film oder eine Serie in mehreren gibt; **Aus den Bouquets** nimmt einer Line ihre eigene weg. |
| **Set-Top-Box** | Eine Nachricht auf den Bildschirm der Set-Top-Boxen oder ein Befehl: Portal neu laden, neu starten, Kanal öffnen. Lines ohne Box werden übersprungen und gezählt; die Boxen holen einen Befehl der Reihe nach ab, zehn pro Sekunde. |
| **Besitzer** | Verschiebt die Lines zu einem Reseller. |
| **Löschen** | Entfernt Lines und Verbindungen endgültig. Credits, die innerhalb der Erstattungsfrist berechnet wurden, gehen zurück auf das Konto. |

Die Lines-Aktionen gleichen denen in **Kunden & Verkauf › Lines** (Kapitel
[Lines](./lines.md)). **Verbindungen**, **Ablaufdatum**, **Bouquets** und
**Besitzer** gibt es nur für das Team.

### Zugriff einschränken

Jedes Feld des Fensters steht auf **Unverändert lassen**; gesetzt wird nur, was
du änderst.

| Feld | Auswahl |
|---|---|
| **Erlaubte Länder** | **Setzen auf…** mit den Ländern oder **Alle Länder**. |
| **Erlaubte IPs / Netze** | **Setzen auf…** mit einer Adresse oder einem Netz pro Zeile oder **Jede Adresse**. |
| **Erlaubte Apps (User-Agent)** | **Setzen auf…** mit einem pro Zeile oder **Jede App**. MAG-Lines in der Auswahl bleiben ohne Apps. |
| **ISP-Sperre** | **An**, **Aus** oder **Anbieter zurücksetzen**: Gesperrte Lines vergessen ihren Anbieter, die nächste Nutzung sperrt sie neu. |
| **VPN erlauben** (nur Team) | **An** oder **Aus**. |
| **Bevorzugter Stream-Server** (nur Team) | Ein Stream-Server oder **Keiner: die normale Auswahl**. |
| **Wenn alle Verbindungen belegt sind** (nur Team) | Eine der fünf Regeln (Kapitel [Lines](./lines.md), Abschnitt 7). |
| **Ausgabeformate** (nur Team) | **Setzen auf…** mit **MPEG-TS**, **HLS** und **Webplayer**. Das Fenster warnt, wenn die Auswahl den Webplayer oder alle Apps aussperrt. |

Unter den Feldern zählt das Fenster: „{n} von {total} ändern sich.“ und wie
viele das alles schon haben. Der Knopf **Auf {n} anwenden** trägt dieselbe Zahl.
Was hier gesetzt wird, gilt als an der Line selbst gesetzt: Eine spätere
Änderung ihres Pakets lässt es unberührt (Kapitel [Pakete](./pakete.md),
Abschnitt 5). Reseller ändern so ihre eigenen Lines.

### Beispiel: Bouquet „Österreich“ für ein Paket

1. Tab **Lines**, Filter **Paket**: „Deutschland · 1 Monat“, **Status**:
   **Aktiv**.
2. **Alle {n} auswählen**.
3. **Bouquets**, Modus **Hinzufügen**, „Österreich“ anhaken.
4. **Auf {n} anwenden**.

> **Achtung bei Lines ohne Bouquet:** Eine Line ohne Bouquet sieht alle
> Kanäle, Filme und Serien. Fügst du ihr ein Bouquet hinzu, sieht sie danach
> **nur noch dieses**. Das Panel warnt dabei nicht. Prüfe vorher, ob unter den
> ausgewählten Lines solche ohne Bouquet sind (Kapitel
> [Bouquets & Kategorien](./bouquets-und-kategorien.md), Abschnitt 4).

---

## 5. Tab Reseller

Filter: Reseller-Gruppe (die Gruppen der gelisteten Konten), Status (**Aktiv**,
**Deaktiviert**) und Suche nach Benutzername, E-Mail und Firma.

Die Leiste hat eigene Aktionen:

| Aktion | Wirkung |
|---|---|
| **Aktivieren** / **Deaktivieren** | Schaltet die Konten an oder aus. |
| **Credits {n}** | Gibt jedem Konto die Zahl aus dem Feld daneben (Vorgabe 10). Mit Minus ziehst du Credits ab. Ein Guthaben fällt nie unter 0; solche Konten melden „Nicht genügend Credits.“ Im Credit-Verlauf steht als Notiz „Massenbearbeitung“. |
| **Löschen** | Geht nur bei Konten ohne Lines und ohne Konten darunter. |

Jede Aktion fragt nach: „Dies ändert {n} Konten.“ Anders als in den anderen
Tabs wirkt sie nur auf ausgewählte Konten, die der Filter gerade zeigt. Mehr
zu Credits im Kapitel [Reseller & Credits](./reseller-und-credits.md).

---

## 6. URL ersetzen

Hier ersetzt du Text in den Quell-Adressen deiner Streams, z. B. wenn ein
Provider auf eine neue Domain umzieht. Das Beispiel:

1. **Kunden & Verkauf › Massenbearbeitung**, Tab **URL ersetzen**.
2. **Suchen**: `alt.muster-iptv.example`.
3. **Ersetzen durch**: `neu.muster-iptv.example`.
4. Eingrenzen (optional): Provider „Muster-IPTV“, Typ (**Live-Streams** oder
   **VOD-Streams**), Kategorie.
5. Schalter:
   - **Auch Backup-Quellen** (Vorgabe: an): ersetzt auch in den Backups. Der
     Provider-Filter gilt dann für den Provider jeder einzelnen Quelle, nicht nur
     der Hauptquelle.
   - **Groß-/Kleinschreibung ignorieren**.
   - **Laufende Streams neu starten**: Laufende Streams, deren Hauptquelle sich
     ändert, lesen die neue Adresse sofort, auch wenn sie gerade über ein Backup
     laufen. Ohne den Schalter startet nur ein Stream neu, der eine geänderte
     Adresse abspielt; einer auf einem unveränderten Backup läuft weiter, bis
     seine Hauptquelle wieder versucht wird.
6. **Vorschau**. Die Karte „Vorschau – noch nichts geändert“ zeigt „{streams}
   Streams, {backups} Backup-Quellen“ und bis zu 10 Beispiele mit alter und
   neuer Adresse.
7. **Ersetzen** und bestätigen („In allen passenden Quellen ersetzen?“).

Gut zu wissen:

- Der Suchtext gilt wörtlich, nicht als Muster. Jedes Vorkommen in einer
  Adresse wird ersetzt.
- Eigene Kanäle werden nie geändert.
- Änderst du ein Feld nach der Vorschau, musst du die Vorschau neu starten.
- Rückgängig geht nur von Hand: dieselbe Ersetzung mit vertauschten Feldern.

Wie du die Quelle eines einzelnen Kanals oder eines ganzen Providers sonst
noch tauschst, steht im Kapitel [M3U-Import & Provider](./import-und-provider.md).

---

## 7. Link prüfen

Ein Kunde schickt dir einen Link aus seiner Playlist oder einem Player-Log, und
du willst wissen, zu welcher Line und welchem Kanal er gehört:

1. Tab **Link prüfen**, Link einfügen, **Entschlüsseln**.
2. Das Panel zeigt **Der Link funktioniert** oder **Der Link funktioniert
   nicht** mit dem Grund, z. B. „Das Passwort der Line wurde geändert, nachdem
   der Link erstellt wurde.“
3. Darunter: **Format** (**Verschlüsselter /play/-Link** oder **Legacy-Link
   (Benutzername/Passwort)**), die Line (Klick öffnet sie), der Typ und der
   **Kanal**.

„Der Link funktioniert“ heißt nur: Passwort und Kanal passen. Ob die Line
abgelaufen, deaktiviert oder gesperrt ist, prüft der Tab nicht; das siehst du
in der Line selbst. Gehört der Link zu einer gelöschten Line, meldet das Panel
„Nicht gefunden.“

---

## 8. Große Auswahlen

Bis 1000 Einträge erledigt das Panel sofort. Ab 1001 startet ein **Auftrag**
mit dem Fenster **Massenbearbeitung** und „{done} von {total}“. Du kannst es mit
**Schließen (läuft weiter)** schließen; kommst du zurück, zeigt die Seite den
Auftrag wieder an. Ist das Fenster am Ende des Auftrags offen, bleiben nur die
noch offenen Einträge ausgewählt; schließt du es vorher, wird die Auswahl
aufgehoben.

- Ein Auftrag fasst bis zu 200 000 Einträge.
- Im ganzen Panel laufen höchstens 4 Aufträge gleichzeitig.
- **Starten** läuft nie als Auftrag; es gilt die Grenze von 50 Kanälen.

---

## 9. Wartung › Werkzeuge

„Wartung mit einem Klick – jedes Werkzeug zeigt vorher, was es betrifft.“
Jedes Werkzeug hat ein Kennzeichen „{n} betroffen“ und den Button
**Ausführen**. Bei 0 ist der Button gesperrt, bei Werkzeugen, die löschen oder
abschalten, ist er rot. Die Zahlen werden alle 30 Sekunden neu geladen; die der
Werkzeuge, die Lines löschen, werden höchstens einmal pro Minute gezählt („wird
gezählt …“, bis die erste Zahl da ist). Eine Zahl, die sich nicht ermitteln
ließ, steht als „konnte nicht gezählt werden“ da, nie als 0, und das Werkzeug
lässt sich dann nicht ausführen.

### Vor dem Lauf: die Vorschau

**Ausführen** startet das Werkzeug noch nicht. Es öffnet ein Fenster, das mit
Namen auflistet, was das Werkzeug gerade betrifft: „Betrifft diese {n}.
Ausführen ändert nur, was hier steht:“

| Werkzeug | Die Liste zeigt |
|---|---|
| **Ausgefallene Kanäle neu starten**, **Kanäle ohne Ton oder Bild neu starten**, **Problem-Quellen prüfen**, **Doppelte Kanäle deaktivieren** | Kanäle mit ihrer Kategorie |
| **Leere Live-Kategorien löschen** | Kategorien |
| **Abgelaufene Lines löschen**, **Abgelaufene Test-Lines löschen**, **Test-Lines löschen**, **Nie benutzte Lines löschen**, **Abgelaufene und gesperrte Lines trennen**, **ISP-Sperren zurücksetzen** | Lines mit ihrem Ablaufdatum |
| **EPG jetzt aktualisieren** | EPG-Quellen |
| **Temporäre IP-Sperren aufheben** | gesperrte IPs mit dem Grund |

Neben Kanälen und Lines steht ein Link, der sie in einem neuen Tab öffnet.

Der Button im Fenster heißt **Für {n} ausführen**. Er führt das Werkzeug nur für
das aus, was in der Liste stand, und davon nur für das, was noch betroffen ist:
Eine Line, die inzwischen verlängert wurde, wird nicht gelöscht.
**Abbrechen** schließt das Fenster ohne Lauf.

- **Ausgefallene Kanäle neu starten** und **Kanäle ohne Ton oder Bild neu
  starten** erledigen höchstens 50 pro Lauf, **Problem-Quellen prüfen**
  höchstens 30. Sind es mehr, steht im Fenster „Ein
  Durchlauf erledigt höchstens {n}; für den Rest erneut ausführen.“
- Das Fenster listet höchstens 500 Einträge. Darunter steht „… und {n} weitere
  (Ausführen betrifft sie auch).“
- Die Werkzeuge, die Lines löschen, nehmen nichts, was nicht auf der Liste
  stand: „‚Ausführen‘ löscht nur Lines, die beim Erstellen dieser Liste darauf
  standen und die Bedingungen noch erfüllen.“ Eine Line, die benutzt, bezahlt
  oder verlängert wurde, nachdem du das Fenster geöffnet hast, bleibt. Eine
  Liste, die älter als eine Stunde ist, wird abgelehnt: Öffne das Werkzeug
  erneut.
- **Temporäre IP-Sperren aufheben** hebt immer alle Sperren auf, die beim Lauf
  gelten.
- **Fehlende TMDB-Daten laden** kann seine Titel nicht vorher auflisten: „Dieses
  Werkzeug kann vorher nicht auflisten, was es betrifft.“
- Gibt es nichts zu tun, steht im Fenster „Gerade gibt es nichts zu tun.“

### Kanäle

| Werkzeug | Was es tut |
|---|---|
| **Ausgefallene Kanäle neu starten** | Startet aktive Kanäle im Modus **Live**, die nicht laufen. Höchstens 50 pro Lauf; sind es mehr, führst du es erneut aus. |
| **Kanäle ohne Ton oder Bild neu starten** | Startet laufende Kanäle neu, deren Bild steht oder deren Ton fehlt oder stumm ist (die Zustände **Standbild** und **Kein Ton** der Kanalliste). Höchstens 50 pro Lauf. |
| **Problem-Quellen prüfen** | Prüft die Quelle von Kanälen, die als nicht funktionierend markiert sind, höchstens 30 pro Lauf. Jede Prüfung belegt kurz eine Provider-Verbindung. |
| **Doppelte Kanäle deaktivieren** | Streams mit derselben Quelle wie ein älterer Stream werden deaktiviert, der älteste bleibt. Das gilt auch für VOD-Streams. |
| **Leere Live-Kategorien löschen** | Löscht Live-Kategorien ohne Kanal, auch wenn sie in einem Bouquet stehen. Eine Kategorie mit nur deaktivierten Kanälen gilt nicht als leer. |

### Lines

| Werkzeug | Was es tut |
|---|---|
| **Abgelaufene Lines löschen** | Löscht Lines, die vor mehr als N Tagen abgelaufen sind. N wählst du daneben: 7, 30 (Vorgabe), 90, 180 oder 365 Tage. Ohne Gutschrift. |
| **Abgelaufene Test-Lines löschen** | Löscht alle abgelaufenen Testlines, egal wie lange her. Eine Testline mit Bestellung oder Abrechnungs-ID bleibt. Eine verlängerte Testline ist eine normale Line und bleibt ebenfalls (siehe unten). |
| **Test-Lines löschen** | Löscht Test-Lines, abgelaufen oder nicht: nur solche aus einem Testpaket, deren Ende nie über den Test hinaus verschoben wurde. Lines mit Bestellung, Credit-Buchung oder Abrechnungs-ID, importierte Lines und Lines, auf denen gerade jemand schaut, bleiben. |
| **Nie benutzte Lines löschen** | Löscht Lines, die vor mehr als N Tagen angelegt und nie benutzt wurden: keine Verbindung, nichts geschaut, nie eine Box oder App gesehen. N wählst du daneben, mindestens 7 Tage. Lines aus der Zeit, bevor dieses Panel die erste Nutzung festhielt (das Update auf 2.1.0), und importierte Lines werden nie erfasst. Lines mit Bestellung, Credit-Buchung oder Abrechnungs-ID bleiben, ebenso Lines, die bei der ersten Nutzung starten (Aktivierungscodes). Von den Lines eines Resellers werden nur unberührte Test-Lines erfasst. |
| **Abgelaufene und gesperrte Lines trennen** | Trennt Lines, die abgelaufen, deaktiviert oder gesperrt, aber noch verbunden sind. |
| **ISP-Sperren zurücksetzen** | Lines mit ISP-Sperre binden sich bei der nächsten Nutzung neu an den Internetanbieter, z. B. nach einem Anbieterwechsel der Kunden. |

### Bibliothek und EPG

| Werkzeug | Was es tut |
|---|---|
| **EPG jetzt aktualisieren** | Lädt jede aktive EPG-Quelle neu, im Hintergrund (Kapitel [EPG & Logos](./epg-und-logos.md)). |
| **Fehlende TMDB-Daten laden** | Holt Poster, Beschreibung und Besetzung für Titel, denen sie fehlen. Ohne Zahl; das Panel meldet „Gestartet – läuft im Hintergrund.“ |

### Sicherheit

| Werkzeug | Was es tut |
|---|---|
| **Temporäre IP-Sperren aufheben** | IPs, die wegen Fehlversuchen oder zu vieler Anfragen gesperrt sind, können sich sofort wieder verbinden, auch auf den Load Balancern. |

### Ein Titel pro Film

Die Karte unter den Werkzeugen gruppiert die Titel, die derselbe Film oder
dieselbe Serie sind, nach ihrer TMDB-Nummer, damit die Player sie einmal mit
ihren Sprachen listen können (Kapitel [Bibliothek](./bibliothek.md),
Abschnitt 5.5). „Kein Titel wird zusammengeführt, verschoben oder gelöscht, und
ein Lauf lässt sich rückgängig machen.“

Die Karte zeigt, was ein Lauf tun würde:

| Zeile | Bedeutung |
|---|---|
| **Filme und Serien mit mehr als einem Titel** | Wie viele Filme und Serien es in mehreren Titeln gibt. |
| **Deren Titel** | Die Titel davon. |
| **Titel, die ein Lauf gruppieren würde** | Was noch zu tun ist. Bei 0 ist **Ausführen** gesperrt. |
| **Filme und Serien mit derselben Sprache doppelt** | „Zwei Titel derselben Sprache sind meist Kopien in anderer Qualität oder Schnittfassung. Apps, die einen Film einmal listen, zeigen eine davon: die Hauptversion, sonst die ältere. Um beide zu listen, nutze bei einer davon Trennen.“ |
| **Davon Titel mit unbekannter Sprache** | Weder der Titel noch seine Kategorie noch seine Datei nennt eine Sprache. Eine solche Version wird nach Sprache nur über ihre Bibliothek gewählt. |
| **Titel ohne TMDB-ID (bleiben allein)** | Sie werden nicht gruppiert. Ordne sie mit **Zuordnung korrigieren…** zu oder nutze **Gleicher Titel wie…** auf der Seite des Titels. |

**Ausführen** zeigt die Zahlen noch einmal und startet mit **Für {n}
ausführen**. Die Titel werden im Hintergrund schrittweise gruppiert; die Karte
zeigt **Läuft**, dann **Fertig** mit der Zahl der Titel und der Filme und
Serien. Was du mit **Gleicher Titel wie…** oder **Trennen** von Hand entschieden
hast, bleibt unberührt. Titel aus Erwachsenenbibliotheken werden nicht
gruppiert.

**Rückgängig** neben einem fertigen Lauf nimmt ihn zurück: „Die {n} Titel, die
dieser Lauf gruppiert hat, werden wieder einzeln gelistet. Was seitdem von Hand
entschieden wurde, bleibt. Erst ein neuer Lauf gruppiert die Titel wieder.“
Titel, die schon vor dem Lauf Versionen waren, bleiben Versionen.

Das Gruppieren allein ändert nichts, was ein Zuschauer sieht: Listen, IDs,
Positionen und Verbindungen bleiben, wie sie sind. Die Player listen einen Film
erst dann einmal, wenn **Einstellungen › Allgemein › Titel in mehreren
Sprachen** oder die Line **Einmal pro Titel** sagt; was sich dann ändert, steht
im Kapitel [Bibliothek](./bibliothek.md), Abschnitt 5.5.

Jeder Lauf steht im Protokoll, mit Werkzeug, Anzahl und wer es ausgeführt hat.
Bei den Werkzeugen, die Lines löschen, nennt ein Protokolleintrag „Werkzeuge ·
Lines gelöscht“ zusätzlich die Lines (die ersten 200 mit ID und Benutzername und
wie viele weitere).

**Was diese Werkzeuge nie nehmen.** Im Zweifel bleibt eine Line:

- **Eine verlängerte Testline ist eine normale Line.** Sobald das Ende einer
  Testline über ihren Test hinaus verschoben wird (**Verlängern** um Tage, ein
  neues Datum unter **Läuft ab**, die API), ist sie keine Testline mehr, mit
  oder ohne Paket. Sie bekommt dann Ablauf-Erinnerungen wie jede Line, zählt im
  Testline-Dialog als Test, der zur zahlenden Line wurde, und zählt nicht mehr
  zu den **Laufenden Testlines** eines Resellers. Kein Werkzeug für Testlines
  fasst sie an.
- **Lines, die ein anderes System verkauft hat** (eine Abrechnungs-ID, zum
  Beispiel aus WHMCS), und **importierte Lines** werden von **Test-Lines
  löschen** und **Nie benutzte Lines löschen** nie erfasst.
- **Nie benutzte Lines löschen** richtet sich nach der ersten Nutzung, die das
  Panel seit dem Update auf 2.1.0 für jede Line festhält: eine Adresse, ein
  Stream-Server, der die Line als schauend meldet, eine Portal-App, ein
  Aktivierungscode, der startet. Für Lines aus der Zeit davor weiß es niemand
  sicher, deshalb werden sie nie erfasst.

> **Tipp:** **EPG jetzt aktualisieren** meldet „Erledigt“, sobald der Lauf
> gestartet ist. Fertig ist es erst einige Zeit später.

---

## 10. Wer darf was?

| Seite | Inhaber, Admin | Mitarbeiter | Betrachter |
|---|---|---|---|
| **Massenbearbeitung** | alle Tabs | die Tabs, für deren Bereich (**Kanäle**, **Lines & Pakete**, **Reseller**) sie Schreibrecht haben; **Link prüfen** mit Schreibrecht für **Lines & Pakete** | keine Änderungen |
| **Werkzeuge** | alles | mit Berechtigung **Einstellungen**: lesen = Liste sehen, schreiben = ausführen. Die Werkzeuge, die Lines löschen, brauchen zusätzlich Schreibrecht für **Lines & Pakete**; ohne es steht am Werkzeug „Dein Konto darf keine Lines bearbeiten und kann dieses Werkzeug daher nicht ausführen.“ | kein Zugriff |

Reseller haben beide Seiten nicht. Die Aktionsleiste für Lines sehen sie aber in
ihrer eigenen Liste **Lines**, nur für ihre eigenen Lines und ohne die
Team-Aktionen (Kapitel [Das Reseller-Panel](./reseller-panel.md)).

---

## 11. Häufige Fragen

**Kann ich eine Massenbearbeitung rückgängig machen?**
Nein. Gelöschte Streams und Lines sind weg. Andere Änderungen machst du mit der
umgekehrten Aktion rückgängig, z. B. **Entfernen** statt **Hinzufügen**. Jede
Änderung steht im Audit-Log.

**Warum wurden mehr Lines geändert, als der Filter zeigt?**
Die Auswahl bleibt beim Umstellen der Filter bestehen. Hebe sie vor jeder neuen
Auswahl mit **Auswahl aufheben** auf.

**Ich habe „Ausgefallene Kanäle neu starten“ ausgeführt, aber es sind noch
welche aus.**
Pro Lauf startet das Werkzeug höchstens 50 Kanäle. Führe es erneut aus. Bleibt
ein Kanal aus, prüfe seine Quelle (**Problem-Quellen prüfen** oder im
Kanal-Editor).

**Bekommen Reseller Credits zurück, wenn ich abgelaufene Lines lösche?**
Mit dem Werkzeug **Abgelaufene Lines löschen** nicht. Beim Löschen über die
Aktionsleiste nur für Credits, die innerhalb der Erstattungsfrist berechnet
wurden.

**Wie gebe ich allen Resellern 50 Credits?**
Tab **Reseller**, **Alle {n} auswählen**, im Feld `50` eintragen, **Credits 50**
und bestätigen.
