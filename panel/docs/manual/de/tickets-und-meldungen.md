---
description: "Tickets in IPTV OS beantworten und eskalieren, Regeln und Reaktionszeiten festlegen, per E-Mail antworten, Problemmeldungen und Statusseite."
---

# Tickets und Problemmeldungen

Über **Tickets** schreiben dir Kunden, Reseller und das Team, wenn etwas nicht
funktioniert oder eine Frage offen ist. **Problemmeldungen** sind kürzer: ein
Kanal, Film oder eine Serie läuft nicht richtig, mehr nicht. Dieses Kapitel
zeigt beides, dazu Textbausteine, Regeln, Reaktionszeiten, Antworten per
E-Mail, die Statusseite und die Wissensdatenbank.

Das durchgehende Beispiel: Der Kunde mit der Line `muster-kunde` schreibt
abends, dass „Muster Kino HD“ ständig hängen bleibt. Die Line gehört dem
Reseller der obersten Ebene „Muster Media“.

Im Menü findest du beides unter **Support & Meldungen**: **Tickets** und
**Problemmeldungen**. Reseller sehen dieselben zwei Einträge oben in ihrem Menü
(Kapitel [Das Reseller-Panel](./reseller-panel.md)).

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **Kundenticket** | Ein Ticket, das ein Kunde im Kundenbereich eröffnet. Es landet beim Konto, dem seine Line gehört. |
| **Eskalation** | Ein Ticket, das ein Konto an das Konto darüber schickt, weil es selbst nicht weiterkommt. |
| **Bearbeiter** | Wer das Ticket beantwortet: das Konto, dem die Line gehört, bzw. bei einer Eskalation das Konto darüber. |
| **Interne Notiz** | Ein Eintrag im Ticket, den der Anfragende nicht sieht. |
| **Textbaustein** | Eine fertige Antwort, die du mit einem Klick einfügst. |
| **Regel** | Eine Automatik: Wenn ein Ticket eingeht oder zu lange wartet, dann setze die Priorität, antworte, erinnere … |
| **SLA** | Wie schnell ein Ticket seine erste Antwort und seine Lösung bekommen soll. |
| **Störung** | Ein bekanntes Problem, das viele Kunden betrifft. Es steht auf der Statusseite. |
| **Problemmeldung** | Ein kurzer Hinweis „das läuft nicht“ zu einem Kanal, Film oder einer Serie. |

Die Kurzform:

> **Tickets laufen immer ein Konto nach oben: Kunde → Besitzer der Line → das
> Konto darüber → … → Team. Wer ein Ticket eskaliert, bleibt dafür
> verantwortlich; die Antwort kommt zu ihm zurück.**

---

## 2. Wer schreibt an wen?

| Von | An |
|---|---|
| Kunde (Kundenbereich) | das Konto, dem seine Line gehört; bei Lines des Teams direkt das Team |
| Reseller mit einem Konto über sich | dieses Konto (eine Ebene nach oben, egal wie tief der Baum ist) |
| Reseller der obersten Ebene | das Team des Betreibers |
| Team | nur an Reseller der obersten Ebene |

Das Team beantwortet also Eskalationen der Reseller der obersten Ebene und Kundentickets von
Lines, die dem Team selbst gehören. Kundentickets in den Konten der Reseller
kann das Team unter **Alle Tickets** mitlesen, aber nicht beantworten.

Kunden sehen nie, welches Konto ihnen antwortet. Bei ihnen steht der
Markenname des Line-Besitzers, und sie sehen auch keine Eskalation.

---

## 3. Die Ticket-Seite

### 3.1 Die Tabs

| Tab | Team | Reseller | Inhalt |
|---|---|---|---|
| **Posteingang** | ✓ | ✓ | Tickets, die du beantwortest |
| **Meine Anfragen** | – | ✓ | Was du selbst nach oben geschickt hast |
| **Meine Struktur** | – | ✓ | Tickets in allen Konten unter dir, nur lesend |
| **Alle Tickets** | ✓ | – | Alle Tickets des Panels, zum Mitlesen |
| **Statusseite** | ✓ | lesen | Störungen, siehe Abschnitt 9 |
| **Wissensdatenbank** | ✓ | lesen | Hilfe-Artikel, siehe Abschnitt 10 |
| **Statistik** | ✓ | ✓ | Zahlen zu deinen Tickets, siehe Abschnitt 11 |
| **Textbausteine** | ✓ | ✓ | siehe Abschnitt 5 |
| **Regeln** | ✓ | ✓ | siehe Abschnitt 6 |
| **Einstellungen** | Inhaber, Admin | – | Kategorien, Reaktionszeiten, Supportzeiten |

