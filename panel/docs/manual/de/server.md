---
description: "Stream-Server in IPTV OS 2.0: Main und Load Balancer hinzufügen, prüfen, aktualisieren und neu starten, und wie Zuschauer auf sie verteilt werden."
---

# Server und Load Balancer

Auf der Seite **Server** siehst du die Stream-Server deines Panels: **Main**,
den Server, auf dem das Panel selbst läuft, und deine **Load Balancer**. Hier
fügst du neue Load Balancer hinzu, prüfst, ob sie laufen und wie ausgelastet
sie sind, und aktualisierst ihren Agenten oder startest ihn neu. Das
durchgehende Beispiel: Du fügst einen Load Balancer „LB Frankfurt“ mit der
IP-Adresse `203.0.113.10` hinzu.

Im Menü findest du die Seite unter **Überwachung › Server**. Sie gibt es nur
für das Team und trägt das Abzeichen BETA.

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **Stream-Server** | Ein Server, der Kanäle, Catch-up und Filme an Zuschauer ausliefert: Main oder ein Load Balancer. |
| **Main** | Der Server, auf dem das Panel läuft. Er liefert selbst aus wie ein Load Balancer. |
| **Load Balancer** | Ein zusätzlicher Server ohne Datenbank, der nur ausliefert. |
| **Agent** | Das Programm `iptv-agent` auf jedem Stream-Server. Er liest die Quellen, liefert aus und meldet sich alle 5 Sekunden beim Panel. |
| **Registrierung** | Der Agent meldet sich einmal mit einem Einmal-Code beim Panel an. Danach verbindet er sich mit einem eigenen Zertifikat. |
| **Wiedergabe-Adresse** | Die Adresse, an die das Panel Zuschauer schickt, z. B. `https://203.0.113.10`. |
| **Wiedergabe-Zertifikat** | Ein HTTPS-Zertifikat für deine **Wiedergabe-Domain**, das das Panel holt und an alle Stream-Server schickt. |

Die Kurzform:

> **Ein Load Balancer braucht seine IP-Adresse, den Fingerabdruck seines
> SSH-Schlüssels und das root-Passwort. Den Rest installiert das Panel, das
> Passwort behält es nicht.**

---

## 2. Die Seite

„Der Server dieses Panels (Main) und deine Load Balancer. Öffne einen
Server, um zu sehen, was auf ihm läuft.“ Oben stehen vier gleich hohe Kacheln:

| Kachel | Inhalt |
|---|---|
| **Server online** | Verbundene Server von allen, z. B. „3 / 5“; darunter, wie viele nicht verbunden sind („2 nicht verbunden“). |
| **Zuschauer** | Zuschauer auf allen Servern jetzt. |
| **Senden** | Was alle Server pro Sekunde senden; darunter der Anteil an der Gesamtgeschwindigkeit ihrer Netzwerkkarten („16 % von 2.1 Gbit/s Kartenkapazität“) oder „Kartengeschwindigkeiten nicht gesetzt“. |
| **Brauchen Aufmerksamkeit** | Verbundene Server mit einer Last ab 80 %, einem langsamen Ping (ab 150 ms), einem Agenten, der älter ist als das Panel, oder die geleert werden, jeder Server, der nicht verbunden ist, Main, solange sein Agent nicht registriert ist, und jeder Server mit einem Fehler (Abschnitt 2.2). Ein gerade hinzugefügter Load Balancer wartet nur auf seine Installation und zählt nicht. „alle Server in Ordnung“ steht nur da, wenn auch das Dashboard kein Serverproblem nennt; sonst führt „Probleme im Dashboard: {n}“ dorthin. |

Darunter die Tabelle. Darüber: die Suche (**Name, Adresse oder Land suchen**:
Name, Host, jede Adresse oder ein Ländercode wie „DE“), der Statusfilter
**Alle**, **Online**, **Braucht Aufmerksamkeit**, **Nicht verbunden** mit ihren Zahlen,
zwei Symbole für **Komfortabel** und **Kompakt** (dein Browser merkt sich die Wahl) und **Live**
mit dem Alter der Zahlen („vor 4 s aktualisiert“) und einem Knopf, der die
Aktualisierung anhält und fortsetzt. Die Seite lädt alle 5 Sekunden neu; kommt
keine Antwort, wird die Zeile gelb („seit 23 s keine Aktualisierung“).

| Spalte | Inhalt |
|---|---|
| (Griff) | Eine Zeile ziehen ändert die Reihenfolge (Abschnitt 2.1). |
| **Server** | Ein Punkt für den Status (zeigst du darauf, siehst du das Wort, siehe unten), der Name und darunter „Load Balancer“ (Main: „Server dieses Panels“) oder, wenn der Server nicht verbunden ist, sein Status („Wartet auf Registrierung“); dann der Host, wenn er nicht die Adresse in **IP-Adresse** ist (der SSH-Host, sonst der Host der Wiedergabe-Adresse). Hat ein Server **Bevorzugte Zuschauer**, stehen auch sie dort („bevorzugt DE, AT“, „nur AS64500“; Abschnitt 6.2). Ein gelbes Warnzeichen nach dem Namen heißt, der Server braucht Aufmerksamkeit; zeigst du darauf, siehst du warum („Braucht Aufmerksamkeit: CPU, Datenträger /srv zu 97 % voll“). Rot ist das Zeichen, wenn einer seiner Fehler kritisch ist (Abschnitt 2.2). |
| **IP-Adresse** | Die erste öffentliche Adresse des Servers, mit „+{n}“, wenn er mehr hat; darunter Flagge und Ländercode (zeigst du auf den Code, siehst du den Namen des Landes) oder „privat“ für eine Adresse, die nur in seinem Netz erreichbar ist. Zeigst du auf die Zelle, siehst du alle Adressen. Ein Server, der noch keine Adressen gemeldet hat, zeigt seinen SSH-Host, sonst den Host seiner Wiedergabe-Adresse. |
| **Zuschauer** | Zuschauer auf diesem Server, von Kanälen, Catch-up, Filmen und Episoden; andere Server, die Kanäle von ihm beziehen, zählen nicht; ein Balken gegen **Max. Zuschauer** und darunter „von {max}“ oder „kein Limit“. |
| **Netzwerk** | „↑ {gesendet} ↓ {empfangen}“ pro Sekunde (M: Mbit/s, G: Gbit/s); ein Balken gegen die **Geschwindigkeit der Netzwerkkarte** und darunter „{Anteil}% · {Geschwindigkeit}“ oder „Kartengeschwindigkeit nicht gesetzt“. |
| **CPU**, **RAM** | Ein Ring und der Anteil in Prozent. Zeigst du darauf, siehst du die Kerne oder den Arbeitsspeicher („3.1 GB / 11.7 GB“). |
| **Ping** | Die Umlaufzeit vom Panel zum Server über seine Steuerverbindung, z. B. „0.5 ms“. |
| **Agent** | Die Version des Agenten; **Veraltet**, wenn er älter ist als das Panel (breite Bildschirme, ab 1536 px). |
| **Kanäle** | Die Kanäle, die gerade auf diesem Server laufen (ab 1536 px). |
| **Laufzeit** | Wie lange der Server schon läuft (ab 1536 px). |
| **Zuschauer · 1 h** | Die letzte Stunde als kleine Linie, ein Punkt pro Minute; der Spaltenkopf wechselt zwischen **Zuschauer · 1 h** und **Senden · 1 h**. Zeigst du auf die Linie, siehst du den Wert der Minute. |

Ringe und Balken sind blau, ab 80 % gelb und ab 95 % rot; die Zahl steht immer
daneben. Ping wird ab 150 ms gelb und ab 400 ms rot. Die Zahlen kommen aus der
letzten Meldung des Servers: CPU, RAM, Netzwerk und Laufzeit von Agenten mit
Protokoll 17 oder neuer, die Adressen ab 18, Ping ab 19. Ein älterer Agent und
ein nicht verbundener Server zeigen dort „–“.

Zeigst du auf eine Zeile, erscheint an ihrem Ende **Einstellungen öffnen…** als
Knopf; **…** öffnet die Server-Aktionen (Abschnitt 5). Ein Klick auf eine Zeile
öffnet die Seite des Servers (Abschnitt 6). Die Tabelle zeigt 10 Server pro
Seite; **Zeilen pro Seite** bietet 10, 25 und 50. Auf dem Handy ist jeder Server
eine Karte mit denselben Zahlen, und **{n} weitere zeigen** lädt die nächsten.

Die Adressen sind die, von der die Verbindung des Servers zum Panel kommt, und
die seiner Netzwerk-Schnittstellen. Das Land kommt aus der GeoIP-Datenbank des
Panels (DB-IP), derselben, die **Live-Verbindungen** nutzt; eine private Adresse
hat keins.

Die **Status** (das Wort des Punkts):

| Status | Bedeutung |
|---|---|
| **Verbunden** | Der Agent ist verbunden und meldet sich (grüner Punkt). |
| **Nicht verbunden** | Der Server ist registriert, aber seine Verbindung zum Panel ist weg (rot). |
| **Wartet auf Registrierung** | Ein Load Balancer, dessen Agent sich noch nicht angemeldet hat (blau). |
| **Wartet auf seinen Agenten** | Main, dessen Agent sich noch nicht angemeldet hat (Abschnitt 3; blau). |
| **Agent zu alt (aktualisieren)** | Der Agent ist zu alt für das Panel. Nimm **Agent aktualisieren…** (Abschnitt 5; gelb). |
| **Wird geleert** | Der Server nimmt keine neuen Zuschauer an; laufende schauen weiter. Du hast auf seiner Seite **Leeren: keine neuen Zuschauer** eingeschaltet (Abschnitt 6.2), oder sein Agent startet gerade neu oder wird aktualisiert (gelb). |
| **Gekündigt** | Das Panel nimmt diesen Server nicht mehr an (grau). |

