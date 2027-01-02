---
description: "Das Reseller-Panel von IPTV OS aus Sicht eines Resellers: Credits kaufen und verkaufen, Lines anlegen, die Konten unter dir mit ihren Berechtigungen und Preisen und Tickets betreuen."
---

# Das Reseller-Panel

Dieses Kapitel ist für **Reseller**, auf jeder Ebene des Baums. Es zeigt das
Reseller-Panel so, wie du es als Reseller siehst – mit einem durchgehenden
Beispiel: Du bist der Reseller `kanalwerk`, kaufst Credits beim Konto über dir,
`muster-media`, verkaufst Lines und gibst deinem Sub-Reseller `kanalwerk-ost`
Credits.

Bist du Betreiber und willst Reseller anlegen und verwalten, lies das Kapitel
[Reseller und Credits](./reseller-und-credits.md).

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **Credits** | Dein Guthaben. Damit bezahlst du neue Lines und Verlängerungen. |
| **Paket** | Die Vorlage für eine Line: Laufzeit, Verbindungen und Kanäle. Pakete legt der Betreiber an. |
| **Preis** | Was dich eine Line eines Pakets in Credits kostet. Das Konto über dir legt ihn fest; ohne Preis zahlst du die Credits des Pakets. |
| **Gruppe** | Deine Reseller-Gruppe, z. B. **Reseller**. Sie gibt deine Berechtigungen: ob du Sub-Reseller anlegen darfst und in welchen Gruppen, welche Pakete du verkaufst, Testlines, eigene Marke, API-Schlüssel, Lines löschen. |
| **Line** | Der Zugang eines Kunden. |
| **Übergeordnetes Konto** | Das Konto direkt über dir; auf der obersten Ebene der Betreiber. Von dort bekommst du Credits und Preise, dorthin eskalierst du Tickets. |
| **Konten unter dir** | Deine Sub-Reseller und deren Sub-Reseller, in beliebiger Tiefe. Du siehst alle; verwalten kannst du die direkt unter dir. |

Die Kurzform:

> **Credits und Preise kommen von oben, Lines gehen an deine Kunden, Credits
> und Preise gibst du nach unten weiter.**

---

## 2. Anmelden

Das Reseller-Panel hat eine eigene Adresse, z. B.
`https://panel.example.com/<code>/login`. Den genauen Link bekommst du von
deinem Anbieter. Du meldest dich mit **Benutzername oder E-Mail** und Passwort
an, wahlweise **Mit Passkey anmelden**. **Passwort vergessen?** schickt dir
einen Link per E-Mail.

- Mit einem Reseller-Konto kannst du dich nur im Reseller-Panel anmelden, nicht
  im Admin-Panel des Betreibers. Im falschen Panel heißt es wie bei einem
  falschen Passwort: „Ungültiger Benutzername oder ungültiges Passwort.“
- Hast du noch kein Konto und der Betreiber erlaubt es, kannst du dich über
  **Als Reseller registrieren** selbst anmelden. Du wirst dann Reseller der
  obersten Ebene beim Betreiber, in der Gruppe, die er für neue Registrierungen
  gewählt hat.

- Verlangt deine Gruppe den zweiten Faktor, siehst du nach der Anmeldung
  **Zweiten Faktor einrichten**: „Dein Konto braucht einen zweiten Schritt bei
  der Anmeldung, bevor du das Panel nutzen kannst: eine Authenticator-App oder
  einen Passkey.“ Wähle **2FA aktivieren** oder **Passkeys**, bewahre die
  Wiederherstellungscodes auf, und das Panel öffnet sich. Bis dahin geht nichts
  anderes. API-Schlüssel, die du schon hast, funktionieren weiter. Kommst du
  aus deinem Abrechnungssystem (**Im Panel öffnen**), sagt die Seite „Diese
  Anmeldung kam aus deinem Abrechnungssystem und kann ihn nicht einrichten.“:
  Melde dich ab, melde dich hier mit Benutzername und Passwort an, richte ihn
  ein, und das Abrechnungssystem öffnet das Panel wie zuvor. Solange deine
  Gruppe ihn verlangt, kannst du deinen letzten zweiten Schritt nicht
  entfernen.

