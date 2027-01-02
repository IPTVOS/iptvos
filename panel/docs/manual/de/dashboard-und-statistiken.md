---
description: "Das Dashboard von IPTV OS lesen, unter Live-Verbindungen sehen, wer was schaut, und Zuschauer, Bandbreite und Verkäufe verfolgen."
---

# Dashboard, Live-Verbindungen und Statistiken

Drei Seiten zeigen dir, wie es deinem Panel gerade geht und wie es in den
letzten Tagen lief:

- Das **Dashboard** zeigt den Zustand auf einen Blick.
- **Live-Verbindungen** zeigt, wer gerade was schaut.
- **Statistiken** zeigt Zuschauer, Bandbreite und Verkäufe über die Zeit.

Das durchgehende Beispiel: Am Abend meldet das Dashboard ein Problem, und die
Line `muster-kunde` schaut seit Stunden den Kanal „Muster Kino HD“ von einer
Serveradresse aus.

Im Menü findest du alle drei Seiten unter **Überwachung**. Reseller haben ein
eigenes Dashboard und eine eigene Liste **Live-Verbindungen** (Abschnitt 6),
aber keine **Statistiken**.

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **Zustandsbanner** | Die Leiste oben auf dem Dashboard: grün „Alles läuft“, sonst gelb oder rot mit der Liste der Probleme. |
| **Kachel** | Ein Feld mit einer Zahl, z. B. **Zuschauer jetzt**. Ein Klick öffnet die passende Seite. |
| **Verbindung** | Ein Player, der gerade einen Kanal, Film oder eine Folge über eine Line bezieht. |
| **Trennen** | Beendet eine Verbindung sofort. Die Line bleibt dabei aktiv. |
| **Fingerprint** | Markiert einen Kanal: Für kurze Zeit sieht jeder, der ihn schaut, seinen eigenen Benutzernamen im Bild. |

Die Kurzform:

> **Das Dashboard sagt dir, dass etwas los ist, die Live-Verbindungen sagen
> dir, wer gerade schaut, und die Statistiken zeigen dir den Verlauf.**

---

## 2. Das Dashboard

Oben steht „Live-Zustand deiner IPTV-Plattform.“ und rechts die **Serverzeit**.
Die Uhrzeit zeigt dein Browser in seiner eigenen Zeitzone an. Steht dein Server
in einer anderen Zeitzone, weicht sie also ab.

Hat die Suche nach Updates eine neue Version gefunden, erscheint darüber ein
Hinweis. Von selbst sucht das Panel nicht. Eingespielt werden Updates
unter **Wartung › Updates** (Kapitel
[Backups & Updates](./backups-und-updates.md)).

### 2.1 Das Zustandsbanner

Das Banner prüft die Stream-Server (Kapitel [Server](./server.md)) und den
Server des Panels. Es lädt alle 5 Sekunden neu. Ist alles in Ordnung, steht
dort „Alles läuft“ mit „Server erreichbar: {n} · laufende Kanäle: {c}“. Sonst
zeigt es „{n} Probleme brauchen Aufmerksamkeit“, gelb bei reinen Warnungen,
rot, wenn mindestens ein Problem kritisch ist. Jedes Problem hat einen Link
**Öffnen** zur passenden Seite; beim Wiedergabe-Zertifikat ist das
**Einstellungen › Streaming**:

| Problem | Stufe |
|---|---|
| „{server} ist nicht erreichbar: keine Meldung von ihm“ | kritisch |
| „Der Stream-Agent auf dem Server des Panels ({server}) ist nicht verbunden: …“ | Warnung |
| „Ausgefallene Kanäle, ihre Quelle funktioniert nicht ({n}): {names}“ | kritisch |
| „Ausgefallene Kanäle, alle Quellen gescheitert, neuer Versuch in Kürze ({n}): {names}“ | kritisch |
| „Kanäle ohne Server, der sie abspielen kann ({n}): {names}“ | kritisch |
| „{server}: Festplatte zu {pct} % voll“ (ab 85 %) | Warnung |
| „{server}: Festplatte voll ({pct} %), Aufnahme und Import gestoppt“ (ab 97 %) | kritisch |
| „Das Wiedergabe-Zertifikat läuft in {n} Tagen ab“ | unter 30 Tagen Warnung, unter 21 Tagen kritisch |
| „Kein Wiedergabe-Zertifikat: der Abruf ist fehlgeschlagen“ | kritisch |
| „Server mit älterem Agenten, bitte aktualisieren: {n}“ | Warnung |
| „{server}: hohe Netzwerkauslastung ({n} % seiner Netzwerkkarte)“ (ab 95 % seiner **Geschwindigkeit der Netzwerkkarte**; der Server nimmt weiter neue Zuschauer an) | Warnung |
| „{server}: Prozessor ausgelastet ({n} %)“, „{server}: Arbeitsspeicher fast voll ({n} %)“ (ab 90 %, wenn es zehn Minuten lang nicht unter 80 % fällt) | Warnung |

Bei den ausgefallenen Kanälen nennt das Dashboard höchstens drei Namen. Die
Prüfungen des Panel-Servers, der EPG-Quellen und der Provider stehen ebenfalls
in der Liste. Für den Server des Panels gelten diese Grenzen:

| Was | Warnung ab | Kritisch ab |
|---|---|---|
| CPU | 85 % | 95 % |
| Arbeitsspeicher | 90 % | 97 % |
| Festplatte | 85 % | 95 % |

Eine EPG-Quelle oder Provider-Playlist, die sich nicht laden lässt, gibt eine
Warnung.

Aus den Problemen im Banner eröffnet das Panel auch die **Vorfälle** (Kapitel
[Vorfälle & Restream](./vorfaelle-und-restream.md)); hohe Netzwerkauslastung
ist nur eine Warnung im Dashboard, ohne Vorfall.

### 2.2 Die letzten 24 Stunden, und was auf dich wartet

- **Letzte 24 Stunden**: die meisten Zuschauer gleichzeitig mit dem Durchschnitt
  und die höchste Bandbreite mit den gesendeten Daten, jeweils mit dem Verlauf
  über den Tag. Die Prozentzahl vergleicht mit den 24 Stunden davor; sie
  erscheint, sobald zwei volle Tage gezählt sind. **Statistiken** öffnet die Seite
  mit den Diagrammen.
- **Wartet auf dich**: Provider-Konten, die abgelaufen sind, in den nächsten 7
  Tagen ablaufen oder alle Verbindungen nutzen, Bestellungen, die auf ihre
  Zahlung warten, offene Tickets und Problemmeldungen, Lines zur Verlängerung und
  Anfragen nach Filmen und Serien. Jeder Eintrag öffnet seine Seite. Du siehst
  nur, was dein Konto öffnen darf; wartet nichts, fehlt die Karte.

### 2.3 Die Kacheln

Die meisten Zahlen laden alle 5 bis 15 Sekunden neu. Die ersten fünf kommen aus
den Meldungen der Stream-Server:

| Kachel | Zahl | Darunter |
|---|---|---|
| **Server** | Erreichbare / alle Stream-Server | „Alle erreichbar“, „Nicht erreichbar: {n}“ oder „Wartend: {n}“ |
| **Laufende Kanäle** | Kanäle, die auf irgendeinem Server laufen | „{starting} starten · {down} ausgefallen“ |
| **Zuschauer jetzt** | Zuschauer auf allen Stream-Servern | „auf den Stream-Servern“ |
| **Ausgehender Traffic** | Was alle Server senden | „Eingang …“; „Benötigt aktuelle Agenten“, wenn ein Agent die Zahlen noch nicht meldet |
| **Zertifikat** | Tage bis zum Ablauf des Wiedergabe-Zertifikats; ein Klick öffnet **Einstellungen › Streaming** | „Restlaufzeit des Wiedergabe-Zertifikats“ oder „Keine Wiedergabe-Domain eingerichtet“ |
| **Lines** | Alle Lines | Wie viele aktiv und wie viele abgelaufen sind |
| **Kanäle** | Alle Streams, auch VOD-Streams und deaktivierte | Die Aufteilung Live / VOD |
| **Filme** / **Serien** | Titel in deinen Bibliotheken | „in der Bibliothek (VOD OS) – VOD-Streams zählen nicht mit“ |
| **Anfragen** | Offene Anfragen nach Filmen und Serien | „warten“ |
| **EPG** | Anteil der Live-Kanäle mit Programm | „{n} von {total} Live-Kanälen“ |
| **Provider** | Zahl der Provider | „{used} / {max} Verbindungen belegt“; ∞, wenn ein aktiver Provider kein Limit hat |