Gibt es noch keinen Server, steht dort „Noch keine Stream-Server“ mit dem Knopf
**Load Balancer hinzufügen**; findet die Suche oder der Filter nichts, „Kein
Server passt“ mit **Suche und Filter zurücksetzen**.

### 2.2 Fehler

Jeder Fehler, den das Panel an einem Server sieht, steht an vier Stellen: am
Warnzeichen seiner Zeile, in der Liste **Probleme** oben auf seiner Seite
(Abschnitt 6), in der Problemliste des Dashboards und als Vorfall unter
**Vorfälle** mit seinen Benachrichtigungen (Kapitel
[Vorfälle & Restream](./vorfaelle-und-restream.md)). Der Vorfall schließt sich
von selbst, wenn der Fehler vorbei ist. Nichts steht nur in einer Logdatei.

| Fehler | Wann | Nächster Schritt auf der Seite des Servers |
|---|---|---|
| **Nicht verbunden** | Die Verbindung des Agenten zum Panel ist seit 30 Sekunden weg (eine Übergabe des Agenten verbindet sofort wieder). | Prüfen, ob der Server läuft, sein Agent aktiv ist (`systemctl status iptvos-agent`) und er den Steuerport des Panels erreicht. |
| **Aktualisierung nötig: Agent {version}, Panel {panel}** | Der Agent ist älter als das Panel und wird nicht von selbst aktualisiert; der Grund steht darunter (Abschnitt 10). | **Agent aktualisieren…** (über SSH). |
| **Agent-Aktualisierung fehlgeschlagen** | Seine Aktualisierung ist fehlgeschlagen, von selbst oder mit **Agent aktualisieren…**; die Meldung des Servers oder des Netzes steht darunter. | Ursache beheben, dann **Agent aktualisieren…**; diese Version versucht das Panel nicht noch einmal von selbst. |
| **Zertifikat nicht erhalten ({names})** | Die Zertifizierungsstelle konnte den Server nicht prüfen, und sein Zertifikat läuft in 21 Tagen ab (oder er hat keines). | Port 80 in der Firewall des Servers und des Anbieters öffnen; das Panel versucht es stündlich erneut. |
| **Zertifikat läuft in {n} Tagen ab** | Weniger als ein Viertel der Laufzeit ist übrig (21 von 90 Tagen, bei einem kurzlebigen unter zwei Tagen). | Das Panel erneuert es von selbst; bleibt die Meldung, den Fehler des Zertifikats und Port 80 prüfen. |
| **Datenträger {mount} zu {n} % voll** | Ein Datenträger ist zu 95 % voll, die Aufnahme-Disk hat angehalten, oder die Film-Disk ist zu 97 % voll. | Platz freigeben oder Aufnahmen und Filme auf einen größeren Datenträger legen. |
| **{n} Kanäle hier ohne funktionierende Quelle** | Kanäle auf diesem Server, deren Quellen ausfallen (kein eigener Vorfall: die Benachrichtigungen der Kanäle decken es ab). | Reiter **Prozesse** oder **Kanäle › Ausgefallen**. |
| **Weiterleitungen zu {Server} verbinden nicht** | Dreimal hintereinander hat dieser Server den anderen nicht erreicht, um Kanäle von ihm zu lesen. | Prüfen, ob dieser Server den anderen auf dessen Relay-Port erreicht. |
| **Wiedergabeport {Adresse} vom Panel aus nicht erreichbar** | Das Panel prüft alle zwei Minuten von außen, ob es den Wiedergabeport des Servers erreicht; zweimal hintereinander nicht. | Port in der Firewall des Servers und des Anbieters öffnen; die Wiedergabeadresse prüfen. |
| **Hohe Netzwerkauslastung: {n} % seiner Netzwerkkarte mit {speed} Mbit/s** | Der Server sendet oder empfängt 95 % seiner **Geschwindigkeit der Netzwerkkarte** oder mehr (Warnung auf seiner Seite und im Dashboard, kein Vorfall). Neue Zuschauer kommen weiter herein. | Die Quelle einiger Kanäle auf einen anderen Server legen, einen Server hinzufügen oder beim Anbieter einen schnelleren Port anfragen. |
| **Prozessor ausgelastet: {n} %** | Der Prozessor lag im Mittel bei 90 % oder mehr und ist seit mindestens zehn Minuten nicht unter 80 % gefallen (Warnung auf seiner Seite und im Dashboard, kein Vorfall; für Main hat das Dashboard eine eigene). | Leg die Quelle einiger Kanäle auf einen anderen Server, füge einen Server hinzu oder nimm einen mit mehr Kernen. Auch das Umwandeln von Filmen braucht den Prozessor. |
| **Arbeitsspeicher fast voll: {n} %** | Dasselbe für den Arbeitsspeicher. Ohne freien Arbeitsspeicher beendet das System Programme. | Leg einige Kanäle auf einen anderen Server, füge einen Server hinzu oder gib diesem mehr Arbeitsspeicher. |
| **Die Verbindung zum Panel ist in der letzten Stunde {n}-mal abgebrochen** | Die Verbindung des Servers zum Panel ist innerhalb einer Stunde dreimal oder öfter abgebrochen (Warnung). | Das Netz zwischen Server und Panel prüfen (Paketverlust, eine Firewall, die ruhende Verbindungen schließt, die Statusseite des Anbieters). Ohne das Panel nimmt der Server keine neuen Zuschauer an. |
| **Uhr weicht um {n} Sekunden ab** | Die Uhr des Servers unterscheidet sich über seine letzten zehn Meldungen von der des Panels: 1,5 Sekunden nach oder 5 Sekunden vor (kritisch ab 2 Sekunden nach oder 20 vor). Zuschauer werden dann abgewiesen, obwohl der Kanal läuft. | `timedatectl set-ntp true` auf dem Server. Zeigen es mehrere Server, die Uhr des Panel-Servers prüfen. |

Lässt sich das Zertifikat einer Wiedergabe-Domain nicht erneuern, bleibt das ein
Vorfall für alle Server („Das Wiedergabe-Zertifikat für … konnte nicht erneuert
werden“), nicht einer pro Server.

### 2.3 Das Zertifikat

Zuschauer erreichen einen Load Balancer über HTTPS, wenn ein Zertifikat seine
Adresse nennt:

- **Das Zertifikat der Wiedergabe-Domain**: Mit einer Wiedergabe-Domain
  (**Einstellungen › Streaming**, Abschnitt 8) bekommt jeder Server dieses.
- **Ein Zertifikat für seine IP-Adresse**: Ohne Wiedergabe-Domain bekommt ein
  Load Balancer, der mit einer öffentlichen IP-Adresse hinzugefügt wurde, ein
  Zertifikat für diese Adresse von Let's Encrypt (das kurzlebige Profil, etwa
  sechs Tage). Das Panel holt es allein über diesen Server (die Prüfung kommt auf
  seinem Port 80), erneuert es, wenn die Hälfte übrig ist, und schickt es dem
  Server. Sein Port 443 liefert dann `https://{Adresse}`. Die Wiedergabeadresse
  bleibt, wie du sie gesetzt hast: HTTP auf Port 80 bleibt für ältere
  Set-Top-Boxen; setze die Wiedergabeadresse im Reiter **Einstellungen** auf
  `https://…`, wenn deine Player HTTPS können.

Die Seite des Servers zeigt das Zertifikat in der Karte **Zertifikat**: welches,
seine Namen, seinen Status (**Gültig**, **Wartet**, **Fehlgeschlagen**), den
Aussteller, wann es ausgestellt wurde, wann es abläuft, den letzten Versuch, den
Fehler und **Jetzt ausgeliefert**: was der Agent meldet, dass er ausliefert
(Agenten ab Protokoll 20).

### 2.1 Die Reihenfolge

Die Server stehen in deiner Reihenfolge. Zieh eine Zeile an ihrem Griff, oder
nimm **Ganz nach oben**, **Nach oben**, **Nach unten** oder **Ganz nach unten**
in ihrem Menü **…**. Die Reihenfolge wird sofort gespeichert. Solange eine
Spalte die Tabelle sortiert oder eine Suche oder ein Filter sie eingrenzt, lässt
sich die Reihenfolge nicht ändern (zeigst du auf einen Griff, steht dort warum). Ein neuer Server kommt ans Ende.

Zuschauerverteilung und Wiedergabe-Zertifikat stehen unter **Einstellungen ›
Streaming** (Abschnitt 8). Die Filmdateien auf den Stream-Servern stehen auf der
Seite **Bibliotheken** (Abschnitt 9).

---

## 3. Main: der Server des Panels

Main musst du nicht hinzufügen. Der Installer und jedes Update auf dem Server
(Kapitel [Installation](./installation.md)) registrieren den Agenten des
Panel-Servers selbst, und der Server tut es auch immer dann, wenn die
Stream-Engine später eingeschaltet wird (`sudo iptvos engine on`,
`sudo iptvos domain`). Bis dahin steht Main auf **Wartet auf seinen Agenten**,
und das Dashboard meldet: „Der Stream-Agent auf dem Server des Panels ({server})
ist nicht verbunden: Führe auf dem Panel-Server sudo iptvos check aus, der
Befehl nennt den nächsten Schritt“. `sudo iptvos check` beantwortet zwei Fragen
getrennt, ist das Panel bereit und ist die Stream-Engine bereit, und nennt den
einen nächsten Schritt, wenn eines davon nicht bereit ist.

Bei einer Neuinstallation startet die Stream-Engine automatisch. Ohne Domain oder Adresse verwendet der Installer die lokale Route. Prüfe hinter NAT, ob die Load Balancer Main auf Port 8444 erreichen. Mit `sudo iptvos engine on <Adresse>` änderst du die Adresse.