Oben rechts siehst du immer dein Guthaben (**Credits**); ein Klick öffnet
**Mein Konto**.

Über den Seiten kann ein **Hinweis** deines Anbieters stehen. **Ausblenden**
blendet ihn für dich aus, wenn dein Anbieter das erlaubt; ein geänderter Text
wird wieder angezeigt. Während einer Wartung kann dein Anbieter das Panel nur
zum Lesen offen lassen: „Während dieser Wartung kannst du alles ansehen,
Änderungen sind aber nicht möglich.“ Jede Änderung, auch mit einem
API-Schlüssel, wird dann abgelehnt: „Es läuft eine Wartung: Im Moment kann
nichts geändert werden. Bitte versuchen Sie es später noch einmal.“

---

## 3. Das Menü

Welche Punkte du siehst, hängt von deinen Berechtigungen ab:

| Menüpunkt | Wer ihn sieht |
|---|---|
| **Dashboard** | alle |
| **Lines** | alle |
| **Sub-Reseller** | mit der Berechtigung **Sub-Reseller anlegen** |
| **Credits kaufen** | alle |
| **Bestellungen** | alle (die Bestellungen deiner Verkäufe; manuelle Zahlungen bestätigst du hier) |
| **Credits verkaufen** | mit **Sub-Reseller anlegen** (Credit-Pakete für die Konten unter dir und deine Shops) |
| **Verkauf & Zahlung** | ohne **Sub-Reseller anlegen** (Zahlungseinrichtung nur für deine Shops) |
| **Shops** (BETA) | alle |
| **Reseller-Berichte** | alle |
| **Live-Verbindungen** | alle |
| **Tickets** | alle |
| **Anfragen** | alle |
| **Problemmeldungen** | alle |
| **Erinnerung an die Verlängerung** | mit der Berechtigung **Eigene Erinnerung an die Verlängerung** (dein Text und deine Adresse in der Erinnerung, die deine Lines vor ihrem Ende auf dem Bildschirm sehen; ohne deine Adresse sehen sie keine, außer der Betreiber zeigt seine; ob und wann sie gezeigt wird, legt der Betreiber fest) |
| **Mein Konto** (unten im Menü: dein Name) | alle |

---

## 4. Das Dashboard

Oben steht „Willkommen zurück, kanalwerk“ und der Button **Neue Line**.
Darunter vier Kacheln:

| Kachel | Inhalt |
|---|---|
| **Credits** | Dein Guthaben. Mit Credits werden neue Lines und Verlängerungen bezahlt. |
| **Aktive Lines** | Laufende Lines, darunter gesamt, abgelaufen und Testlines. |
| **Zuschauer jetzt** | Wie viele deiner Kunden gerade schauen. |
| **Sub-Reseller** bzw. **Läuft in 7 Tagen ab** | Darfst du Sub-Reseller anlegen: die Zahl der Konten unter dir, ein Klick öffnet die Liste. Sonst: Lines, die in den nächsten 7 Tagen ablaufen. |

Darunter die Karte **Läuft in 7 Tagen ab** („Verlängere diese Lines, bevor
deine Kunden den Zugang verlieren.“) und **Letzte Verbindungen**. **Verlängern**
in einer Zeile öffnet die Verlängerung dieser Line, **Alle anzeigen** die Liste
**Zur Verlängerung** unter **Lines**. Dort kannst du auch viele Lines auf einmal
verlängern. Die tägliche Erinnerung per E-Mail führt zur selben Liste.

Hast du einen Unlimited-Plan (Abschnitt 10) und die Gebühr ist nicht bezahlt,
zeigt das Dashboard einen Hinweis: „Dein Plan ist nicht bezahlt“ oder „Deine
Lines sind gestoppt“. Ist der Plan eines Kontos über dir nicht bezahlt, heißt
es „Der Plan deines Anbieters ist nicht bezahlt“ bzw. „Deine Lines sind
pausiert“.

---

## 5. Das Beispiel: von Credits zur ersten Line

### Schritt 1 – Credits kaufen

1. **Credits kaufen**. Du kaufst immer beim Konto direkt über dir, hier bei
   `muster-media`. Reseller der obersten Ebene kaufen beim Betreiber.