Unter den ersten Kacheln steht die Tabelle **Server**: „Live-Werte aus der
letzten Meldung jedes Servers. Öffne einen, um zu sehen, was darauf
läuft.“ Spalten: **Name**, **Status** (mit **Älterer Agent**, wenn er
aktualisiert werden sollte), **Zuschauer**, **Eingang**, **Ausgang**,
**Festplatte** und **Agent**. Ein Klick öffnet die Seite des Servers. Server,
die noch auf ihre Registrierung warten, stehen als eine Zeile darunter („1
Server wartet auf Registrierung“).

### 2.4 Die Karten darunter

- **Meistgesehene Streams**: die Top 10 der **Letzte 7 Tage**, mit den Tabs
  **Live**, **Eigene Kanäle** und VOD (die beiden letzten nur, wenn es solche
  gibt). **Alle anzeigen** öffnet die **Statistiken**.
- **Zuletzt hinzugefügt**: die zwölf neuesten Filme und Folgen der Bibliothek.
  Die Karte erscheint nur, wenn es welche gibt.

### Beispiel: Das Banner wird gelb

1. Das Banner wird gelb und nennt eine Warnung zur CPU-Last des
   Hauptservers.
2. **Öffnen** führt zur Seite **Server** (Kapitel [Server](./server.md)).
3. Die Kachel **Zuschauer jetzt** zeigt dir, ob die Last von vielen Zuschauern
   kommt. Wer es ist, zeigen die **Live-Verbindungen**.

---

## 3. Live-Verbindungen

„Wer gerade was schaut.“ Rechts oben steht „Live · vor {n} s aktualisiert“: Die
Seite lädt alle 5 Sekunden neu. Der Knopf daneben hält die Aktualisierung an
(die Liste bleibt dann, wie sie ist, „Angehalten“) und startet sie wieder.

Vier Kacheln fassen den Moment zusammen: **Zuschauer** (live sowie Filme und
Folgen), **Aktive Leitungen** (wie viele davon auf mehr als einer Verbindung),
**Kanäle und Titel** (mit dem meistgesehenen) und **Länder** (mit dem Land mit
den meisten Zuschauern). Vorschauen im Panel zählen nicht mit.

### 3.1 Die Karte

Die Karte **Zuschauer nach Land** zeigt die Zuschauer aller Server nach Land
(GeoIP). Mit **Welt** siehst du die ganze Karte, mit **Zuschauer** nur die Länder,
in denen jemand schaut. Daneben stehen die **Top-Länder**. Ein Klick auf ein
Land filtert die Tabelle darauf. Den Filter hebst du mit dem × neben dem Land
wieder auf.

Mitgezählt werden Live- und VOD-Zuschauer. Verbindungen ohne erkanntes Land und
Vorschauen im Panel fehlen auf der Karte.

Neben der Karte listet **Am meisten gesehen** die acht Kanäle oder Titel,
**Server** oder **Netze** (Internetanbieter) mit den meisten Zuschauern, jeweils
mit ihrem Anteil als Balken. Die Wahl einer Zeile zeigt in der Tabelle nur deren
Zuschauer.

### 3.2 Die Tabelle

Über der Tabelle stehen die Zahl („{n} Zuschauer“), die Auswahl **Alle**,
**Live**, **Filme** und **Serien** (nur, wenn gerade jemand VOD schaut), die
Gruppierung (**Liste**, **Nach Leitung**, **Nach Kanal**, **Nach Server**) und die
Suche. Die Suche findet Benutzername, Kanal, IP-Adresse, Anbieter und Server.
Ein Klick auf einen Benutzernamen zeigt nur die Verbindungen dieser Line. Jeder
Filter steht als Knopf mit × neben der Gruppierung; **Filter löschen**
hebt alle auf. Filter und Gruppierung stehen in der Adresse der Seite, eine
gefilterte Ansicht lässt sich also als Lesezeichen speichern oder verschicken.