Main ist einer der Stream-Server, wie bei XUI: Die Serverliste eines Kanals
kann es nennen wie jeden Load Balancer, und ein Server führt einen Kanal genau
dann, wenn die Liste ihn nennt. Es gibt keinen Schalter, der Main herausnimmt,
keine Vorgabe und keinen Ersatz, und keine Datei zieht von selbst um. Jeder
Live-Kanal nennt mindestens einen Server: Kanal-Editor, Kanal eines Anbieters,
24/7-Kanal und M3U-Import fragen nach den Servern (bei einer Installation nur
mit Main ist Main im Formular angehakt), und keiner speichert einen Kanal ohne.
Ein Kanal ohne Server – ein älterer, ein früherer Import, sein einziger Server
entfernt – ist **Kein Server**: Er läuft nicht, Dashboard und Vorfälle sagen
es, und **Live-Streams** filtert sie (Problemfilter **Kein Server**), damit du
ihnen mit der Sammelaktion **Server** Server gibst, oder einzeln im Kanal. Das
Entfernen eines Servers nennt zuerst die Kanäle, die nur auf ihm laufen.

Main liefert wie ein Load Balancer aus:
Live-Kanäle, Catch-up und Filme. Die Zuschauer kommen über die Adresse des Panels; Caddy, der Webserver des Panels,
reicht sie an den Agenten weiter. Für die Load Balancer öffnet der Installer
zwei Ports: **8444** (die Verbindung der Agenten zum Panel) und **8445** (über
diesen Port holen Load Balancer Kanäle und Filme von Main).

Im Menü **Server-Aktionen** von Main gibt es **Einstellungen öffnen…** und, bei
einem Agenten mit Protokoll 17 oder neuer, **Agent neu starten…** (Abschnitt 5).
**Einstellungen öffnen…** öffnet den Reiter **Einstellungen** der Seite von Main
(Abschnitt 6.2); dort sagen die Felder von Main:

| Feld | Wirkung |
|---|---|
| **Name** | Der Name in den Listen. |
| **Wiedergabe-Adresse** | „Leer: die Adresse des Panels. Caddy auf diesem Server leitet die Zuschauer an seinen Stream-Agenten weiter.“ |
| **Relay-Adresse (optional)** | „Leer: die Link-Adresse des Panels, Port 8445 (die Load Balancer holen dort ihre Relays).“ |
| **Max. Zuschauer** | „Neue Zuschauer werden nach freier Kapazität verteilt. 0: keine Grenze.“ |

> **Panel hinter einem CDN:** Läuft die Adresse des Panels über einen CDN-Proxy,
> nimmt Main keine Zuschauer an, solange du keine **Wiedergabe-Adresse**
> einträgst, die nicht über den Proxy läuft.

Eine Installation nur mit Main ist ein vollständiges Panel: Sobald sich der
Agent von Main angemeldet hat, gehen die Zuschauer zu ihm.

---

## 4. Einen Load Balancer hinzufügen

Du brauchst:

- einen frischen Server mit **Ubuntu 24.04 oder 26.04** (amd64 oder arm64),
  auf dem kein IPTV-OS-Panel läuft;
- das **root-Passwort**, und der Server erlaubt root die Anmeldung per Passwort;
- den **SHA256-Fingerabdruck des SSH-Schlüssels des Servers**, abgelesen in der
  Konsole des Servers bei deinem Hosting-Anbieter (siehe „Der Fingerabdruck“
  unten);
- den SSH-Port des Servers, vom Panel aus erreichbar;
- der Server muss den Port **8444** des Panels erreichen, und seine Ports
  **80** und **443** müssen für Zuschauer und für die Zertifikatsprüfung offen
  sein.

So geht es mit „LB Frankfurt“:

1. **Überwachung › Server**, **Load Balancer hinzufügen**.
2. **IP-Adresse oder Hostname**: `203.0.113.10`.
3. **SSH-Port**: Vorgabe `22`.
4. **SSH-Fingerabdruck des Servers (SHA256)**: der Fingerabdruck aus der
   Konsole des Servers, also `SHA256:` und 43 Zeichen. Du kannst die ganze
   Zeile einfügen, die die Konsole ausgegeben hat; das Feld nimmt den
   Fingerabdruck heraus. **Installieren** bleibt grau, bis der Fingerabdruck
   vollständig ist.
5. **root-Passwort**: „Wird nur für diese Installation verwendet und nirgends
   gespeichert.“
6. **Name (optional)**: `LB Frankfurt`. Leer heißt: der Hostname des Servers.
7. **Installieren**.

### Der Fingerabdruck

Der Fingerabdruck sagt dem Panel, mit welchem Server es spricht. Das Panel
vergleicht ihn mit dem Schlüssel, den der Server zeigt, **bevor** es das
Passwort sendet. Ist es ein anderer Schlüssel, sendet das Panel nichts: kein
Passwort, keinen Befehl.

Im Fenster zeigt **Wo finde ich den Fingerabdruck?** die Schritte:

1. „Öffne die Konsole des Servers auf der Website deines Hosting-Anbieters (oft Konsole, VNC oder KVM genannt) und melde dich dort an. Verwende dafür kein SSH-Programm.“
2. „Führe diesen Befehl aus:“
   `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`
3. „Kopiere den Teil, der mit ‚SHA256:‘ beginnt, bis zum nächsten Leerzeichen und füge ihn in das Feld oben ein.“

> **In der Konsole ablesen, nicht über SSH.** „Warum die Konsole: Sie ist ein zweiter Weg zum Server, der nicht über SSH führt. Ein über SSH abgelesener Fingerabdruck stammt von dem, der unter dieser Adresse antwortet, und genau das prüft das Panel gleich.“

Das Panel füllt das Feld nie für dich aus und zeigt einen Schlüssel, den der
Server angeboten hat, nie als Wert zum Kopieren: Der Fingerabdruck muss von dir
kommen.

Das Fenster zeigt jetzt die Schritte; ein Symbol neben jedem Schritt zeigt, ob
er wartet, läuft, fertig ist, nicht nötig war oder fehlschlug:

| Schritt | Was passiert |
|---|---|
| **Per SSH anmelden** | Das Panel vergleicht den Schlüssel des Servers mit deinem Fingerabdruck, meldet sich dann als root an und speichert den Schlüssel: „Server-Schlüssel {fp} – geprüft und gespeichert; spätere Anmeldungen müssen denselben Schlüssel zeigen.“ |
| **System prüfen** | Ubuntu 24.04 oder 26.04, amd64 oder arm64, kein Panel auf dem Server. |
| **Agent herunterladen (signiertes Release)** | Der Server lädt den Agenten aus dem Release, das zur Version deines Panels passt, und prüft die Signatur von IPTV OS. |
| **Agent und Dienst installieren** | Agent und Worker als systemd-Dienst, dazu FFmpeg, eine Bibliothek für Filme mit ihren Watch Foldern und ein Verzeichnis für Aufnahmen, auf der Festplatte mit dem meisten freien Platz. |
| **Bei diesem Panel registrieren** | Der Agent meldet sich mit einem Einmal-Code an. |
| **Agent starten** | Der Dienst startet. |
| **Warten, bis er sich verbindet** | Bis zu 2 Minuten. |

Ist die Firewall `ufw` auf dem Server aktiv, öffnet die Installation dort die
Ports 80 und 443. Am Ende steht „Der Load Balancer ist installiert und
verbunden.“ Die ganze
Installation darf höchstens 30 Minuten dauern. Mit **Installation abbrechen**
hörst du vorher auf.

Der neue Load Balancer bekommt die Wiedergabe-Adresse `https://` und seine
IP-Adresse, hier `https://203.0.113.10`. Hast du einen Namen für ihn, trägst du
ihn auf der Seite des Servers im Reiter **Einstellungen** ein (Abschnitt 6.2).

> **Das Passwort:** Das Panel nutzt es nur für diese eine Anmeldung. Es
> speichert es nicht und schreibt es in kein Protokoll. Für **Agent
> aktualisieren…** gibst du es erneut ein.

### Wenn es nicht klappt

Schlägt ein Schritt fehl, sagt das Fenster warum. Hatte sich der Agent noch
nicht registriert, verschwindet der Server wieder aus der Liste. **Erneut versuchen** führt zurück zum Formular.

