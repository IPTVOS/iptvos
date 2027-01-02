---
description: "Kundenzugänge (Lines) in IPTV OS anlegen, Playlist-Links und Xtream-Codes-Zugang weitergeben, Lines verlängern und absichern."
---

# Lines

Eine **Line** ist ein Kundenzugang: Benutzername und Passwort für IPTV-Apps,
dazu die Playlist-Links, der Xtream-Codes-Login und auf Wunsch eine MAG-Box.
Dieses Kapitel zeigt, wie du Lines anlegst, weitergibst, verlängerst und
absicherst – mit einem durchgehenden Beispiel „Muster-Kunde“.

Im Menü findest du alles unter **Kunden & Verkauf › Lines**.

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **Line** | Ein Kundenzugang mit Benutzername und Passwort. Funktioniert in jeder App, die M3U oder Xtream Codes kann. |
| **Testline** | Eine Line aus einem Testpaket, mit kurzer Laufzeit. In Player-Apps wird sie als Testkonto angezeigt. |
| **MAG-Line** | Eine Line für genau eine MAG-Box (oder ein Smart-STB-Gerät). Statt Benutzername und Passwort zählt die MAC-Adresse. Emulatoren und Apps: [Einstellungen › Emulatoren und ältere Boxen](./einstellungen.md). |
| **Verbindung** | Ein gleichzeitig laufender Stream. **Max. Verbindungen** begrenzt, wie viele Streams eine Line zugleich abspielt. Umschalten zählt nicht als zweiter Stream: Bei 1 Verbindung beendet der neue Kanal den bisherigen sofort, auch wenn ihn ein zweites Gerät im selben Haushalt öffnet. Eine andere Sprache eines Films zählt wie der nächste Film (Kapitel [Bibliothek](./bibliothek.md), Abschnitt 5.5). |
| **Paket** | Die Vorlage für neue Lines: Laufzeit, Verbindungen, Bouquets, Preis (siehe Kapitel [Pakete](./pakete.md)). |

---

## 2. Die Liste

**Kunden & Verkauf › Lines** zeigt alle Lines. Oben stehen die Buttons
**Testline**, **Aktivierungscodes**, **Neue MAG-Line** und **Neue Line**.

Filtern kannst du nach:

- Status: **Alle**, **Zur Verlängerung**, **Aktiv**, **Abgelaufen**,
  **Deaktiviert** (mit Anzahl). **Zur Verlängerung** zeigt Lines, die in den
  nächsten 7 Tagen ablaufen oder in den letzten 7 abgelaufen sind, die nächste
  zuerst und jede mit der Schaltfläche **Verlängern**; Testlines und
  deaktivierte Lines fehlen dort. **Nicht eingelöst** erscheint, sobald es
  Aktivierungscodes gibt, die noch niemand abgespielt hat,
- Typ: **Alle Typen**, **Line**, **MAG**,
- Besitzer: **Alle Besitzer**, **Inhaber (Panel)** oder ein bestimmter Reseller,
- **Suchen…**: Benutzername, Notizen, E-Mail des Kunden, MAC-Adresse.

Die Liste lädt immer nur eine Seite; Suche, Filter und Sortierung gelten für alle
Lines. Das Kästchen im Tabellenkopf markiert die Lines der Seite. Passen mehr zum
Filter, erscheint dann **Alle … auswählen** über der Tabelle und markiert alle.

**Ansichten** merkt sich Filter und Suche unter einem Namen: Wähle
**Diese Ansicht speichern** und öffne sie später im selben Menü. Mit **Ansichten
verwalten** benennst du sie um oder löschst sie. Jedes Konto hat seine eigenen
Ansichten, bis zu 12 je Liste, in dem Browser, in dem sie gespeichert wurden.

**Spalten** blendet Spalten ein und aus; dein Browser merkt sich die Auswahl, und
**Standardspalten** stellt den Anfang wieder her. Ein schmales Fenster zeigt weniger
Spalten; auf dem Handy ist jede Line eine Karte.

Der **Status** einer Line ist einer von:

| Status | Bedeutung |
|---|---|
| **Aktiv** | Die Line funktioniert. |
| **Nicht eingelöst** | Ein Aktivierungscode, den noch niemand abgespielt hat (Abschnitt 5). Der Filter **Aktiv** zeigt ihn mit an. |
| **Abgelaufen** | Das Ablaufdatum ist vorbei. |
| **Deaktiviert** | Von dir oder einem Reseller abgeschaltet. Die Laufzeit läuft weiter. |
| **Pausiert** | Die Line selbst ist aktiv, aber ein Konto über ihr hat seine Lines pausiert (**Alle Lines pausieren**) oder sein Flatrate-Plan ist nicht bezahlt. Sie spielt wieder, sobald das aufgehoben ist. Der Filter **Deaktiviert** zeigt sie mit an. |
| **Gesperrt** | Vom Team gesperrt. Nur das Team kann die Sperre aufheben. |

Neben dem Benutzernamen stehen bei Bedarf Kennzeichen: **MAG**,
**Testline** oder in Rot **Geteilt?**. Letzteres erscheint,
wenn die Line in den letzten 24 Stunden von mehr IPs oder Ländern genutzt wurde,
als die Sharing-Grenzen in den Einstellungen erlauben.

Ein Klick auf eine Zeile öffnet den Dialog **Zugriff** (Abschnitt 4). Ein Klick
auf die Anzeige in der Spalte **Verbindungen** zeigt, was die Line gerade
abspielt (Abschnitt 8).

---

## 3. Das Beispiel: eine Line für „Muster-Kunde“

Ein neuer Kunde möchte einen Monat lang auf zwei Geräten schauen. Du hast ein
Paket „Deutschland · 1 Monat“ mit 2 Verbindungen.

### Schritt 1 – Neue Line

1. **Kunden & Verkauf › Lines**, **Neue Line**.
2. **Benutzername**: Das Panel schlägt einen freien Namen vor (ein Wort mit
   Ziffern, z. B. `harbor42`). Du kannst ihn überschreiben oder mit
   **Generieren** einen neuen holen. Erlaubt sind Buchstaben, Ziffern und
   `_ . @ -`, höchstens 64 Zeichen.
3. **Passwort**: Das Panel erzeugt ein zufälliges Passwort mit 10 Zeichen.
   Erlaubt sind 4–72 Zeichen (Buchstaben wie `ü` zählen doppelt), aber keine
   Leerzeichen und keines von `/ ? # &`.
4. **Notizen**: z. B. `Muster-Kunde, Telefon 0123 456789`. Nur im Panel sichtbar.

### Schritt 2 – Paket wählen

Im Bereich **Paket** wählst du `Deutschland · 1 Monat`. Das Panel übernimmt
daraus Laufzeit, **Max. Verbindungen**, Testkonto ja/nein und die Bouquets. Als
Team-Mitglied kannst du alles danach noch ändern.

Willst du die Line ganz von Hand einstellen, wähle **Individuell (ohne Paket)**.

### Schritt 3 – Abonnement prüfen

Im Bereich **Abonnement**:

- **Status**: **Aktiv**.
- **Sprache**: die Sprache der Line.
- **Ablaufdatum**: Die Line läuft am Ende dieses Tages ab (23:59:59).
  Leer = läuft nie ab. Eine bestehende Line behält ihre genaue Uhrzeit, bis du
  das Datum änderst; das Formular zeigt sie unter dem Feld.
- **Max. Verbindungen**: `2`. 0 = unbegrenzt.
- **Testkonto**: aus.
- **Besitzer**: **Inhaber (Panel)**, ein Reseller oder ein Kundenkonto. Für
  einen Kunden wählst du **Ein Kunde …** und tippst darunter im Feld **Kunde**
  mindestens zwei Buchstaben der E-Mail oder des Namens ein. Gehört die Line
  einem Reseller, nutzen ihre Playlist-Links dessen DNS.
- **Filme und Serien auf den Stream-Servern**: **Automatisch** lassen. Für
  ältere Set-Top-Boxen gibt es **Eine Kopie für ältere Geräte** (Kapitel
  [Bibliothek](./bibliothek.md), Abschnitt 4.6).
- **Inhaltssprache**: „Die Sprache, die diese Line zuerst bekommt, wenn es einen
  Film oder eine Serie in mehreren gibt. Ohne Angabe zählen die Sprachen ihrer
  Bouquets, danach die des Players.“ **Aus den Bouquets** ist der Standard. Auf
  einer Line mit **Einmal pro Titel** kann auch der Kunde sie setzen, im
  Kundenbereich unter **Self-Service** (Kapitel [Bibliothek](./bibliothek.md),
  Abschnitt 5.5).
- **Titel in mehreren Sprachen**: **Panel-Standard**, **Jede Sprache** oder
  **Einmal pro Titel**: ob die Player der Line jede Sprache eines Films als
  eigenen Eintrag listen oder den Film einmal (Kapitel
  [Bibliothek](./bibliothek.md), Abschnitt 5.5).

### Schritt 4 – Bouquets und Erwachseneninhalte

