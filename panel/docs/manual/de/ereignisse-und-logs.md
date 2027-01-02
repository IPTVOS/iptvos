---
description: "Verfolge in IPTV OS, was bei Kanälen und Stream-Servern schiefgeht: Ereignisse, Alarmschwellen, Logs im Panel, das Support-Paket und die Verbindungsqualität jedes Zuschauers."
---

# Ereignisse, Alarmschwellen, Logs und das Support-Paket

Dieses Kapitel behandelt fünf Dinge, mit denen du die Ursache eines Problems
findest, ohne dich auf einem Server anzumelden:

- **Ereignisse** listet auf, was bei allen Kanälen und Stream-Servern
  schiefgeht.
- **Alarmschwellen** legen fest, wann so ein Problem zur Meldung wird.
- **Logs** zeigt die letzten Logzeilen des Panels und jedes Stream-Servers.
- **Support-Paket** ist eine Datei für den Support, ohne Geheimnisse.
- **Qualität** unter **Live-Verbindungen** sagt, wie gut die Verbindung jedes
  Zuschauers mithält.

Das durchgehende Beispiel: Der Provider „Muster 1“ fällt am Abend aus, und 40
seiner Kanäle fallen innerhalb einer Minute aus.

Im Menü steht **Ereignisse** unter **Streams**. **Logs** und **Support-Paket**
sind Reiter von **Wartung** (unter **Einstellungen**). Wer was sieht:
Abschnitt 7.

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **Ereignis** | Ein Problem eines Kanals oder Stream-Servers: was, wo, seit wann, wie oft. |
| **Offen** | Das Problem dauert noch an. |
| **Alarmschwelle** | Eine Grenze, die du festlegst. Darüber sendet das Panel eine Meldung an deine Benachrichtigungskanäle. |
| **Ruhezeiten** | Zeiten, in denen die Schwellen nichts senden. |
| **Platzhalter** | Was im Support-Paket steht, wo ein Name oder eine Adresse stand, zum Beispiel `line-3fa2b1c9`. |

Kurz gesagt:

> **Ereignisse sind eine Liste, die du liest. Meldungen kommen von den Schwellen, und alle bis auf eine sind aus, bis du sie einschaltest.**

---

## 2. Ereignisse

**Streams › Ereignisse** hat drei Reiter: **Jetzt**, **Alle Ereignisse** und
**Alarmschwellen**.

**Jetzt** zeigt nur, was offen ist, mit der Anzahl neben dem Reiter. **Alle
Ereignisse** zeigt alles, was es im gewählten Zeitraum gab: Was noch offen ist,
steht zuerst, egal wann es begann, danach der Rest, das neueste zuerst. Vier
Kacheln über der Tabelle zählen die Zeilen: **Probleme jetzt** (oder
**Ereignisse**), **Kritisch**, **Warnung** und **Info**.

| Spalte | Inhalt |
|---|---|
| **Ereignis** | Die Art, in der Farbe ihrer Schwere; ein Punkt markiert ein offenes. Daneben „7×“, wenn es siebenmal aufgetreten ist, und darunter die Ursache, wie der Server sie gemeldet hat. |
| **Kanal** | Der Kanal; ein Klick öffnet ihn. „–“ bei einem Ereignis eines Servers. |
| **Server** | Der Stream-Server; ein Klick öffnet seine Seite. |
| **Provider** | Der Provider des Kanals; ein Klick zeigt nur die Ereignisse dieses Providers. |
| **Zuerst** | Wann das Problem begann |
| **Stand** | „Offen seit 17 Min.“ oder „Beendet vor 2 Std.“ |

Die Arten:

| Art | Bedeutung | Schwere |
|---|---|---|
| **Quelle ausgefallen** | Der Kanal läuft auf diesem Server von keiner seiner Quellen. | Kritisch |
| **Auf Backup-Quelle** | Der Kanal läuft von einer Backup-Quelle. Die Zeile endet, wenn er wieder auf der ersten ist. | Warnung |
| **Kein Bild** | Die Quelle liefert, aber das Bild steht. | Warnung |
| **Kein Ton** | Die Quelle hat keine Tonspur, die läuft. | Warnung |
| **Stille** | Die Tonspur ist da, aber stumm. | Warnung |
| **Beschädigte Quelle** | Die Quelle liefert fehlerhafte Daten. | Warnung |
| **Quelle neu gestartet** | Der Server hat sich neu mit der Quelle verbunden. | Info |
| **Umwandlung zu langsam** | Das Transcoding kommt mit dem Kanal nicht mit. | Warnung |
| **Server nicht verbunden** | Ein Stream-Server ist nicht mit dem Panel verbunden. | Kritisch |
| **Aufnahme fehlgeschlagen** | Eine Aufnahme oder die Catch-up-Aufnahme konnte nicht geschrieben werden. | Kritisch |
| **Push fehlgeschlagen** | Das Senden eines Kanals an eine andere Plattform ist fehlgeschlagen. | Warnung |
| **Import fehlgeschlagen** | Ein Film oder eine Episode konnte nicht importiert werden. | Warnung |