| Spalte | Inhalt |
|---|---|
| **Line** | Der Benutzername. „markiert“ steht dabei, wenn die Line gerade einen Fingerprint sieht. |
| **Schaut** | Der Kanal, oder **Film** / **Episode** mit dem Titel. Für das Team öffnet ein Klick auf den Kanal „Schaut gerade: {name}“. Steht eine Größe neben dem Kanal, zum Beispiel **480p**, bekommt der Player gerade diese niedrigere Qualität (Kapitel [Live-Streams](./live-streams.md), Abschnitt 5.6, Niedrigere Qualitäten). |
| **Server** | Der Load Balancer, über den die Verbindung läuft, oder **Haupt** |
| **IP-Adresse** | Flagge, Adresse und darunter der Internetanbieter |
| **Client** | Der Player (User-Agent). Den vollen Text zeigt der Tooltip. |
| **Seit** | Wie lange die Verbindung schon besteht |
| **Qualität** | **Gut**, **Mäßig** oder **Schlecht** mit dem Grund darunter, bei Live-Kanälen: wie gut die Verbindung mithält (Kapitel [Ereignisse, Alarmschwellen, Logs](./ereignisse-und-logs.md), Abschnitt 6) |
| **Gesendete Daten** | Was der Server bisher an diese Verbindung geschickt hat. Darunter **Sprünge**: wie oft die Verbindung des Zuschauers zu langsam war und das Bild deshalb nach vorn sprang (nur MPEG-TS) |

Neueste Verbindungen stehen oben, pro Seite siehst du 50; zur Wahl stehen 25,
50, 100 und 250. **Trennen** ist das Symbol am Ende jeder Zeile.

Die Gruppierungen zeigen eine Zeile je Line, Kanal oder Server: ihre Zuschauer
(mit dem Anteil als Balken), wie viele IP-Adressen und Länder und die
gesendeten Daten. **Nach Leitung** zeigt eine Line, die auf vielen Adressen
läuft, auf einen Blick. Ein Klick auf eine Zeile zeigt ihre Verbindungen.

Die Liste kommt aus den Meldungen der Stream-Server (alle 5 Sekunden). **Server** zeigt den Stream-Server der Verbindung. Ältere Agenten
melden keine gesendeten Daten und keinen Client.

### 3.3 Trennen

**Trennen** beendet eine Verbindung. Das Panel fragt nach („{user} von {channel}
trennen?“) und meldet „Zuschauer getrennt.“

Der Server beendet die Verbindung sofort, und sie verschwindet für 15 Sekunden
aus der Liste.

> **Wichtig:** **Trennen** sperrt nichts. Die Line bleibt aktiv, und der Player
> kann sich sofort neu verbinden. Soll eine Line wirklich nicht mehr schauen,
> deaktiviere sie (Kapitel [Lines](./lines.md)).

### 3.4 Fingerprint

Ein Fingerprint kommt auf einen Kanal, nicht auf einen einzelnen Zuschauer:
Jeder, der den Kanal schaut, sieht seinen eigenen Benutzernamen im Bild. Taucht
der Kanal bei einem fremden Dienst auf, verrät der Name darin die Line, über
die er weitergegeben wird.

Klicke in der Tabelle unter **Schaut** auf den Kanal. Es öffnet sich „Schaut
gerade: {name}“ mit allen, die ihn sehen; **Kanal mit Fingerprint markieren** unten
öffnet das Fenster **Fingerprint für Kanal: {name}**. Dasselbe Fenster erreichst du
über **Kanäle** (Abschnitt 4 im Kapitel [Live-Streams](./live-streams.md)).

1. Das Fenster beginnt mit dem ganzen Kanal: „Alle {n} Lines, die gerade
   schauen“. Die Zeile darunter zeigt, wie viele Encoder dafür etwa
   30 Sekunden laufen. **Lines auswählen** öffnet die Liste, wenn du einzelne
   Lines auslassen willst.