2. Bietet dein Anbieter mehrere an, wählst du unter **Zahlung**: **11Pay**
   oder **Manuell / Überweisung**.
3. Hast du einen Gutschein, gib ihn unter **Code** ein und klicke **Einlösen**.
4. Wähle ein Credit-Paket, z. B. `100 Credits`, und klicke **Mit 11Pay
   bezahlen** bzw. **Bestellen (per Überweisung zahlen)**.
5. Unter **Meine Bestellungen** siehst du den Stand. Bei Überweisung steht dort
   „Wartet auf deine Zahlung (Verwendungszweck …)“ mit den Zahlungsdaten.

Nach der Zahlung (bei Überweisung: sobald dein Anbieter sie bestätigt) sind die
Credits in deinem Guthaben.

Steht dort „Credit-Kauf ist nicht freigeschaltet“, verkauft dein Anbieter keine
Credits über das Panel. Du bekommst sie dann direkt von ihm, z. B. nach
Überweisung, und er bucht sie dir gut.

### Schritt 2 – Eine Line erstellen

1. **Lines › Neue Line**.
2. **Paket**: Pflicht. Die Liste zeigt die Pakete, die du verkaufen darfst, mit
   Laufzeit, Verbindungen und deinem Preis, z. B. „Deutschland · 1 Monat — 30 Tage · 2 Verb. · 1 Credits“.
   Laufzeit, Verbindungen und Geräte kommen aus dem Paket; du kannst sie nicht
   ändern.
3. **Bouquets**: die Bouquets des Pakets, alle angehakt. Entferne einen Haken,
   um ein Bouquet bei dieser Line wegzulassen (z. B. Erwachsenenkanäle);
   mindestens eines bleibt angehakt („Lass mindestens ein Bouquet des Pakets
   angehakt.“). Bouquets außerhalb des Pakets lassen sich nicht hinzufügen. Hat
   das Paket keine, steht dort „Dieses Paket hat keine Bouquets: Die Line sieht
   alle Kanäle, Filme und Serien.“
4. **Konto**: Benutzername und Passwort des Kunden, optional Notizen.
5. **Abonnement**: Status (**Aktiv** / **Deaktiviert**) und **Sprache**.
6. Optional **Inhalte für Erwachsene** und **Zugriff einschränken** (IPs,
   Länder, Apps, **ISP-Sperre**).
7. Unten steht **Kosten**: „1 Credits · Guthaben danach: 99“. Klicke
   **Erstellen**.

Reicht dein Guthaben nicht, lässt sich die Line nicht speichern („Nicht
genügend Credits.“). Ist das Paket kostenlos, heißt es „Dieses Paket ist
kostenlos – es werden keine Credits abgebucht.“ Siehst du kein Paket, bitte
das Konto über dir, dir eines zu erlauben (Berechtigung **Pakete**).

Unter **Bearbeiten** kannst du die Bouquets des Pakets der Line genauso abhaken
und wieder anhaken. Eine Verlängerung mit demselben Paket behält deine Auswahl;
ein Bouquet, das dein Anbieter dem Paket später hinzufügt, bekommt die Line
dazu, eines, das er entfernt, verliert sie.

Zwei Berechtigungen können dieses Formular einschränken. Ohne
**Line-Passwörter sehen** steht am Passwortfeld „Wird nach dem Speichern einmal
angezeigt; dein Konto kann es später nicht lesen.“, und nach dem Speichern
siehst du es ein Mal („Kopiere das Passwort jetzt. Es wird nicht noch einmal
angezeigt.“); **Zugriff** zeigt dann **Passwort verborgen** und nur Server und
Benutzername, und **Als Kunde ansehen** öffnet den Kundenbereich ohne das
Passwort und die Links, die es enthalten. Um eine Line erneut weiterzugeben,
lege unter **Bearbeiten** ein neues Passwort fest. Ohne **Line-Einschränkungen ändern** steht in der Karte
**Zugriff einschränken** „Dein Konto kann die Einschränkungen einer Line nicht
ändern. Die gesetzten bleiben, wie sie sind.“

Den Zugang gibst du über **Zugriff** in der Zeile weiter (Playlist-Link,
Xtream-Codes-Login, QR-Code). Die Links beginnen mit deiner DNS bzw. der deines
Anbieters (Abschnitt 9). Alles Weitere zu Lines steht im Kapitel
[Lines](./lines.md), Abschnitt „Was Reseller anders sehen“.