Die Zahl im Menü und am **Posteingang** zählt offene Tickets. Ein Punkt zeigt,
dass etwas ungelesen ist. Bei Resellern zählt die Zahl im Menü auch ungelesene
Antworten auf **Meine Anfragen**.

### 3.2 Die Liste

Oben filterst du nach Status: **Aktiv** (Vorgabe: offen, wartend und eskaliert),
**Offen**, **Wartet auf Antwort**, **Eskaliert**, **Gelöst**, **Geschlossen**
und **Alle**. Daneben stehen **Alle Kategorien**, **Alle Prioritäten** und im
Posteingang des Teams **Alle** / **Meine** / **Nicht zugewiesen**. Mit **Nur
überfällige** siehst du nur Tickets, deren Reaktionszeit abgelaufen ist.

Die Suche findet Betreff, Line, E-Mail, Antworttexte und die Nummer
(z. B. `#42`).

Die Spalten sind **#**, **Betreff** (darunter **Kunde** oder **Eskalation**),
**Kategorie**, **Zugewiesen an** (nur im Posteingang des Teams), **Priorität**,
**Status**, **SLA** und **Letzte Aktivität**. Die Liste zeigt zuerst 50
Tickets. Gibt es mehr, lädt **Mehr anzeigen** darunter die nächsten. Die Filter
bleiben erhalten, wenn du ein Ticket öffnest und zur Liste zurückkehrst.

| Status | Bedeutung |
|---|---|
| **Offen** | Der Anfragende hat zuletzt geschrieben, du bist dran. |
| **Wartet auf Antwort** | Du hast geantwortet und wartest auf den Anfragenden. |
| **Eskaliert** | Du hast das Ticket nach oben gegeben und wartest auf die Antwort von dort. |
| **Gelöst** | Erledigt. Schreibt der Anfragende noch einmal, ist es wieder offen. |
| **Geschlossen** | Endgültig zu, siehe Abschnitt 7.4. |

Die Priorität (**Niedrig**, **Normal**, **Hoch**, **Dringend**) steht nur als
Kennzeichen da, wenn sie nicht **Normal** ist. In der Spalte **SLA** steht
„Antwort in {d}“, „Lösung in {d}“, „{d} überfällig“ oder **Pausiert**. Bleibt
weniger als eine Stunde, wird das Kennzeichen gelb.

### 3.3 Ein neues Ticket

**Neues Ticket** schickt eine Anfrage an das Konto über dir („Dein Ticket geht
an {name}.“). Das Team kann nur an Reseller der obersten Ebene schreiben und
wählt sie unter **Reseller der obersten Ebene**.

1. **Kategorie** wählen. Sie setzt auch die Vorgabe für die **Priorität**.
2. **Kanal**: Manche Kategorien brauchen ihn („Diese Kategorie braucht den
   Kanal.“). Reseller sehen nur Kanäle, die ihre Lines schauen können.
3. **Betreff** (höchstens 200 Zeichen) und **Nachricht** (höchstens 10 000
   Zeichen).
4. Mit **Anhängen** bis zu 5 Dateien: Bilder, Videos, Text oder PDF.
5. **Senden**.

> **Achtung:** Schreib keine Passwörter in ein Ticket. Das Panel ersetzt
> Passwörter im Text automatisch, auch in Playlist-Links, und markiert die
> Stelle mit „Zugangsdaten entfernt“. Ein Kunde, der seinen Link einfügt,
> verrät sein Passwort so nicht.

---

## 4. Ein Ticket bearbeiten

### 4.1 Antworten und Notizen

Unten im Ticket schreibst du im Tab **Antworten** an den Anfragenden oder im Tab
**Interne Notiz** nur für dich und dein Team. Mit **Textbaustein einfügen …**
übernimmst du eine fertige Antwort.