Über der Tabelle filterst du nach **Art**, **Schwere**, Server und Provider und,
unter **Alle Ereignisse**, nach Zeitraum (**Letzte Stunde**, **Letzte 24
Stunden**, **Letzte 7 Tage**, **Letzte 14 Tage**; was offen ist, steht in
jedem davon). Die Suche findet Kanal,
Server, Provider und den Text der Ursache. Filter sind Teil der Seitenadresse.
Die Tabelle zeigt die neuesten 200 Zeilen; grenze den Zeitraum oder die Filter
ein, um ältere zu sehen.

### Eine Zeile pro Problem

Ein Problem ist eine Zeile, egal wie lange es dauert. Ein Problem, das endet
und innerhalb von 15 Minuten wiederkommt, zählt seine Zeile hoch, statt eine
neue anzulegen: Ein Kanal, dessen Quelle eine Stunde lang jede Minute abbricht,
ist eine Zeile mit „31×“, nicht 60 Zeilen.

Verfolgt werden nur gestartete Kanäle. Ein Kanal, den niemand schaut und der
nicht dauerhaft läuft, hat keine Ereignisse.

### Wie lange Ereignisse aufbewahrt werden

14 Tage; das änderst du unter **Einstellungen › Daten & Logs**, Zeile
**Ereignisse** (1 bis 90 Tage). Unabhängig von den Tagen behält das Panel
höchstens 500.000 Zeilen und löscht darüber hinaus die ältesten beendeten.

### Beispiel: Der Provider fällt aus

Unter **Jetzt** erscheinen 40 Zeilen **Quelle ausgefallen**. Du klickst in der
Spalte **Provider** auf „Muster 1“: Nur seine Zeilen bleiben, und **Jeder
Server** zeigt, dass sie auf jedem Server liegen – die Ursache ist also der
Provider, nicht einer deiner Server.

---

## 3. Alarmschwellen

Der Reiter **Alarmschwellen** enthält neun Schwellen. Nach dem Update sendet das
Panel, was es bisher gesendet hat, die Meldungen aus **Einstellungen ›
Benachrichtigungen**, und acht Schwellen sind aus. **Ein Netz kommt nicht an** ist
an: Sie ersetzt die frühere Meldung, dass Starts aus einem Netz fehlschlagen. Eine
Schwelle, die du einschaltest, fügt ihre eigene Meldung hinzu.

| Schwelle | Sendet, wenn | Vorgabe |
|---|---|---|
| **Kanal ausgefallen** | ein gestarteter Kanal so lange auf keinem Server läuft | 5 Minuten |
| **Viele Kanäle eines Providers ausgefallen** | so viele Kanäle eines Providers gleichzeitig ausgefallen sind. Du bekommst eine Meldung für den Provider, nicht eine pro Kanal. Sie dauert an, bis weniger als die Hälfte dieser Zahl ausgefallen ist. | 10 Kanäle, für 2 Minuten |
| **Provider-Verbindungen fast aufgebraucht** | ein Provider mit Verbindungslimit diesen Anteil davon belegt | 90 Prozent, für 5 Minuten |
| **Prozessorlast** | der Prozessor eines Servers so stark ausgelastet ist | 90 Prozent, für 10 Minuten |
| **Arbeitsspeicher** | der Arbeitsspeicher eines Servers so voll ist | 90 Prozent, für 10 Minuten |
| **Festplatte** | die vollste Festplatte eines Servers so voll ist | 90 Prozent, für 5 Minuten |
| **Datenverkehr** | die Netzwerkkarte eines Servers so stark ausgelastet ist, gemessen an ihrer Geschwindigkeit | 90 Prozent, für 10 Minuten |
| **Zertifikat läuft ab** | ein Zertifikat, das ein Stream-Server ausliefert, höchstens noch so viele Tage gültig ist | 14 Tage |
| **Ein Netz kommt nicht an** | **Überwachung › Erreichbarkeit** stellt fest, dass die Zuschauer eines Netzes nicht mehr bei einem Server ankommen, die anderen aber schon (Kapitel [Server](./server.md), Abschnitt 11) | wie unter **Einstellungen › Streaming › Erreichbarkeit beobachten** eingestellt |