### Schritt 3 – Verlängern, Testlines, Löschen

- **Verlängern**: wähle ein Paket. Es kostet wieder deinen Preis; ein größeres
  Paket als das der Line kostet zusätzlich die Differenz für die Restzeit. Die
  Summe siehst du, bevor du bestätigst.
  Testpakete gehen zum Verlängern nicht.
- **Paket wechseln…**: ein anderes Paket, ohne zu verlängern. Ein größeres kostet
  die Differenz für die Restzeit, ein kleineres ist kostenlos, ohne Erstattung.
- **Testline**: eine Line aus einem Testpaket. Die Karte zeigt **Testlines
  heute** und **Laufende Testlines** mit deinen Grenzen. Wie viele du darfst,
  kommt aus deinen Berechtigungen (**Testlines pro Tag**, **Höchstens laufende
  Testlines**), die das Konto über dir oder der Betreiber festlegt. Eine
  Testline, die du löschst oder mit einem normalen Paket verlängerst, zählt für
  den Tag, an dem du sie erstellt hast, weiter mit. Deine Gruppe kann auch ein
  Mindestguthaben verlangen: „Testlines brauchen ein Guthaben von mindestens
  {n} Credits. Lade zuerst Credits auf.“
- **Neue MAG-Line**: für MAG-Set-Top-Boxen, ebenfalls aus einem Paket.
- **Löschen**: Löschst du eine Line kurz nach dem Erstellen oder Verlängern,
  bekommst du die Credits zurück. Der Dialog sagt, wie viele, z. B. „1 Credits
  gehen zurück auf das Konto (vor weniger als 30 Minuten berechnet).“ Später
  gibt es nichts zurück. Löschen kannst du nur mit der Berechtigung **Lines
  löschen**.

In der Liste siehst du deine eigenen Lines **und** die aller Konten unter dir.
Markierst du mehrere, kannst du sie gemeinsam **Aktivieren**, **Deaktivieren**,
**Verlängern**, für **18+** freigeben oder **Löschen**. Eine einzelne Line
deaktivierst oder aktivierst du in ihrem Menü **Aktionen**.

### Schritt 4 – Einen Sub-Reseller anlegen, seine Preise festlegen und ihm Credits geben

Nur mit der Berechtigung **Sub-Reseller anlegen**:

1. **Sub-Reseller › Neuer Sub-Reseller**.
2. **Gruppe**: eine der Gruppen, in denen du Sub-Reseller anlegen darfst
   (Berechtigung **Gruppen der Sub-Reseller**), hier **Subreseller**. Gibt es
   nur eine, ist sie vorgewählt. Gibt es keine: „Es gibt keine Gruppe, in der
   du Konten anlegen darfst.“
3. **Benutzername**: `kanalwerk-ost`. Das Konto kann ihn später unter
   **Mein Konto** ändern.
4. **Zugriff**: **Einladung senden** (E-Mail mit Link, 72 h gültig) oder
   **Passwort jetzt festlegen** (mindestens 10 Zeichen).
5. **E-Mail**, optional **Firma** und **Notizen** (das Konto sieht sie nicht).
6. **Einladung senden** bzw. **Erstellen**.

Legt deine Gruppe eine **Gebühr für einen Sub-Reseller** fest, sagt das
Formular es, bevor du das Konto anlegst: „Dieses Konto anzulegen kostet einmalig
{n} Credits. Guthaben danach: {after}.“ Die Gebühr wird zusammen mit dem Konto
gebucht (**Sub-Reseller angelegt** in deinem Credit-Verlauf); reichen die
Credits nicht, wird kein Konto angelegt.

Das neue Konto steht immer direkt unter dir. Öffne dann in seiner Zeile
**Aktionen › Berechtigungen & Preise**:

- **Gruppe**: Du kannst es in eine andere deiner Sub-Reseller-Gruppen
  verschieben.