| Meldung | Was du tust |
|---|---|
| „Das root-Passwort für {host} ist falsch, oder der Server erlaubt root keine Anmeldung mit Passwort.“ | Passwort prüfen; beim Anbieter die root-Anmeldung per Passwort erlauben. |
| „{host} ist auf Port {port} nicht erreichbar: …“ | Adresse, SSH-Port und Firewall prüfen. |
| „Der Server unter {host} zeigt einen anderen SSH-Schlüssel als den eingegebenen Fingerabdruck. Es wurde nichts an ihn gesendet: kein Passwort, kein Befehl. …“ | Den Fingerabdruck noch einmal mit der Konsole des Servers vergleichen. Unter der Meldung nennt das Panel die Art des Schlüssels, den der Server angeboten hat, und den Befehl dazu („Der Server hat seinen {kind}-Schlüssel angeboten. Lies den Fingerabdruck dieses Schlüssels in der Konsole ab: ssh-keygen -lf /etc/ssh/{file}“). Stimmt der Fingerabdruck in der Konsole, nicht weitermachen: Unter dieser Adresse könnte jemand anderes antworten. |
| „Das ist ein MD5-Fingerabdruck. …“ / „Der Fingerabdruck ist nicht vollständig: …“ / „Das ist kein SHA256-Fingerabdruck. …“ / „Das enthält mehr als einen Fingerabdruck. …“ (unter dem Feld) | Den SHA256-Fingerabdruck eines Schlüssels einfügen: `SHA256:` und 43 Zeichen. |
| „Der Server zeigt einen anderen SSH-Schlüssel als den für ihn gespeicherten. Es wurde nichts an ihn gesendet: kein Passwort, kein Befehl. …“ | Hast du den Server neu installiert, entferne ihn und füge ihn mit seinem neuen Fingerabdruck neu hinzu. Sonst nicht weitermachen: Jemand anderes könnte antworten. |
| „Der Eintrag dieses Servers hat sich während der Installation geändert: …“ | Jemand hat den Server entfernt, oder für ihn wurde ein Schlüssel gespeichert, während die Installation lief. Öffne **Überwachung › Server** erneut und wiederhole die Installation, falls sie noch nötig ist. |
| „Dieses System wird nicht unterstützt. …“ | Den Server mit Ubuntu 24.04 oder 26.04 neu installieren. |
| „Auf diesem Server ist ein IPTV-OS-Panel installiert. …“ | Einen eigenen Server für den Load Balancer nehmen. |
| „Der Server kann das Release nicht herunterladen. …“ | Internetverbindung und DNS des Servers prüfen. |
| „Das Release dieses Panels ist auf dem Release-Server noch nicht veröffentlicht.“ | Später erneut versuchen. |
| „Der Agent konnte sich nicht bei diesem Panel registrieren. …“ / „Der Agent läuft, hat sich aber nicht mit diesem Panel verbunden. …“ | Der Server muss Port 8444 des Panels erreichen (Firewall des Panels und des Anbieters). |

Ein heruntergeladenes Release mit falscher Signatur oder ein beschädigtes Paket
wird nicht installiert.

### Ohne SSH: der Installationsbefehl

Erreicht das Panel den Server nicht per SSH, klickst du im Fenster auf „Per SSH
nicht erreichbar? Den Installationsbefehl verwenden“:

1. **IP-Adresse oder Hostname** und **Name (optional)** eintragen.
2. **Befehl erzeugen**.
3. Den **Registrierungsbefehl** mit **Kopieren** kopieren und als root auf dem
   Server ausführen. Er installiert den Stream-Agenten in der Version des
   Panels, verbindet den Server mit dem Panel und startet ihn. Der Server muss
   den Port **8444** des Panels erreichen.

Beginnt der Befehl mit `iptv-agent enroll`, hat das Panel keine Release-Dateien
für Load Balancer. Dieser Befehl verbindet nur einen Server, auf dem der Agent
schon installiert ist.

Der Code darin gilt nur einmal und läuft nach 24 Stunden ab. Er wird nicht noch
einmal angezeigt; einen neuen holst du mit **Installationsbefehl…** in der
Zeile des Servers. Einen so hinzugefügten Server aktualisiert das Panel nicht
per SSH.

---

## 5. Server-Aktionen

Das Menü **Server-Aktionen** (drei Punkte) einer Zeile; dieselben Aktionen
stehen oben auf der Seite eines Servers unter **Mehr**:

| Aktion | Was sie tut |
|---|---|
| **Einstellungen öffnen…** | Nur in der Zeile: öffnet die Seite des Servers im Reiter **Einstellungen** (Abschnitt 6.2). |
| **Agent aktualisieren…** | Nur bei per SSH installierten Load Balancern. Das Panel meldet sich mit dem root-Passwort, das du eingibst, erneut an, prüft den gespeicherten Server-Schlüssel, bevor es das Passwort sendet, und bringt den Agenten auf das Release deines Panels. Zuschauer bleiben verbunden. Ein gespeicherter Schlüssel wird hier nie ersetzt; ist für einen Server noch keiner gespeichert, übernimmt das Panel den, den der Server jetzt zeigt. Trägst du vorher den Fingerabdruck ein, prüft es den Schlüssel, bevor es das Passwort sendet. |
| **Installationsbefehl…** | Nur bei Servern, die mit dem Befehl hinzugefügt wurden: ein neuer Registrierungsbefehl mit neuem Einmal-Code. |
| **Agent neu starten…** | Nur bei einem verbundenen Server, dessen Agent Protokoll 17 oder neuer hat, auch bei Main. Fragt „Agent auf {name} neu starten?“: „Ein neuer Agent-Prozess übernimmt, wie bei einem Update. Zuschauer schauen weiter; einzelne über HTTPS verbinden sich vielleicht einmal neu.“ Danach steht dort „Der Agent auf {name} startet neu.“ |
| **Entfernen…** | Nur bei Load Balancern. „Seine Zuschauer und Kanäle stoppen sofort, und das Panel nimmt ihn nicht mehr an. Um ihn wieder zu nutzen, füge ihn erneut hinzu.“ Auf dem Server selbst deinstalliert das Panel nichts. |

### Beispiel: „LB Frankfurt“ unter einem Namen

Du hast bei deinem DNS-Anbieter `lb1.example.com` auf `203.0.113.10` gelegt.

1. **Server-Aktionen › Einstellungen öffnen…** bei „LB Frankfurt“.
2. **Wiedergabe-Adresse**: `https://lb1.example.com`.
3. **Max. Zuschauer**: `800`.
4. **Speichern**.

Neue Zuschauer gehen jetzt an `https://lb1.example.com`. Das Zertifikat für
diesen Namen bekommt der Server über das Wiedergabe-Zertifikat (Kapitel
[Einstellungen](./einstellungen.md), Abschnitt 6.3).

---

## 6. Die Seite eines Servers

Ein Klick auf die Zeile eines Servers öffnet seine Seite. Oben stehen sein Name,
sein Status, „Load Balancer“ (bei Main „Main · Server dieses Panels“, oder
„Server dieses Panels · keine Zuschauer“, solange es keine beliefert) mit seinem
Host, wenn der keine seiner Adressen ist, und **Mehr** mit den Server-Aktionen
(Abschnitt 5). Darunter:

| Angabe | Inhalt |
|---|---|
| **IP-Adressen** | Bis zu drei Adressen, jede mit Flagge und Ländercode oder „privat“; „+{n} weitere“ für den Rest. |
| **Kanäle** | Die Kanäle, die gerade auf dem Server laufen. |
| **Letzte Meldung** | Wann sich sein Agent zuletzt gemeldet hat. |

Hat der Server Fehler, folgt die Liste **Probleme** (Abschnitt 2.2): jeder mit
seit wann, was der Server, die Zertifizierungsstelle oder das Netz gemeldet hat,
und **Nächster Schritt:**; neben einem Aktualisierungsfehler steht **Agent
aktualisieren…**.

Ein verbundener Server zeigt dann sechs gleich hohe Kacheln mit denselben Zahlen
wie die Liste: **Zuschauer** (von {max}, mit Balken), **Netzwerk** (↑ gesendet,
↓ empfangen, Balken gegen die Netzwerkkarte), **CPU** (Ring und Kerne), **RAM**
(Ring und belegt / gesamt), **Ping** („Panel ↔ Server“; „braucht einen neueren
Agent“ bei einem Agenten vor Protokoll 19) und **Agent** (Version, **Veraltet**,
wenn er älter ist als das Panel, „läuft seit {Zeit}“).

Ist der Server nicht verbunden, zeigt die Seite „Dieser Server ist nicht
erreichbar. Seine letzte Meldung kam {when}.“ Ein Load Balancer, der sich noch
nicht angemeldet hat, zeigt „Der Agent dieses Servers hat sich noch nicht
angemeldet. Seine Zahlen erscheinen, sobald er verbunden ist.“; Main zeigt „Der
Agent auf dem Server des Panels hat sich noch nicht angemeldet. Er tut das
innerhalb einer Minute von selbst; bleibt es dabei, führe auf dem Server
des Panels sudo iptvos check aus.“ Die Seite lädt alle 5 Sekunden neu und hat
drei Reiter.

### 6.1 Übersicht

**Ressourcennutzung**: „Die letzten 24 Stunden, ein Punkt pro Minute.“ Vier
Diagramme: **CPU**, **RAM**, **Disk (vollste)** und **Netzwerk** (**Gesendet**
und **Empfangen**), jedes oben rechts mit seinem Wert jetzt. Zeigst du auf ein
Diagramm, siehst du die Werte dieser Minute. Das Panel hebt die Last eines
Servers pro Minute einen Tag lang auf. Ein Server ohne Daten zeigt „Noch keine
Nutzung aufgezeichnet“; ein Agent älter als Protokoll 17 „Sein Agent (Protokoll
{n}) meldet die Last des Servers nicht. Aktualisiere ihn, um die Diagramme
hier zu sehen.“

Ist eine **Geschwindigkeit der Netzwerkkarte** gesetzt (Abschnitt 6.2) und
nutzt der Server mehr als 90 % davon (gesendet oder empfangen), steht unter den Diagrammen eine blasse
Zeile: „Nutzt {pct} % seiner Netzwerkkarte mit {n} Mbit/s. Erwäge, die
Quelle einiger Kanäle auf einen anderen Server zu legen.“ Ab 95 % ist das auch
ein Fehler (Abschnitt 2.2). Zuschauer werden dadurch nicht begrenzt.

Unter den Diagrammen fasst das Panel den Tag zusammen, sobald es Daten für
20 Stunden hat: „Es ist Luft“ oder „Wenig Luft“. Es nimmt den Prozessor und den
Arbeitsspeicher, lässt die vollsten 5 % der Minuten weg und nennt den Teil, der
stärker genutzt war. Ab 85 % heißt es „Wenig Luft“, mit dem, was du tun kannst. Daneben
steht, wann die meisten Zuschauer gleichzeitig da waren.

Neben den Diagrammen steht die Karte **Zertifikat** (Abschnitt 2.3).