Jede Schwelle hat einen Schalter, ihre Zahl, wo es passt **Für Minuten**, und
**Geht an**. Lass **Geht an** leer, damit sie an jeden Benachrichtigungskanal
geht, der diese Art von Meldung annimmt: „Kanalausfälle“ für die beiden
Kanal-Schwellen, „Serverprobleme“ für die anderen. Oder wähle die Kanäle, die
sie bekommen. Eine Schwelle sendet nichts, solange kein aktiver
Benachrichtigungskanal ihre Art annimmt; die Seite sagt das.

Die Karte **Versand** gilt nur für die Schwellen dieser Seite:

| Einstellung | Wirkung |
|---|---|
| **Ruhezeiten** | Zwischen **Von** und **Bis** wird keine Meldung dieser Schwellen gesendet. Was danach noch gestört ist, wird dann gesendet, ebenso die Meldung, dass etwas vorbei ist, das vorher gemeldet wurde. Die Zeiten gelten in der Zeitzone des Panels. |
| **Auch kritische Meldungen zurückhalten** | Aus: **Kanal ausgefallen** und **Viele Kanäle eines Providers ausgefallen** werden jederzeit gesendet. |
| **Meldung, wenn es vorbei ist** | Eine Meldung, wenn das Problem einer Meldung beendet ist (siehe unten). |
| **Nicht erneut innerhalb von (Minuten)** | Dieselbe Meldung wird innerhalb dieser Zeit nicht erneut gesendet, auch wenn das Problem vorbei war und wiederkam. Vorgabe 60. |

Jede Meldung einer Schwelle ist auch ein Vorfall unter **Überwachung ›
Vorfälle** (Kapitel [Vorfälle & Restream](./vorfaelle-und-restream.md)); er
schließt sich von selbst, wenn das Problem vorbei ist. Schaltest du eine
Schwelle aus, schließen sich ihre offenen Vorfälle ohne Meldung. Ein kritischer
Vorfall, den niemand bestätigt, wird jede Stunde erneut gesendet: an die Kanäle
aus **Geht an**, und nicht in den **Ruhezeiten**, wenn **Auch kritische
Meldungen zurückhalten** an ist.

### Wann eine Meldung vorbei ist

Ein Problem ist vorbei, wenn es so lange weg ist, wie es vor der Meldung dauern
musste, höchstens fünf Minuten. Eine kurze Besserung beendet nichts. Ein
erneuertes Zertifikat ist sofort vorbei.

Die Meldung sagt, was das Panel weiß:

- Ein Kanal „läuft wieder“, wenn ein Server ihn laufend zeigt. Hat sein Server
  ihn beendet, weil ihn niemand mehr schaut, sagt die Meldung, dass er nicht
  mehr gestartet wird.
- Die Meldung zu einem Provider sagt, wie viele seiner Kanäle noch ausgefallen
  sind. Bis dahin senden seine Kanäle nichts Eigenes.
- Solange ein Stream-Server nichts meldet, weiß niemand, wie es seinen Kanälen
  geht: Ihre Meldungen bleiben offen, bis er wieder meldet oder du ihn
  entfernst. Die Meldungen zu Kanälen auf anderen Servern laufen normal weiter.
- Ein Netz „kommt wieder an“, wenn seine Lines fünf Minuten lang angekommen sind.
  Wurde eine Stunde lang niemand daraus dorthin geschickt, sagt die Meldung, dass
  es nicht bekannt ist.
- Gibt es das nicht mehr, worum es ging (einen Kanal, einen Server, das Limit
  eines Providers), schließt sich der Vorfall ohne Meldung.

Ein Neustart des Panels ändert daran nichts: Offene Meldungen bleiben offen,
werden nicht erneut gesendet und enden wie beschrieben.

**Speichern** wendet die Änderungen innerhalb einer halben Minute an.

### Beispiel: eine Meldung statt vierzig

Du schaltest **Kanal ausgefallen** (5 Minuten) und **Viele Kanäle eines
Providers ausgefallen** (10 Kanäle) ein. Fällt „Muster 1“ aus, bekommst du nach
zwei Minuten eine Meldung: „Provider Muster 1: 40 Kanäle sind gleichzeitig
ausgefallen.“ Die 40 Kanäle senden keine eigene Meldung. Laufen sie wieder:
„Provider Muster 1: Der Ausfall ist vorbei. Noch ausgefallene Kanäle: 0.“

---

## 4. Logs

