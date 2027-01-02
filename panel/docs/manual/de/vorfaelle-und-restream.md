---
description: "Vorfälle in IPTV OS von der ersten Warnung bis zur Lösung betreuen, Restream-Verdacht prüfen und den Stream-Zustand einstellen."
---

# Vorfälle, Restream-Verdacht und Stream-Zustand

In diesem Kapitel geht es um drei Arten, auf die dich das Panel auf Probleme
hinweist:

- **Vorfälle** sammeln, was im Betrieb schiefgeht, von der ersten Warnung bis
  das Problem vorbei ist.
- **Restream-Verdacht** listet Lines, die aussehen, als würde jemand sie
  weiterleiten oder weiterverkaufen.
- **Stream-Zustand** legt fest, wann ein Kanal als instabil gilt.

Das durchgehende Beispiel: Der Load Balancer „LB Frankfurt“ fällt nachts aus,
und die Line `muster-kunde` taucht mit 70 Punkten unter **Restream-Verdacht**
auf.

Im Menü findest du **Vorfälle** (BETA) unter **Überwachung**;
**Restream-Verdacht** ist ein Reiter dieser Seite, neben **Offen**, **Gelöst**
und **Wartung** (die alte Adresse `/restream` führt dorthin; Wartungsfenster:
Kapitel [Statusseite & Wartung](./statusseite.md)). Den **Stream-Zustand**
findest du unter **Einstellungen › Streaming**. Alle drei gibt es nur für das
Team. Ein Team-Konto, das nur die Lines lesen darf, sieht unter **Vorfälle**
allein den Reiter **Restream-Verdacht**.

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **Vorfall** | Ein Problem mit Verlauf: wann es anfing, wie oft es auftrat, wer es übernommen hat und wann es vorbei war. |
| **Übernehmen** | Du zeigst deinem Team, dass sich jemand kümmert. Die Erinnerungen hören auf. |
| **Lösen** | Du schließt den Vorfall von Hand, optional mit einer Notiz. |
| **Punkte** | Die Bewertung einer Line unter **Restream-Verdacht**, von 0 bis 100. |
| **Als unbedenklich markieren** | Eine Line wird nicht mehr als Verdacht gemeldet. |

Die Kurzform:

> **Vorfälle öffnen und schließen sich von selbst. Du übernimmst sie, damit dein
> Team Bescheid weiß. Beim Restream-Verdacht sperrt das Panel nichts
> automatisch – du entscheidest.**

---

## 2. Vorfälle

„Was schiefging und schiefgeht – Server, Domains, Kanäle, Anbieter – von der
ersten Warnung bis es vorbei ist. Übernimm einen Vorfall, und die stündlichen
Erinnerungen enden.“

### 2.1 Zuerst: einen Kanal für Benachrichtigungen einrichten

Steht oben „Noch kein Kanal erhält die Systemwarnungen – Vorfälle werden
erfasst, aber niemand wird benachrichtigt.“, klicke auf **Kanal hinzufügen**. Du
landest unter **Einstellungen › Benachrichtigungen** und richtest dort Telegram,
E-Mail oder einen Webhook ein. Ohne Kanal erfährst du von einem Vorfall nur,
wenn du ins Panel schaust.

### 2.2 Die Seite

Oben stehen vier Kacheln:

| Kachel | Bedeutung |
|---|---|
| **Jetzt offen** | Offene und übernommene Vorfälle, darunter „{n} kritisch“ |
| **Letzte 30 Tage** | Vorfälle, die in den letzten 30 Tagen geöffnet wurden |
| **Zeit bis zur Lösung** | Wie lange es im Schnitt bis zur Lösung dauerte, letzte 30 Tage |
| **So funktioniert es** | **Automatisch**: „von den Warnungen geöffnet, geschlossen, wenn das Problem weg ist“ |

Darunter liegen die Tabs **Offen** und **Gelöst** mit den Spalten **Status**,
**Was**, **Geöffnet** und **Dauer**. Unter dem Titel steht die Art: **Server und
Dienste** oder **Kanäle**. Tritt ein Problem mehrfach auf, steht die Zahl dabei
(z. B. „3×“). Die Seite lädt alle 30 Sekunden neu. Die Zahl im Menü zählt
offene und übernommene Vorfälle.

