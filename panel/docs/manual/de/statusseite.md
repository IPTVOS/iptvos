---
description: "Die öffentliche Statusseite von IPTV OS: automatische Prüfungen je Komponente, wann ein Problem öffentlich wird, vorab angekündigte Wartungen, Feeds und die Einstellungen."
---

# Statusseite und Wartung

Dein Panel hat eine öffentliche Statusseite unter `/status`. Kunden sehen dort
ohne Anmeldung, ob der Dienst läuft, was geplant ist und was zuletzt schiefging.
Das Panel prüft jeden Teil des Dienstes selbst; du kündigst Wartungen vorab an
und erklärst Probleme in deinen eigenen Worten.

Das durchgehende Beispiel: Der Load Balancer, den das Panel als `lb-fra-1`
führt (öffentlicher Name „Europa 1“), antwortet nachts um 02:10 nicht mehr; am
Samstag bekommt das Panel zwischen 02:00 und 03:00 ein Update.

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **Komponente** | Ein Teil des Dienstes, den die Seite einzeln zeigt: das Panel, jeder Stream-Server, Live-Kanäle, Filme und Serien, das TV-Programm, der Shop. |
| **Prüfung** | Das Panel testet jede Komponente, standardmäßig alle 5 Minuten. |
| **Öffentlicher Name** | Was Kunden für eine Komponente lesen („Europa 1“). Ein Stream-Server zeigt nie seinen Hostnamen, seine Adresse, seinen Port, seine Version oder einen Fehlertext. |
| **Ausfall** / **Teilweise gestört** | Eine Komponente, die gar nicht / nur teilweise läuft – angezeigt, sobald das Problem andauert. |
| **Wartung** | Geplante Arbeit, vorab angekündigt; ihre Komponenten zeigen **Wartung** statt eines Problems. |

Kurz gesagt:

> **Dein Team erfährt von einem Problem bei der ersten fehlgeschlagenen
> Prüfung. Kunden sehen es erst, wenn es andauert (10 Minuten und drei
> Prüfungen). Zwei erfolgreiche Prüfungen beenden es.**

---

## 2. Was die Seite zeigt

Von oben nach unten:

- den Gesamtzustand: **Alle Systeme laufen**, **Einige Dienste sind teilweise
  gestört**, **Teilweiser Ausfall**, **Schwere Störung** oder **Wartung läuft**,
  mit der Zeit der letzten Aktualisierung und wie oft das
  Panel prüft;
- laufende und angekündigte Wartungen mit Countdown („endet in 1 Std. 9 Min.“,
  „beginnt in 2 T 3 Std.“), ihrem Text und den betroffenen Komponenten;
- offene Störungen mit deinen öffentlichen Updates;
- jede Komponente, die du zeigst, mit ihrem Zustand, ihrer Verfügbarkeit in
  Prozent und einem Balken pro Tag für die letzten 90 Tage (30 auf dem Handy).
  Ein Tagesbalken nimmt den schlechtesten Zustand des Tages; beim Darüberfahren
  zeigt er die Minuten;
- die Störungen der letzten 30 Tage und wie lange sie dauerten;
- den Weg zur Hilfe: **Hilfe-Center** und **Problem melden**;
- die Feeds: **Atom**, **RSS** und **JSON** (`/api/status/feed.atom`,
  `/api/status/feed.rss`, `/api/status`).

Die Seite folgt der Sprache des Besuchers sowie dem Namen und Logo deines
Panels, hat ein helles und ein dunkles Aussehen (Mond- und Sonnenknopf) und
funktioniert auf dem Handy.

Die **Verfügbarkeit** rechnet die Minuten mit **Ausfall** gegen die Zeit, die
keine Wartung war: Ein geplantes Fenster senkt sie nicht, und **Teilweise
gestört** zählt als verfügbar.

---

## 3. Die Prüfungen