**Wartung › Logs** zeigt die letzten Logzeilen des Panels und jedes
Stream-Servers, ohne Zugang zum Server. Wähle die Quelle (**Panel** oder einen
Server), die Stufe (**Jede Stufe**, **Info und höher**, **Warnungen und
Fehler**, **Nur Fehler**) und einen Text, nach dem gesucht wird. Die Seite
aktualisiert sich von selbst; die Schaltfläche neben „Live“ hält das an.

Jede Quelle hält ihre neuesten 2.000 Zeilen im Arbeitsspeicher, und die Seite
zeigt die neuesten 500, die passen. Die Zeilen beginnen neu, wenn das Panel
oder der Agent des Servers neu startet: Für ältere Zeilen brauchst du weiterhin
das Log des Servers selbst. Ein Server, der „nicht verbunden“ ist oder „ein
Update braucht“, hat hier keine Zeilen.

Bevor eine Zeile aufbewahrt wird, entfernen das Panel und die Agenten daraus:
Passwörter, Tokens und Schlüssel, die Zugangsdaten in der Adresse einer Quelle
(der Host bleibt), was in der Adresse eines Players oder Portals steht
(Benutzername, Passwort, Token), alles nach einem `?`, E-Mail-Adressen und die
Adressen von Set-Top-Boxen. An ihrer Stelle steht `[removed]`. Eine sehr lange
Zeile wird gekürzt und endet mit „…“. Namen von Lines und Konten und
Netzwerkadressen sehen nur die Rollen aus Abschnitt 7.

---

## 5. Support-Paket

**Wartung › Support-Paket** erstellt eine ZIP-Datei für den Support. Nur der
Owner (Inhaber) kann es erstellen.

1. Klicke auf **Paket erstellen**.
2. Die Karte **Das Paket** listet jede Datei auf. Klicke auf eine Datei, um sie
   genau so zu lesen, wie sie im ZIP liegt.
3. Klicke auf **Herunterladen**. Das Paket ist 15 Minuten lang bereit; danach
   erstellst du es neu.

**Was darin ist:** die Versionen von Panel, Datenbank und dem Agent jedes
Stream-Servers; die Einstellungen, die Schalter und Zahlen sind; Zustand und
Last jedes Stream-Servers; die letzten 500 Ereignisse mit den Namen von
Kanälen, Servern und Providern; die letzten 500 Logzeilen des Panels und jedes
verbundenen Stream-Servers; der Migrationsstand der Datenbank und wie viele
Lines, Kanäle und Provider es gibt.

**Was nicht darin ist:** Passwörter, Tokens, Schlüssel und Zertifikate; Namen
und E-Mail-Adressen von Kunden sowie die Namen der Konten des Panels;
Benutzernamen und Passwörter von Lines und Zugangsdaten von Providern und
Quellen; Netzwerkadressen und Hostnamen, die des Panels, der Zuschauer und der
Quellen (nur die Namen öffentlicher Dienste bleiben; `README.txt` im Paket nennt
sie); Einstellungen, die einen Namen, eine Adresse, einen Pfad oder einen Text
enthalten (dort steht `[not included]`).

Wo ein Name, Zugangsdaten oder eine Adresse standen, steht ein Platzhalter, etwa
`line-3fa2b1c9`, `ip-5c01d2aa` oder `host-77b0c3e1`: derselbe für denselben Wert, sodass der
Support eine Line durch die Datei verfolgen kann, ohne zu wissen, wer es ist.
Die Platzhalter eines anderen Panels sind andere. Namen und Passwörter, die
gewöhnliche Wörter oder kurze Zahlen sind, etwa `admin` oder `8080`, werden nur
ersetzt, wo sie als Zugangsdaten stehen. Was jemand in einen freien Text
getippt hat, kann das Panel nicht wissen: Lies die Dateien, bevor du sie
weitergibst.

Das Panel sendet das Paket nirgendwohin: Du lädst es herunter und entscheidest,
wer es bekommt. Erstellen und Herunterladen eines Pakets stehen im
**Audit-Log**.

---

## 6. Verbindungsqualität eines Zuschauers

**Überwachung › Live-Verbindungen** hat für Live-Kanäle die Spalte
**Qualität**:

| Bewertung | Bedeutung |
|---|---|
| **Gut** | Die Verbindung hält mit dem Kanal mit. |
| **Mäßig** | Sie fällt hin und wieder zurück: Der Server ist in der letzten Minute einmal nach vorn gesprungen, sie liest 6 Sekunden oder mehr weiter hinter live als zu Beginn, nimmt weniger als 93 % der Daten ab, die der Kanal sendet, oder hat in der letzten Minute 2 oder mehr HLS-Segmente zu spät angefragt. |
| **Schlecht** | Sie hält nicht mit: Der Server ist in der letzten Minute mindestens zweimal nach vorn gesprungen, sie liest 15 Sekunden oder mehr weiter hinter live als zu Beginn, sie nimmt weniger als 80 % der Daten ab, die der Kanal sendet, oder sie hat in der letzten Minute 3 oder mehr HLS-Segmente ausgelassen. |

Der Grund steht in Worten unter der Bewertung, zum Beispiel „Liest 8 s hinter
live“. „–“ heißt nicht bewertet: die erste halbe Minute einer Verbindung, ein
pausierter Player und die ersten Sekunden, nachdem er weiterläuft, ein Kanal mit
**Direkter Stream**, ein Film oder eine Aufnahme. Um nur eine Line zu sehen,
klicke auf ihren Benutzernamen oder öffne **Live-Verbindungen** von der Line
aus.

„Als zu Beginn“ berücksichtigt den **Startpuffer** des Kanals: Ein Zuschauer, der
seine ersten 5 Sekunden auf einmal bekommt, bleibt 5 Sekunden hinter live, und
daran ist nichts falsch. Nach einer Pause zählt es ab der Stelle, an der der
Player weiterlief.

Die Bewertung entsteht aus dem, was der Stream-Server von der Verbindung sieht;
sie misst nicht das Gerät des Zuschauers. Die Karte **Verbindungsqualität**
über der Tabelle fasst sie **Nach Server** und nach dem Netz der Zuschauer
zusammen und sagt in einem Satz, wo die Ursache vermutlich liegt: bei einem
Server, in einem Netz oder bei einzelnen Zuschauern. Ein Server oder ein Netz
ist mit **Viele schlecht** markiert, wenn mindestens 5 seiner Zuschauer
bewertet sind und ein Drittel oder mehr davon schlecht ist.

Ein Stream-Server mit älterem Agent meldet nichts, was die Bewertung braucht;
seine Zuschauer bleiben „–“, bis der Server aktualisiert ist.

---

## 7. Wer darf was?

| Rolle | Ereignisse | Alarmschwellen | Logs | Support-Paket | Qualität |
|---|---|---|---|---|---|
| **Owner** | sieht | ändert | sieht, mit Namen und Netzwerkadressen | erstellt und lädt herunter | sieht |
| **Admin** | sieht | ändert | sieht, mit Namen und Netzwerkadressen | – | sieht |
| **Betrachter** | sieht | liest | sieht, mit Namen, ohne Netzwerkadressen | – | sieht |
| **Mitarbeiter** | mit dem Bereich **Kanäle** oder **Server** | liest mit dem Bereich **Einstellungen**, ändert mit Schreibzugriff darauf | mit dem Bereich **Server**; Namen nur mit **Lines & Pakete**, Netzwerkadressen nur mit **Live-Verbindungen** | – | mit dem Bereich **Live-Verbindungen** |
| **Reseller** | – | – | – | – | die Bewertung bei den Verbindungen der eigenen Lines |

Ein Mitarbeiterkonto, das **Ereignisse** nur über **Server** sieht, bekommt die
Namen der Kanäle ohne Link.

---

## 8. Häufige Fragen

**Ein Kanal war ausgefallen und hat kein Ereignis.** Verfolgt werden nur
gestartete Kanäle. Ein Kanal, den zu der Zeit niemand schaute, lief nicht, also
konnte nichts ausfallen.

**Ich habe eine Schwelle eingeschaltet und bekomme nichts.** Prüfe, ob ein
aktiver Kanal unter **Einstellungen › Benachrichtigungen** „Kanalausfälle“ oder
„Serverprobleme“ annimmt, ob gerade **Ruhezeiten** gelten und ob dieselbe
Meldung nicht schon innerhalb von **Nicht erneut innerhalb von (Minuten)**
gesendet wurde.

**Ersetzen die Schwellen die Meldungen, die ich schon bekomme?** Nein, mit einer
Ausnahme: **Ein Netz kommt nicht an** ersetzt die Meldung, dass Starts aus einem
Netz fehlschlagen. Die anderen kommen dazu; was vor dem Update gesendet wurde,
wird wie bisher gesendet.

**Das Log eines Servers ist leer.** Sein Agent ist gerade neu gestartet, oder
der Server ist nicht verbunden.

**Sieht der Support meine Kunden im Paket?** Nein. Lies die Dateien in der
Karte **Das Paket**, bevor du herunterlädst: Was du dort siehst, ist, was im
ZIP liegt.