Ist kein Vorfall offen, das Dashboard zeigt aber ein Problem, listet der Tab
**Offen** es ebenfalls auf, darunter steht **Kein offener Vorfall**. „Nichts
offen – alles läuft.“ steht nur da, wenn auch das Dashboard kein Problem zeigt.

Den Status zeigt ein Kennzeichen: **Warnung**, **Kritisch** (blinkt, solange
niemand den Vorfall übernommen hat), **Übernommen** oder **Gelöst**.

### 2.3 Wann ein Vorfall entsteht

Vorfälle eröffnet das Panel selbst. Von Hand anlegen kannst du keine.

| Quelle | Beispiele | Geschlossen wird er … |
|---|---|---|
| **Server und Dienste** | CPU, Arbeitsspeicher oder Festplatte über der Grenze, Server nicht erreichbar, Stream-Server antwortet nicht, Fehler bei EPG oder Provider-Playlist (die Liste aus dem Zustandsbanner, Kapitel [Dashboard & Statistiken](./dashboard-und-statistiken.md)) | wenn das Problem zwei Minuten lang weg ist |
| **Provider-Konten** | Login abgelehnt, Line des Providers abgelaufen, alle Verbindungen belegt, läuft bald ab | von selbst, wenn die Meldung einen Tag lang nicht mehr kommt |
| **Domains** | Domain nicht erreichbar, Zertifikat läuft ab | wenn die Domain wieder erreichbar ist bzw. nach einigen Stunden ohne neue Meldung |
| **Kanäle** | Kanäle ausgefallen, instabil, eingefroren, in Schleife | siehe unten |

Probleme der Server und Dienste müssen erst eine Weile bestehen: eine Warnung 5
Minuten, ein kritisches Problem 2 Minuten. Kurze Spitzen werden so kein
Vorfall.
Wird eine gemeldete Warnung kritisch und bleibt es 2 Minuten lang, meldet das
Panel sie noch einmal, als kritisch.

**Kanäle** hängen am **Kanalbericht** unter **Einstellungen ›
Benachrichtigungen**:

- Ist der Kanalbericht an (Vorgabe: **Bericht alle** 30 Minuten), sammelt
  **ein** gemeinsamer Vorfall alle Kanalprobleme. Jeder Bericht hängt die Liste
  der Kanäle als Notiz an. Kritisch wird der Vorfall ab 10 ausgefallenen oder
  50 aufgeführten Kanälen. Er schließt sich, wenn ein Bericht nichts mehr
  findet.
- Ist der Kanalbericht aus, bekommt jeder Kanal mit einem Problem einen eigenen
  Vorfall.

Ein Kanal gilt als ausgefallen, wenn alle seine Quellen nach Fehlern pausieren
oder nach drei Fehlern in Folge ohne Bild dazwischen. Ist der Bericht aus,
bekommst du dafür eine Meldung und eine Entwarnung, wenn er wieder läuft, wenn
eine Prüfung seiner Quelle klappt oder wenn er nicht mehr laufen soll: Du
stoppst, deaktivierst oder löschst ihn oder deaktivierst den Provider aller
seiner Quellen. Ein Kanal, der über ein Backup oder auf einem anderen Server läuft, ist nicht
ausgefallen. Schaut niemand mehr zu, endet der Ausfall nach 24 Stunden ohne
Meldung.

Mit **Probleme, bis ein Kanal aufgeführt wird** legst du fest, ab wie vielen
Problemen ein Kanal im Bericht steht (Vorgabe 5).

### 2.4 Einen Vorfall bearbeiten

Ein Klick auf eine Zeile öffnet den Vorfall. Oben stehen Nummer, Art und
Beginn, rechts die Buttons:

- **Übernehmen**: nur, solange der Vorfall offen ist. Dein Name steht danach in
  den **Details**.
- **Lösen**: schließt den Vorfall. Steht etwas im Notizfeld, wird es als
  Abschluss-Notiz gespeichert.