- **Bouquets**: kommen aus dem Paket. Ohne Bouquet sieht die Line alle Kanäle,
  Filme und Serien. Mehr dazu im Kapitel
  [Bouquets & Kategorien](./bouquets-und-kategorien.md).
- **Erwachsenenkanäle**:

| Option | Wirkung |
|---|---|
| **Panel-Standard** | Verwendet den Standard aus **Einstellungen › Allgemein**. |
| **Anzeigen** | Erwachsenenkategorien sind wie alle anderen sichtbar. |
| **Mit PIN sperren** | Der Web-Player und das Portal einer Box blenden Kanäle, Filme und Serien für Erwachsene aus, bis die PIN eingegeben wird. **Erwachsenenkategorien sperren** im Web-Player blendet sie wieder aus. Apps nutzen ihre eigene Kindersicherung. |
| **Komplett ausblenden** | Erwachsenenkanäle werden aus Playlist, Apps und EPG entfernt und können nicht abgespielt werden. |

  Bei **Mit PIN sperren** kannst du eine **PIN** mit 4–8 Ziffern vorgeben.
  Leer = der Kunde wählt eine im Web-Player.
- **PIN abfragen ab Alter**: die Alterssperre für Filme und Serien mit
  Altersfreigabe. **Aus** oder **Ab 6**, **Ab 12**, **Ab 16**, **Ab 18**. Sie
  nutzt dieselbe **PIN** wie **Mit PIN sperren** und braucht eine: Ohne PIN
  speichert das Formular die Sperre nicht. Wo die PIN abgefragt wird, hängt vom
  Player ab:

  | Player | Was passiert |
  |---|---|
  | Web-Player, das Portal des Panels für Set-Top-Boxen | Titel ab diesem Alter werden nicht gelistet, nicht gefunden und nicht als andere Version angeboten, bis die **PIN** der Line eingegeben wird: **Titel entsperren** über **Filme** und **Serien** im Web-Player (mit der Anzahl der Titel), die gelbe Taste im Portal. **Titel sperren** im Web-Player blendet sie wieder aus, das Schließen des Players auch. |
  | Boxen und Apps mit dem Portal-Protokoll | Sie fragen vor einem solchen Titel nach der Jugendschutz-PIN der Box (**Jugendschutz-PIN der Box**, Abschnitt 5). Sie ist **0000**, bis du eine andere einträgst; trage also mit der Sperre auch eine ein. |
  | Playlists und Apps, die sich mit den Zugangsdaten anmelden | Sie können nicht fragen. Sie listen und spielen diese Titel ohne PIN, außer **Diese Titel weglassen, wo keine PIN abgefragt werden kann** ist an. Eine App, die selbst nach der PIN fragt, sagt das mit `locks=1` in ihren Anfragen: Sie bekommt diese Titel stattdessen markiert (`age_lock`). |

  **Auch Titel ohne Altersfreigabe** behandelt Titel, deren Freigabe nicht
  bekannt ist, wie freigegebene ab diesem Alter. Das ist nach dem Update auf
  diese Version wichtig: Ein Titel, der vorher schon in deiner Bibliothek war,
  hat keine Freigabe, bis seine Details neu geladen werden. Öffne dafür unter
  **Filme** und **Serien** das Menü **TMDB** und wähle **Alle Metadaten neu
  holen**, oder wähle Titel aus und klicke **Metadaten aktualisieren**. Solange eine Sperre
  eingestellt ist, sagt das Formular, wie viele Filme und Serien keine Freigabe
  haben. Filme, die VOD-Streams sind, gehören nicht zur Bibliothek und haben nie
  eine. **Diese Titel weglassen, wo
  keine PIN abgefragt werden kann** nimmt die Titel aus der Playlist und den
  Listen dieser Apps; ein Link zu einem solchen Titel, den eine App zuvor
  gespeichert hat, spielt weiterhin. Die Sperre gilt für Filme und Serien;
  Kanäle folgen wie bisher **Erwachsenenkanäle**. Ein Film oder eine Serie aus
  einer Kategorie oder Bibliothek für Erwachsene zählt wie eine Freigabe über
  jedem Alter: Die Sperre hält auch sie zurück, auch wenn **Erwachsenenkanäle**
  auf **Anzeigen** steht.
  Der Kunde kann die Alterssperre im Kundenbereich ändern (**Alterssperre** auf
  der Seite der Line); sobald die Line eine PIN hat, braucht jede Änderung dort
  die PIN.

### Schritt 5 – Erstellen

Klicke **Erstellen**. Das Panel öffnet direkt den Dialog **Zugriff** mit allen
Zugangsdaten für den Kunden.

Verlässt du das Formular einer neuen oder bestehenden Line mit ungespeicherten
Änderungen, auch mit **Abbrechen**, fragt das Panel „Ohne Speichern verlassen?“.

---

## 4. Zugangsdaten weitergeben: der Dialog „Zugriff“

Du öffnest ihn über einen Klick auf die Line oder über **Zugriff** in der Zeile.
Er enthält:

| Abschnitt | Inhalt | Wofür |
|---|---|---|
| **Zugangstext** | Der Text zum Weitergeben an den Kunden, mit **Zugang kopieren** und, auf Geräten, die es können, **Teilen**. Du schreibst ihn unter **Einstellungen › Playlist & API › Zugangstext**. | Eine Nachricht an den Kunden. Das Panel verschickt selbst nichts. |
| **M3U-Playlist** | Die Links **M3U Plus** und **M3U**, dazu **Herunterladen** (speichert `<benutzername>.m3u`). | Apps, die eine Playlist-URL oder -Datei erwarten. |
| **Enigma2 (Dreambox, Vu+, Gigablue)** | **Installationsbefehl** und **Bouquet-Datei (userbouquet)**. | Den Befehl führt der Kunde einmal auf dem Receiver aus (Telnet / SSH). |
| **Weitere Geräte** | **Gerät**, dann dessen **Link** mit **Herunterladen** oder dessen **Installationsbefehl**. | Sat-Receiver und ältere Geräte, siehe unten. |
| **Xtream-Codes-Login** | **Server-URL**, Benutzername, Passwort. | Apps mit „Xtream Codes“ / „XC API“. |
| QR-Code | Der M3U-Plus-Link als QR-Code. | Mit dem Handy scannen. |

Gut zu wissen:

- Gehört die Line einem Reseller, beginnen die Links mit dessen DNS.
- Der Rolle **Betrachter** zeigt der Dialog weder Passwort noch Links.
- Der **Zugangstext** enthält das Passwort. Ein Konto, das Line-Passwörter
  nicht lesen darf (die Rolle **Betrachter**, ein Reseller ohne
  **Line-Passwörter sehen**), bekommt keinen Zugangstext.
- Der Text kommt in der Sprache der Line. Ein Reseller mit eigenem Text bekommt
  für seine Lines diesen.
- Bei sehr alten Lines kann „Passwort nicht verfügbar“ erscheinen. Lege dann im
  Formular ein neues Passwort fest, danach erscheinen die Links.

### Weitere Geräte

„Kanallisten für Sat-Receiver und ältere Geräte.“ Wähle das **Gerät**; der Dialog
zeigt dann den **Link** der Liste im Format dieses Geräts, **Herunterladen**
(speichert die Datei unter dem Namen, den das Gerät erwartet) und eine Zeile dazu,
wie die Liste auf das Gerät kommt. Bei einem Installationsskript zeigt er stattdessen den
**Installationsbefehl**, den der Kunde einmal auf dem Receiver ausführt (Telnet /
SSH).

| Gerät | Datei | `type=` |
|---|---|---|
| **Enigma2, older images (OE 1.6)** | `userbouquet.<server>.tv` | `enigma16` |
| **Enigma2, older images (OE 1.6), install script** | Installationsbefehl | `enigma216_script` |
| **GigaBlue** | `userbouquet.<server>.tv` | `gigablue` |
| **Ariva** | `ariva_<benutzername>.txt` | `ariva` |
| **Fortec, Prifix, Starport** | `Royal.cfg` | `fps` |
| **Geant, Hyper, Qmax, Royal, Starsat, Tiger** | `<benutzername>_list.txt` | `gst` |
| **MediaStar, StarLive 4** | `tvlist.txt` | `mediastar` |
| **Octagon** | `internettv.feed` | `octagon` |
| **Octagon, install script** | Installationsbefehl | `octagon_script` |
| **Revolution, Sunplus** | `network_iptv.cfg` | `revosun` |
| **Spark** | `webtv_usr.xml` | `spark` |
| **StarLive 3, AZclass** | `iptvlist.txt` | `starlivev3` |
| **StarLive 5** | `channel.jason` | `starlivev5` |
| **Zorro** | `iptv.cfg` | `zorro` |
| **Web TV list (name and address on two lines)** | `webtv list.txt` | `webtvlist` |
| **Plain list (address, then name)** | `simple_<benutzername>.txt` | `simple` |

Gut zu wissen:

- Der Link enthält Benutzername und Passwort der Line. Die Adressen in der Datei
  enthalten sie nicht, solange **Stream-Links in Playlists** auf einer der
  verschlüsselten Arten steht; mit **Legacy (Benutzername/Passwort im Link)**
  enthalten sie sie. Der Dialog sagt, welches von beiden gilt.
- Die Adressen der Kanäle in diesen Dateien laufen nicht ab und sind an keine
  Verbindung gebunden, auch nicht mit **Verschlüsselt, ablaufend**: Ein Receiver
  lädt seine Liste einmal und behält sie. Sie enden, wenn sich das Passwort der
  Line ändert. Filme, VOD-Streams und Folgen bekommen dieselben Links wie in der
  M3U-Playlist; mit **Verschlüsselt, ablaufend** muss der Receiver seine Liste
  für sie also neu laden.
- Die Dateien für Enigma2 und die Installationsskripte enthalten nur Kanäle. Die
  anderen Listen enthalten, was die M3U-Playlist enthält. Mit `key=` am Link schränkst du eine Liste ein, mit
  einem oder mehreren von `live`, `movie` und `series`, durch Kommas getrennt, zum
  Beispiel `?key=live`. Das kann nur einschränken: Ein unbekanntes Wort fügt nichts
  hinzu.
- Solange **M3U-Download erlauben (/playlist/… und get.php)** aus ist, antwortet
  keiner dieser Links; der Dialog sagt dann „Der M3U-Download ist ausgeschaltet“.
- Die Links einer App, die an einem anderen Panel eingerichtet wurde
  (`get.php?…&type=…`), funktionieren mit denselben `type=`-Werten weiter.
- Kunden finden **Weitere Geräte** in ihrem Kundenbereich auf der Seite der Line,
  unter **M3U-Playlist**, solange der M3U-Download erlaubt ist.

### Der Web-Player

Kunden können auch im Browser schauen, mit Benutzername und Passwort ihrer Line.
Neben Live-Kanälen, TV-Guide, Filmen und Serien bietet er:

- **Weiterschauen**: die angefangenen Titel, ganz oben unter **Filme** und
  **Serien**. Die Positionen folgen der Line auf andere Geräte mit dem Web-Player.
- **Wiedergabegeschwindigkeit** für Filme, Folgen und Catch-up, von 0,5× bis 2×.
- **Sprachen eines Titels**: Ein Film oder eine Serie, die es in mehreren
  Sprachen gibt, zeigt sie als Schaltflächen auf der eigenen Seite und, während
  der Titel läuft, unter **Ton & Untertitel**, in einer Liste mit den Tonspuren
  der Datei (Kapitel [Bibliothek](./bibliothek.md), Abschnitt 5.5).
- **Nächste Folge**: Am Ende einer Folge startet nach 10 Sekunden die nächste,
  auch über Staffeln hinweg. **Jetzt abspielen** überspringt das Warten,
  **Abbrechen** beendet es.
- **Ähnliche Titel** und, wenn es einen gibt, **Trailer** (öffnet YouTube in einem
  neuen Tab) auf der Seite eines Titels. Filme und Serien für Erwachsene werden
  nie neben anderen vorgeschlagen, und keine, solange sie gesperrt sind.
- **Von Anfang an** für die laufende Sendung, bei Kanälen mit Catch-up.
- **Kanalnummern**: Nummer tippen, der Kanal spielt nach einem Moment oder mit
  Enter. **L** geht zurück zum letzten Kanal.
- **Pause** bei einem Live-Kanal mit der Leertaste oder **K**. Die Abspieltaste über
  dem Bild oder dieselbe Taste setzt mit dem fort, was gerade läuft.
- **Qualität** bei einem Live-Kanal, der mehrere hat: **Automatisch** folgt der
  Verbindung, oder der Kunde bleibt bei einer Größe. Das Menü zeigt, was gerade läuft.
- **Titel anfragen**: Der Kunde sucht in einer der fünf Sprachen des Panels;
  vorgewählt ist die Sprache des Players.
- Tasten auf Tastatur, Headset und Sperrbildschirm: Wiedergabe, Pause, nächste
  Folge oder nächster Kanal. **?** oder **Tastenkürzel** im Menü zeigt alle Tasten.

War die Verbindung weg, spielt der Player von selbst weiter, sobald sie wieder da
ist. Eine Liste, die nicht geladen werden konnte, sagt das und bietet **Erneut
versuchen** an.

Eine Line, deren **Ausgabeformate** den **Webplayer** auslassen (Abschnitt 7),
liest im Player: „Diese Line kann im Webplayer keine Kanäle abspielen. Nutze
eine App mit deinen Zugangsdaten.“

---

## 5. Sonderfälle: Testlines, Aktivierungscodes und MAG-Lines

### Testline

Für Interessenten gibt es den Button **Testline**:

1. **Testpaket** wählen. Gibt es noch keines, lege unter **Pakete** ein Paket mit
   der Paketart **Testpaket** an.
2. Benutzername (beginnt mit `test`) und Passwort sind schon ausgefüllt.
3. **Notiz**: z. B. Name oder Telefon des Interessenten. Sie erscheint in der
   Line-Liste.
4. **Testline erstellen**.

Der Dialog zeigt auch, wie viele Testlines der letzten 30 Tage zu zahlenden
Lines wurden. Eine Testline wird zur zahlenden Line, sobald du sie mit einem
normalen Paket **verlängerst**. Sie ist auch dann keine Testline mehr, wenn ihr
Ende auf anderem Weg über den Test hinaus verschoben wird: **Verlängern** um
Tage ohne Paket oder ein neues Datum unter **Läuft ab**. Die Werkzeuge, die
Testlines löschen (**Wartung › Werkzeuge**), nehmen eine solche Line nie.

Für Reseller gelten Grenzen: höchstens **Testlines pro Tag** (Standard 5) und
**Gleichzeitig laufend** (Standard 20). Die Standardwerte stellst du unter
**Einstellungen › Allgemein** ein, pro Reseller-Gruppe oder pro Konto unter
**Berechtigungen & Preise**. Für das Team gibt es keine Grenzen. Kostenlose
Tests aus dem Shop eines Resellers zählen zu dessen Zahlen; bei 0 pro Tag bietet
der Shop keine an.

### Aktivierungscodes

Aktivierungscodes sind Lines, die du auf Vorrat anlegst, zum Beispiel zum Drucken
oder für ein Ladengeschäft. Jede hat einen eigenen Benutzernamen und ein eigenes
Passwort. Die Laufzeit des Pakets beginnt mit der **ersten Wiedergabe**, nicht
beim Erstellen und nicht, wenn sich der Kunde anmeldet.

1. **Aktivierungscodes** oben in der Liste.
2. **Paket** wählen. Testpakete werden nicht angeboten.
3. **Anzahl**: bis zu 200 auf einmal.
4. **Einlösbar (Tage)**: Ein Code, den bis dahin niemand abgespielt hat, läuft ab
   (Standard 365).
5. **Beginnt mit** (optional) setzt jedem Benutzernamen dieselben Zeichen voran,
   die **Notiz** steht bei jeder Line, damit du sie mit der Suche wiederfindest.
   Das Team kann auch den **Besitzer** wählen.
6. **Codes erstellen**. Mit **Alle kopieren** und **CSV** nimmst du die Liste mit;
   später zeigt **Zugriff** jeden Zugang wieder.

Bis zur ersten Nutzung ist eine Line **Nicht eingelöst**, und die Spalte
**Ablauf** zeigt ihre Laufzeit und den letzten Tag zum Einlösen. Sie bekommt keine
Erinnerung und steht nicht unter **Zur Verlängerung**. Verlängern erhöht ihre
Laufzeit. Trägt das Team ein neues Ablaufdatum ein, wird sie zur normalen Line.

Reseller zahlen die Credits für alle Codes beim Erstellen, auch für nie
eingelöste. Mit einem Unlimited-Plan zählen nicht eingelöste Codes als Lines.
Filme, Serien und Catch-up starten die Laufzeit genauso wie Kanäle; Anmelden oder
das Laden der Kanalliste und des TV-Programms nicht.

### MAG-Line

1. **Neue MAG-Line**.
2. **MAC-Adresse** der Box eintragen, z. B. `00:1A:79:12:34:56` (steht auf dem
   Aufkleber der Box oder in den Einstellungen des Emulators).
3. Paket und Abonnement wie bei einer normalen Line. **Max. Verbindungen** ist
   fest 1: Eine MAG-Line ist eine Box.
4. **Erstellen**.

Pakete, deren **Line-Arten** auf **Lines** steht, werden für eine MAG-Line nicht
angeboten, die für **MAG-Lines** nicht für eine normale Line.

Benutzername und Passwort erzeugt das Panel selbst. Der Dialog **Zugriff** zeigt
statt Playlist-Links die **Portal-URL dieser Line**. Diese Adresse trägt der Kunde
als „Portal 1“ auf der Box ein (Einstellungen › Server › Portale) oder in Smart
STB. Die Portal-URL ist das Geheimnis der Line. Mit **Neu erzeugen** bekommt die
Line eine neue, alle Boxen an der alten Adresse werden abgemeldet.