Unter **Status nach dem Senden** wählst du, wie es weitergeht. Vorgabe ist
**Wartet auf Antwort**; du kannst das Ticket auch gleich lösen, offen lassen
oder schließen. **Senden** schickt die Antwort, **Notiz hinzufügen** speichert
die Notiz. Strg + Enter sendet ebenfalls. Verlässt du das Ticket mit nicht
gesendetem Text, fragt das Panel „Ohne Speichern verlassen?“; auch Kunden werden
in ihrem Bereich gefragt.

Rechts in **Details** änderst du **Status**, **Priorität**, **Kategorie**, im
Team auch **Zugewiesen an**, und Tags. Dort stehen außerdem Kunde, E-Mail,
Kanal, Gerät, **Erstellt**, **Erste Antwort**, die Fälligkeiten der SLA und die
**Bewertung** des Kunden.

### 4.2 Die Line-Karte

Bei Kundentickets zeigt eine eigene Karte die Line, umschaltbar zwischen
**jetzt** und **beim Eröffnen**: Status, **Läuft ab**, **Verbindungen jetzt**,
**Besitzer**, **ISP-Sperre**, **Länder**, den Zustand des Kanals (**läuft**,
**auf einer Backup-Quelle**, **fehlerhaft**, **ausgefallen**), **Zuletzt
abgelehnt** mit dem Grund und **Letzte Adressen**.

Die häufigsten Probleme behebst du direkt dort: **Line aktivieren**,
**ISP-Sperre zurücksetzen**, **VPN erlauben** und **Line-Einstellungen**. So
siehst du zum Beispiel sofort, dass der Kunde gerade aus einem anderen Netz
schaut und von der ISP-Sperre abgewiesen wird (Kapitel [Lines](./lines.md)).

### 4.3 Eskalieren

Kommst du nicht weiter, klickst du **An {name} eskalieren**:

1. Unter **Was brauchst du von ihnen?** beschreibst du, was du wissen musst,
   z. B. „Kanal X friert seit 18:00 bei mehreren Kunden ein – ist die Quelle
   ausgefallen?“.
2. **Unterhaltung mit dem Kunden teilen (nur lesend)** ist bei Kundentickets
   vorgewählt. Das Konto über dir sieht dann die öffentlichen Antworten, aber
   keine internen Notizen.
3. Priorität wählen und **Eskalieren**.

Das Panel legt dafür ein neues Ticket beim Konto über dir an. Dein Ticket
steht so lange auf **Eskaliert**. Ist die Eskalation gelöst, steht im Verlauf
„Die Eskalation wurde gelöst“, und dein Ticket ist wieder **Offen**. Dem Kunden
antwortest du weiter selbst; er sieht die Eskalation nicht.

Das Team hat kein Konto über sich und kann nicht eskalieren.

### 4.4 Lösen, schließen, wieder öffnen

- **Lösen** (Bearbeiter) bzw. **Schließen** (Anfragender) beendet das Ticket.
- **Wieder öffnen** holt ein gelöstes oder geschlossenes Ticket zurück.
- Ist ein Ticket gelöst oder geschlossen, kann der Anfragende die Antwort mit 1
  bis 5 Sternen bewerten. Bei 1 oder 2 Sternen bekommt der Bearbeiter eine
  Nachricht.

Der **Verlauf** unten im Ticket zeigt jede Änderung, auch automatische, z. B.
„Regel angewendet: {name}“ oder „SLA verfehlt“. Konnte eine E-Mail nicht
gesendet werden, steht dort in einem Satz warum, z. B. „Der Mailserver ist nicht
erreichbar.“

### Beispiel: „Muster Kino HD“ hängt

1. `muster-kunde` eröffnet im Kundenbereich ein Ticket in der Kategorie
   „Channel not working“ mit dem Kanal „Muster Kino HD“. Es landet im
   **Posteingang** von „Muster Media“.
2. „Muster Media“ sieht in der Line-Karte: Die Line ist aktiv, der Kanal steht
   auf **fehlerhaft**. Das kann der Reseller nicht selbst beheben.
3. **An Betreiber eskalieren**, Unterhaltung teilen, **Eskalieren**. Im
   Posteingang des Teams erscheint eine **Eskalation**.
4. Das Team stellt die Quelle des Kanals um und antwortet „Quelle getauscht,
   bitte noch einmal testen“, Status **Gelöst**.