- **Berechtigungen**: Jede Zeile zeigt den Wert der Gruppe und was das Konto am
  Ende hat (**Wirksam**). **Eigener Wert** setzt einen Wert nur für dieses
  Konto, z. B. **Testlines pro Tag** `2`. Das Konto bekommt nie mehr, als du
  hast: Gibst du ihm mehr, zeigt die Zeile **Begrenzt durch kanalwerk**.
  „Zweiter Faktor, Credits für Testlines und die Gebühr für einen Sub-Reseller
  lassen sich hier höher setzen als in der Gruppe. Niedriger setzt sie nur das
  Team des Panels.“
- **Preise**: für jedes Paket, das du verkaufen darfst: **Credits des Pakets**,
  **kanalwerk zahlt** (dein eigener Preis) und **Preis für kanalwerk-ost**.
  Leer = die Credits des Pakets. Was du hier festlegst, zahlt `kanalwerk-ost`
  pro Line; der Unterschied zu deinem eigenen Preis ist deine Marge. Ein Preis
  unter deinem eigenen ist erlaubt; die Zeile zeigt dann „Unter dem, was
  kanalwerk zahlt: Jede Line kostet {n} Credits Verlust“.
- **Speichern**.

Dann in der Zeile **Aktionen › Credits übertragen**:

1. Oben siehst du **Guthaben von kanalwerk-ost** und **Dein Guthaben**.
2. **Geben** ist gewählt.
3. **Betrag**: `20` (mindestens 1). Die Credits gehen von deinem Guthaben ab.
4. Optional **Notiz** und **Erhaltener Betrag (optional)**, wenn er dich bar
   oder per Überweisung bezahlt hat, in deiner eigenen **Währung** (Abschnitt 6).
5. **Übertragen**.

Um Credits zurückzuholen, etwa weil das Konto sie nicht bezahlt hat, wählst du
im selben Dialog **Zurücknehmen**:

1. **Betrag**: höchstens das Guthaben des Kontos („Höchstens das Guthaben von
   kanalwerk-ost (20).“). Unter 0 fällt es nie.
2. **Notiz**, z. B. `nicht bezahlt`.
3. **Zurücknehmen**. Das Panel meldet „5 Credits von kanalwerk-ost
   zurückgenommen.“

Die Credits gehen zurück auf dein Guthaben. Beide Credit-Verläufe zeigen die
Buchung mit Notiz und wer sie gemacht hat: deiner **Bei kanalwerk-ost
zurückgenommen**, der des Kontos **Von {name} zurückgenommen** mit deinem Namen.
Zurücknehmen kannst du, wie das Geben, nur bei den Konten direkt unter dir.

Darunter steht der **Credit-Verlauf** des Kontos.

Weitere Aktionen in der Zeile: **Bearbeiten**, **Berechtigungen & Preise**,
**Als kanalwerk-ost anmelden** (du siehst sein Panel; mit **Zurück zu meinem
Konto** kommst du zurück), **Einladung senden**, **2FA zurücksetzen**, **Alle
Lines pausieren**, **Konto deaktivieren** und **Löschen**. **Alle Lines
pausieren** stoppt jede Line des Kontos und der Konten darunter, etwa solange es
nicht bezahlt hat; **Alle Lines fortsetzen** schaltet sie auf einmal wieder ein.
Unter **Bearbeiten** änderst du **Firma** und **Notizen**. Das Konto
sieht deine Notizen nicht. Sie sind getrennt von denen des Betreiber-Teams, die
du nicht siehst. Ob es eigene Marke und DNS setzen, API-Schlüssel nutzen oder
Testlines erstellen darf, sind seine Berechtigungen (**Berechtigungen & Preise**).

Du verwaltest nur die Konten **direkt** unter dir. Du siehst den ganzen Baum
unter dir (Ansicht **Baum**), mit Lines, Verbindungen, Berichten und Tickets
jeder Ebene, und kannst die **Berechtigungen & Preise** eines tieferen Kontos
lesen; ändern können sie nur sein eigenes übergeordnetes Konto und der
Betreiber. Wie Löschen und Deaktivieren wirken, steht im Kapitel
[Reseller und Credits](./reseller-und-credits.md), Abschnitt 7.

---

## 6. Credits verkaufen