**Kanäle auf diesem Server** („Die Kanäle, die dieser Server zurzeit führt, und
woher er jeden bekommt.“) listet die Kanäle nach Namen mit **Bezieht von**:
**Der Anbieter** (er ist der Quellserver des Kanals, oder jeder Server bei
**Mehrere Quellserver**), der Name des Servers, von dem er holt, oder **Der
Anbieter (sein Server ist nicht erreichbar)** (Abschnitt 7); **Catch-up** zeigt
**Zeichnet auf**, wo der Server den Kanal aufzeichnet. Ein Klick öffnet den
Kanal.

**Verbindung zum Panel** („Ohne das Panel lässt ein Server niemanden Neuen
herein; seine Zuschauer enden nach der Zeit aus Einstellungen › Streaming.“):
**Abbrüche in der letzten Stunde** (ab 3 in Bernstein, dann auch ein Fehler,
Abschnitt 2.2), **Verbunden seit**, **Letzte Meldung**, **Ping**,
**Langsamster Relay-Verbindungsaufbau** (die langsamste Verbindung zu den
Servern, von denen er Kanäle holt) und **Letzter Abbruch**.

**Transcoding** („Womit dieser Server umwandelt, was seine Umwandlungen gerade
brauchen und wie viel sie brauchen dürfen.“), nicht bei einem Proxy-Server:

- **Grafikkarten**: Beim Start seines Agenten sucht der Server mit einer kurzen
  Testkodierung nach Grafikkarten („Der Server sucht mit einer kurzen
  Testkodierung nach Grafikkarten.“). Für **NVIDIA (NVENC)**, **Intel Quick
  Sync** und **VAAPI** zeigt er die Codecs, die die Karte kodiert hat
  (**H.264**, **H.265**), die **Karte**, ihren **Treiber**, die **Sitzungen in
  Gebrauch** („{n} von {max}“, wenn der Treiber sie begrenzt, und „{n} mit
  anderen Programmen“, wenn auch andere Programme die Karte nutzen) und die
  **Kartenlast**. Eine Karte, die da ist, aber nicht genutzt werden kann, zeigt
  **Nicht verfügbar** und „Nicht verfügbar, weil: …“ mit dem Grund, zum
  Beispiel ein Treiber, der nicht installiert ist, oder ein FFmpeg ohne den
  Encoder. „Keine Grafikkarte gefunden. Der Prozessor wandelt um.“ ist der
  Normalfall auf einem Server ohne Karte. Ein Kanal, der startet, während der
  Server noch sucht, wartet auf die Antwort, höchstens acht Sekunden und nur
  auf einem Server mit Karte. Der Server merkt sich die nutzbaren Karten,
  solange sein FFmpeg, seine Karten und ihre Treiber dieselben bleiben: Nach
  einem Agent-Update kennt er sie sofort.
- **Jetzt**: der **Prozessoranteil des Transcodings** („{pct} % aller Kerne ·
  Limit {limit} %“), die **Kanäle in Umwandlung** und, wenn es welche gibt, die
  Zahl bei **Unverändert weitergegeben** sowie unter **Niedrigere Qualitäten in
  Umwandlung** deren Zahl (mit einem Limit auch **Zusammen gegen das Limit**). Darunter jeder
  umgewandelte Kanal und jede niedrigere Qualität (mit ihrer Größe) mit dem, der sie
  umwandelt, und dem Anteil am Prozessor; ein Klick öffnet den Kanal.
- **Gleichzeitig umgewandelte Kanäle, höchstens** (0: kein Limit) und
  **Prozessoranteil für Transcoding, höchstens** (0: der Standard, 80 %; sonst
  10 bis 100): Darüber startet keine neue Umwandlung, damit die Kanäle, die der
  Server nur weitergibt, ihren Anteil behalten. Ein Kanal über einem Limit wird
  so weitergegeben, wie die Quelle ihn sendet, und meldet das. Der Anteil
  bezieht sich auf die Kerne, die der Server nutzen darf (in einem Container:
  auf dessen Kontingent). Eine Umwandlung, die startet, zählt mit einer
  Schätzung aus Bildgröße, Bildrate und Codec, bis der Server sie gemessen
  hat; so überschreiten Kanäle, die gemeinsam starten, das Limit nicht
  gemeinsam. Brauchen die Umwandlungen eine halbe Minute lang mehr als den
  Anteil, lässt der Server zuerst niedrigere Qualitäten weg und gibt
  dann den zuletzt gestarteten Kanal weiter, einen nach dem anderen; er wird wieder umgewandelt, wenn er das nächste Mal startet und
  Platz ist. Umwandlungen
  laufen außerdem mit niedrigerer Priorität als alles andere, was der Server
  tut. **Speichern** wendet die Limits sofort an.

Was ein Server für eine Grafikkarte braucht: den Treiber der Karte (bei NVIDIA
den proprietären Treiber mit seiner Encode-Bibliothek; bei Intel und AMD den
VAAPI-Treiber der Karte) und ein FFmpeg, das den Encoder hat (`h264_nvenc`,
`hevc_nvenc`, `h264_qsv`, `hevc_qsv`, `h264_vaapi`, `hevc_vaapi`). Die
Stream-Server nutzen das FFmpeg aus Ubuntus eigenem Paket; fehlt ihm ein
Encoder, nennt die Karte ihn beim Namen. Der Installer installiert keine
Treiber. Starte nach der Installation eines Treibers den Agenten auf dem Server
neu (`systemctl restart iptvos-agent`): Er sucht dann erneut.

**Disks und Speicher** zeigt jede Disk des Servers mit ihrem Einhängepunkt und
„{used} von {total}“, danach die **Filmbibliothek** (oder den **Film-Cache**
eines Servers, der Filme nur zwischenspeichert) und die **Aufnahmen**-Disk mit
ihrer Belegung, dem freien Platz und „aufgenommene Kanäle: {n}“. Ein Balken wird
ab 80 % gelb und ab 100 % rot.

### 6.2 Einstellungen

Die Karte **Server-Einstellungen** („Name, Adressen und Grenzen dieses Servers.
Neue Zuschauer folgen ihnen sofort.“):

| Feld | Wirkung |
|---|---|
| **Name** | Der Name in den Listen. |
| **Wiedergabe-Adresse** | „Wohin Zuschauer geschickt werden: https:// und der Name des Servers (mit Port, wenn nicht 443), ohne Pfad.“ (Main: Abschnitt 3.) |
| **Relay-Adresse (optional)** | „host:port, unter dem die anderen Stream-Server Kanäle von diesem Server beziehen. Leer: Host und Port der Wiedergabe-Adresse.“ |
| **Max. Zuschauer** | „Neue Zuschauer werden nach freier Kapazität verteilt. 0: keine Grenze.“ Gezählt werden Zuschauer von Kanälen, Catch-up, Filmen und Episoden. |
| **Max. Bandbreite** | Mbit/s. „Solange der Server so viel sendet, nimmt er keine neuen Zuschauer an. 0: keine Grenze.“ Das gilt für Kanäle, Catch-up, Filme und Episoden; wer dort schon einen Titel oder Catch-up schaut, kann weiter spulen. |
| **Geschwindigkeit der Netzwerkkarte** | Mbit/s. „Leer lassen, um die Geschwindigkeit zu nutzen, die der Server erkennt. Über 95 % davon warnt das Dashboard; Zuschauer werden dadurch nicht begrenzt.“ Darunter die erkannte Geschwindigkeit; **Ignorieren** verwirft eine erkannte Geschwindigkeit (kein Netzwerk-Balken, keine Warnung), **Erkannte nutzen** leert das Feld. |

**Speichern** ist nur aktiv, wenn sich etwas geändert hat; **Verwerfen** nimmt
die Änderungen zurück. Danach steht dort „Server-Einstellungen gespeichert.“

Die Karte **Neue Zuschauer** hat den Schalter **Leeren: keine neuen Zuschauer**:
„Neue Zuschauer gehen zu den anderen Servern des Kanals; wer hier schon schaut,
schaut weiter. Für eine Wartung: warte, bis Zuschauer 0 ist.“ Er wirkt
sofort („{name} nimmt keine neuen Zuschauer an.“ / „{name} nimmt wieder neue
Zuschauer an.“), und der Status zeigt **Wird geleert**. Ein geleerter Server
nimmt auch keine neuen Catch-up-Zuschauer an (Catch-up, das nur auf ihm liegt,
gibt es so lange nicht), und der nächste Server im Server-Baum eines Kanals wird
sein Quellserver; der geleerte Server behält seine Kanäle für die Zuschauer, die er
noch hat. Leert sein Agent selbst
für einen Neustart oder ein Update, steht in der Karte „Sein Agent leert gerade
selbst (ein Neustart oder Update).“

Die Karte **Seine Kanäle** hat die Schaltfläche **Seine Kanäle verschieben
nach …**: Sie „setzt in der Serverliste jedes Kanals einen anderen Server an die
Stelle von diesem“, bevor du den Server entfernst oder wenn er voll ist. Wähle
den anderen Server unter **Verschieben nach**. Noch ändert sich nichts: Das
Fenster listet „{n} Kanal/Kanäle werden verschoben:“ und gegebenenfalls „{n}
Kanal/Kanäle bleiben auf diesem Server:“ mit dem Grund je Kanal:

| Grund | Bedeutung |
|---|---|
| „seine Dateien liegen auf diesem Server“ | Ein eigener 24/7-Kanal, dessen Dateien auf diesem Server liegen und nicht auf dem anderen. |
| „der Agent des anderen Servers ist zu alt für seine Quelle oder seine festen Zeiten“ | Aktualisiere zuerst den anderen Server (Abschnitt 10). |
| „seine Serverliste wäre mit dem anderen Server nicht gültig; bearbeite sie am Kanal“ | Die Liste des Kanals wäre keine, die der Kanal-Editor speichert, zum Beispiel weil sie einen gekündigten Server nennt. Korrigiere die Liste auf der Seite des Kanals und verschiebe dann erneut. |