5. Bei „Muster Media“ ist das Ticket wieder **Offen**. Der Reseller
   schreibt dem Kunden und setzt **Status nach dem Senden** auf **Gelöst**.

---

## 5. Textbausteine

„Fertige Antworten. Platzhalter werden beim Einfügen ausgefüllt.“

**Neuer Textbaustein** öffnet ein Formular mit **Titel** (höchstens 100
Zeichen), Kategorie und **Text**. Diese Platzhalter füllt das Panel beim
Einfügen aus:

| Platzhalter | Wird zu |
|---|---|
| `{customer_name}` | Name des Kunden |
| `{line_username}` | Benutzername der Line |
| `{expiry_date}` | Ablaufdatum der Line |
| `{package}` | Paket der Line |
| `{ticket}` | Ticketnummer, z. B. `#42` |

Die Textbausteine des Teams gelten für das ganze Team. Jedes Reseller-Konto hat
eigene und kann die des Teams mitbenutzen (Kennzeichen „vom Betreiber“), aber
nicht ändern.

> **Achtung:** Sendet eine Regel einen Textbaustein (Abschnitt 6), füllt sie nur
> `{customer_name}`, `{line_username}` und `{ticket}` aus. `{expiry_date}` und
> `{package}` kommen dann unverändert beim Kunden an. Nutze sie nur in
> Textbausteinen, die du von Hand einfügst.

---

## 6. Regeln

„Regeln erledigen Routinearbeit: Prioritäten setzen, taggen, antworten oder
dich erinnern, wenn ein Ticket eingeht oder zu lange wartet.“

Eine Regel hat drei Teile:

**Wenn**

| Auslöser | Wann |
|---|---|
| **Ein Ticket wird erstellt** | sofort |
| **Der Anfragende antwortet** | bei jeder Antwort des Anfragenden |
| **Ein Ticket bleibt unbeantwortet** | Das Ticket ist offen, der Anfragende hat zuletzt geschrieben, und **Nach** … Minuten kam keine Antwort. |
| **Der Anfragende antwortet nicht** | Das Ticket wartet **Nach** … Minuten noch auf den Anfragenden. |
| **Ein Ticket wird gelöst** | beim Lösen |

Bei den beiden Zeit-Auslösern sind mindestens 5 Minuten möglich, Vorgabe 60.
Das Panel prüft sie jede Minute.

**Nur wenn alle Bedingungen zutreffen**: Typ, Kategorie, Priorität, Kanal
(**Web** oder **E-Mail**) und **Betreff oder Text enthält**.

**Dann**: bis zu 10 Aktionen aus **Priorität setzen**, **Kategorie setzen**,
**Tag hinzufügen**, **Zuweisen an** (nur Team), **Status setzen**,
**Textbaustein senden**, **Interne Notiz hinzufügen** und **Mich
benachrichtigen**.

Gut zu wissen:

- Jede Regel läuft pro Ticket und Auslöser nur einmal. Regeln lösen keine
  anderen Regeln aus.
- Regeln des Teams gelten nur für Tickets, die das Team beantwortet; Regeln
  eines Resellers nur für seine.
- **Textbaustein senden** schickt die Antwort als „Automatische Nachricht“ und
  stellt das Ticket auf **Wartet auf Antwort**. Sie zählt als erste Antwort für
  die SLA.
- **Mich benachrichtigen** schickt dem Team eine Nachricht über die
  Benachrichtigungskanäle, einem Reseller eine E-Mail.
- In der Liste steht bei jeder Regel, wie oft sie angewendet wurde („{n}×
  angewendet“).

### Beispiel

Tickets, in denen „buffer“ vorkommt, sollen sofort hohe Priorität und den Link
zum Hilfe-Artikel bekommen:

1. **Neue Regel**, Name „Buffering“.
2. **Wenn**: **Ein Ticket wird erstellt**.
3. **Betreff oder Text enthält**: `buffer`.
4. **Dann**: **Priorität setzen** → **Hoch**, **Aktion hinzufügen** →
   **Textbaustein senden** → dein Baustein mit dem Link aus der
   Wissensdatenbank.

---

## 7. Einstellungen

Den Tab **Einstellungen** sehen nur Inhaber und Admins.

### 7.1 Kategorien