2. **Text**: **Benutzername** (Standard), **Line-ID** oder **Eigener**
   (höchstens 60 Zeichen, für alle Lines derselbe; er zeigt also nur, dass der
   Kanal markiert wurde, nicht wer ihn weitergibt).
3. **Textgröße** und **Text sichtbar für** (3 bis 7 Sekunden).
4. **Alle {n} markieren** (**{n} markieren**, sobald du die Liste geändert
   hast).

Jede markierte Line sieht ihren Text für etwa 30 Sekunden im Bild dieses
Kanals; ihre anderen Kanäle sind nicht betroffen. Höchstens 20 Encoder laufen
gleichzeitig; bei mehr Zuschauern folgt der Rest in Wellen. Mit **Stoppen**
brichst du ab, auch die noch wartenden Wellen.

### Beispiel: `muster-kunde` prüfen

1. Suche nach `muster-kunde`. Die Zeile zeigt „Muster Kino HD“, als Client
   `Lavf/…` und als Internetanbieter ein Rechenzentrum.
2. Klicke unter **Schaut** auf den Kanal, dann **Kanal mit Fingerprint markieren**,
   **Text**: **Benutzername**, **Alle {n} markieren**. Jeder, der den Kanal
   schaut, sieht seinen eigenen Namen.
3. Siehst du `muster-kunde` danach im Bild eines fremden Dienstes, deaktiviere
   die Line. Einen Verdacht dieser Art meldet das Panel auch selbst unter
   **Restream-Verdacht** (Kapitel [Vorfälle & Restream](./vorfaelle-und-restream.md)).

---

## 4. Statistiken

„Zuschauer, Bandbreite und Verkäufe im Zeitverlauf. Jede Minute erfasst, alle 5
Minuten gespeichert.“ Oben wählst du den Zeitraum: **24 h**, **7 Tage**,
**30 Tage** oder **90 Tage**. Je länger der Zeitraum, desto gröber die Punkte:
5 Minuten, 1 Stunde, 6 Stunden, 1 Tag. Wie lange die Werte gespeichert bleiben,
stellst du unter **Einstellungen › Daten & Logs** ein (Vorgabe: 400 Tage).

Steht dort **Noch keine Daten**, sammelt das Panel gerade erst. Die ersten Werte
erscheinen nach 5 Minuten.

### 4.1 Kacheln

| Kachel | Bedeutung |
|---|---|
| **Max. Zuschauer** | Die höchste Zahl gleichzeitiger Zuschauer im Zeitraum, mit Zeitpunkt |
| **Ø Zuschauer** | Der Durchschnitt; darunter „max. {n} Lines gleichzeitig“ |
| **Max. Bandbreite** | Die höchste ausgehende Bandbreite aller Server zusammen |
| **Gesendete Daten** | Was alle Server im Zeitraum gesendet haben, in GB oder TB |

Die Zuschauerzahlen der **Statistiken** zählen wie **Zuschauer jetzt** auf
dem Dashboard jede laufende Verbindung: Live-Kanäle, eigene Kanäle (24/7),
Filme und Folgen. Deine eigenen Vorschauen im Panel zählen nicht.

### 4.2 Diagramme

- **Zuschauer**: „Höchstwert pro Intervall: Verbindungen auf Kanäle, Filme
  und Folgen sowie zuschauende Lines.“ Schaut eine Line einen Kanal und einen
  Film, zählt sie bei **Zuschauer (Verbindungen)** zweimal, bei **Lines**
  einmal.
- **Ausgehende Bandbreite (Mbit/s)**: „Durchschnitt pro Intervall, nach Server
  gestapelt.“ Der **Hauptserver** steht zuerst. Beim Hauptserver ist das der
  gesamte ausgehende Verkehr der Maschine, nicht nur die Streams.
- **Neue Lines**: alle Lines, die an einem Tag angelegt wurden, auch Testlines.
- **Ausgegebene Credits**: „Credits, die Reseller pro Tag für neue und
  verlängerte Lines ausgegeben haben.“ Erstattungen ziehen davon ab.

**Neue Lines** und **Ausgegebene Credits** zeigen immer mindestens 7 Tage, auch
im Zeitraum **24 h**.