Über den Listen warnt das Fenster, wenn „Der andere Server ist gerade nicht
verbunden. Die verschobenen Kanäle laufen erst, wenn er wieder da ist.“, und es
zählt die Kanäle, deren Catch-up-Aufnahmen auf diesem Server liegen: Die
Aufnahmen bleiben hier und sind vom anderen Server aus nicht abrufbar; er
beginnt neu aufzunehmen. Für Kanäle mit **Minute Delay** darunter gilt der
Fallback der Verzögerung, bis der andere Server so lange aufgenommen hat wie die
Verzögerung.

**{n} verschieben** führt es aus, in einem Schritt: Jeder Kanal der Liste wird
verschoben oder keiner. Hat jemand die Server eines dieser Kanäle geändert,
nachdem das Fenster sie gelesen hat, wird nichts verschoben („Nichts wurde
verschoben: Die Server eines dieser Kanäle wurden inzwischen geändert. Prüfen
Sie die Liste erneut.“) und das Fenster liest die Liste neu. Die Meldung danach
sagt, wie viele verschoben wurden und wie viele bleiben. In jeder Liste bekommt der andere Server
dieselbe Position, hält also die Quelle, wo dieser sie hielt, und die Server,
die von diesem gezogen haben, ziehen von ihm. Stand der andere Server schon in
der Liste eines Kanals, steht er danach einmal darin. Auch als Server, auf dem
der Kanal aufnimmt oder sein Vorschaubild erzeugt, wird er eingesetzt. Laufende
Kanäle starten auf dem anderen Server neu; Catch-up, das auf diesem Server
aufgenommen wurde, zieht nicht mit um. Um die Kanäle eines Servers vorher zu
sehen: **Massenbearbeitung › Streams**, Filter **Server**.

Die Karte **SSH** zeigt **Host**, **SSH-Port** und **Host-Schlüssel**, den
SHA256-Fingerabdruck des Schlüssels, den das Panel bei der ersten Anmeldung
mit deinem Fingerabdruck verglichen und gespeichert hat (Abschnitt 4). Ändern kannst du sie hier nicht. Ein mit dem
Installationsbefehl hinzugefügter Server zeigt „Mit dem Installationsbefehl
hinzugefügt: das Panel hat keinen SSH-Zugang.“

#### Bevorzugte Zuschauer

In der Karte **Bevorzugte Zuschauer** darunter legst du fest, für welche
Zuschauer dieser Server da ist, nach Land oder Anbieter ihrer Adresse. Beides
schlägt das Panel in seinen GeoIP-Datenbanken nach. **Nimmt** hat drei
Möglichkeiten:

| Auswahl | Wirkung |
|---|---|
| **Alle** | Keine Regel (Vorgabe): Es entscheidet allein die Zuschauerverteilung. |
| **Bevorzugt** | „Zuschauer von dort kommen zuerst hierher, solange der Server Platz hat, sonst auf einen anderen. Alle anderen kommen nur, wenn kein anderer Server sie annehmen kann.“ |
| **Nur** | „Zuschauer von dort kommen zuerst hierher, sonst niemand: Was nur auf solchen Servern läuft, spielt für andere nicht. Hier aufgezeichnetes Catch-up und Minute Delay spielen für alle.“ |

Bei **Bevorzugt** und **Nur** gibst du mindestens eines von beiden an, höchstens
je 50:

- **Länder**: Wähle sie aus der Liste.
- **Anbieter (AS-Nummern)**: die Nummern ihrer Netze, durch Kommas getrennt, zum
  Beispiel `AS64500, AS64501`. Unter **IP prüfen** (Kapitel
  [Sicherheit](./sicherheit.md)) siehst du die Nummer zu jeder Adresse.

Ein Zuschauer passt, wenn eines davon auf ihn zutrifft. In welcher Reihenfolge
die Server gefragt werden, steht in Abschnitt 7. Beispiel: „LB Frankfurt“
bevorzugt Deutschland und Österreich, „LB Istanbul“ die Türkei. Ein Zuschauer aus
Wien bekommt Frankfurt, und Istanbul nur, wenn Frankfurt voll oder nicht
erreichbar ist.

Gut zu wissen:

- Eine Adresse, die die GeoIP-Datenbank nicht kennt (zum Beispiel ein Gerät in
  deinem eigenen Netz), passt zu keiner Regel.
- Solange eine GeoIP-Datenbank nicht geladen ist, sagt dir das die Karte, und die
  Regel sperrt niemanden aus: **Nur** nimmt dann auch Zuschauer, die kein anderer
  Server annehmen kann.
- Auch Filme und Episoden folgen der Regel. Einen Titel aus einer Playlist, den
  keiner seiner Server für einen Zuschauer spielen darf, leitet das Panel selbst
  weiter.
- Wer schon schaut, bleibt, wo er ist. Vorschauen des Teams beachten die Regel
  nicht.
- Ein Proxy-Server hat diese Karte nicht: Es zählt die Regel des Stream-Servers
  dahinter.

### 6.3 Prozesse

„Was jetzt auf diesem Server läuft: Kanäle, Prozesse und Importe. Alle 5
Sekunden aktualisiert.“ Die Zahl neben dem Reiter sind die laufenden Kanäle.

Oben stehen vier Kacheln: **Zuschauer** (mit „Laufende Kanäle: {n}“),
**Ausgehender Traffic** (mit „Eingang …“), **Speicher** (Arbeitsspeicher von
Agent und Workern, mit „Prozesse: {n}“) und **Festplatte** (die Aufnahme- und
VOD-Festplatte, mit der Agent-Version). Die Festplatte ist ab 85 % gelb und ab
97 % rot.

| Karte | Inhalt |
|---|---|
| **Kanäle** | Die Kanäle, die gerade auf dem Server laufen. Filter **Alle**, **Läuft**, **Startet**, **Ausgefallen** und die Suche **Kanäle suchen**. Spalten: **Kanal**, **Status**, **Quelle** (**Hauptquelle** oder **Backup {n}**), **Laufzeit**, **Neustarts (24 h)**, **Erstes Bild** (so lange hat es beim letzten Start des Kanals gedauert), **Zuschauer**, **Bitrate**, **Prozess** (**Agent** oder **Worker {pid}**). Ein Klick öffnet den Kanal. |
| **Prozesse** | „Der Agent und die Worker-Prozesse, die verschlüsselte Quellen lesen.“ Mit **PID**, **Kanäle**, **Quellverbindungen** und **Speicher**. |
| **Importe (FFmpeg)** | „Filme und Episoden, die dieser Server importiert.“ Mit **Datei**, **Schritt** und **Status** (**Läuft**, **Wartet**, **Fehlgeschlagen**). |

**Neustarts (24 h)** zählt, wie oft die Quelle in den letzten 24 Stunden
abbrach und der Kanal sich neu verband oder auf ein Backup wechselte. Ruhende
Kanäle stehen nicht in der Liste; sie starten, sobald ein Zuschauer sie öffnet.
Ein älterer Agent zeigt hier nichts: „Aktualisiere ihn, um hier seine
Kanäle und Prozesse zu sehen.“

---

## 7. Wie Zuschauer verteilt werden

Für jeden neuen Zuschauer wählt das Panel einen Stream-Server so:

1. **Die Server des Kanals**: die angehakten Server in der Karte **Server** im
   Kanal-Editor (Kapitel [Live-Streams](./live-streams.md), Abschnitt 5.7).
   Ein Kanal ohne angehakten Server läuft nirgends (**Kein Server**, Abschnitt 3).
2. Davon nur die Server, die verbunden sind, sich in den letzten 15 Sekunden
   gemeldet haben, nicht geleert werden (Abschnitt 6.2) und noch nicht mit
   ihrer **Max. Bandbreite** senden.
3. Haben Server **Bevorzugte Zuschauer** (Abschnitt 6.2), werden sie in dieser
   Reihenfolge gefragt: zuerst die für den Anbieter des Zuschauers, dann die für
   sein Land, dann die für alle, zuletzt die, die andere Zuschauer bevorzugen. Die
   nächste Gruppe bekommt den Zuschauer nur, wenn jeder Server der vorigen voll
   ist. Ein Server, der **Nur** andere Zuschauer nimmt, wird nicht gefragt.
4. Unter ihnen entscheidet die **Zuschauerverteilung** des Kanals, sonst die
   unter **Einstellungen › Streaming** (Abschnitt 8):
   - **Nach freier Kapazität** (Vorgabe): Je mehr Platz ein Server bis zu
     seinen **Max. Zuschauer** hat, desto mehr neue Zuschauer bekommt er; ein
     voller Server bekommt keine.
   - **Der Reihe nach**: ein Server nach dem anderen.

Das Panel zählt die Verbindungen einer Line über alle Server zusammen. Ist ihr
Limit erreicht, wird der neue Zuschauer abgewiesen; ein Wiederverbinden vom
selben Gerät und derselben Adresse zählt nicht doppelt.

Bei **Ein Quellserver** holt nur ein Server den Kanal vom Provider (der
Quellserver); die anderen holen ihn von diesem Server oder von dem Server, unter
dem sie hängen. Der Quellserver steht oben im Server-Baum des Kanals. Fällt der
Quellserver aus, übernimmt der nächste im Baum sofort; kommt ein früherer zurück, geht
die Quelle zu ihm zurück. Erreicht ein Server den Server nicht, von dem er holt
(der ist noch mit dem Panel verbunden, aber der Weg zwischen beiden ist
gestört), liest er den Anbieter selbst, bis das Panel neu plant, solange das
Panel verbunden ist und das Verbindungslimit des Anbieters Platz dafür lässt;
seine Zuschauer schauen weiter.