„Was Kunden und Reseller beim Eröffnen eines Tickets wählen. Felder können je
Kategorie Pflicht sein.“

| Feld | Bedeutung |
|---|---|
| **Name (Englisch)** | Der Name der Kategorie. Er wird in allen Sprachen gezeigt, außer Türkisch. |
| **Name (Türkisch)** | Der Name für türkische Kunden |
| **Kurzbeschreibung** | Höchstens 300 Zeichen |
| **Für** | **Alle**, **Nur Kunden** oder **Nur Reseller** |
| **Priorität** | Die Priorität, mit der neue Tickets dieser Kategorie starten |
| **Reihenfolge** | Position in der Auswahl |
| **Kanal erforderlich**, **Gerät erforderlich** | Ohne Kanal bzw. Gerät lässt sich das Ticket nicht senden. |
| **aktiv** | Ausgeschaltete Kategorien stehen nicht mehr zur Auswahl. |

Vorbereitet sind acht Kategorien, z. B. „Channel not working“ (Hoch, mit Kanal
und Gerät), „Cannot log in“ und „Credits & billing“ (nur Reseller). Löschst du
eine Kategorie, behalten die Tickets ihren Text und verlieren nur die
Kategorie.

### 7.2 Reaktionszeiten (SLA)

„Legt fest, wie schnell ein Ticket seine erste Antwort und seine Lösung
erhalten muss.“

Eine Richtlinie hat einen Namen, gilt für einen Typ, eine Priorität und/oder
eine Kategorie und legt **Erste Antwort innerhalb** und **Lösung innerhalb** in
Minuten fest. Mit **Nur Supportzeiten zählen** zählen Nächte und Wochenenden
nicht. Vorbereitet sind:

| Priorität | Erste Antwort | Lösung | Zählt |
|---|---|---|---|
| Dringend | 30 Min. | 4 Std. | rund um die Uhr |
| Hoch | 2 Std. | 24 Std. | rund um die Uhr |
| Normal | 8 Std. | 2 Tage | Supportzeiten |
| Niedrig | 24 Std. | 5 Tage | Supportzeiten |

Passen mehrere Richtlinien, gilt die genaueste: Eine passende Kategorie wiegt
am meisten, Typ und Priorität zählen gleich viel. Bei Gleichstand gewinnt die
Richtlinie, die weiter oben steht.

Die Zeit läuft ab dem Eröffnen. Während ein Ticket auf **Wartet auf Antwort**
steht, ist die Lösungszeit pausiert; die Frist für die erste Antwort läuft
weiter. Wird eine Frist überschritten, steht das im Verlauf, und der Bearbeiter
bekommt eine Nachricht.

> **Achtung:** Änderst du Priorität oder Kategorie eines Tickets, rechnet das
> Panel die Fristen neu ab dem Eröffnen. Pausen davor zählen dann nicht mehr.

### 7.3 Supportzeiten

„Für Richtlinien, die nur Supportzeiten zählen“. Mit **Supportzeiten
verwenden** legst du pro Tag **Geöffnet** von … bis … fest, Vorgabe Montag bis
Freitag 09:00–18:00. Es gilt die Zeitzone des Panels. Ist der Schalter aus,
zählt jede Stunde, auch nachts.

### 7.4 Regeln (Zahlen)

| Feld | Vorgabe | Bereich | Bedeutung |
|---|---|---|---|
| **Gelöste schließen nach** | 3 Tagen | 0–60 (0 = nie) | Gelöste Tickets werden danach **Geschlossen**. Das Panel prüft alle 15 Minuten. |
| **Per Antwort wieder öffnen innerhalb** | 14 Tagen | 0–365 | So lange öffnet eine Antwort des Anfragenden ein geschlossenes Ticket wieder. Danach muss er ein neues eröffnen. |
| **Kundentickets pro Line** | 5 pro 24 Stunden | 1–100 | Schutz vor Spam |
| **Größter Anhang** | 5 MB | 1–20 | pro Datei |

Ändern kann diese Zahlen nur der Inhaber.

---

## 8. Antworten per E-Mail

Jede Antwort im Ticket schickt das Panel auch per E-Mail. Ob die Gegenseite
einfach auf diese E-Mail antworten kann, hängt vom E-Mail-Versand ab
(**Einstellungen › E-Mail**):