Unter **Geräte** siehst du, ob die Box schon **gebunden** ist oder noch
**wartet auf erste Anmeldung**. **Lösen** gibt die Bindung frei, z. B. wenn der
Kunde eine neue Box hat.

Manche Boxen und Portal-Apps fragen selbst nach einer Jugendschutz-PIN. Sie ist
**0000**, bis du unter **Jugendschutz-PIN der Box** (Abschnitt **Inhalte für Erwachsene und Alterssperre**
im Formular) 4 Ziffern einträgst. An einer Box, die das anbietet, kann auch der
Kunde die PIN ändern. Eine im Panel geänderte PIN bekommt die Box beim nächsten
Start. Diese PIN ist unabhängig von der **PIN** für **Mit PIN sperren**. Die
Alterssperre fragt an diesen Boxen und Apps nach ihr: Ist **PIN abfragen ab
Alter** eingestellt und hier keine eigene PIN eingetragen, öffnet jeder die
Titel, der 0000 kennt, und das Formular sagt das.

Emulatoren (Stb Emulator for Windows, StbEmu) und Apps mit Stalker-Portal
(TiviMate, Formuler / MYTVOnline und andere) nutzen dieselbe Portal-URL und MAC.
Einrichtung und Fehlersuche: Abschnitt „Emulatoren und ältere Boxen“ im Kapitel
[Einstellungen](./einstellungen.md) (10.1).

### Eine Line in eine MAG-Line umwandeln und zurück

**Aktionen › In MAG-Line umwandeln…** in der Liste oder der gleichnamige Knopf
oben im Formular. Die Line bleibt dieselbe Line: Paket, Ablauf, Bouquets,
Besitzer, Kunde und Verlauf bleiben erhalten. Das Fenster nennt zuerst, **Was
danach nicht mehr funktioniert**, und wie viele offene Sitzungen enden:

- **In MAG-Line umwandeln…** fragt nach der **MAC-Adresse** der Box; eine MAC,
  die eine andere Line hat, wird abgelehnt. Benutzername und Passwort
  funktionieren nicht mehr und damit jede Playlist und jede App, die sie nutzt.
  Mit der Line gekoppelte Apps werden abgemeldet, und ihre erlaubten Apps werden
  geleert: Eine Box ist keine App. **Max. Verbindungen** wird 1: Eine MAG-Line
  ist eine Box.
- **In Line umwandeln…** entfernt die Box und ihre Bindung an die Line, ihre
  Portal-URL und ihre Jugendschutz-PIN. Die Line bekommt einen neuen
  Benutzernamen und ein neues Passwort, die der Dialog **Zugriff** gleich danach
  zeigt. Ihre Verbindungen sind wieder die ihres Pakets, und sie übernimmt die
  erlaubten Apps des Pakets.

Es wird nichts berechnet und nichts erstattet. Wo Geld verloren ginge, lehnt
das Panel ab: Eine Line mit Zusatzverbindungen kann keine MAG-Line werden, weil
eine MAG-Line eine Verbindung hat; ebenso wenig eine Line, für die eine offene
Bestellung Zusatzverbindungen kauft (storniere zuerst die Bestellung); und eine
Restream-Line lässt sich gar nicht umwandeln.

Ist das Paket der Line nur für die andere Art gedacht (**Line-Arten** des
Pakets), muss das Team **Line trotzdem umwandeln** anhaken. Reseller können
eigene Lines nur umwandeln, wenn das Paket für **Alle** Line-Arten ist. Die
Umwandlung steht im **Audit-Log**.

---

## 6. Verlängern

1. In der Zeile **Aktionen › Verlängern** (oder mehrere Lines markieren und in
   der Leiste **Verlängern**).
2. Wählen:
   - **Paket**: die Laufzeit des Pakets kommt dazu. Vorausgewählt ist das
     bisherige Paket der Line.
   - **Eigene Tage** (nur Team und Reseller mit Unlimited-Plan): 1–3660 Tage.
3. Prüfen: **Aktueller Ablauf** und **Neuer Ablauf**. Reseller sehen zusätzlich
   die **Kosten** in Credits und das **Guthaben danach**, bei einem größeren
   Paket auch die **Differenz für die Restzeit**.
4. Bestätigen: „Verlängert bis {Datum}.“

Die Laufzeit kommt zum aktuellen Ablaufdatum dazu, bei einer schon
abgelaufenen Line zu heute. Eine Line, die nie abläuft, lässt sich nicht
verlängern; verlängerst du mehrere Lines, bleibt sie unverändert und das Ergebnis
zählt sie.

Verlängern mit einem **Paket** übernimmt außerdem:

- die **Max. Verbindungen** des Pakets (plus im Shop gekaufte Zusatzverbindungen),
- die **Bouquets** des Pakets, wenn das Paket welche hat (sie ersetzen die
  bisherigen; eine mit ihrem eigenen Paket verlängerte Line behält eine Auswahl
  aus den Bouquets des Pakets),
- aus einer Testline wird eine normale Line.

**Ein größeres Paket:** Ist das neue Paket pro Tag mehr wert als das bisherige,
zahlt ein Reseller dessen Preis und dazu die Differenz für die Zeit, die die Line
noch hat. So sind die zusätzlichen Verbindungen bis zum alten Ablauf nicht
umsonst. Beispiel: Die Line hat noch 15 Tage „Basic“ (30 Tage, 1 Verbindung,
1 Credit) und wird mit „Familie“ (30 Tage, 4 Verbindungen, 3 Credits) verlängert.
Kosten: 3 Credits plus (3 − 1) × 15 / 30 = 1 Credit, also 4 Credits. Keine
Differenz kosten Testlines, abgelaufene Lines und ein kürzeres Paket, das nicht
mehr Verbindungen oder Bouquets bringt. **Ein kleineres Paket** gilt sofort, und
es wird nichts erstattet.

**Eigene Tage** ändert nur das Ablaufdatum.

**Wer zahlt?** Reseller zahlen die Credits des Pakets von ihrem Guthaben. Reicht
es nicht, heißt es „Nicht genügend Credits.“ Das Team und Reseller mit
Unlimited-Plan zahlen nichts. Testpakete können Reseller nicht zum Verlängern
nutzen.

### Das Paket wechseln, ohne zu verlängern

**Aktionen › Paket wechseln…** in der Liste oder **Paket wechseln…** in der Karte
**Paket** des Formulars. Die Line bekommt sofort die Verbindungen und Bouquets des
neuen Pakets, ihr Ablauf bleibt. Von den Vorgaben des Pakets übernimmt sie die,
für die sie keinen eigenen Wert hat (Kapitel [Pakete](./pakete.md),
Abschnitt 5). Das Fenster zeigt den Preis, bevor du
bestätigst: Ein größeres Paket kostet Reseller die Differenz für die Restzeit, ein
kleineres kostet nichts, und es wird nichts erstattet. Änderungen durch das Team
sind kostenlos. Testlines haben diese Aktion nicht: Sie wechseln das Paket beim
Verlängern.

### Zusatzpakete auf einer Line

**Aktionen › Zusatzpakete…** in der Liste oder **Zusatzpakete…** in der Karte
**Paket** des Formulars öffnet die Zusatzpakete der Line (was ein Zusatzpaket
ist: Kapitel [Pakete](./pakete.md), Abschnitt 7).

- **Auf dieser Line** listet die Zusatzpakete, die die Line hat, und wann jedes
  endet. **Entfernen** beendet eines sofort. Seine Credits kommen nur zurück,
  wenn es innerhalb der **Erstattungsfrist für Credits** bezahlt wurde
  (**Einstellungen › Allgemein**); das Fenster sagt vor dem Bestätigen, ob und
  wie viel. Danach wird nichts erstattet. Ein Reseller-Konto ohne die
  Berechtigung **Lines löschen** kann ein Zusatzpaket entfernen, bekommt aber
  nichts zurück – wie bei einer Line.
- **Kann hinzugefügt werden** listet die Zusatzpakete, die zum Paket der Line
  passen, jedes mit seinem Preis pro Monat, den Tagen, für die es bezahlt wird,
  und den Credits für diese Tage. Hake eines oder mehrere an; darunter siehst
  du, wann die Line endet, die **Kosten** und das Guthaben danach.
  **Hinzufügen** zieht die Credits sofort ab. Reichen sie nicht, wird nichts
  hinzugefügt.

Eine Line mit Zusatzpaketen zeigt deren Anzahl in der Liste neben ihrem Paket.