**Credits verkaufen** (Konten, die Sub-Reseller anlegen dürfen) richtet ein, wie die Konten
unter dir bei dir Credits kaufen. Bei Zahlung gehen die Credits von deinem
Guthaben an den Käufer – du kannst also nur Credits verkaufen, die du hast.
Oben zeigt die Seite „{n} Credits zum Verkauf“.

| Tab | Inhalt |
|---|---|
| **Credit-Pakete** | Deine Angebote: Name, Credits, **Preis** in deiner Währung, **Aktiviert**. Dazu der **Margenrechner**: was dich ein Credit kostet, wofür du ihn verkaufst und dein Gewinn pro Monat. |
| **Gutscheine** | Rabattcodes für Credit-Pakete, Verlängerungen und den Shop. |
| **Zahlungseinstellungen** | Dein eigener 11Pay-Shop (Kapitel [Shop & Zahlungen](./shop-und-zahlungen.md)), deine **Währung**, was bezahlt werden kann, und **Manuelle Zahlungen** (**Manuelle Zahlung anbieten**, **Zahlungsdaten für den Käufer**). |

Steht oben „Deine Konten können noch keine Credits bei dir kaufen“, fehlt noch
etwas davon: Verbinde deinen 11Pay-Shop oder erlaube manuelle Zahlung,
aktiviere unter **Was bezahlt werden kann** den Credit-Verkauf (**Reseller kaufen
Credits**) und lege Credit-Pakete an.

Die Bestellungen deiner Käufer stehen im Menü unter **Bestellungen**. Bei
Überweisung: **Zahlung erhalten** bucht die Credits, **Bestellung stornieren**
bricht ab.

Konten ohne die Berechtigung **Sub-Reseller anlegen** sehen statt dessen
**Verkauf & Zahlung**: dieselbe
Zahlungseinrichtung, aber nur für ihre Shops (Gutscheine, 11Pay, manuelle
Zahlungen), ohne Credit-Pakete.

---

## 7. Shops (BETA)

Unter **Shops** betreibst du eigene Shops mit eigener Marke auf eigenen
Domains, in denen Kunden Lines direkt kaufen. Mit **Neuer Shop** legst du so
viele an, wie du möchtest.

Verkauft dein Shop eine Line, geht dein Preis dafür von deinem Guthaben ab –
halte also genug Credits bereit. Ein Shop verkauft nur die Pakete, die du
verkaufen darfst, für die Zeiträume, die du in seinem Tab **Angebot** wählst
(1–12 Monate, 2 Jahre), jeweils zu deinem eigenen oder dem automatischen
Preis, nie unter dem Mindestpreis des Betreibers; ein längerer Zeitraum kostet
dich die Credits des Pakets auf ihn umgerechnet (3 Monate eines 1-Monats-Pakets:
dreimal seine Credits). Mit einem Unlimited-Plan (Abschnitt 10) kosten dich
Verkäufe, Verlängerungen und kostenlose Tests keine Credits.

Wie ein Shop aufgebaut ist, erklärt das Kapitel
[Shop, Zahlungen & Newsletter](./shop-und-zahlungen.md).

---

## 8. Überblick und Support

### Reseller-Berichte

Credits und Lines für dich und alle Konten unter dir in einem Zeitraum
(**Von** / **Bis**): **Credits erhalten**, **Credits verbraucht**, **An
Sub-Reseller**, **Lines erstellt**, **Verlängert**, **Aktive Lines** und das
Guthaben, dazu das Diagramm **Letzte 12 Monate** und **CSV** zum Herunterladen.

### Live-Verbindungen

Wer von deinen Kunden gerade was schaut. Mit **Trennen** beendest du eine
Verbindung.

### Tickets

Tickets laufen immer ein Konto nach oben: Kunden schreiben dem Besitzer ihrer
Line, jeder Reseller dem Konto direkt über ihm, Reseller der obersten Ebene dem
Team des Betreibers.

- **Posteingang**: Anfragen deiner Kunden und was Konten unter dir eskalieren.
- **Meine Anfragen**: was du selbst nach oben geschickt hast. **Neues Ticket**
  geht an das Konto über dir.
- **Meine Struktur**: Tickets in allen Konten unter dir, zum Mitlesen.
- In einem Ticket gibt **An {name} eskalieren** es nach oben weiter. Du bleibst
  dafür verantwortlich, die Antwort kommt zu dir zurück. Der Kunde sieht die
  Eskalation nicht.