**Wenn das Panel nicht erreichbar ist**, tut ein Load Balancer nichts von sich
aus: Er lässt **niemanden Neuen** herein, auch keine Line, die sich direkt bei
ihm anmeldet. Laufende Zuschauer schauen noch so lange weiter, wie unter
**Zuschauer ohne das Panel** in **Einstellungen › Streaming** eingestellt
(Vorgabe 5 Minuten, 0 bis 10), damit ein Neustart oder Update des Panels
niemanden trennt; danach beendet der Load Balancer alle Zuschauer und stoppt
seine Kanäle. Ist das Panel zurück, sagt es den Load Balancern zuerst, welche
Lines inzwischen gesperrt, deaktiviert oder geändert wurden, und deren Zuschauer
enden sofort; Verbindungen über dem Limit einer Line schließen nach 30 bis 90
Sekunden. Solange das Panel verbunden ist, endet eine gesperrte oder
deaktivierte Line sofort auf jedem Server. **Server kündigen** stoppt einen Server
sofort.

---

## 8. Zuschauerverteilung und Wiedergabe-Zertifikat

Die Einstellungen der Stream-Server stehen unter **Einstellungen › Streaming**,
in den Karten **Stream-Server** (**Zuschauerverteilung**, **Zuschauer ohne das
Panel**) und
**Wiedergabe-Zertifikat**: Kapitel [Einstellungen](./einstellungen.md),
Abschnitte 6.1 und 6.3.

---

## 9. Filme und Serien auf den Stream-Servern

Die auf den Stream-Servern importierten Dateien stehen in der Karte **Dateien
auf den Stream-Servern** unten auf der Seite **Bibliotheken**
(**Bibliothek › Bibliotheken**): Kapitel
[Bibliothek](./bibliothek.md), Abschnitt 4.6.

Die Verzeichnisse, die ein Server nach neuen Dateien durchsucht, stehen in der
Karte **Watch Folder** auf derselben Seite (Abschnitt 4.7). Welche
Verzeichnisse das Panel dort nennen darf, wird auf dem Server selbst gesetzt:
`watch_roots` in `/etc/iptvos/agent.json`. Ein Server, dessen Agent für die
Karte zu alt ist, zeigt dort **Diesen Stream-Server aktualisieren**; nutze
**Agent aktualisieren…** (Abschnitt 5).

---

## 10. Updates

- **Main**: Ein Update des Panels (Kapitel
  [Backups & Updates](./backups-und-updates.md)) bringt auch den Agenten von
  Main auf die neue Version. Der laufende Agent übergibt seine Verbindungen an
  das neue Programm; Zuschauer bleiben verbunden.
- **Load Balancer** folgen von selbst: Nach dem Update des Panels bittet das
  Panel den Agenten jedes Load Balancers, einen nach dem anderen, sich auf die
  Version des Panels zu aktualisieren. Der Server lädt das signierte Release
  selbst, prüft es, und der laufende Agent übergibt seine Verbindungen an das
  neue Programm: Zuschauer bleiben verbunden. Erzwungen wird nichts. Ein Load
  Balancer behält seine Version und zeigt **Aktualisierung nötig** mit dem Grund,
  wenn:

  | Grund | Was tun |
  |---|---|
  | „Sein Agent kann sich noch nicht selbst aktualisieren“ | Sein Agent ist älter als diese Funktion oder wurde vor ihr installiert: Einmal **Agent aktualisieren…** über SSH richtet sie ein. |
  | „Sein Agent ist älter als Verbindungsprotokoll 21: Er bekommt keine Kanäle und keine Zuschauer, bis er aktualisiert ist“ | Ein kritischer Fehler: Ein Agent von vor dem 19.12.2026 prüft Lines noch selbst, solange das Panel weg ist; deshalb schickt ihm das Panel nichts. **Agent aktualisieren…** (über SSH). |
  | „Die Aktualisierung würde seine Zuschauer neu verbinden lassen“ | Das Update braucht einen Neustart des Agenten (neuer Speicher). Nimm **Agent aktualisieren…** zu einer ruhigen Stunde. |
  | „Er war nicht verbunden“ | Er wird aktualisiert, sobald er zurück ist. |
  | „Die Aktualisierung auf dem Server ist fehlgeschlagen“ / „nicht innerhalb von 15 Minuten geantwortet“ | Lies die Meldung auf seiner Seite, behebe die Ursache, dann **Agent aktualisieren…**. |
  | „Das Update ist zuerst auf einem anderen Server fehlgeschlagen“ | Nach einem Fehlschlag warten die übrigen, damit eine Version, die auf einem Server nicht läuft, nicht zum nächsten kommt. Es geht von selbst weiter, sobald mindestens so viele Server die neue Version haben, wie fehlgeschlagen sind: Bring den fehlgeschlagenen in Ordnung oder nimm **Agent aktualisieren…** auf einem Server. |
  | „Automatische Agent-Aktualisierungen sind aus“ | Schalte sie unter **Wartung › Updates** ein oder aktualisiere von Hand. |

  Ein Load Balancer, der fehlschlägt, berührt nie das Panel oder Main. **Wartung
  › Updates** sagt, wie viele Server die Version des Panels haben („3 von 4
  Servern sind auf 2.1.0“), listet die anderen mit ihrem Stand und hat den
  Schalter **Load Balancer nach dem Panel aktualisieren**. Das Terminal des
  Updates setzt sich mit einer Zeile pro Load Balancer fort („==> Load balancer
  LB Frankfurt: agent updated to 2.1.0“). Die Version jedes Servers steht in der
  Spalte **Agent**; Dashboard und Serverseite zeigen **Aktualisierung nötig**
  (Abschnitt 2.2).
- **Von Hand**: **Server-Aktionen › Agent aktualisieren…** (Abschnitt 5)
  aktualisiert den Agenten eines Load Balancers jederzeit über SSH.

#### Älteres Aktualisierungsskript eines Load Balancers reparieren

Bei älteren Installationen kann der Agent bereits die aktuelle Version melden, obwohl das Aktualisierungsskript oder die Lizenzdateien fehlen oder veraltet sind. Bei einer Installation über SSH verwendest du zuerst **Agent aktualisieren…**. Sonst brauchst du auf dem Load Balancer eine vertrauenswürdige Kopie des IPTV OS-Quellcodes mit dem Reparaturbefehl. Führe im Hauptverzeichnis des Repositorys als Administrator Folgendes aus.

```sh
sudo bash panel/internal/streamlink/lbinstall.sh repair
sudo iptvos check
```

Main muss das signierte Paket für die installierte Agentenversion und die CPU vorhalten. Der Befehl verwendet das vorhandene Serverzertifikat und prüft die Signatur, die Prüfsumme und den installierten Agenten. Bei Versionen ohne LICENSE und NOTICE ist zuerst ein Update nötig. Das bisherige Skript bleibt als `/opt/iptvos/lib/lbinstall.sh.before-repair` erhalten. Agent und Worker laufen weiter. Die Registrierung bleibt bestehen. Prüfe, ob LICENSE und NOTICE unter `/opt/iptvos` liegen.

### 10.1 Betriebssystem-Updates

Diese Updates bringen nur die IPTV-OS-Software. Das Betriebssystem auf deinen
Servern (zum Beispiel Ubuntu oder Debian) verwaltest du selbst: Das Panel
spielt keine System-Updates ein und startet keinen Server von selbst neu. Das
gilt auch für einen Server, den du bei IPTV OS mietest. Seine Seite in deinem
Kundenbereich hat eine Karte **Sicherheitsupdates** mit denselben Schritten.

Wir empfehlen, automatische Sicherheitsupdates einzuschalten und den
automatischen Neustart ausgeschaltet zu lassen.

**Ubuntu / Debian**

```bash
apt update && apt install -y unattended-upgrades
dpkg-reconfigure -plow unattended-upgrades
```

Damit werden Sicherheitsupdates einmal täglich installiert. Der Server startet
nur dann von selbst neu, wenn du das einschaltest: Lass
`Unattended-Upgrade::Automatic-Reboot` in
`/etc/apt/apt.conf.d/50unattended-upgrades` auf `"false"`. Unter Debian kommen
damit auch die normalen Stable-Updates. Wenn du nur Sicherheitsupdates
möchtest, lass in dieser Datei nur die Zeilen mit `label=Debian-Security`
stehen.

**AlmaLinux / Rocky Linux**

```bash
dnf install -y dnf-automatic
```

In `/etc/dnf/automatic.conf` `upgrade_type = security`, `apply_updates = yes`
und `reboot = never` setzen, danach einschalten:

```bash
systemctl enable --now dnf-automatic.timer
```

> **Neustarts unterbrechen Live-Streams.** Beim Neustart eines Servers, oder
> wenn ein Update einen Dienst neu startet, verlieren alle, die gerade live
> über ihn schauen, die Verbindung. Leg den Neustart in eine ruhige Stunde
> deiner Wahl und starte die Load Balancer nacheinander neu, nicht alle auf
> einmal.

Steht ein Neustart an? `ls /var/run/reboot-required` (Ubuntu / Debian) oder
`dnf needs-restarting -r` (AlmaLinux / Rocky Linux).

---

## 11. Welches Netz kommt nicht an

„Kunden eines Anbieters sagen, seit acht läuft nichts mehr. Liegt es an meinem
Server, am Namen, am Zertifikat oder nur an ihrem Netz?“ Das beantwortet
**Überwachung › Erreichbarkeit**.

Startet ein Zuschauer einen Kanal, schickt das Panel den Player zu einem
Stream-Server, und der Server meldet, welche Zuschauer kamen. Die Seite zählt
beides nach dem Netz der Zuschauer (AS-Nummer und Name, dazu das Land). Gezählt
werden Lines, nicht Versuche: Ein Player, der es zehnmal versucht, ist eine
Line. Adressen von Zuschauern werden nicht aufbewahrt. Server mit einem Agenten
vor 2.1.0 werden erst nach ihrem Update gezählt; die Seite nennt sie.