**Verlängern:** Die Zusatzpakete der Line werden für dieselbe Zeit mitverlängert,
und das Fenster zeigt ihren Preis als eigene Zeile **Zusatzpakete**. Ein Paket
über einen oder mehrere Monate kostet für jeden Monat den Monatspreis des
Zusatzpakets; andere Laufzeiten werden nach Tagen berechnet. Unter
**Zusatzpakete mitverlängern** nimmst du den Haken bei einem Zusatzpaket weg, das
du nicht verlängern willst: Es endet dann an dem Tag, an dem die Line geendet
hätte. Reichen die Credits nicht für die Line und ihre Zusatzpakete zusammen,
wird nichts verlängert. Beim Verlängern mehrerer Lines auf einmal werden alle
ihre Zusatzpakete mitverlängert. Ein Zusatzpaket, das nicht für das Paket ist,
mit dem du verlängerst, lässt sich nicht anhaken: Es endet sofort. Eines, das du
einmal ausgelassen hast, steht beim nächsten Mal ohne Haken da und wird erst
wieder verlängert, wenn du es anhakst.

**Andere Änderungen:**

- **Paket wechseln…**: Ein Zusatzpaket, das nicht für das neue Paket ist, endet
  sofort; seine Credits kommen nur innerhalb der Erstattungsfrist zurück. Die
  anderen bleiben.
- **Line löschen** beendet ihre Zusatzpakete; was sie innerhalb der
  Erstattungsfrist gekostet haben, kommt zusammen mit den eigenen Buchungen der
  Line zurück.
- **Ablaufdatum von Hand gesetzt** (das Team, im Formular oder per
  Massenbearbeitung): Die Zusatzpakete bekommen dasselbe Ende, und niemand wird
  belastet; das Formular sagt es. Ohne Ende bleiben sie so lange wie die Line.
- **Anderer Besitzer**: Die Zusatzpakete bleiben auf der Line. Es wird nichts
  berechnet oder erstattet.
- **Ausschalten der Line** hält die Zeit des Zusatzpakets nicht an, so wie es
  die Zeit der Line nicht anhält.
- **Eine Line, die jeden Kanal bekommt** (keine eigenen Bouquets mehr, zum
  Beispiel nach dem Wechsel in ein Paket ohne Bouquets), sieht alles; ihre
  Zusatzpakete fügen dann nichts hinzu. Sie bleiben bis zu ihrem Ende und werden
  nicht verlängert.
- **Eine Verlängerung durch den Kunden** im Kundenbereich führt die
  Zusatzpakete der Line auf, angehakt, mit ihren Preisen. Die angehakten werden
  mit der Line verlängert; eines, bei dem der Kunde den Haken entfernt, oder
  eines ohne Shop-Preis endet an dem Tag, an dem die Line geendet hätte, und der
  Kunde erfährt das vor dem Bezahlen. Siehe [Pakete](./pakete.md), Abschnitt 7,
  „Zusatzpakete im Shop“.

---

## 7. Zugriff einschränken

Im Formular der Line (**Bearbeiten**) gibt es den Bereich
**Zugriff einschränken**. Alle Felder sind optional; leere Felder erlauben alles.
Geprüft wird bei Login, Playlist, API und Stream-Start. Eine Ausnahme ist die
Guide-Datei für Apps (`xmltv.php` oder der Guide-Link in der Playlist): Für sie
gelten nur **Erlaubte IPs / Netze** und **Erlaubte Länder**, weil manche Apps sie
von eigenen Servern abrufen lassen.

Unter **IP-, Länder- und App-Grenzen**:

| Feld | Wirkung |
|---|---|
| **Erlaubte IPs / Netze** | Eine pro Zeile, z. B. `203.0.113.7` oder `198.51.100.0/24`. Achtung: Mobil- und Heimanschlüsse wechseln oft ihre IP. |
| **Erlaubte Länder** | Länder anhand der IP-Adresse. Leer = **Alle Länder**. |
| **Erlaubte Apps (User-Agent)** | Einer pro Zeile, ein Teil des User-Agents, Groß-/Kleinschreibung egal (z. B. `TiviMate`). Nicht bei MAG-Lines. |

Pro Liste sind höchstens 50 Einträge erlaubt. Die eigenen Länder einer Line
gehen der Länderregel des Panels (**Einstellungen › Länder**) vor.

Eine neue Line beginnt mit den **Vorgaben für Lines** ihres Pakets: **Erlaubte
Länder**, **Erlaubte Apps (User-Agent)**, **ISP-Sperre** und **VPN erlauben**.
Das Formular trägt sie ein, sobald du das Paket wählst, und du änderst, was
diese Line anders haben soll. Bei einer bestehenden Line nennt die Karte, was
noch „Aus dem Paket, nicht an dieser Line selbst gesetzt“ ist. Sobald du der
Line einen anderen Wert gibst, ist er ihr eigener, und ein späterer Paketwechsel
lässt ihn unberührt (Kapitel [Pakete](./pakete.md), Abschnitt 5).

Außerdem:

- **ISP-Sperre**: Die Line funktioniert nur über den Internetanbieter, über den
  sie zuerst genutzt wird. Das verhindert geteilte Logins über mehrere Haushalte.
  Darunter steht, an welchen Anbieter sie **Gebunden an** ist. Wechselt der
  Kunde den Anbieter, klicke **Zurücksetzen**.
- **VPN erlauben** (nur Team): Die Line ist von der VPN-/Proxy-Sperre in den
  Einstellungen ausgenommen.

### Auslieferung

Die Karte **Auslieferung** im Formular der Line ist nur für das Team. Sie legt
fest, wie die Line ausgeliefert wird. Eine Line hat diese drei Werte aus ihrem
Paket, wie die Zugriffsregeln oben, bis du ihr einen anderen gibst.

| Feld | Wirkung |
|---|---|
| **Bevorzugter Stream-Server** | Zuschauer der Line gehen zu diesem Server, wenn er das Gewünschte ausliefern kann und Platz hat. Sonst gilt die normale Auswahl: Ein Server, der weg, voll oder in Wartung ist oder den Kanal nicht führt, lässt nie einen Zuschauer ohne Bild. **Keiner: die normale Auswahl** schaltet das aus. |
| **Ausgabeformate** | **MPEG-TS**, **HLS** und **Webplayer**, am Anfang alle angehakt; mindestens eines bleibt angehakt. |
| **Wenn alle Verbindungen belegt sind** | Was passiert, wenn ein anderer Zuschauer spielen will, siehe unten. |

**Ausgabeformate** gelten für Kanäle und Catch-up. Playlists und die Player-API
bieten nur an, was angehakt ist. Eine Anfrage ohne Format bekommt eines der
angehakten; eine Anfrage nach einem anderen Format wird mit „Diese Line kann in
diesem Format oder Player nicht abgespielt werden.“ abgewiesen und steht unter
**Monitor › Abweisungen** als **Ausgabeformat nicht erlaubt**. Das Formular warnt,
bevor du etwas aussperrst: Ohne **Webplayer** spielt der Webplayer im
Kundenbereich für die Line keine Kanäle und kein Catch-up, und ohne **MPEG-TS**
und **HLS** bekommt keine App ein Bild, und die Line hat keine Playlist.
MAG-Lines sind nicht betroffen: Eine Box spielt auf ihrem Portal immer.
Restream-Lines sind ebenfalls nicht betroffen. Eine eigene App, die das Panel
nach einem Link fragt, bekommt ihn in einem angehakten Format, egal welches sie
angefragt hat.

> **Webplayer ist kein Schutz.** Der Webplayer sagt dem Panel, dass er der
> Webplayer ist; eine App kann dasselbe sagen und bekommt dann HLS, und sonst
> nichts. Hake **Webplayer** ab, um Kunden aus dem Player im Kundenbereich
> herauszuhalten, nicht um das Kopieren eines Streams zu verhindern.

**Wenn alle Verbindungen belegt sind:**

| Auswahl | Wirkung |
|---|---|
| **Die neue abweisen** | Die Vorgabe. Eine andere Adresse wird abgewiesen, bis eine Verbindung frei ist. |
| **Die neue spielt, die älteste endet** | Eine andere Adresse kommt hinein, und die zuerst geöffnete Verbindung endet. |
| **Die neue spielt, die am längsten laufende endet** | Eine andere Adresse kommt hinein, und die Adresse, die am längsten ohne Pause schaut, endet. |
| **Ein Zuhause: ein anderes Zuhause wird abgewiesen** | Alle Verbindungen immer nur in einem Zuhause. Solange dort jemand schaut, wird ein anderes Zuhause abgewiesen, auch wenn Verbindungen frei sind. |
| **Ein Zuhause: ein anderes Zuhause übernimmt** | Wie zuvor, aber ein anderes Zuhause kommt hinein und beendet alles, was das erste spielt. |

**Was ein Zuhause ist.** Eine IPv4-Adresse oder ein IPv6-/64-Netz. Ein Gerät,
das beides hat, ist ein Zuhause: Das Panel lernt je Line, welche IPv4-Adresse
und welches IPv6-Netz zusammengehören, vom Gerät selbst, und vergisst es einen
Tag, nachdem es sie zuletzt zusammen gesehen hat. Bis es das weiß, zählen eine
IPv4- und eine IPv6-Adresse als ein Zuhause, solange die Line eine Verbindung
frei hat, und für den Zweifel wird niemand abgewiesen oder beendet. Was diese
Regel nicht sehen kann:

- **Haushalte, die sich eine Adresse teilen,** zählen als ein Zuhause: Kunden
  eines Providers, der viele Haushalte hinter eine Adresse legt (Carrier-Grade
  NAT), und alle hinter demselben VPN-Server.
- **Ein Handy im Mobilfunk** ist ein anderes Zuhause als das WLAN, das es
  verlassen hat. Ein Zuschauer, der vom WLAN in den Mobilfunk wechselt, kommt
  hinein, sobald seine letzte Verbindung als still erkannt ist: bei HLS nach
  etwa 12 bis 25 Sekunden (längere Stücke brauchen länger), bei MPEG-TS nach
  wenigen Sekunden.
- **Ein VPN** gibt einem Gerät eine andere Adresse: Es ist ein anderes Zuhause,
  solange es an ist.

Gut zu wissen:

- Ein Zuschauer schaltet um wie immer, bei jeder Regel: Sein neuer Kanal nimmt
  den Platz des bisherigen ein, wird nie abgewiesen und wartet nie, und nichts
  von einem anderen Zuschauer endet dafür.
- Ein Gerät, das durch eine Regel seine Verbindung verloren hat, bekommt keine
  zurück, solange die anderen schauen, egal wie oft es es versucht. So beenden
  sich zwei Geräte, die ihren Kanal von selbst wieder öffnen, nicht abwechselnd:
  Das zweite spielt weiter, das erste liest „Alle Verbindungen dieser Line sind
  belegt: Ein anderes Gerät hat diese übernommen. Sie läuft hier wieder, sobald
  das andere Gerät stoppt.“ Stoppt das andere Gerät oder ist eine Verbindung
  frei, spielt es sofort. Wer zum ersten Gerät zurückgeht, bekommt die Line,
  wenn dieses Gerät es 15 Minuten lang nicht versucht hat; ein Gerät, das es von
  selbst immer wieder versucht, bekommt sie nie.
- Nichts endet, bevor die neue Verbindung ihren Platz hat: Ein Player, der
  einen Link nur ansieht oder dessen Start scheitert, beendet niemanden.
- Die Regel gilt auf allen Stream-Servern und für Kanäle, Filme, Serien,
  Catch-up und Aufnahmen. Restream-Lines haben keine Regel.
- Ein Zuschauer, den die Regel abweist, liest den Grund oder sieht das
  Status-Video **Zu viele Geräte**, wenn es an ist. Unter **Abweisungen** heißen die Gründe
  **in einem anderen Zuhause in Benutzung (Ein Zuhause)** und **Verbindung von anderem
  Gerät übernommen**.
- **Live-Verbindungen** und das Fenster **Verbindungen** einer Line sagen, wenn
  ein Zuschauer nicht auf dem bevorzugten Server der Line ist, und warum: Er ist
  weg oder nimmt keine Zuschauer, er führt den Kanal nicht, oder er hatte keinen
  Platz.

---

## 8. Weitere Aktionen

In der Zeile unter **Aktionen**:

| Aktion | Was sie tut |
|---|---|
| **Verlängern** | Abschnitt 6. |
| **Paket wechseln…** | Ein anderes Paket, ohne zu verlängern (Abschnitt 6). |
| **IP-Verlauf** | Von wo die Line genutzt wurde (Apps, Playlist, Streams): IP-Adresse, Client, zuletzt gesehen, Zugriffe. Oben die Zusammenfassung der letzten 24 Stunden. Darunter **Zuletzt abgelehnt**: die letzten 20 Ablehnungen der letzten 7 Tage mit dem Grund (z. B. **zu viele Verbindungen**, **falsches Passwort**, **abgelaufen**), der IP-Adresse und dem Zeitpunkt. Reseller sehen das bei ihren eigenen Lines. |
| **Wiedergabe-Verlauf** | Welche Sender, Filme und Folgen die Line gesehen hat, wann und wie lange, das Neueste zuerst. Leer, bis das Team unter **Einstellungen › Daten & Logs** **Aufzeichnen** einschaltet. Die Zeiten sind auf etwa zwei Minuten genau, und was du selbst über **Als Kunde ansehen** abspielst, zählt zur Line. Reseller sehen das bei ihren eigenen Lines. |
| **Als Kunde ansehen** | Öffnet den Kundenbereich so, wie der Kunde ihn sieht. |
| **Set-Top-Box…** | Nur bei Lines mit Set-Top-Box: eine Nachricht auf den Bildschirm, Portal neu laden, Box neu starten oder Kanal öffnen (siehe unten). |
| **Fingerprint** (nur Team) | Blendet für etwa 30 Sekunden einen Text (z. B. den Benutzernamen) in das Bild des Kanals ein, den die Line gerade schaut. Taucht ein Restream auf, zeigt der Text, wer ihn weitergibt. |
| **Löschen** | Playlists und laufende Streams funktionieren sofort nicht mehr. Das kann nicht rückgängig gemacht werden. |

**Gerade laufende Verbindungen trennen:** Klick auf die Anzeige in der Spalte
**Verbindungen**, dann bei der Verbindung **Trennen**.

**Deaktivieren und aktivieren:** im Menü **Aktionen** der Line, **Deaktivieren**
(nach einer Rückfrage) oder **Aktivieren**, oder im Formular über **Status**.
Sperren: nur im Formular. Ändern sich Status,
Passwort oder Benutzername, werden alte Sitzungen und Playlists sofort ungültig.
Nach einer Umbenennung braucht der Kunde in Playlists und Apps den neuen Namen.

**Credits beim Löschen:** Löschst du eine Line kurz nach dem Erstellen oder
Verlängern, bekommt der Reseller die Credits zurück. Wie lange das geht,
stellst du unter **Einstellungen › Allgemein** bei
**Erstattungsfrist für Credits** ein (Standard 30 Minuten, 0 = nie). Der
Löschdialog sagt dir dann, wie viele Credits zurückgehen.

### Die Set-Top-Box einer Line

Hat eine Line eine Set-Top-Box, öffnet **Set-Top-Box…** im Menü **Aktionen** der
Line, oben auf der Seite der Line und neben der Box unter **Geräte** im Formular
der Line ein Fenster für alles, was du ihr senden kannst. Oben steht
**Die Box ist an**, wenn die Box in den letzten 3 Minuten beim Panel
nachgefragt hat, sonst **Kein Lebenszeichen der Box in den letzten 3 Minuten**.
Wähle unter **Was gesendet wird**:

| Was gesendet wird | Was passiert | Wo es funktioniert |
|---|---|---|
| **Nachricht auf dem Bildschirm** | Ein Text liegt über dem laufenden Bild, bis der Zuschauer ihn bestätigt (siehe unten). | Portal des Panels sowie Boxen und Apps, die die Nachrichten des Portal-Protokolls anzeigen. |
| **Portal neu laden** | Die Box lädt ihr Portal neu, mit den Kanallisten und Einstellungen von jetzt. | Portal des Panels und Boxen im Protokoll-Modus; die meisten Apps übergehen es. |
| **Box neu starten** | Die Box startet nach einer Rückfrage neu, als wäre sie aus- und eingeschaltet worden. | MAG-kompatible Boxen, mit dem Portal des Panels und im Protokoll-Modus. Ein Emulator oder eine App ohne Neustart meldet das oder übergeht den Befehl. |
| **Kanal öffnen** | Die Box schaltet im Vollbild auf den **Kanal**, den du wählst. Nur Kanäle der Line; Erwachsenen-Kanäle lassen sich vom Panel aus nicht öffnen. | Portal des Panels und Boxen im Protokoll-Modus, die die Kanalnummer erhalten; die meisten Apps übergehen es. |

Ein Befehl wartet 15 Minuten auf die Box. Eine Box, die später eingeschaltet
wird, bekommt ihn nicht mehr: Eine Box, die nächste Woche angeht, startet also
nicht neu. Eine eingeschaltete Box fragt alle ein bis zwei Minuten nach. Damit
niemand eine Box beschäftigt halten kann:

- Jeder Befehl wird einmal ausgegeben, und pro Line wartet immer nur ein
  Befehl. Sende den nächsten, wenn die Box den ersten abgeholt hat, oder zieh
  ihn zurück.
- Dieselbe Art Befehl kommt erst nach einer Pause wieder, egal wer sendet:
  **Box neu starten** nach 10 Minuten, **Portal neu laden** nach 2 Minuten,
  **Kanal öffnen** nach 10 Sekunden.
- Solange eine Nachricht auf dem Bildschirm steht, bekommt die Box keinen
  Befehl: Der Zuschauer liest erst, dann startet die Box neu.

**Zurückziehen** neben einem wartenden Befehl nimmt ihn zurück, solange keine
Box ihn abgeholt hat.

Unter **Bisher gesendet** siehst du, was aus jeder Nachricht und jedem Befehl
wurde:

| Stand | Bedeutung |
|---|---|
| **Wartet** | Die Box hat ihn noch nicht abgeholt. |
| **Gesendet** | Die Box hat ihn abgeholt, mit Zeitpunkt und ob das Portal des Panels oder ein Protokoll-Client es war. |
| **Bestätigt** | Die Box hat gemeldet, dass sie es getan hat. Das Portal des Panels meldet das immer, andere Clients nicht immer. |
| **Nicht online** | In der Wartezeit hat keine Box gefragt. |
| **Zu alt** | Die Box hat gemeldet, dass sie das nicht kann, oder sie zeigt noch eine Portal-Seite von vor dieser Funktion: Schalte sie einmal aus und ein. |
| **Kanal fehlt** | Der Kanal ist nicht mehr in der Liste der Box (seither aus der Line entfernt oder dort gesperrt). |
| **Zurückgezogen** | Du hast ihn zurückgenommen, bevor eine Box ihn abgeholt hat. |

Boxen, die nicht das Portal des Panels nutzen, sondern ihre eigene Oberfläche
oder eine App (Protokoll-Modus), bestätigen Befehle nicht: **Gesendet** ist der
letzte Stand, den du siehst, und das Fenster sagt das.

Jedes Konto kann pro Stunde Befehle an 20.000 Lines senden; jede Line einer
Massenaktion zählt. Nach 30 Tagen verschwinden die Einträge.

Unter **Die Line** hat das Fenster außerdem **Deaktivieren** oder **Aktivieren**
(damit eine Box nichts mehr abspielt) und **Live-Verbindungen** (um zu beenden,
was sie gerade abspielt).

#### Nachricht auf dem Bildschirm

Eine Nachricht, z. B. „Wir haben dein Paket umgestellt.“, liegt über dem
laufenden Bild, bis der Zuschauer sie bestätigt.

1. Unter **Was gesendet wird** **Nachricht auf dem Bildschirm** wählen.
2. **Nachricht** eintragen: reiner Text, bis zu 500 Zeichen.
3. Unter **Auf die Box warten** wählen, wie lange die Nachricht gilt (Vorgabe
   7 Tage). Wird die Box in dieser Zeit nicht eingeschaltet, verfällt sie.
4. **Senden**.

Die Nachrichten der Line stehen unter **Bisher gesendet** mit diesen Ständen:

| Stand | Bedeutung |
|---|---|
| **Ausstehend** | Die Box hat sie noch nicht abgeholt. |
| **Zugestellt** | Die Box hat sie abgeholt, mit Zeitpunkt. Ob jemand sie gelesen hat, weiß das Panel nicht. |
| **Verfallen** | Die Box hat sich in der Wartezeit nicht gemeldet. |

Jede Nachricht kommt einmal, auch wenn die Box danach neu startet. Für eine Line
können höchstens 5 Nachrichten warten, und jedes Konto kann 60 Nachrichten pro
Stunde senden; eine Nachricht an viele Lines zählt als eine. Nach 30 Tagen
verschwinden die Einträge.

> **Apps mit Portal-Zugang:** Nicht jede App, die sich wie eine Box anmeldet,
> zeigt Nachrichten an. Auch dann steht dort **Zugestellt**, sobald die App sie
> abgeholt hat.

### Viele Lines auf einmal

Markiere Lines in der Liste. In der Leiste erscheinen **Aktivieren**,
**Deaktivieren**, **Verlängern**, **Zugriff einschränken**, **18+**, **Set-Top-Box** und **Löschen**, für das Team außerdem
**Verbindungen**, **Ablaufdatum**, **Bouquets**, **Inhaltssprache** und **Besitzer** (Lines zu einem
Reseller verschieben). Jede Aktion fragt nach und endet mit **Auf {n} anwenden**.
Beim **Löschen** gehen Credits wie beim einzelnen Löschen innerhalb der
Erstattungsfrist zurück. **Verlängern** beginnt mit **Eigenes Paket jeder
Line**: Jede Line wird mit ihrem jetzigen Paket verlängert. Du kannst auch ein
Paket für alle wählen.
Verlängern kostet Reseller dabei die Credits des Pakets für jede Line, dazu die
Differenz für Lines, die ein kleineres Paket hatten; der Dialog zeigt vorher die
Summe. Konnten einige Lines nicht geändert werden, bleiben nur diese ausgewählt:
Behebe den Grund und starte die Aktion noch einmal, die anderen werden nicht
doppelt geändert.

**Set-Top-Box** sendet eine Nachricht oder einen Befehl und erreicht nur Lines
mit Set-Top-Box. Die anderen werden übersprungen, das Ergebnis zählt sie. Die
Boxen holen einen Befehl der Reihe nach ab, zehn pro Sekunde, damit nicht viele
Boxen im selben Moment laden oder neu starten. Bei **Kanal öffnen** wählst du
unter den Kanälen der ersten gewählten Line; Lines ohne ihn stehen unter den
fehlgeschlagenen. **Box neu starten** fragt vorher nach und nennt die Zahl der
Boxen. Ein Befehl an viele Lines läuft im Hintergrund; sein Fenster hat
**Wartende Befehle zurückziehen**: Das hält ihn an und nimmt zurück, was noch
keine Box abgeholt hat. Boxen, die den Befehl schon abgeholt hatten, führen ihn
aus.

**Zugriff einschränken** setzt **Erlaubte Länder**, **Erlaubte IPs / Netze**,
**Erlaubte Apps (User-Agent)**, **ISP-Sperre** und, für das Team, **VPN
erlauben** für alle ausgewählten Lines. Jedes Feld steht auf **Unverändert
lassen**, bis du es änderst. Das Fenster zählt, wie viele Lines sich ändern,
bevor du anwendest (Kapitel
[Massenbearbeitung und Werkzeuge](./massenbearbeitung-und-werkzeuge.md),
Abschnitt 4). Für das Team hat das Fenster außerdem die Gruppe
**Auslieferung**: **Bevorzugter Stream-Server**, **Ausgabeformate** und **Wenn
alle Verbindungen belegt sind** (Abschnitt 7).

Für noch größere Änderungen gibt es **Kunden & Verkauf › Massenbearbeitung**.

---

## 9. Was Reseller anders sehen

Reseller sehen nur ihre eigenen Lines und die aller Konten unter ihnen, in jeder
Tiefe. Außerdem:

- Eine neue Line entsteht immer aus einem **Paket**. Ablaufdatum, Verbindungen,
  Testkonto und Besitzer kommen aus dem Paket und sind nicht änderbar.
- **Bouquets** (neue Line und **Bearbeiten**): Reseller sehen nur die Bouquets
  des Pakets der Line, bei einer neuen Line alle angehakt. Sie können welche
  abhaken und wieder anhaken, aber keine anderen hinzufügen, und mindestens eines
  bleibt angehakt. Bouquets, die du der Line zusätzlich gegeben hast, bleiben,
  wenn ein Reseller seine Auswahl ändert. Ein Paket ohne Bouquets lässt keine
  Wahl.
- Ändern können Reseller: Benutzername, Passwort, Notizen, Sprache, Status
  (**Aktiv** / **Deaktiviert**), Erwachseneninhalte mit PIN, die Jugendschutz-PIN einer Box,
  **Inhaltssprache**, **Titel in mehreren Sprachen**, die Grenzen unter
  **Zugriff einschränken** und die **ISP-Sperre**. Die letzten beiden nur mit
  der Berechtigung **Line-Einschränkungen ändern**, und ein Reseller ohne
  **Line-Passwörter sehen** liest ein Passwort nur einmal, wenn er es setzt
  (Kapitel [Reseller und Credits](./reseller-und-credits.md), Abschnitt 2).
- Die Karte **Auslieferung** ist für das Team: Reseller sehen sie und ihre
  Werte nicht, im Panel und in der API, und können sie nicht ändern, auch nicht
  in einer Massenbearbeitung.
- **Set-Top-Box** (Nachrichten und Befehle) geht an die eigenen Lines und die der Konten darunter.
- Das Formular zeigt die Kosten und das Guthaben danach. Reicht das Guthaben
  nicht, lässt sich die Line nicht speichern.
- Reseller mit Unlimited-Plan zahlen nichts und dürfen ein beliebiges
  Ablaufdatum wählen.

---

## 10. Einblendungen

Eine Einblendung sehen Zuschauer einige Sekunden über dem Bild eines
Live-Senders: eine Ankündigung, die du schreibst, oder die Erinnerung, dass ihre
Line endet. Filme, Serien und Catch-up zeigen keine. Alles ist aus, bis du es
einschaltest. Die Seite steht unter **Kunden & Verkauf › Einblendungen**; dein
Team braucht das Recht **Lines & Pakete**.

### Eine Ankündigung

1. Klicke auf **Neue Ankündigung** und gib ihr einen **Namen**; nur du und dein
   Team sehen ihn.
2. Schreib den Text, höchstens 160 Zeichen. **EN**, **TR**, **DE**, **FR** und
   **ES** sind die fünf Sprachen; eine fett gedruckte hat einen Text. Eine Line
   sieht ihre Sprache, und ohne Text darin die Sprache des Panels. Lateinische,
   griechische und kyrillische Buchstaben gehen, arabische und hebräische nicht:
   Die Seite nennt dann die Zeichen. ₺ erscheint als TL und ẞ als SS; Player, die
   die Einblendung selbst zeichnen, zeigen beide so, wie du sie geschrieben hast.