- Dazu **Textbausteine**, **Regeln** und **Statistik** für dein eigenes
  Postfach; **Statusseite** und **Wissensdatenbank** des Betreibers kannst du
  lesen.

Mehr dazu im Kapitel [Tickets & Problemmeldungen](./tickets-und-meldungen.md).

### Anfragen und Problemmeldungen

- **Anfragen**: Mit **Neue Anfrage** wünschst du dir Filme und Serien für deine
  Kunden. Freigeben oder ablehnen kann nur das Team.
- **Problemmeldungen**: **Problem melden**, wenn ein Kanal, Film oder eine Serie
  nicht richtig funktioniert. Die Meldung geht direkt an das Team des
  Betreibers.

---

## 9. Mein Konto

Neben Passwort, 2FA, Passkeys, Sitzungen, API-Keys und Webhooks (wie bei allen
Konten) haben Reseller hier eigene Bereiche:

- **Geschäftlich**: **Firma** und die **DNS**, mit der sich deine Kunden
  verbinden, z. B. `http://tv.example.com`. Leer = die Server-URL. Ohne
  die Berechtigung **Eigene Marke und DNS** steht dort: „Deine Lines nutzen die
  Domain des übergeordneten Kontos.“
- **Deine Domain** (mit der Berechtigung **Eigene Marke und DNS**): wohin deine
  Domain zeigen muss und ob sie es tut (Abschnitt 9.1).
- **Branding (White Label)**: **Markenname**, **Logo**, **Farbe** und
  **Support-Kontakt**, die deine Kunden sehen. Ohne die Berechtigung: „Die Marke stammt
  von {name}.“
- **Credits** mit deinem Credit-Verlauf.
- **Unlimited-Plan** (Abschnitt 10).
- **Zugangstext**: was **Zugang kopieren** im Dialog **Zugriff** einer Line dir
  zum Weitergeben an den Kunden liefert, ein **Text** je **Sprache** der Line,
  mit Platzhaltern wie `{server}`, `{username}`, `{password}`, `{m3u}` und
  `{expiry}`. Die **Vorschau** füllt ihn für eine Line aus, die es nicht gibt.
  Ohne eigenen Text gilt der Text des Panels (**Text des Panels verwenden**).
  Ohne die Berechtigung **Line-Passwörter sehen** zeigt der Dialog keinen
  Zugangstext.

### 9.1 Deine Domain: ein CNAME auf den Main-Server

Deine Domain zeigt **nur auf den Main-Server**, nie auf einen Streaming-Server.
Der Main-Server beantwortet unter deinem Namen alles, was deine Kunden nutzen:
die Player-API, Playlists und den EPG (ihre Links beginnen mit deiner Domain),
das Set-Top-Box-Portal, den Kundenbereich mit deiner Marke und die Streams; die
Streams leitet er selbst an die Streaming-Server weiter. Die Adresse eines
Streaming-Servers brauchst du nie.

1. Trag deine Domain unter **Geschäftlich › DNS** ein, z. B.
   `http://tv.example.com`, und **Speichern**. Lass einen Port weg: Der
   Main-Server antwortet nur auf den Ports 80 und 443.
2. Kopiere unter **Deine Domain** das **CNAME-Ziel** (mit **Kopieren**).
3. Lege bei deinem DNS-Anbieter für `tv.example.com` einen CNAME-Eintrag an,
   der auf diesen Namen zeigt. Schalte einen Proxy dort aus (nur DNS). Hat der
   Main-Server noch keinen Domainnamen, zeigt die Karte stattdessen einen
   **A-Eintrag** mit seiner Adresse.
4. Warte einige Minuten. Die Karte prüft den Eintrag von selbst:

| Meldung | Bedeutung |
|---|---|
| „Zeigt auf den Main-Server: CNAME auf {name}.“ | Fertig. |
| „Zeigt auf den Main-Server: A-Eintrag auf {ips}.“ | Funktioniert. Ein CNAME-Eintrag ist besser: Er folgt dem Main-Server, wenn sich seine Adresse ändert. |
| „Zeigt nicht auf den Main-Server: …“ | Der Eintrag führt woandershin; korrigiere ihn. |
| „Noch kein DNS-Eintrag gefunden. …“ | Der Eintrag fehlt oder ist noch nicht sichtbar. |
| „Der Main-Server antwortet nur auf den Ports 80 und 443. …“ | Entferne den Port aus deiner DNS. |