- Du richtest unter **Einstellungen › E-Mail ›
  Eingehende E-Mails** ein Support-Postfach ein: **Antworten aus dem Postfach
  lesen**, **Adresse**, **IMAP-Server**, **Port** (Vorgabe 993),
  **Verschlüsselung**, **Ordner**, **Benutzer** und **Passwort**. Mit
  **Testen** prüfst du die Verbindung. Speichern kann nur der Inhaber.
  Nur er sieht auch wörtlich, was der Mailserver geantwortet hat; andere
  Team-Konten lesen den Grund in einem Satz.
- Ohne Postfach steht in der E-Mail, dass der Empfänger über den Link antworten
  soll.

Das Panel liest das Postfach jede Minute, höchstens 50 neue E-Mails pro Runde,
und markiert jede gelesene E-Mail als gelesen. Nimm deshalb eine eigene Adresse
wie `support@deine-domain` und nicht deine persönliche. Stoppt das Panel beim
Lesen oder antwortet seine Datenbank nicht, bleibt die E-Mail ungelesen und
kommt in der nächsten Runde.

Welche E-Mail zu welchem Ticket gehört, erkennt das Panel an einem Kennzeichen
im Betreff (z. B. `[#42-…]`) oder mit **Plus-Adressen** an der Adresse
(`support+t42-…@`). Zitierter Text unter der Zeile „##- Bitte oberhalb dieser
Zeile antworten -##“ wird abgeschnitten, Anhänge bleiben.

Angenommen werden nur E-Mails vom Anfragenden und vom Bearbeiter. Alles andere
landet als „E-Mail von {from} abgelehnt (nicht am Ticket beteiligt)“ im
Verlauf.

---

## 9. Statusseite und Störungen

### 9.1 Störungen

„Bekannte Probleme, die viele Kunden betreffen. Neue Tickets zu diesen Kanälen
werden automatisch verknüpft, und Kunden sehen einen Hinweis, bevor sie
schreiben.“

Mit **Neue Störung** legst du eine an:

| Feld | Bedeutung |
|---|---|
| **Titel** | z. B. „Sportkanäle buffern“ |
| **Schweregrad** | **Klein (hellgrün)**, **Störung (gelb)** oder **Kritisch (rot)**, so erscheint sie auf der Statusseite |
| **Nachricht an Kunden** | Was bekannt ist und wann es behoben wird. Kunden sehen sie in ihrem Supportbereich. |
| **Betroffene Kanäle** | Leer bedeutet: der ganze Dienst. |
| **Nachricht bei Behebung** | geht an jedes offene verknüpfte Ticket; leer = Standardtext |
| **Automatisch beheben** | „Sobald alle betroffenen Kanäle wieder normal laufen (Prüfung alle 5 Minuten).“ Nur mit Kanälen. |
| **Verknüpfte Tickets beantworten** | Kunden bekommen die Nachricht per E-Mail, sobald die Störung behoben ist. |

Was passiert:

- Neue **Kundentickets** zu einem betroffenen Kanal verknüpft das Panel mit der
  Störung („Teil einer bekannten Störung“). Eine Störung ohne Kanäle gilt für
  alle Kundentickets.
- **Als behoben markieren** löst alle offenen verknüpften Tickets. Mit
  **Verknüpfte Tickets beantworten** bekommen sie vorher die Nachricht bei
  Behebung.
- Melden 3 oder mehr Kunden denselben Kanal innerhalb einer Stunde und es gibt
  noch keine Störung dafür, fragt dich das Panel per Benachrichtigung, ob du
  eine eröffnen willst.
- Fällt eine Komponente der Statusseite lange genug aus – ein Stream-Server,
  die Live-Kanäle, das Panel selbst (standardmäßig 10 Minuten und drei
  Prüfungen) –, eröffnet das Panel selbst eine Störung mit dem Kennzeichen
  **automatisch**: „Europa 1: Ausfall“ (**Kritisch**) oder „…: teilweise
  gestört“ (**Störung**). Sie schließt sich nach zwei erfolgreichen Prüfungen.
  Kapitel [Statusseite & Wartung](./statusseite.md).
- Haben Kanäle 3 Minuten lang ein Standbild oder keinen Ton, eröffnet das Panel
  eine **automatische** Störung (**Klein**), die diese Kanäle nennt. Die Liste
  folgt den Kanälen; die Störung schließt sich, wenn keiner mehr betroffen ist.