| Komponente | Was das Panel prüft | Problem |
|---|---|---|
| **Panel und Kundenbereich** | seine Datenbank und sein Cache antworten | **Ausfall**, wenn eines nicht antwortet |
| jeder Stream-Server („Wiedergabe 1“, bis du ihn benennst) | sein Agent ist verbunden, sein Wiedergabe-Port antwortet von außen, sein Agent ist neu genug für Zuschauer, wie viele seiner Kanäle laufen | **Ausfall**, wenn er weg ist, der Port nicht antwortet oder der Agent zu alt ist; **Teilweise gestört**, wenn mehr als ein Zehntel seiner Kanäle ausgefallen ist |
| **Wiedergabe** (alle Server zusammen) | die Server oben | **Ausfall**, wenn keiner läuft; **Teilweise gestört**, wenn einer ein Problem hat |
| **Live-Kanäle** | Kanäle, die laufen sollen, gegen die ausgefallenen | **Ausfall**, wenn alle ausgefallen sind oder kein Server läuft; **Teilweise gestört** ab einem Zehntel |
| **Filme und Serien** (nur mit Bibliothek) | ein Stream-Server läuft, der sie liefert | **Ausfall**, wenn keiner läuft |
| **TV-Programm** (nur mit Programmquellen) | der Guide jeder Quelle hat noch Sendungen vor sich. Ein fehlgeschlagener Import allein zählt nicht, auch keine Quelle von IPTV OS EPG, deren Testzeitraum oder Abo beendet ist | **Teilweise gestört** |
| **Shop** (nur wenn der Shop an ist) | sein Zahlungsserver (11Pay, wenn aktiv) antwortet | **Teilweise gestört** |

Komponenten erscheinen von selbst: Ein neuer Load Balancer bekommt mit der
nächsten Prüfung seine Zeile, ein entfernter verschwindet von der Seite (seine
Geschichte bleibt für die Balken).

### 3.1 Wann ein Problem öffentlich wird

Das Beispiel mit den Standardeinstellungen (alle 5 Minuten, öffentlich nach
10 Minuten):

| Uhrzeit | Prüfung | Dein Team | Die Seite |
|---|---|---|---|
| 02:10 | 1. fehlgeschlagen | ein Vorfall unter **Überwachung › Vorfälle** und seine Benachrichtigungen | Europa 1: in Betrieb |
| 02:15 | 2. fehlgeschlagen | – | in Betrieb |
| 02:20 | 3. fehlgeschlagen, 10 Minuten | eine Notiz „Auf der öffentlichen Statusseite angezeigt“ | **Europa 1: Ausfall**, eine Störung „Europa 1: Ausfall“ |
| 02:25 | erfolgreich | – | weiter Ausfall |
| 02:30 | erfolgreich | der Vorfall endet | in Betrieb; die Störung ist behoben |

Ein kürzeres Problem bleibt bei deinem Team: Die Seite zeigt es nie.

Fällt eine Komponente weg, während sie gestört ist – du löschst den Server,
schaltest den Shop aus –, beendet die nächste Prüfung ihre Vorfälle und ihre
Störung. Kann das Panel eine Komponente gerade nicht abfragen, bleibt sie, wie
sie ist.

Hat schon vor der Prüfung etwas das Problem bemerkt – der Agent des Servers ist
weg, sein Wiedergabe-Port, ein Zertifikat, eine volle Platte (Kapitel
[Server](./server.md)) –, ist der Vorfall schon offen. Die Prüfung schreibt dann
die Notiz **Prüfung der Statusseite fehlgeschlagen** in diesen Vorfall, statt
einen zweiten zu öffnen.

### 3.2 Was Kunden lesen

Die öffentliche Störung ist dieselbe Art wie die, die du unter **Tickets ›
Statusseite** schreibst (Kapitel [Tickets & Problemmeldungen](./tickets-und-meldungen.md)):
eine Liste für Kunden, im Kundenbereich, auf der Statusseite und in den Feeds.
Ihr erster Text ist „Wir wissen davon und arbeiten daran. Diese Seite zeigt,
wenn es behoben ist.“