HTTP funktioniert sofort, auch für alte Set-Top-Boxen. HTTPS startet von
selbst: Der Main-Server holt beim ersten Aufruf ein Zertifikat für deine
Domain.

---

## 10. Unlimited-Plan

Statt Credits pro Line kannst du einen **Unlimited-Plan** haben: eine
Monatsgebühr in Credits, dafür Lines beliebiger Laufzeit ohne Credits pro Line,
bis zu einer festen Zahl aktiver Lines (deine und die aller Konten unter dir).
Pläne gibt es nur für Reseller der obersten Ebene; du wählst sie unter **Mein
Konto › Unlimited-Plan** mit **Plan wählen**, oder der Betreiber weist dir einen zu.

Wichtig:

- Die Gebühr wird am Fälligkeitstag von deinem Guthaben gebucht. Kauf
  rechtzeitig Credits.
- Reicht das Guthaben nicht, ist der Plan überfällig. Nach der Kulanzfrist
  stoppen alle Lines – deine und die der Konten unter dir –, bis er bezahlt ist.
- Solange der Plan nicht bezahlt ist, verkauft und verlängert dein Shop nichts.
  Sind die aktiven Lines ausgeschöpft, verkauft er keine neuen Lines. Käufer lesen
  „Das ist derzeit nicht verfügbar.“ Eine schon aufgegebene Bestellung wird
  geliefert wie bestellt.
- Eine abgelaufene Line, die du verlängerst, und eine deaktivierte, die du wieder
  einschaltest, zählen wie eine neue zu den aktiven Lines.
- Zurück zu Credits kannst du nicht selbst wechseln; das kann nur der
  Betreiber.

Mit Plan zeigt das Line-Formular als Kosten „kostenlos (Unlimited-Plan)“, und
du wählst das **Ablaufdatum** selbst.

---

## 11. Häufige Fragen

**Ich sehe kein Paket beim Erstellen einer Line.**
Pakete legt der Betreiber an; du siehst die, die deine Berechtigung **Pakete**
erlaubt. Frag das Konto über dir.

**Warum kostet mich eine Line mehr oder weniger, als beim Paket steht?**
Das Konto über dir legt deinen Preis pro Paket fest (**Berechtigungen &
Preise**). Das Line-Formular zeigt, was du zahlst.

**„Nicht genügend Credits.“**
Dein Guthaben reicht nicht für das Paket. Kaufe Credits (**Credits kaufen**)
oder bitte das Konto über dir darum.

**Ich habe bezahlt, die Credits sind aber nicht da.**
Bei Überweisung muss dein Anbieter die Zahlung erst bestätigen. Den Stand siehst
du unter **Credits kaufen › Meine Bestellungen**.

**Mein Sub-Reseller soll eine eigene Domain nutzen.**
Setze auf seiner Seite **Berechtigungen & Preise** bei **Eigene Marke und DNS**
**Eigener Wert** auf **Ja** (du brauchst die Berechtigung selbst). Er trägt die
DNS dann selbst unter **Mein Konto** ein und richtet sie per CNAME-Eintrag auf
den Main-Server (Abschnitt 9.1).

**Kann ich einen Sub-Reseller in einer anderen Gruppe anlegen?**
Nur in den Gruppen deiner Berechtigung **Gruppen der Sub-Reseller**. Für mehr
frag das Konto über dir oder den Betreiber.

**Kann ich einem Sub-Reseller Credits wieder abziehen?**
Ja, bis zu seinem aktuellen Guthaben: **Aktionen › Credits übertragen ›
Zurücknehmen** (Abschnitt oben). Credits, die er schon für Lines ausgegeben hat,
bleiben ausgegeben.

**Warum sind meine Lines gestoppt, obwohl ich Credits habe?**
Dann ist wahrscheinlich ein Unlimited-Plan nicht bezahlt – deiner oder der
eines Kontos über dir. Das Dashboard zeigt einen Hinweis.