Reseller sehen die Störungen des Teams nur. Ihre Kunden sehen sie im
Supportbereich, wenn ihre Lines betroffen sind.

Diese Störungen sind etwas anderes als die **Vorfälle** unter **Überwachung**
(Kapitel [Vorfälle & Restream](./vorfaelle-und-restream.md)): Vorfälle sind für
dein Team, Störungen für deine Kunden.

### 9.2 Die öffentliche Statusseite

Unter **Einstellungen › Öffentliche Statusseite** schaltest du die
**Öffentliche Statusseite** ein oder aus (Vorgabe: an). Sie liegt unter
`/status` deines Panels und braucht keine Anmeldung: der Zustand jeder
Komponente mit 90 Tagen Balken, vorab angekündigte Wartungen, die offenen
Störungen mit deinen öffentlichen Updates und die in den letzten 30 Tagen
behobenen. Kapitel [Statusseite & Wartung](./statusseite.md).

Der Button **Problem melden** auf der Statusseite öffnet ein neues Kundenticket.

---

## 10. Wissensdatenbank

„Artikel und Geräte-Anleitungen für das Hilfe-Center. Kunden sehen Vorschläge,
während sie ein Ticket schreiben.“

**Neuer Artikel** öffnet den Editor:

- **Typ**: **Artikel** oder **Geräte-Anleitung**.
- Kategorie, **Für** (alle, nur Kunden, nur Reseller) und **Reihenfolge**.
- **Titel** und **Text** in Markdown (`# Überschrift`, `- Liste`, `**fett**`,
  Links). Mit **Vorschau** siehst du das Ergebnis.
- In Geräte-Anleitungen setzt das Panel `{server}`, `{portal}` und `{username}`
  mit den Daten des jeweiligen Kunden ein.
- Neben der Hauptsprache gibt es eine türkische Fassung. Alle anderen Sprachen
  sehen die Hauptfassung.
- **Veröffentlicht**: Erst dann sehen Kunden und Reseller den Artikel.

Kunden finden die Artikel im Kundenbereich im **Hilfe-Center**. Schreiben sie ein
Ticket, schlägt das Panel passende Artikel nach Betreff und Kategorie vor
(„Diese Artikel könnten helfen“). Jede Karte zeigt, wie oft der Artikel gelesen
und wie er bewertet wurde. Vorbereitet sind sechs Anleitungen, z. B. für
gängige Player-Apps, MAG-Boxen und gegen Buffering.

---

## 11. Statistik

Der Tab **Statistik** zeigt für 7, 30 oder 90 Tage: **Neu** (mit „{n}
gelöst“), **Ungelöst**, **Erste Antwort** und **Bis zur Lösung** (je als
Median), **Eskaliert** und **Antworten per E-Mail**. Dazu kommen Diagramme
**Neu und gelöst pro Tag**, **Nach Kategorie**, **Nach Priorität**, **Am
häufigsten gemeldete Kanäle** und **Pro Konto**.

Unter **Servicequalität** stehen **Erste Antwort rechtzeitig**, **Rechtzeitig
gelöst**, **Jetzt überfällig** (mit **Anzeigen** zur Liste), **Zufriedenheit**
aus den Bewertungen, die **Störungen** im Zeitraum und die **Neueste
Bewertungen**.

Das Team sieht alle Tickets des Panels, ein Reseller die Tickets, die er und
die Konten unter ihm beantworten.

---

## 12. Problemmeldungen

„Von Resellern und Lines gemeldete Probleme. Gleiche Probleme werden
gruppiert.“

### 12.1 Wie Meldungen entstehen

- **Aus der App**: Apps, die mit der Line angemeldet sind, können einen Kanal,
  Film, eine Serie oder Folge direkt melden.
- **Aus dem Panel**: Reseller und das Team klicken **Problem melden**, wählen
  unter **Betrifft** Kanal, Film, Serie, Folge oder Sonstiges, unter **Problem**
  den Grund und tragen den Namen ein. **Details (optional)** nimmt bis zu 1000
  Zeichen. **Meldung senden** schickt sie ab.

