---
description: "Dein IPTV OS Panel mit eigener Passphrase sichern, automatische Backups behalten, auf einem neuen Server wiederherstellen und Updates für Panel und Stream-Agenten einspielen."
---

# Backups und Updates

Unter **Wartung › Backups** legst du Backups deines Panels an, verschlüsselt mit
einer eigenen Passphrase, und richtest automatische Backups ein. Unter **Wartung ›
Updates** suchst du nach neuen Versionen und spielst sie ein. Unter
**Neuigkeiten** (unten im Menü links) liest du nach, was sich mit jeder Version
geändert hat.

Beide Seiten sieht nur der **Owner**.

Das durchgehende Beispiel: Vor einer großen Änderung sicherst du von Hand und
lädst das Backup herunter. Eine neue Version ist erschienen, und du spielst sie
aus dem Panel ein. Später ziehst du das Panel mit diesem Backup auf einen
größeren Server um.

Alles bleibt auf deinem Server: Das Panel braucht kein Konto bei IPTV OS und
sendet nichts an IPTV OS. Es holt nur den öffentlichen Release-Kanal, um zu
sehen, ob eine neue Version erschienen ist.

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **Backup** | Eine verschlüsselte Datei mit allem, was du brauchst, um dein Panel zurückzuholen: die Datenbank, die Einstellungen und Schlüssel, die gespeicherten Dateien. |
| **Passphrase** | Dein Geheimnis, mit dem jedes Backup verschlüsselt wird. Ohne sie lässt sich ein Backup nicht wiederherstellen. |
| **Automatische Backups** | Backups, die das Panel von selbst anlegt, täglich oder wöchentlich. |
| **Wiederherstellen** | Ein Backup auf einen Server zurückholen: auf einen neuen mit dem Installer oder auf denselben mit `iptvos restore`. |
| **Update** | Eine neue Version von IPTV OS für das Panel und den Stream-Agenten. |
| **Release-Kanal** | Welche Versionen dein Server bekommt: **Stabil** oder **Beta** (neue Versionen zuerst). |

Die Kurzform:

> **Setze eine Passphrase, schalte automatische Backups ein und lade ab und zu
> ein Backup herunter. Bewahre die Passphrase getrennt von den Backups auf.**

---

## 2. Backups

Öffne **Wartung › Backups**.

### 2.1 Was ein Backup enthält

- die **Datenbank** des Panels: Lines, Pakete, Kanäle, Bouquets, Reseller,
  Einstellungen, Tickets und so weiter;
- die **Einstellungen und Schlüssel**, die zum Wiederherstellen nötig sind,
  z. B. den Schlüssel, der die gespeicherten Passwörter und die 2FA-Geheimnisse
  schützt. Ohne ihn wäre eine wiederhergestellte Datenbank wenig wert;
- die **gespeicherten Dateien** des Panels, z. B. hochgeladene Dateien.