### 11.1 Befunde jetzt

Hier steht ein Netz, wenn viele seiner Lines nicht bei einem Server ankommen.
Das Panel prüft einmal in der Minute. Alles davon muss stimmen:

- mindestens 10 Lines des Netzes wurden in zehn Minuten zum Server geschickt;
- mindestens die Hälfte kam nicht an, und mindestens 5 Lines. Bei wenigen Lines
  müssen mehr fehlen, damit Zufall kein Befund ist: von zehn Lines sechs;
- in den letzten sieben Tagen dieses Netzes fehlten deutlich weniger. Dafür
  braucht das Netz eine Vergangenheit bei diesem Server;
- andere Netze kommen währenddessen beim Server an, mit mindestens 10 Lines. Das
  Panel wartet, bis es das mehrmals im Abstand von Minuten gesehen hat.

Am Abend dauert das fünf bis zehn Minuten, in einem kleinen Netz länger. Fallen
mehrere Netze zugleich aus, etwa alle eines Landes, ist jedes davon ein Befund.

Kein Befund ist deshalb: ein Server, der ausgefallen ist oder gerade
aktualisiert wird (dort kommt niemand an), eine Nacht mit drei Zuschauern, das
Laden von Playlists, Apps, die eine Adresse nur ausprobieren. **Kleinere Netze
werden nie bewertet**: Ihre Kunden können trotzdem ein Problem haben, das diese
Seite nicht zeigt.

Jeder Befund sagt, seit wann, wie viele Lines, ob dasselbe Netz bei deinen
anderen Servern noch ankommt, und einen dieser Zustände:

| Zustand | Bedeutung |
|---|---|
| **Kommt nicht an** | Höchstens eine von zehn Lines kommt an. |
| **Kommt schlechter an** | Einige kommen an, deutlich weniger als sonst. |

Darunter steht, wo es klemmt. Das Panel und bis zu zehn deiner anderen
Stream-Server sehen sich die Wiedergabe-Adressen des Servers an: den Namen (IPv4
und IPv6), den Port, das Zertifikat und die Antwort.

| Text | Was du tun kannst |
|---|---|
| **Der Server ist nicht erreichbar: Kein Ort bekommt eine Verbindung zu …** | Sieh nach dem Server und seiner Firewall (Abschnitte 2.2 und 6). Das steht nur da, wenn keine seiner Adressen eine Verbindung annimmt. |
| **Kein Ort bekommt eine Verbindung zu …; eine andere Adresse des Servers nimmt Verbindungen an.** | Der Server läuft. Sieh nach dieser einen Adresse: ihrem Port in der Firewall, ihrem Proxy, ihrem DNS-Eintrag. |
| **Der Name lässt sich nicht auflösen: …** | Prüfe den DNS-Eintrag der Wiedergabe-Domain. |
| **Der Name führt zu einer Adresse, die das Panel nicht als die dieses Servers kennt: …** | Prüfe den DNS-Eintrag, oder trage die Adresse beim Server ein. |
| **Das Zertifikat ist abgelaufen: …**, **Das Zertifikat gilt für einen anderen Namen: …**, **Dem Zertifikat wird nicht vertraut: …** | Erneuere es (Abschnitt 2.3). |
| **… ist von 2 von 3 Orten aus in Ordnung, von den anderen nicht.** | Etwas zwischen einigen Netzen und dem Server. Frag den Anbieter des Servers. |
| **Von 3 anderen Orten aus ist alles in Ordnung; … kommt nicht an.** | Server, Name und Zertifikat gehen. Es klemmt zwischen diesem Netz und dem Server. |

Angesehen werden die Adressen, zu denen Zuschauer jetzt geschickt werden. Eine,
deren eigene Prüfung fehlschlug (etwa **Port nicht erreichbar** in der Liste des
Servers), wird als „Nicht geprüft“ genannt. Zu
einer Adresse innerhalb eines Netzwerks (etwa `10.…` oder `192.168.…`) wird nur
verbunden, wenn das Panel sie als eigene Adresse des Servers kennt.

Die Seite sagt, dass Zuschauer nicht ankommen, nie warum. Sie ändert nichts:
Wegen eines Befunds kommt niemand auf einen anderen Server.

- **Lines anzeigen** öffnet **Lines** nur mit den betroffenen Lines (mit dem Recht,
  Lines zu sehen).
- **Verlauf** zeichnet die Ankünfte dieses Netzes bei diesem Server.
- **Adressen prüfen** lässt die Adressen jetzt noch einmal ansehen.
- **Hinweis schreiben** sagt es den Kunden dieses Netzes auf der Statusseite
  (Kapitel [Statusseite und Wartung](./statusseite.md), Abschnitt 3.3).

Ein Befund endet, wenn das Netz fünf Minuten lang wieder ankommt, oder wenn eine
Stunde lang niemand daraus dorthin geschickt wurde. Ist der Server selbst weg,
wartet der Befund bis zu einem Tag auf ihn. Danach steht er 30 Tage unter
**Frühere Befunde**.

Gemeldet wird es dir von der Alarmschwelle **Ein Netz kommt nicht an**
(**Streams › Ereignisse › Alarmschwellen**), die von Anfang an eingeschaltet ist:
eine Meldung je Befund, etwa
„Netz Example Telecom (ES) kommt seit 20:05 nicht bei LB Frankfurt an (41
Lines).“, und eine, wenn es vorbei ist.

### 11.2 Server und Netze

**Server** vergleicht die letzte Stunde jedes Servers mit seinen letzten sieben
Tagen, alle Netze zusammen. **Netze** listet jedes Netz bei jedem Server:
geschickte Lines, der Anteil, der ankam, der übliche Anteil und die Zeit, bis der
Zuschauer da war. Jede Line zählt einmal je Viertelstunde. Filtere nach Netz oder
AS-Nummer, Server, Land und Zeit. Netze mit weniger als drei Lines in einer
Viertelstunde stehen zusammen unter **Andere Netze**. Die Zahlen bleiben 30 Tage,
aber höchstens 3 Millionen Zeilen, eine je Netz, Server und Viertelstunde: 15
Server mit je 200 Netzen füllen das in etwa zehn Tagen, und die ältesten gehen
zuerst.

Die Grenzen stehen unter **Einstellungen › Streaming › Erreichbarkeit
beobachten** (Kapitel [Einstellungen](./einstellungen.md), Abschnitt 6.7).

---

## 12. Wer darf was?

| | Inhaber | Admin | Mitarbeiter | Betrachter |
|---|---|---|---|---|
| Seite **Server** ansehen | ja | ja | mit Berechtigung **Server** (lesen) | ja, ohne die Adressen |
| Seite eines Servers öffnen | ja | ja | mit Berechtigung **Server** (lesen) | nein |
| **Load Balancer hinzufügen**, **Server-Aktionen**, der Reiter **Einstellungen** eines Servers | ja | ja | mit Berechtigung **Server** (schreiben) | nein |
| **Erreichbarkeit** ansehen | ja | ja | mit Berechtigung **Server** (lesen) | ja, ohne die Adressen |
| **Adressen prüfen**, Hinweise auf der Statusseite | ja | ja | mit Berechtigung **Server** (schreiben) | nein |
| **Watch Folder** eines Servers (auf der Seite **Bibliotheken**) | ja | ja | mit Berechtigung **Filme & Serien** | nein |

---

## 13. Häufige Fragen

**Brauche ich überhaupt Load Balancer?**
Nein. Main liefert selbst aus. Load Balancer lohnen sich, wenn die Bandbreite
oder CPU des Panel-Servers nicht mehr reicht oder du Zuschauer in anderen
Ländern näher bedienen willst.

**Main steht auf „Wartet auf seinen Agenten“.**
Der Agent meldet sich innerhalb einer Minute von selbst an. Bleibt es dabei,
führe auf dem Panel-Server `sudo iptvos check` aus und nimm den nächsten
Schritt, den es nennt (Abschnitt 3).

**Die Installation meldet, der Agent habe sich nicht verbunden.**
Der Load Balancer muss Port 8444 des Panels erreichen. Prüfe die Firewall des
Panel-Servers und die deines Anbieters.

**Ich habe den Load Balancer neu installiert, jetzt meldet das Panel einen
geänderten SSH-Schlüssel.**
Das Panel arbeitet nur mit dem Schlüssel weiter, den es beim ersten Mal
gespeichert hat, und nichts ersetzt einen gespeicherten Schlüssel. Entferne den
Server mit **Entfernen…** und füge ihn mit dem neuen Fingerabdruck aus der
Konsole des Servers neu hinzu.

**Wie nehme ich einen Load Balancer aus dem Betrieb?**
Für eine Weile (Wartung): schalte auf seiner Seite **Leeren: keine neuen
Zuschauer** ein (Abschnitt 6.2) und warte, bis **Zuschauer** 0 ist. Endgültig:
mit **Entfernen…**. Seine Zuschauer und Kanäle stoppen sofort. Neue Zuschauer
gehen an die anderen Server. Willst du ihn später wieder nutzen, füge ihn neu
hinzu.

**Das Wiedergabe-Zertifikat bleibt auf „Wartet auf einen Server“.**
Das Panel fragt nur an, wenn mindestens ein Stream-Server verbunden ist. Sieh
nach, ob die Server auf **Verbunden** stehen.

**Das Zertifikat schlägt fehl.**
Die Fehlermeldung steht in der Karte. Meist zeigt ein Name noch nicht auf die
Server, oder Port 80 eines Servers ist geschlossen (Kapitel
[Einstellungen](./einstellungen.md), Abschnitt 6.3).