Die Karte **Verlauf** zeigt alles, was passiert ist: **Geöffnet**, **Auf
kritisch hochgestuft**, **Übernommen**, **Notiz**, **Erinnerung gesendet**,
**Gelöst** oder **Von selbst gelöst**. Darunter schreibst du eine Notiz („Was
geprüft, was getan wurde …“, höchstens 4000 Zeichen) und speicherst sie mit
**Notiz hinzufügen**.

Die **Details** zeigen **Dauer**, **Zuletzt gesehen** mit der Zahl der
Wiederholungen, wer übernommen und wer gelöst hat („von selbst (das Problem ist
weg)“). **Seite öffnen** führt zur betroffenen Seite im Panel. Solange der
Vorfall offen ist, steht dort auch „Kunden betroffen? Informiere sie auf der
Statusseite“.

**Erinnerungen** gibt es nur für kritische Vorfälle, die noch niemand
übernommen hat: etwa einmal pro Stunde über deine Benachrichtigungskanäle. Sobald
jemand **Übernehmen** klickt, hören sie auf.

> **Achtung:** Löse einen Vorfall nur von Hand, wenn das Problem wirklich behoben
> ist. Besteht ein Server-Problem weiter, öffnet das Panel dafür keinen neuen
> Vorfall, bis es einmal weg war und wiederkommt. In den meisten Fällen
> brauchst du **Lösen** gar nicht: Vorfälle schließen sich von selbst.

Gelöste Vorfälle bleiben ein Jahr lang sichtbar. Der Tab **Gelöst** zeigt die
letzten 200.

### Beispiel: „LB Frankfurt“ fällt aus

1. Nachts meldet sich der Load Balancer „LB Frankfurt“ nicht mehr. Nach zwei
   Minuten öffnet das Panel einen kritischen Vorfall und schickt die Warnung an
   deine Benachrichtigungskanäle.
2. Morgens klickt dein Admin auf **Übernehmen**. Die stündlichen Erinnerungen
   hören auf.
3. Er startet den Server neu und schreibt als Notiz: „Server beim Hoster neu
   gestartet“.
4. Sobald „LB Frankfurt“ wieder erreichbar ist, steht im **Verlauf** „Von selbst
   gelöst“. Die **Dauer** zeigt, wie lange der Ausfall ging.

---

## 3. Restream-Verdacht

„Lines, die aussehen, als würde jemand sie per Restream weiterleiten oder
weiterverkaufen. Es wird nichts automatisch gesperrt.“

### 3.1 So entstehen die Punkte

Jede Stunde bewertet das Panel jede Line, die am letzten Tag genutzt wurde.
Dafür schaut es nur in die eigene Datenbank und öffnet keine Verbindung.
Grundlage sind alle Adressen und Player der Line aus den letzten 24 Stunden
und das, was die Line an den letzten drei Tagen abgespielt hat.

Die Hauptregel: Eine Verbindung spielt immer nur eine Sache ab, einen Kanal,
einen Film oder eine Folge. Wer zuschaut, schaltet um, ein Restream hält einen
Stream Tag und Nacht. Eine Line, die rund um die Uhr dasselbe abspielt, wird
deshalb schon allein dafür gemeldet.

| Grund | Punkte | Wann |
|---|---|---|
| **Ein Stream rund um die Uhr** | +60 | Derselbe Kanal, Film oder dieselbe Folge an 2 der letzten 3 Tage 20 Stunden oder mehr abgespielt (heute zählt mit). Im Detail stehen der Stream und sein längster Tag. |
| **Kopiert die Bibliothek** | +40 | Ein Hinweis: Die Line hat in den letzten 24 Stunden 20 oder mehr Filme oder Folgen fast vollständig abgeholt, mindestens 24 Stunden Film, und das in weniger als der Hälfte der Zeit, die ihre Verbindungen zum Abspielen brauchen. Im Detail steht zum Beispiel „41 Titel, 63 h Film in 5 h abgeholt“. |
| **Serveradresse** | +40 | Mindestens eine Adresse gehört zu einem Rechenzentrum oder Hoster. |
| **Streaming-Tool als Player** | +30 | Der Player meldet sich als Werkzeug, z. B. FFmpeg, curl, wget, Streamlink oder ein Restream-Programm. |
| **FFmpeg-basierter Player** | +10 | Der Player beginnt mit `Lavf/` (nur, wenn kein Werkzeug erkannt wurde). |
| **Spielt rund um die Uhr ab** | +20 | An 2 der letzten 3 Tage 20 Stunden oder mehr abgespielt, mit Umschalten: Kanäle, Filme und Folgen zählen alle (nur, wenn die Line nicht einen Stream gehalten hat). |
| **Viele Adressen (24 h)** | +15 | 5 oder mehr Adressen |
| **Mehrere Länder** | +10 | 2 oder mehr Länder |