3. Wähle die **Position** und prüfe die **Vorschau**.
4. Setze **Beginn** und **Ende**, wenn sie nur eine Zeit lang gilt, wie oft sie
   erscheinen darf (**Mal am Tag je Line**, 1 bis 24) und die **Dauer** (5 bis 30
   Sekunden).
5. Unter **Empfänger** wählst du **Pakete**, **Bouquets**, **Reseller**,
   **Server**, **Länder** und **Sender**. Leer gelassen sehen sie alle; sind
   mehrere ausgefüllt, muss eine Line zu allen passen.
6. Schalte **Diese Ankündigung zeigen** ein und klicke auf **Speichern**.

Schreib nichts Persönliches: Alle Empfänger sehen denselben Text. In der Liste
sagt **Status**, ob sie **Läuft**, **Geplant**, **Beendet** oder **Aus** ist, und
**Zuschauer**, wie viele Lines sie in den letzten 90 Tagen gesehen haben, jede
einmal am Tag gezählt. Das Panel behält nur, was es für „Mal am Tag“ braucht:
welche Line heute und gestern welche Einblendung gesehen hat. Eine Line zählt,
wenn sie mindestens drei Sekunden der Einblendung gesehen hat, bei einer kürzeren
die Hälfte. Schaltest du eine Ankündigung aus oder löschst sie, endet sie auch
dort, wo sie gerade zu sehen ist; im Web-Player bleibt sie bis zum Ende ihrer
Sekunden.

### Die Erinnerung an die Verlängerung

**Zuschauer vor dem Ende ihrer Line erinnern** zeigt einmal am Tag einen Text, an
den **Tagen vor dem Ende**, die du einträgst, zum Beispiel 7, 3 und 1. Lass den
Text leer, um den des Panels zu nehmen („Ihr Abo endet in 3 Tagen.“); in
deinem eigenen Text wird **{days}** zur Zahl der Tage. Darunter steht die
**Adresse zum Verlängern**. Zuschauer tippen sie ab, halte sie also kurz.

Kunden eines Resellers sehen deine Adresse nicht: Sie würden sonst bei dir
verlängern statt beim Reseller. Sie sehen die Erinnerung ohne Adresse oder mit
der des Resellers. **Diese Adresse auch Kunden von Resellern zeigen** ändert das
für Reseller ohne eigene Adresse.

Testlines sehen die Erinnerung nur mit **Auch Testlines erinnern**. Unter **Keine
Erinnerung für** nimmst du Pakete, Reseller und einzelne Lines aus. Ein Reseller
mit der Berechtigung **Eigene Erinnerung an die Verlängerung** schreibt für seine
eigenen Lines Text und Adresse selbst. Was sie geschrieben haben, siehst du unter
**Erinnerungen der Reseller**. Lines ohne Ablaufdatum, Lines, die nicht
aktiv sind, und noch nicht eingelöste Aktivierungscodes werden nie erinnert.

### Jetzt auf einer Line zeigen

**Jetzt auf einer Line zeigen…** ist für den Blick auf deinem eigenen Gerät.
Öffne mit einer eigenen Line einen Live-Sender, wähle diese Line und klicke auf
**Zeigen**. Die Einblendung erscheint innerhalb von etwa einer Minute, auch
solange sie ausgeschaltet ist, und wird nicht gezählt. Lass das Fenster offen: Es
sagt dir, wenn sie gezeigt wurde, und wenn sie auf diesem Sender oder Server
nicht geht, warum.

### Wann und wo Einblendungen erscheinen

- Eine Einblendung kommt, wenn ein Zuschauer mindestens 30 Sekunden auf einem
  Sender ist, und eine Line sieht zwei Einblendungen mit mindestens zehn Minuten
  Abstand. Das Umschalten wird dadurch nicht langsamer.
- Der Web-Player und das Portal für Set-Top-Boxen zeichnen die Einblendung
  selbst. Apps können das mit der Adresse `/api/line/cards` auch (Kapitel
  [API & WHMCS](./api-und-whmcs.md)).
- Für jede andere App macht der Stream-Server eine Kopie des Senders mit der
  Einblendung im Bild, solange sie dauert. Alle Zuschauer des Senders, die sie
  sehen sollen, teilen sich eine Kopie, und sie öffnet keine weitere Verbindung
  zu deinem Anbieter. Beim Wechsel in die Kopie kann das Bild einen Moment stehen
  bleiben, meist 0,3 Sekunden; der Ton läuft weiter. Sonst ändert sich am Sender
  nichts: Alle Tonspuren, Untertitel und der Teletext bleiben, wie sie sind.
- Bleibt eine Kopie hängen, kommt sie zu spät oder wechselt die Quelle des
  Senders, endet sie, und der Zuschauer ist nach höchstens rund einer halben
  Sekunde Standbild wieder auf dem Sender, bei einer Verbindung, die kaum
  schneller ist als der Sender, nach bis zu anderthalb. Ist ein Server für einen Sender zu
  langsam, lässt das Panel diesen Sender 15 Minuten lang in Ruhe.
- Eine Kopie braucht Prozessorzeit. **Kopien gleichzeitig je Server** (2, solange
  du nichts änderst) ist die Grenze; die Kopien zählen auch in den Grenzen der
  Karte **Transcoding** des Servers. Ist nichts frei, kommt die Einblendung
  später. Bekommt der Server inzwischen viel zu tun, endet die Kopie, und die
  Sender laufen weiter.
- Mit wenigen Kopien dauert es eine Weile, bis alle eine Einblendung gesehen
  haben, denn jede Kopie dient einem Sender. Ein Beispiel: 1.000 Zuschauer auf
  300 Sendern eines Servers, 2 Kopien, 10 Sekunden. Nach 20 Minuten hat sie rund
  die Hälfte gesehen, nach 40 fast jeder. Beginne eine Ankündigung zu einer
  Wartung also früh genug, oder erlaube mehr Kopien.
- Von manchen Sendern ist keine Kopie möglich: bei MPEG-2-Bildern, bei H.265 auf
  einem Server mit weniger als 8 Prozessorkernen, bei Sendern mit
  **Direkter Stream** oder **Direkte Quelle** und bei Sendern, deren Keyframes mehr als 2
  Sekunden auseinanderliegen. Für MPEG-2 und H.265 gibt es einen anderen Weg.
  Schalte **Vor dem Sender zeigen, wo
  keine Kopie möglich ist** ein, dann sieht der Zuschauer beim nächsten Start des
  Senders rund 7 Sekunden ein Standbild mit der Einblendung. Ohne den Schalter
  sehen diese Zuschauer sie nicht. Player, die HLS nutzen, bekommen das Standbild
  nicht.
- Radiosender und Restream-Lines bekommen nie Einblendungen. Ist der Player
  eines Zuschauers gerade auf einer kleineren Qualität (**Niedrigere Qualitäten**),
  kommt sie, wenn er wieder auf der vollen ist.
- Stream-Server brauchen die aktuelle Version und FFmpeg. Die Seite sagt, wenn
  einige nichts einblenden können.

---

## 11. Häufige Fragen

**Der Kunde kann sich nicht anmelden.**
Prüfe in der Liste den Status (**Abgelaufen**, **Deaktiviert**, **Gesperrt**)
und im Formular **Zugriff einschränken**: Passt seine IP, sein Land, seine App?
Ist die **ISP-Sperre** an einen anderen Anbieter gebunden, klicke
**Zurücksetzen**.

**Der Kunde kann auf einem weiteren Gerät nicht schauen.**
Vermutlich laufen schon so viele Streams wie **Max. Verbindungen** erlaubt. Klicke auf
die Spalte **Verbindungen** und trenne alte Verbindungen, oder erhöhe die Zahl.

**Ich habe das Passwort geändert, jetzt geht die App nicht mehr.**
Das ist so gewollt: Alte Sitzungen und Playlists werden ungültig. Gib dem
Kunden die neuen Daten aus **Zugriff**.

**Die Box meldet sich nach einem Tausch nicht mehr an.**
Die MAG-Line ist an die alte Box gebunden. Öffne **Zugriff**, unter **Geräte**
**Lösen**. Die nächste Box meldet sich dann mit dem neuen Gerätecode an.

**Ein Reseller hat keine Paketauswahl.**
„Keine Pakete verfügbar. Bitte deinen Anbieter, eines freizuschalten.“ Es gibt
kein aktiviertes Paket. Lege unter **Kunden & Verkauf › Pakete** eines an oder
aktiviere eines.

**Neben der Line steht „Geteilt?“.**
Die Line wurde in den letzten 24 Stunden aus mehr IPs oder Ländern genutzt, als
die Sharing-Grenzen erlauben. Sieh dir unter **IP-Verlauf** an, woher die
Zugriffe kommen.