Die Backups liegen auf dem Server unter `/var/lib/iptvos/core/backups`. Ein
Backup auf demselben Server hilft nicht, wenn der Server verloren geht: Lass das
Panel jedes Backup an einen [zweiten Ort](#zweiter-ort) kopieren, oder **lade**
regelmäßig ein Backup **herunter** und bewahre es woanders auf.

### 2.2 Passphrase setzen

Gib in der Karte **Backup-Einstellungen** eine **Passphrase** ein (mindestens
12 Zeichen) und klicke auf **Speichern**. Danach zeigt die Karte „Eine
Passphrase ist gesetzt.“ Mit **Passphrase ändern** setzt du eine neue; sie gilt
für die Backups ab dann. Ältere Backups brauchen weiter die Passphrase, mit der
sie angelegt wurden.

> **Achtung:** IPTV OS kann ein Backup ohne seine Passphrase nicht öffnen, und
> es gibt keinen Weg, sie wiederherzustellen. Schreib sie auf und bewahre sie
> getrennt von den Backups auf, z. B. in deinem Passwortmanager.

Ohne Passphrase gibt es kein Backup: **Jetzt sichern** und die automatischen
Backups brauchen sie zuerst.

### 2.3 Automatische Backups

In derselben Karte:

| Feld | Bedeutung |
|---|---|
| **Automatische Backups** | **Aus**, **Täglich** oder **Wöchentlich (sonntags)** |
| **Uhrzeit** | wann das Backup läuft, in der Zeitzone des Panels |
| **Aufbewahren** | wie viele automatische Backups bleiben (1–60). Sind es mehr, werden die ältesten automatischen gelöscht. |

Klicke auf **Speichern**. Backups, die du mit **Jetzt sichern** angelegt hast,
zählen nicht mit und bleiben, bis du sie löschst.

Es gilt die Zeitzone unter **Einstellungen › Allgemein**. Nachdem du den Zeitplan
oder die Uhrzeit geändert hast, läuft das erste Backup zur nächsten gewählten Zeit.
Lief das Panel dann nicht, macht es das Backup, sobald es wieder läuft. Fällt die
Stunde durch die Zeitumstellung aus, läuft das Backup gleich danach.

Schlägt ein automatisches Backup fehl, versucht das Panel es in der ersten Stunde
alle 15 Minuten und danach einmal pro Stunde erneut. Solange das letzte Backup ein
fehlgeschlagenes ist, zeigt das **Dashboard** es mit einem kurzen Grund; der Inhaber
liest dort die ganze Meldung. Die Kanäle unter **Einstellungen ›
Benachrichtigungen**, die Serverprobleme bekommen, werden mit dem kurzen Grund
informiert, auch wenn es wieder klappt.

Ein Backup füllt nie die Festplatte, auf der auch die Datenbank liegt: Es bleibt so
viel frei, wie die Datenbank belegt, mindestens 256 MB und höchstens 1 GB. Ist
weniger Platz, werden zuerst die ältesten automatischen Backups gelöscht, aber nur,
wenn das reicht; das neueste und die mit **Jetzt sichern** angelegten bleiben. Sonst
bricht das Backup mit einer Fehlermeldung ab, die den Ordner nennt.

### 2.4 Zweiter Ort {#zweiter-ort}

In der Karte **Zweiter Ort** wählst du, wohin das Panel jedes neue Backup kopiert:

| **Backups kopieren nach** | Was du einträgst |
|---|---|
| **SFTP-Server** | **Server**, **Port**, **Benutzername** und ein **Passwort** oder einen **Privaten Schlüssel** (ohne Passphrase) |
| **S3-Speicher** | **Adresse** (ohne den Bucket, z. B. `https://s3.example.com`), **Bucket**, **Region**, **Zugriffsschlüssel** und **Geheimer Schlüssel** |

**Ordner** ist der Ordner dort; das Panel legt ihn an. **Dort behalten** ist die Zahl
der automatischen Backups, die dort bleiben (1–365), unabhängig von **Aufbewahren** auf
diesem Server.

**Testen und speichern** schreibt dort eine kleine Datei und löscht sie wieder. Nur
wenn beides klappt, wird gespeichert und das neueste Backup gleich kopiert.

Bei einem SFTP-Server zeigt das Panel zuerst den Schlüssel des Servers und fragt
**Ist das dein Server?** Vergleiche den Fingerabdruck mit dem deines Anbieters oder
der Server-Konsole. Das Passwort wird erst gesendet, wenn du den Schlüssel bestätigt
hast. Zeigt der Server später einen anderen Schlüssel, wird nichts kopiert, bis du
den neuen bestätigst: Klicke dafür erneut auf **Testen und speichern**.

Die Kopien sind wie die Backups auf diesem Server mit der Passphrase verschlüsselt.
In der Tabelle zeigt **Zweiter Ort**, welche Backups kopiert sind.
Das Panel hängt dort seinen eigenen Code an die Dateinamen, deshalb können mehrere
Panels denselben Ordner benutzen.

- Schlägt eine Kopie fehl, versucht es das Panel in der ersten Stunde alle
  15 Minuten erneut, danach einmal pro Stunde. Die Karte sagt, was schiefging,
  Dashboard und Benachrichtigungen melden es, und **Jetzt erneut versuchen**
  beginnt sofort. Backups aus der Zwischenzeit werden mitkopiert, solange sie noch
  auf diesem Server liegen.
- Das Panel löscht dort nur Dateien, die es selbst kopiert hat. Backups, die du von
  Hand gemacht hast, und alle Kopien nach einem Wechsel des Ortes bleiben, bis du
  sie dort löschst.
- Ein aus einem Backup wiederhergestelltes Panel kopiert seine neuen Backups an
  denselben Ort, löscht aber nie die älteren Kopien. Stellst du nur zur Probe eines
  wieder her, wähle darin **Nirgendwohin**.

Zum Wiederherstellen kopierst du die Datei vom zweiten Ort auf den neuen Server
(Abschnitt 2.6).

### 2.5 Jetzt sichern, herunterladen, löschen

**Jetzt sichern** (oben rechts) legt sofort ein Backup an.

Die Tabelle listet die Backups auf dem Server:

| Spalte | Inhalt |
|---|---|
| **Backup** | der Dateiname |
| **Art** | **Automatisch** oder **Manuell** |
| **Erstellt** | wann es angelegt wurde |
| **Größe** | die Größe der Datei |

Pro Zeile:

- **Herunterladen** speichert die Backup-Datei auf deinem Computer. Sie bleibt
  verschlüsselt; zum Wiederherstellen brauchst du die Passphrase.
- **Löschen** entfernt das Backup vom Server.

Im Beispiel klickst du vor der großen Änderung auf **Jetzt sichern** und dann
auf **Herunterladen**.

#### Wiederherstellen testen {#wiederherstellen-testen}

Ein Backup nützt nur, wenn es sich wiederherstellen lässt. **Wiederherstellen testen**
im Menü **Aktionen** eines Backups probiert es aus: Das Panel öffnet die Datei mit der
jetzigen Passphrase, spielt sie in eine eigene, leere Datenbank auf diesem Server
zurück, zählt Konten, Lines, Sender und Dateien und löscht dort alles wieder. Dein
Panel läuft weiter, und nichts darin ändert sich. Das Ergebnis steht über der Liste.

Mit **Wiederherstellen einmal pro Woche testen** in den **Backup-Einstellungen** macht
das Panel das nach einem automatischen Backup von selbst. Schlägt dieser Test fehl,
melden es das **Dashboard** und die Benachrichtigungen, und das Panel testet das nächste
automatische Backup erneut.

- Der Test braucht so viel freien Speicherplatz wie die Datenbank und ein Viertel mehr,
  dazu das, was ein Backup frei lässt (Abschnitt 2.3). Solange er läuft, entsteht kein
  Backup.
- Er prüft die Datei auf diesem Server, nicht ihre Kopie am zweiten Ort, und auch nicht,
  ob du die Passphrase noch kennst: Schreib sie auf.
- „Die jetzige Passphrase öffnet es nicht“ bei einem alten Backup: Es braucht die
  Passphrase, mit der es erstellt wurde. Neuere können trotzdem in Ordnung sein.

### 2.6 Auf einem neuen Server wiederherstellen

Der Kasten **Auf einem neuen Server wiederherstellen** auf der Seite sagt, wie:
Kopiere die Backup-Datei auf den neuen Server und installiere mit `--restore`:

```sh
curl -fsSL https://raw.githubusercontent.com/IPTVOS/iptvos/main/panel/deploy/install-panel.sh | sudo bash -s -- --restore /root/iptvos-backup-datei
```

Der Installer fragt nach der Passphrase, installiert das Panel und holt die
Datenbank, die Einstellungen und Schlüssel und die gespeicherten Dateien zurück.
Du meldest dich mit deinen bisherigen Konten an. Einzelheiten stehen in
[Installation](./installation.md).

Ein laufendes Panel mit seinen Load Balancern auf einen anderen Server
umziehen? Nimm dafür **Wartung › Main umziehen**: Es erstellt dieses Backup
für dich und übergibt die Load Balancer ([Main umziehen](./main-umziehen.md)).

Auf einem Server, auf dem das Panel schon läuft, holt `sudo iptvos restore
DATEI` ein Backup zurück. Weil es die aktuelle Datenbank ersetzt, lehnt es eine
Datenbank mit Panel-Daten ab, wenn du nicht `--force` hinzufügst: Alles, was
seit dem Backup geändert wurde, ist danach weg, und alle melden sich neu an. Das
bisherige Panel bleibt erhalten, bis das wiederhergestellte antwortet: Schlägt ein
Schritt fehl oder startet das wiederhergestellte Panel nicht, holt der Server es
zurück, startet es und nennt den Schritt. Solange beide Datenbanken bestehen, braucht
die Festplatte Platz für beide.

> **Achtung:** Willst du nur Einzelnes zurück (z. B. versehentlich gelöschte
> Lines), prüfe zuerst im [Audit-Log](./team-und-konto.md), was genau geändert
> wurde. Eine Wiederherstellung holt immer das ganze Panel zurück.

### 2.7 Die Kopie vor jedem Update

Vor jedem Update legt der Server außerdem eine einfache Kopie der Datenbank ab
(`/var/lib/iptvos/backups`, die letzten zwei). Sie ist nicht verschlüsselt und
nur für `root` lesbar. Sie ist für den Fall gedacht, dass ein Update
schiefgeht. Sie lässt so viel frei wie ein Backup und schafft ebenso Platz
(Abschnitt 2.3): Zuerst geht die ältere Kopie, dann alte automatische Backups.

---

## 3. Updates

Öffne **Wartung › Updates**. Oben sagt die Seite, ob das Panel **Aktuell** ist
(„{v} ist die neueste Version im Kanal {channel}“) oder welche Version verfügbar
ist. Darunter stehen die **Installierte Version** (mit dem Paket), der
**Release-Kanal**, die **Letzte Prüfung** und die **Nächste automatische
Prüfung**.

### 3.1 Nach Updates suchen

Das Panel liest den gewählten öffentlichen Release-Kanal (Stable oder Beta) alle 2 Stunden
(das erste Mal etwa eine Minute nach dem Start des Panels) und wenn du auf **Nach Updates
suchen** klickst. Sonst sendet es nichts. Nach einem Klick sagt die Seite, was sie gefunden hat
(„Keine neuere Version im Kanal {channel}.“ oder „Version {v} ist verfügbar“); eine neuere
Version steht außerdem auf dem Dashboard, bis sie installiert ist.

Schlägt die Prüfung fehl, steht dort „Die Prüfung des Kanals {channel} ist fehlgeschlagen“
mit dem Grund und dem Button **Erneut versuchen**. Meist erreicht der Server das Internet
nicht; das Panel versucht es bei der nächsten automatischen Prüfung auch selbst wieder.

Während ein Update läuft, zeigt die Seite seine Schritte (Herunterladen, Signaturprüfung,
Sicherung, Installation, Neustart und Prüfung) und die Ausgabe des Servers, wie sie kommt,
wie in einem Terminal; jede andere Seite zeigt einen Streifen mit dem Schritt.

### 3.2 Ein Update einspielen

Wenn eine neue Version verfügbar ist:

1. Lege, wenn du magst, zuerst ein Backup an (Abschnitt 2.5).
2. Klicke auf **Jetzt aktualisieren** und bestätige.
3. Die Seite zeigt „Wird aktualisiert …“. Am Ende steht **Update
   abgeschlossen** oder **Update fehlgeschlagen**.

Ein abgeschlossenes Update bleibt zwei Minuten nach seinem Ende auf der Seite.
Danach ist die Seite wieder im normalen Zustand, und das Update steht in einer
Zeile, zum Beispiel „2.1.0 installiert (vor 5 Min.)“, mit **Protokoll anzeigen**
für das, was der Server getan hat. Ein fehlgeschlagenes Update bleibt auf der
Seite, bis du **Ausblenden** klickst; dann steht es ebenfalls in einer Zeile.
Dein Browser merkt sich das Ausblenden.

Was auf dem Server passiert:

- Die neue Version wird heruntergeladen und ihre Signatur mit dem
  Signaturschlüssel von IPTV OS geprüft. Ein Paket ohne gültige Signatur oder
  ein verändertes Paket wird abgelehnt.
- Zuerst wird die Datenbank kopiert (Abschnitt 2.7).
- Das Panel startet mit der neuen Version neu, das dauert einen Moment. Startet
  das neue Panel nicht, schaltet der Server auf die vorige Version zurück. Solange
  das neue Panel seine Datenbank noch ändert, wartet der Server, höchstens zwei Stunden.
- Wird das Update unterbrochen, zum Beispiel weil der Server neu startet, zeigt
  die Seite „Das Update auf {v} wurde unterbrochen“: Klicke auf **Update
  abschließen**. Bietet die Seite stattdessen das Update noch einmal an, starte es
  erneut: Es holt den Rest nach. Startet das neue Panel dann nicht, schaltet der
  Server wie bei jedem Update auf die vorige Version zurück. Nach einer Stunde ohne
  Lebenszeichen zeigt die Seite das unterbrochene Update als fehlgeschlagen.
- Der **Stream-Agent** übernimmt, ohne Zuschauer zu verlieren: Der laufende
  Agent übergibt seine Verbindungen an das neue Programm.
- Danach folgen die **Load Balancer**, einer nach dem anderen: Der Agent jedes
  Load Balancers aktualisiert sich selbst auf die neue Version und übergibt
  seine Zuschauer, die verbunden bleiben. Das Terminal setzt sich mit einer
  Zeile pro Load Balancer fort („==> Load balancer LB Frankfurt: agent updated to
  2.1.0“ oder „skipped:“ mit dem Grund). Einer, der nicht verbunden ist, dessen
  Aktualisierung die Wiedergabe unterbrechen würde oder bei dem sie fehlschlägt,
  behält seine Version und zeigt auf der Seite **Server** **Aktualisierung
  nötig**; das Panel setzt er nie zurück. Unter dem Terminal: „3 von 4 Servern
  sind auf 2.1.0“, die anderen mit ihrem Stand, und der Schalter **Load Balancer
  nach dem Panel aktualisieren** (standardmäßig an). Kapitel
  [Server](./server.md), Abschnitt 10.

Auf dem Server geht dasselbe mit `sudo iptvos update`. `sudo iptvos update
--check` zeigt nur, ob eine neuere Version verfügbar ist.

### 3.3 Release-Kanal

Nach 2.0.0 erscheint jede neue Version zuerst im Beta-Kanal und wird in einem eigenen
Schritt als stabil freigegeben. Auf der Seite **Updates** wählst du den
**Release-Kanal**:

| Kanal | Bedeutung |
|---|---|
| **Stabil** | Produktivversionen ab 2.0.0 |
| **Beta** | neue Versionen zuerst, können sich noch ändern |

Der Wechsel gilt für die nächste Suche. Ein Server wird nie auf eine ältere
Version zurückgesetzt: Wechselst du von Beta auf Stabil, während dein Panel eine
neuere Version als Stabil hat, bleibt es auf seiner Version, bis Stabil etwas
Neueres anbietet.

Auf dem Server: `sudo iptvos update --channel beta`.

---

## 4. Neuigkeiten

**Neuigkeiten** steht unten im Menü links, unter den Abschnitten, mit der
installierten Version daneben. Ist das Menü auf Symbole eingeklappt, zeigt
das Symbol den Namen, wenn du darauf zeigst. Die Seite sagt: „Änderungen jeder
Version und was als Nächstes kommt. Installiert: {v}“. Die Versionsnummer in der
Fußzeile jeder Seite führt ebenfalls hierher.

| Tab | Inhalt |
|---|---|
| **Changelog** | was sich mit jeder Version geändert hat |
| **Roadmap** | was als Nächstes geplant ist |

Neuigkeiten sieht jedes Team-Konto, nicht nur der Owner.

---

## 5. Wer darf was?

| Aktion | Owner | Admin | Staff | Viewer |
|---|---|---|---|---|
| **Backups** und **Updates** ansehen | ✓ | – | – | – |
| Passphrase und automatische Backups einstellen | ✓ | – | – | – |
| Sichern, Backups herunterladen und löschen | ✓ | – | – | – |
| Update einspielen, **Release-Kanal** ändern | ✓ | – | – | – |
| **Neuigkeiten** lesen | ✓ | ✓ | ✓ | ✓ |

Reseller sehen diese Seiten nicht.

---

## 6. Häufige Fragen

**Ich sehe die Menüpunkte Backups und Updates nicht.**
Nur der Owner sieht sie. Frag den Owner deines Panels.

**Ich habe die Passphrase vergessen.**
Dann lassen sich die damit angelegten Backups nicht wiederherstellen. Setze eine
neue Passphrase, lege sofort ein neues Backup an und lade es herunter.

**Bewahrt IPTV OS eine Kopie meiner Backups auf?**
Nein. Die Backups bleiben auf deinem Server und dort, wohin du sie herunterlädst.

**Kann ich ein Update rückgängig machen?**
Dafür gibt es keinen Knopf. Startet eine neue Version nicht, kehrt der Server von
selbst zur vorigen zurück. Für andere Probleme bleibt die Kopie der Datenbank vor
dem Update auf dem Server (Abschnitt 2.7).

**Merken Zuschauer ein Update?**
Der Stream-Agent übergibt seine Verbindungen an das neue Programm: Die Zuschauer
schauen weiter, und eine Quelle, deren Provider nur eine Verbindung erlaubt,
behält sie. Zuschauer über HTTPS, Filme und Catch-up laufen aus dem alten
Programm weiter, bis sie enden, höchstens eine Stunde; `iptv-agent status` zeigt
es als „Old process“ mit den Zuschauern, die es noch versorgt. Sie zählen wie
bisher bei den Limits mit und lassen sich im Panel beenden. Umschalten geht
gleich nach dem Update so schnell wie davor, und Aufnahmen laufen ohne Lücke
weiter.

Einige Zuschauer verbinden sich einmal neu, was die meisten Player von selbst
tun:

- über HTTPS ein Zuschauer eines Kanals mit **Direkter Stream** oder sichtbarem
  Fingerprint;
- ein Zuschauer, den das alte Programm nach einer Stunde oder beim nächsten
  Update noch versorgt;
- ein Zuschauer eines Kanals mit **Minute Delay**, sobald dessen Verzögerung
  vorbei ist;
- ein Player, der während des Updates auf Pause steht;
- beim Update von einer 2.0-Version alle Zuschauer über HTTPS, denn das alte
  Programm entscheidet.

Ein eigener Encoder und ein Push zu einer anderen Plattform verbinden sich nach
wenigen Sekunden wieder. Eine Quelle über einen deiner Proxys und eine
DASH-Quelle werden neu geöffnet. Das Panel selbst ist beim Neustart einen Moment
nicht erreichbar.