Mehr als 100 Punkte gibt es nicht.

**Kopiert die Bibliothek** beruht auf einer zweiten Regel: Was die Verbindungen
einer Line in einer Stunde zeigen können, ist je eine Stunde Film. Das Panel
zählt, wie viel von jedem Film und jeder Folge an eine Line gesendet wurde, auf
den Stream-Servern und auf Main, und behält die Zahlen einen Tag. Es ist ein
Hinweis, kein Befund: Mit 40 Punkten steht die Line in der Liste, und das Team
wird nur benachrichtigt, wenn ein weiteres Anzeichen dazukommt, zum Beispiel eine
Serveradresse oder ein Streaming-Tool als Player.

- Ein Titel zählt, sobald 32 MiB von ihm rausgegangen sind, und gilt als fast
  vollständig abgeholt, wenn 80 % seiner Datei rausgegangen sind und 52 der 64
  gleich großen Teile der Datei berührt wurden. Ein Teil, der oft gelesen wird,
  zählt einmal. Eine Box, die für ihre Vorschau den Anfang vieler Filme lädt, ein
  Player, der eine Szene wiederholt, und ein Zuschauer, der in einen Film
  hineinschaut, hinterlassen keine Spur.
- Die Zeit läuft vom Beginn des ersten dieser Titel bis zum Ende des letzten und
  beträgt mindestens eine Stunde. Die Verbindungen der Line sind ihre **Max.
  Verbindungen**; bei einer Line ohne Limit ist es die Zahl der Titel, die sie
  wirklich gleichzeitig abgeholt hat.
- Unter 20 Titeln und 24 Stunden Film wird nichts gemeldet: Ein Kind, das an einem
  Nachmittag dreißig Folgen durchgeht, während der Player ganze Dateien lädt,
  eine Staffel, die in einer App für eine Reise gespeichert wird, eine Familie
  auf vier Verbindungen, ein Serienmarathon und Abspielen mit doppelter
  Geschwindigkeit bleiben unter der Regel. Ebenso eine Bar oder ein Hotel auf
  einer Line ohne Limit, deren Zimmer je eigene Filme sehen.
- Lines der Art Restream werden nicht gezählt.

Was die Regel nicht findet:

- eine Kopie von weniger als 20 Titeln oder weniger als 24 Stunden Film an einem
  Tag;
- eine Kopie, die auf jeder Verbindung der Line höchstens doppelt so schnell ist
  wie das Ansehen;
- auf einer Line ohne Limit eine Kopie, die viele Titel gleichzeitig abholt (sie
  sieht aus wie ebenso viele Zuschauer);
- Titel, deren Länge das Panel nicht kennt, Titel eines Providers, die als HLS
  spielen, und von deinen eigenen Dateien die HLS-Form und die Fassung für ältere
  Player;
- was ein Stream-Server sendet, der noch nicht aktualisiert ist.

Ist ein **Auslieferungstempo von Filmen und Folgen** eingestellt (Kapitel
[Einstellungen](./einstellungen.md), Abschnitt 6.1), dauert eine Kopie deiner
eigenen Dateien viel länger, und die Regel findet sie trotzdem: Das langsamste
Tempo, das du wählen kannst, ist das Dreifache der Bitrate.