Deine Erklärung schreibst du im Vorfall unter **Überwachung › Vorfälle** (der
Sicht deines Teams): Die Karte **Statusseite** zeigt die Komponente, ob sie
schon öffentlich ist, und den öffentlichen Text. **Update veröffentlichen**
stellt eine neue Zeile auf die Statusseite und ersetzt den Text der Störung im
Kundenbereich, in jeder Sprache. Deine Notizen links bleiben bei deinem Team.
Was du hier oder mit **Bearbeiten** unter **Tickets › Statusseite** schreibst,
bleibt bis zum Ende der Störung: Das Panel ändert dann nur noch den
Schweregrad, seinen eigenen Titel und die Kanäle.

### 3.3 Ein Hinweis für die Kunden eines Netzes

Kommt nur ein einzelnes Netz nicht an, sind die Komponenten der Seite in
Ordnung, und seine Kunden finden dort nichts. Du kannst es ihnen sagen:
**Hinweis schreiben** an einem Befund oder einer Zeile unter **Überwachung ›
Erreichbarkeit** (Kapitel [Server](./server.md), Abschnitt 11).

Der Text ist in den Sprachen des Panels schon ausgefüllt („Kunden von {network}:
Wir wissen, dass die Wiedergabe bei einigen von Ihnen zurzeit nicht startet. Wir
gehen der Sache nach.“). Ändere ihn nach Wunsch, eine **Sprache** nach der
anderen. Dann wählst du:

| Feld | Was es bewirkt |
|---|---|
| **Sichtbar für** | **Alle** oder **Besucher aus diesem Netz**. Wer die Seite über ein anderes Netz öffnet, etwa das Mobilfunknetz, sieht die zweite Art nicht. |
| **Sichtbar bis** | Höchstens 30 Tage im Voraus. Danach verschwindet der Hinweis von selbst. |

**Veröffentlichen** stellt ihn sofort auf die Statusseite, über die Störungen. Das
Panel veröffentlicht nie von selbst einen, und ein Befund, der endet, nimmt ihn
nicht weg: Dafür gibt es **Von der Seite nehmen** unter **Hinweise auf der
Statusseite**. In den Feeds (Abschnitt 2) stehen Hinweise nicht.

---

## 4. Wartung

**Überwachung › Vorfälle › Wartung** listet die Fenster: geplante, laufende und
vergangene, mit Countdown.

**Wartung planen…** öffnet das Formular:

| Feld | Bedeutung |
|---|---|
| **Titel** | z. B. „Panel-Update“ – Kunden lesen ihn |
| **Text für Kunden** | optional: was sich ändert und was sie bemerken können |
| **Beginn** / **Ende** | in der Zeit deines Browsers; höchstens 14 Tage lang |
| **Ankündigen** | **Sofort**, **1 / 3 / 7 Tag(e) vorher** oder **Zu einem Zeitpunkt meiner Wahl**: ab dann sehen Kunden sie |
| **Betroffen** | **Alles** oder die Komponenten, die du ankreuzt (**Alle Stream-Server** für jeden Server) |
| **In den Apps anzeigen** | solange sie angekündigt ist, nennt die **Nachricht an alle Lines** (Einstellungen › Playlist & API) sie mit ihren Zeiten; danach kommt deine alte Nachricht zurück, außer jemand hat sie inzwischen geändert |
| **Reseller-Panel nur lesen** | „Solange die Wartung läuft, können Reseller alles ansehen, aber nichts ändern, im Panel und mit API-Schlüsseln.“ Aus: Das Reseller-Panel arbeitet wie immer |

Ist sie angekündigt, erscheint das Fenster

- auf der Statusseite, mit dem Countdown bis zum Beginn,
- als Leiste über den Seiten des Kundenbereichs und des Reseller-Panels (und
  deines Teams), mit **Details** zur Statusseite.

Zum Beginn läuft sie von selbst: Leiste und Seite sagen **Wartung läuft** mit
der verbleibenden Zeit, ihre Komponenten zeigen **Wartung**, und ihre Prüfungen
pausieren – für sie wird weder dem Team noch öffentlich etwas gemeldet. Zum Ende
ist sie von selbst abgeschlossen.

Das Menü der Zeile: **Bearbeiten…**, **Jetzt beginnen** (vor der Zeit; die
geplante Dauer bleibt, das Ende rückt also mit), **Verlängern…** (um Minuten),
**Jetzt beenden** (früher), **Wartung absagen** (nur bevor sie begonnen hat).
Läuft sie, kannst du noch alles ändern außer dem Beginn und der Ankündigung.