Die Gründe sind **Spielt nicht ab**, **Puffert / ruckelt**, **Falscher Ton /
falsche Sprache**, **Schlechte Qualität**, **Falsches TV-Programm**, **Falscher
Inhalt**, **Folge fehlt** und **Sonstiges**. Jede Meldung schickt dem Team eine
Benachrichtigung. Pro Meldendem gehen höchstens 30 Meldungen in 24 Stunden.

Der Kundenbereich im Browser hat kein Meldeformular. Dort führt „Problem
melden“ zu einem Ticket.

### 12.2 Meldungen bearbeiten

Oben filterst du nach **Offen** (Vorgabe für das Team), **In Bearbeitung**,
**Gelöst**, **Abgelehnt** und **Alle**. Jede Zeile zeigt Ziel, Grund, wer
gemeldet hat und die Nachricht. „{n}× gemeldet“ zeigt, wie viele offene
Meldungen es zum selben Ziel gibt.

Ein Klick öffnet den Dialog:

1. **Status**: **In Bearbeitung**, **Gelöst** oder **Abgelehnt**.
2. **Antwort (optional)**, höchstens 500 Zeichen.
3. **Auf alle {n} identischen Meldungen anwenden**, wenn du alle gleichen
   Meldungen auf einmal erledigen willst.

Reseller sehen nur ihre eigenen Meldungen und deren Antwort. Ändern kann den
Status nur das Team.

> **Achtung:** Als „identisch“ zählen derzeit alle offenen Meldungen mit
> demselben Ziel. Bei Meldungen aus dem Panel ist das jede Meldung derselben
> Art, also z. B. alle Meldungen zu **Kanal**, egal welcher Kanal und welcher
> Grund. Prüf die Zahl, bevor du **Auf alle … anwenden** einschaltest.

---

## 13. Wer darf was?

| Aktion | Inhaber, Admin | Mitarbeiter | Betrachter | Reseller |
|---|---|---|---|---|
| Tickets lesen und beantworten | ✓ | Bereich **Support** | nur lesen | eigene und die ihrer Kunden |
| Textbausteine, Regeln | ✓ | Bereich **Support**, schreiben | nur lesen | eigene |
| Kategorien, Reaktionszeiten, Supportzeiten | ✓ | – (Tab nicht sichtbar) | – | – |
| Zahlen unter **Regeln** (Abschnitt 7.4), Postfach speichern | nur Inhaber | – | – | – |
| Störungen, Wissensdatenbank bearbeiten | ✓ | Bereich **Support**, schreiben | nur lesen | nur lesen |
| Problemmeldungen senden | ✓ | Bereich **Support**, schreiben | – | ✓ |
| Problemmeldungen bearbeiten | ✓ | Bereich **Support**, schreiben | nur lesen | – |

---

## 14. Häufige Fragen

**Warum sehe ich das Ticket eines Kunden, kann aber nicht antworten?**
Die Line gehört einem Reseller. Kundentickets bleiben beim Besitzer der Line;
das Team liest sie unter **Alle Tickets** nur mit. Braucht der Reseller Hilfe,
eskaliert er an das Konto über sich.

**Sieht der Kunde, dass ich eskaliert habe?**
Nein. Er sieht weiter nur dich bzw. deinen Markennamen.

**Ein Kunde hat sein Passwort ins Ticket geschrieben.**
Das Panel ersetzt es automatisch und zeigt „Zugangsdaten entfernt“.

**Ein Ticket hat sich von selbst geschlossen.**
Gelöste Tickets schließen sich nach der Zahl bei **Gelöste schließen nach**
(Vorgabe 3 Tage). Antwortet der Kunde innerhalb der Frist bei **Per Antwort
wieder öffnen innerhalb**, ist es wieder offen.

**Kunden antworten per E-Mail, aber nichts kommt im Ticket an.**
Mit eigenem Mailserver brauchst du ein Support-Postfach unter **Einstellungen ›
E-Mail › Eingehende E-Mails**. Prüf außerdem, ob die E-Mail vom Anfragenden
selbst kommt; fremde Absender lehnt das Panel ab.

**Was ist der Unterschied zwischen Problemmeldung und Ticket?**
Eine Problemmeldung ist ein kurzer Hinweis ohne Unterhaltung, gesammelt pro
Kanal oder Titel. Ein Ticket ist ein Gespräch mit Antworten, Eskalation und
Fristen.