- Ab **30 Punkten** steht eine Line in der Liste, gelb.
- Ab **60 Punkten** ist sie rot, und das Team bekommt eine Benachrichtigung
  („{n} Line(s) sehen nach Restream aus: …“). Eine Line meldet das Panel erst
  wieder, wenn ihre Punkte um mindestens 10 gestiegen sind.

Ein Restream-Verdacht wird kein Vorfall. Lines der Art Restream, die du
ausdrücklich zum Weiterleiten verkaufst, bewertet das Panel nicht (Kapitel
[Pakete](./pakete.md)). Fällt eine Line unter 30 Punkte, verschwindet sie beim
nächsten Lauf aus der Liste.

Mit **Jetzt prüfen** startest du die Bewertung sofort. Das Panel meldet danach,
wie viele Lines es geprüft hat. Nach einem Neustart des Panels läuft die erste
automatische Bewertung nach einer Stunde.

### 3.2 Die Liste

Die Spalten sind **Line** (darunter Status, Verbindungen und Besitzer),
**Punkte**, **Gründe** (jeweils mit Punkten und Detail, z. B. dem Player oder
den Ländern) und **Geprüft**. Rechts stehen **Fingerprint** und ein Menü:

| Aktion | Wirkung |
|---|---|
| **Fingerprint** | Für eine Line, die du schon verdächtigst: Wähle einen ihrer Kanäle, dann öffnet sich das Fingerprint-Fenster des Kanals mit nur dieser Line (Kapitel [Dashboard & Statistiken](./dashboard-und-statistiken.md), Abschnitt 3.4). Taucht ihr Benutzername bei einem fremden Dienst auf, hast du die Quelle. |
| **Als unbedenklich markieren** | „Als unbedenklich markiert – wird nicht mehr gemeldet“. Die Line verschwindet aus der Liste. |
| **Wieder beobachten** | Macht das Markieren rückgängig. |
| **Line deaktivieren** | Fragt nach und deaktiviert die Line. Ihre Zuschauer werden gestoppt. |

Markierte Lines siehst du wieder mit dem Schalter **Als unbedenklich markierte
Lines anzeigen**.

> **Tipp:** Punkte sind ein Hinweis, kein Beweis. Ein Hotel oder ein
> Firmennetz kann eine Serveradresse haben, und manche Smart-TV-Player nutzen
> FFmpeg. Sicher bist du erst mit einem Fingerprint.

### 3.3 Restream-Whitelist

Unten auf der Seite steht die Karte **Einstellungen** mit **Restream-Whitelist**:
„Wie viele Server-IPs / Netze eine Restream-Line eintragen darf (Kundenbereich
und Panel).“ Das betrifft nur Lines der Art Restream, nicht die Liste darüber.
Erlaubt sind 1 bis 1000 Einträge, Vorgabe 100.

### Beispiel: `muster-kunde` mit 70 Punkten

Die Liste zeigt `muster-kunde` rot mit 70 Punkten:

- **Serveradresse** +40 (ein Rechenzentrum),
- **Spielt rund um die Uhr ab** +20,
- **FFmpeg-basierter Player** +10 (`Lavf/…`).

1. **Fingerprint** auf dem Kanal, den die Line gerade schaut. Willst du alle
   auf diesem Kanal auf einmal prüfen, nimm stattdessen **Kanal mit
   Fingerprint markieren** (Kapitel [Dashboard & Statistiken](./dashboard-und-statistiken.md),
   Abschnitt 3.4).
2. Taucht `muster-kunde` im Bild eines fremden Dienstes auf: **Line
   deaktivieren**.
3. Stellt sich heraus, dass der Kunde einen eigenen Server für seine
   Hotelanlage betreibt und das so abgesprochen ist: **Als unbedenklich
   markieren**. Für solche Kunden verkaufst du besser ein Restream-Paket.

---

## 4. Stream-Zustand

Unter **Einstellungen › Streaming** steht die Karte **Stream-Zustand**:
„Überwacht die Kanäle: Laufende gelten als funktionierend, fehlgeschlagene Starts
werden gezählt. Beides braucht keine zusätzliche Verbindung.“