Die Werte kommen aus den Meldungen der Stream-Server, die das Panel alle 5
Sekunden abfragt und zu Minuten zusammenfasst. In **Ausgehende Bandbreite**
steht für den Server des Panels sein gesamter Verkehr, jeder andere
Stream-Server unter seinem Namen mit dem, was sein Agent meldet.

### 4.3 Meistgesehen

Die Rangliste unten zeigt, was geschaut wird:

1. Wähle die Art: **Live**, **24/7**, **Filme** oder **Serien**.
2. **Meistgesehen** oder **Am wenigsten gesehen**. Bei Filmen und Serien
   zusätzlich **Nach Wiedergaben** oder **Nach Sehdauer**.
3. Zeitraum: die letzten 7, 30 oder 90 Tage.

Die Spalten sind **Sehdauer**, **Spitze**, **Starts** bzw. **Wiedergaben**,
**Zuschauer** (verschiedene Lines) und **Pro Tag**.

**Am wenigsten gesehen** zeigt auch Einträge, die niemand geschaut hat.

---

## 5. Wer darf was?

| Seite | Inhaber, Admin | Mitarbeiter | Betrachter |
|---|---|---|---|
| **Dashboard** | alles | immer sichtbar; einzelne Kacheln brauchen das Leserecht ihres Bereichs (z. B. **Kanäle** für EPG und Provider) | alles sehen |
| **Live-Verbindungen** | alles | Bereich **Live-Verbindungen**: lesen = Liste, schreiben = **Trennen**; **Kanal mit Fingerprint markieren** braucht Schreibrecht für **Kanäle** | nur ansehen |
| **Statistiken** | alles | immer lesbar | nur ansehen |

---

## 6. Für Reseller

Das Dashboard eines Resellers sieht anders aus: Oben steht „Willkommen zurück,
{name}“ und der Button **Neue Line**. Die Kacheln:

- **Credits**: das Guthaben des Kontos.
- **Aktive Lines**: mit Gesamtzahl, abgelaufenen Lines und Testlines.
- **Zuschauer jetzt**.
- **Sub-Reseller**, wenn das Konto welche anlegen darf, sonst **Läuft in 7
  Tagen ab**.

Darunter stehen die Karten **Läuft in 7 Tagen ab** („Verlängere diese Lines,
bevor deine Kunden den Zugang verlieren.“) und **Letzte Verbindungen**.

Unter **Live-Verbindungen** sieht ein Reseller die Verbindungen seiner Lines
und der Lines aller Konten unter ihm, mit Karte und **Trennen**, aber ohne
**Fingerprint**. Mehr im Kapitel [Das Reseller-Panel](./reseller-panel.md).

---

## 7. Häufige Fragen

**Warum zeigt „Zuschauer jetzt“ eine andere Zahl als die Statistiken?**
Beide zählen dieselben Verbindungen. **Zuschauer jetzt** ist der Stand dieses
Moments, die **Statistiken** erfassen jede Minute und zeigen pro Intervall den
Höchstwert. Werte von vor dem Update, das Filme und Folgen hinzugefügt hat,
enthalten nur Kanäle.

**Ich habe eine Line getrennt, und sie ist sofort wieder da.**
**Trennen** beendet nur die laufende Verbindung. Deaktiviere die Line oder
ändere ihr Passwort, wenn sie nicht mehr schauen soll.

**Die Liste „Live-Verbindungen“ ist leer, obwohl Zuschauer da sind.**
Ist der Stream-Server nicht erreichbar, zeigt die Seite ebenfalls „Gerade schaut
niemand zu.“ Sieh im Zustandsbanner auf dem Dashboard nach, ob ein Problem
gemeldet ist.

**Warum zeigt „Serverzeit“ eine falsche Uhrzeit?**
Die Uhrzeit erscheint in der Zeitzone deines Browsers. Die Tageswerte in den
**Statistiken** rechnet das Panel in seiner eigenen Zeitzone
(**Einstellungen › Allgemein**).

**Wie lange werden die Statistiken aufbewahrt?**
In der Vorgabe 400 Tage, einstellbar unter **Einstellungen › Daten & Logs**.
Die Ranglisten gehen bis 90 Tage zurück.