**Wartung jetzt beginnen…** ist für dringende Arbeit: Titel, Text, Dauer in
Minuten, Komponenten; sie beginnt sofort ohne Ankündigung.

Mit **Reseller-Panel nur lesen** lehnt ein laufendes Fenster jede Änderung eines
Reseller-Kontos auf dem Server ab: im Panel, mit API-Schlüsseln und für Konten
jeder Ebene („Es läuft eine Wartung: Im Moment kann nichts geändert werden.
Bitte versuchen Sie es später noch einmal.“; die API antwortet mit 503
`maintenance_read_only`). Lesen, An- und Abmelden und das Ausblenden eines
Hinweises gehen weiter, ebenso die eigene Anmeldung eines Resellers: den
zweiten Faktor einrichten, seine Passkeys und **Andere Sitzungen abmelden**.
Die Leiste sagt Resellern „Während dieser Wartung kannst du alles ansehen,
Änderungen sind aber nicht möglich.“ Eine Massenbearbeitung, die ein Reseller
vor dem Fenster gestartet hat, ändert ab Beginn des Fensters keine Lines mehr:
Ihr Ergebnis führt die Lines auf, die sie nicht mehr geändert hat, jede mit
dieser Meldung. Was Kunden tun, wird nicht aufgehalten: Ihre Bestellungen und
Verlängerungen werden wie immer geliefert und gebucht. Dein Team ist nicht
betroffen. Es endet mit dem Fenster, spätestens eine halbe Minute nach seinem
Ende.

Auf dem Server des Panels geht dasselbe mit `sudo iptvos maintenance` (Kapitel
[Der Befehl iptvos](./server-befehle.md)).

---

## 5. Einstellungen › Öffentliche Statusseite

| Feld | Standard | Bedeutung |
|---|---|---|
| **Öffentliche Statusseite** | an | die Seite unter `/status`; aus: Sie sagt „Die Statusseite ist nicht verfügbar.“ Die Prüfungen und die Vorfälle deines Teams laufen weiter. |
| **Prüfen alle** | 5 Minuten | 1–15 Minuten |
| **Öffentlich nach** | 10 Minuten | 5–60 Minuten und mindestens drei fehlgeschlagene Prüfungen in Folge |
| **Stream-Server als eine Zeile** | aus | eine Zeile **Wiedergabe** für alle Server statt einer Zeile pro Server |

**Komponenten** listet jede Komponente mit ihrem **Öffentlichen Namen** (leer:
das Wort des Panels, grau angezeigt), ihrem **Platz** (kleinere zuerst),
**Angezeigt**, ihrem Zustand, der letzten Prüfung und – nur für dein Team –
warum sie fehlschlug. **Speichern** sichert die Zeile. Eine ausgeblendete
Komponente wird weiter geprüft und meldet sich weiter bei deinem Team.

Mit **Stream-Server als eine Zeile** sagen die Zeilen der Server „In der Zeile
„Wiedergabe“ angezeigt“; ohne sagt die Zeile **Wiedergabe** „Als eine Zeile pro
Server angezeigt“.

---

## 6. Für Skripte und Überwachung

- `GET /api/status` (ohne Anmeldung): `overall`, `components` (Name, Zustand,
  Verfügbarkeit, Tage), `maintenance`, `open` und `recent` (Störungen),
  `checked`, `check_minutes`.
- `GET /api/maintenance` (ohne Anmeldung): die angekündigten und laufenden
  Fenster – die Leisten nutzen es, auch wenn die Statusseite aus ist.
- `GET /api/status/feed.atom`, `GET /api/status/feed.rss`: die Störungen und
  die angekündigten Wartungen der letzten 30 Tage.

Die API des Teams: `GET /api/admin/status-page`, `PUT
/api/admin/status-page/components/{key}`, `GET|POST /api/admin/maintenance`,
`PUT /api/admin/maintenance/{id}`, `POST
/api/admin/maintenance/{id}/start|end|cancel|extend`, `POST
/api/admin/status-page/incidents/{id}/updates`.