| Feld | Vorgabe | Bedeutung |
|---|---|---|
| **Instabil ab … Ausfällen** | 10 | „Ausfälle (Neustarts) innerhalb des Zeitfensters; du bekommst eine Benachrichtigung.“ |
| **Zeitfenster** | letzte 6 h | 1 bis 48 Stunden |
| **Prüfdauer** | 15 s | Wie lange **Quelle prüfen** höchstens dauert. So lange ist eine Provider-Verbindung belegt. |
| **Kanäle prüfen, die niemand schaut** | Aus | Nach wie langer Zeit ohne Lebenszeichen ein Kanal geprüft wird, siehe unten |

Solange **Kanäle prüfen, die niemand schaut** aus ist, öffnet das Panel von
selbst keine Quelle: Es wertet nur aus, was ohnehin läuft. Einen einzelnen Kanal
prüfst du mit **Quelle prüfen** (Kapitel [Live-Streams](./live-streams.md)).

### Kanäle prüfen, die niemand schaut

Kanäle starten, wenn ein Zuschauer sie öffnet. Einer, den tagelang niemand
geöffnet hat, kann ausgefallen sein, ohne dass es jemand merkt. Mit dieser
Einstellung startet das Panel einen Kanal, der in der gewählten Zeit (6 Stunden
bis 7 Tage) weder lief noch geprüft wurde, auf seinem Stream-Server wie für einen
Zuschauer und stoppt ihn, sobald er läuft oder alle Quellen ausgefallen sind. Das
dauert ein paar Sekunden, höchstens 40.

- Ein Kanal ohne funktionierende Quelle steht in der Liste der Live-Streams als
  **Quelle ausgefallen**, wie nach **Quelle prüfen**; einer, der läuft, bleibt auf
  **Wartet**. Der Grund steht im Startverlauf des Kanals.
- Ein Provider wird nur benutzt, solange er mindestens zwei Verbindungen frei
  hat: eine für die Prüfung und eine für einen Zuschauer, der währenddessen
  kommt. Ein Provider mit einer Verbindung wird nie geprüft.
- Eine Prüfung, die keine Verbindung bekommt oder vom Provider wegen zu vieler
  Anfragen abgewiesen wird, sagt nichts über den Kanal. Sie wird frühestens nach
  einer Stunde wiederholt.
- Höchstens vier Kanäle werden gleichzeitig geprüft, je Provider einer. Bei
  vielen Kanälen dauert eine Runde Stunden: 1.000 Kanäle eines Providers
  brauchen etwa zwei Stunden oder mehr.
- **Direct-Stream-** und eigene Kanäle bleiben außen vor.
- Kanäle, die nicht mehr laufen, kommen in einer Benachrichtigung, höchstens
  alle sechs Stunden; in einer langen Runde nach etwa einer Stunde mit dem, was
  bis dahin gefunden ist. Eine Prüfung löst für einen einzelnen Kanal weder Alarm
  noch Vorfall aus.

### Was das Panel erkennt

| Anzeige | Bedeutung | Benachrichtigung |
|---|---|---|
| **Läuft nicht** | 3 Fehlstarts in Folge, oder alle Quellen sind ausgefallen | ja, kritisch, einmal pro Ausfall |
| **Instabil** | So viele Ausfälle im Zeitfenster wie bei **Instabil ab … Ausfällen** eingestellt | ja, höchstens einmal pro Zeitfenster |
| **Standbild** | Das Bild hat sich seit 10 Sekunden nicht verändert, oder seit 8 Sekunden kommt kein neues Bild, während der Ton weiterläuft | ja, höchstens einmal pro Stunde |
| **Schleife ({n}×)** | Die Zeitstempel springen, oder dieselben Bilder kommen in derselben Reihenfolge wieder | ab 3 Schleifen in 10 Minuten |
| **Kein Ton** | Der Kanal hat keine Tonspur, sein Ton ist seit 10 Sekunden weg, oder er schickt nur Stille | nein |
| **Beschädigte Eingangsdaten** | In den Daten der Quelle fehlten in 3 oder mehr der letzten 60 Sekunden Pakete oder waren defekt | nein |
| **Niedrige Bitrate** | Ein Kanal mit Bild unter 200 kbit/s | nein |

**Standbild**, **Schleife**, **Kein Ton** und **Niedrige Bitrate** erkennt das
Panel nur bei Kanälen, die gerade laufen. Die Stream-Server prüfen jeden
laufenden Kanal ständig; sie dekodieren weder Bild noch Ton, sie vergleichen
die Daten der Bilder.

**Standbild** erkennt auch eine Quelle, die ein stehendes Bild als normales
Video schickt, ein schwarzes Bild und ein Testbild. Ein Kanal, der absichtlich
ein stehendes Bild zeigt (Radio mit Bild), wird ebenfalls als Standbild
gemeldet.

**Kein Ton** erkennt auch Stille, aber nur bei AAC-Ton. Stille in MP2- oder
AC-3-Ton lässt sich an den Daten nicht erkennen.

**Schleife** erkennt eine Aufnahme, die ohne neues Kodieren wieder abgespielt
wird, und eine Quelle, deren Zeitstempel neu beginnen. Eine Aufnahme, die bei
jedem Durchlauf neu kodiert wird, erkennt das Panel nicht. Ein fertiger Clip,
der innerhalb von 10 Minuten unverändert wieder läuft (ein Senderlogo-Clip,
ein Werbespot), zählt ebenfalls als eine Schleife; die Benachrichtigung kommt
erst ab 3 Schleifen.

Ein Kanal, der 3 Minuten lang ein Standbild oder keinen Ton hat, erscheint auf
der Statusseite (Abschnitt 9 im Kapitel [Tickets & Problemmeldungen](./tickets-und-meldungen.md)).

Wie diese Meldungen zu Vorfällen werden, steht in Abschnitt 2.3.

---

## 5. Wer darf was?

| Seite | Inhaber, Admin | Mitarbeiter | Betrachter |
|---|---|---|---|
| **Vorfälle** | alles | Bereich **Server**: lesen = Liste, schreiben = **Übernehmen**, **Lösen**, Notizen, **Update veröffentlichen** (nur bei Vorfällen, die das Panel selbst geöffnet hat) und der Tab **Wartung** | nur ansehen |
| **Restream-Verdacht** | alles | Bereich **Lines & Pakete**: lesen = Liste, schreiben = **Jetzt prüfen**, Aktionen, **Fingerprint** | nur ansehen |
| **Stream-Zustand** | alles | Bereich **Einstellungen** | nur ansehen |

Die Karte **Restream-Whitelist** speichert in die Einstellungen. Ein Mitarbeiter
braucht dafür auch Schreibrecht für **Einstellungen**.

Über die API erlaubt das Schreibrecht für den Bereich **Anfragen & Meldungen**
öffentliche Updates bei jedem Vorfall. Der Bereich **Server** erlaubt sie nur
bei Vorfällen, die das Panel selbst geöffnet hat, nicht bei denen, die dein
Support-Team geöffnet hat.

---

## 6. Häufige Fragen

**Muss ich jeden Vorfall von Hand lösen?**
Nein. Vorfälle schließen sich, sobald das Problem weg ist. **Übernehmen** reicht,
damit dein Team weiß, dass sich jemand kümmert.

**Warum bekomme ich keine Nachricht zu einem Vorfall?**
Prüfe, ob unter **Einstellungen › Benachrichtigungen** ein Kanal eingerichtet
ist und die Systemwarnungen erhält. Erinnerungen gibt es nur für kritische
Vorfälle, die noch niemand übernommen hat.

**Sperrt das Panel Restreamer automatisch?**
Nein. Es listet Verdachtsfälle und benachrichtigt ab 60 Punkten. Deaktivieren
musst du selbst.

**Eine Line steht unter Restream-Verdacht, ist aber ein normaler Kunde.**
Mit **Als unbedenklich markieren** meldet das Panel sie nicht mehr. Mit **Wieder
beobachten** nimmst du das zurück.

**Ein Kanal zeigt „Kein Ton“, aber ich bekomme keine Nachricht.**
Für **Kein Ton** und **Niedrige Bitrate** schickt das Panel keine
Benachrichtigung. Du siehst sie auf dem Dashboard und in der Liste
**Live-Streams**.
