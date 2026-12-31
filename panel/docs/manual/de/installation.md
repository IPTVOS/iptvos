---
description: "Das IPTV OS Panel mit einem Befehl auf deinem eigenen Ubuntu-Server installieren: Voraussetzungen, Optionen, die erste Anmeldung und der Befehl iptvos."
---

# Installation

Dieses Kapitel erklärt, wie du IPTV OS mit einem Befehl auf deinem eigenen
Server installierst, was der Installer auf den Server bringt und wie du dich das
erste Mal anmeldest. Am Ende findest du den Befehl `iptvos`, mit dem du auf dem
Server arbeitest.

Auf den Anmeldeseiten und in den Fußzeilen des Admin- und des Reseller-Panels
steht **Powered by IPTV OS**. Der Link öffnet die Lizenzübersicht in einem neuen
Tab. Ein eigener Servername oder ein Reseller-Logo ersetzt diesen Hinweis nicht.
Die installierte Version enthält `LICENSE` und `NOTICE` unter `/opt/iptvos/current/`.

> Die erste öffentliche Version ist **2.0.0 Stable**. Spätere Testversionen erscheinen im Beta-Kanal.

Streaming startet bei einer Neuinstallation automatisch. Halte die Ports 80, 443, 8444 und 8445 frei. Domain und HTTPS kannst du nach der Installation einrichten.
Wenn du später eine Domain einrichtest, bleibt die erkannte Streaming-Adresse erhalten. Mit `sudo iptvos engine on <Adresse>` änderst du die Adresse für Load Balancer.

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **Installer** | Das Skript `install-panel.sh`. Es prüft den Server, installiert alles und zeigt an, wie du dich anmeldest. |
| **Release-Paket** | Eine Version von IPTV OS für deinen Server, signiert von IPTV OS. |
| **Release-Kanal** | Welche Versionen der Server bekommt: **Stabil** oder **Beta**. |
| **Setup-Token** | Ein einmaliges Geheimnis, das der Installer anzeigt. Du brauchst es einmal, um das Owner-Konto anzulegen. |
| **Zugangscode** | Der geheime Teil der Panel-Adresse, z. B. `http://203.0.113.10/<code>`. |
| **`iptvos`** | Der Befehl auf dem Server für Status, Logs, Updates und Wiederherstellungen. |

Die Kurzform:

> **Ein Befehl installiert das Panel, seine Datenbank und den Stream-Agenten auf
> einem Server. Am Ende zeigt er die Panel-Adresse und das Setup-Token an.**

---

## 2. Was du brauchst

| | Mindestens | Empfohlen |
|---|---|---|
| Betriebssystem | Ubuntu 24.04 LTS (unterstützt) | Ubuntu 26.04 LTS |
| Prozessor | amd64 (x86-64) oder arm64 | – |
| Arbeitsspeicher | 2 GB RAM | 4 GB RAM oder mehr |
| Freier Speicherplatz | 20 GB | 40 GB oder mehr |

Außerdem:

- ein **frischer Server**: Darauf läuft nichts anderes, vor allem kein anderer
  Webserver;
- die Ports **80** und **443** sind frei;
- du kannst dich als `root` oder mit `sudo` anmelden.

Andere Systeme (andere Ubuntu-Versionen, Debian, andere Distributionen) lehnt
der Installer ab. Eine Domain ist optional: Ohne sie antwortet das Panel unter
der IP-Adresse des Servers per HTTP.

---

## 3. Installieren

Melde dich am Server an und führe aus:

```sh
curl -fsSL https://raw.githubusercontent.com/IPTVOS/iptvos/main/panel/deploy/install-panel.sh | sudo bash
```

Der Installer fragt nichts, was er selbst entscheiden kann. Er geht in dieser
Reihenfolge vor:

1. **Prüft den Server**: Betriebssystem, Prozessor, Arbeitsspeicher, freien
   Speicherplatz und ob die Ports frei sind. Passt etwas nicht, bricht er ab,
   bevor er etwas ändert, und sagt warum.
2. **Installiert die Systempakete** aus Ubuntu: PostgreSQL, Redis, FFmpeg und
   die Firewall `ufw`.
3. **Lädt das Release-Paket** des Release-Kanals herunter und prüft seine
   Signatur mit dem Signaturschlüssel von IPTV OS. Ein Paket ohne gültige
   Signatur oder ein verändertes Paket wird abgelehnt.
4. **Richtet die Dienste ein**, als systemd-Dienste auf diesem einen Server: das
   Panel, seine PostgreSQL-Datenbank, Redis, den Stream-Agenten und Caddy (den
   Webserver, der ein HTTPS-Zertifikat holt, wenn du eine Domain angibst).
5. **Legt die Datenbank an** und zufällige Geheimnisse (Passwörter von Datenbank
   und Redis, das Setup-Token, den Zugangscode). Sie bleiben auf dem Server in
   `/opt/iptvos/.env`, lesbar nur für `root`.
6. **Startet alles** und wartet, bis das Panel antwortet. Dann registriert er
   den Stream-Agenten beim Panel: Er erscheint auf der Seite **Server** als
   **Main** (Kapitel [Server](./server.md)).
7. **Öffnet die Firewall** für SSH, Port 80 und Port 443 sowie für die Ports
   8444 und 8445, über die sich Load Balancer mit dem Panel verbinden und
   Kanäle holen. Vorhandene Regeln bleiben.

Am Ende zeigt er an:

- die **Panel-Adresse**, `http://<Serveradresse>/<Zugangscode>` (mit Domain
  `https://<Domain>/<Zugangscode>`),
- das **Setup-Token**.

> **Wichtig:** Das Setup-Token wird **einmal** angezeigt. Kopiere es sofort.
> Solange es noch kein Owner-Konto gibt, zeigt `sudo iptvos setup-token` es
> erneut an.
>
> Außer auf der Einrichtungsseite funktioniert das Token nur auf dem Server
> selbst (für den Befehl `iptvos`). Eigene Programme und WHMCS nutzen einen
> persönlichen API-Key (**Mein Konto** › **API-Keys**).

### 3.1 Optionen

Optionen stehen hinter `bash -s --`, z. B.:

```sh
curl -fsSL https://raw.githubusercontent.com/IPTVOS/iptvos/main/panel/deploy/install-panel.sh | sudo bash -s -- --domain panel.example.com --email du@example.com
```

| Option | Was sie bewirkt |
|---|---|
| `--domain NAME` | Die Domain des Panels. Caddy holt dafür ein HTTPS-Zertifikat. Der DNS-Eintrag der Domain (A-Record) muss vorher auf diesen Server zeigen. |
| `--email ADRESSE` | E-Mail-Adresse für die Zertifikatshinweise von Let's Encrypt. |
| `--ip ADRESSE` | Optionale Adresse für die Verbindung der Load Balancer zu Main. Streaming startet automatisch. Für HTTPS richte DNS ein und führe nach der Installation `sudo iptvos domain <Name>` aus. |
| `--channel stable\|beta` | Der Release-Kanal. Standard: **stable**; solange keine stabile Version veröffentlicht ist, nimmt der Installer **beta** und sagt das. |
| `--version V` | Installiert genau diese Version statt der neuesten des Kanals. |
| `--package DATEI` | Installiert aus einem vorher heruntergeladenen Release-Paket, ohne etwas herunterzuladen. `SHA256SUMS` und `SHA256SUMS.sig` der Version müssen neben der Datei liegen; sie werden wie bei einem Download geprüft. |
| `--restore DATEI` | Stellt ein Backup deines Panels auf diesem Server wieder her (Abschnitt 5). |
| `--no-firewall` | Lässt die Firewall unverändert. |
| `--dry-run` | Prüft nur den Server und zeigt, was der Installer tun würde. Es wird nichts geändert. |

---

## 4. Das erste Mal anmelden

Öffne die Panel-Adresse im Browser. Es erscheint die Seite **Panel einrichten**:

1. Gib das **Setup-Token** aus dem Installer ein.
2. Wähle einen **Benutzernamen**, gib deine **E-Mail** und ein **Passwort** ein.
3. Klicke auf **Konto erstellen und anmelden**.

So entsteht das **Owner**-Konto, das Konto, das alles darf. Wie die Seite im
Einzelnen funktioniert, steht in [Erste Schritte](./erste-schritte.md).

---

## 5. Auf einen neuen Server umziehen (Wiederherstellen)

Um ein Panel umzuziehen oder es nach dem Verlust eines Servers zurückzuholen,
installierst du auf dem neuen Server mit einem Backup des alten (siehe
[Backups](./backups-und-updates.md)):

```sh
curl -fsSL https://raw.githubusercontent.com/IPTVOS/iptvos/main/panel/deploy/install-panel.sh | sudo bash -s -- --restore /root/iptvos-backup-datei
```

Kopiere die Backup-Datei vorher auf den neuen Server (z. B. mit `scp`). Der
Installer fragt nach der **Passphrase** des Backups. Er installiert das Panel,
lädt die Datenbank, die Einstellungen und Schlüssel und die gespeicherten
Dateien aus dem Backup und startet. Du meldest dich mit deinen bisherigen
Konten an; ein neues Setup-Token brauchst du nicht.

Zieht die Domain mit um, lass ihren DNS-Eintrag auf den neuen Server zeigen.

---

## 6. Den Installer erneut ausführen

Du kannst denselben Befehl jederzeit erneut ausführen. Er behält die Daten, die
Datenbank und die Geheimnisse, richtet die Dienste neu ein und installiert die
neueste Version des Kanals (oder dieselbe Version noch einmal). Der
Update-Kanal, ein mit `--base-url` gesetzter Spiegelserver und ein Paket mit Modulen
bleiben, wie sie sind. Eine Installation, die mittendrin abgebrochen ist, wird
so zu Ende geführt; was du beim ersten Mal angegeben hast, zum Beispiel `--ip`
oder `--channel`, gilt weiter. Fehlt die Datenbank eines installierten Panels, etwa
weil ihre Festplatte nicht eingehängt ist, ändert der Installer nichts und sagt es. Das Setup-Token zeigt er nur dann noch einmal an, wenn noch
niemand das Inhaber-Konto angelegt hat.

---

## 7. Der Befehl `iptvos`

Auf dem Server betreust du IPTV OS mit `iptvos` (als `root` oder mit `sudo`):

| Befehl | Was er tut |
|---|---|
| `iptvos status` | Dienste, Zustand, Version, freier Speicherplatz |
| `iptvos logs [Dienst] [-f]` | die Logs (z. B. `core`, `agent`, `db`) |
| `iptvos restart [Dienst…]` | startet alles oder einzelne Dienste neu |
| `iptvos update` | installiert die neueste Version des Release-Kanals |
| `iptvos update --check` | zeigt nur, ob eine neuere Version verfügbar ist |
| `iptvos update --channel beta` | wechselt den Kanal und aktualisiert |
| `iptvos restore DATEI` | stellt ein Backup auf diesem Server wieder her |
| `iptvos setup-token` | zeigt das Setup-Token, nur solange es kein Owner-Konto gibt |
| `iptvos domain NAME [E-MAIL]` | setzt die Domain (HTTPS); `iptvos domain --none` entfernt sie |
| `iptvos check [--wait]` | beantwortet zwei Fragen getrennt: Ist das Panel bereit, ist die Stream-Engine bereit; nennt den einen nächsten Schritt, wenn eines nicht bereit ist (`--wait` wartet bis zu einer Minute auf den Agenten von Main) |
| `iptvos engine on [ADRESSE]` | schaltet die Stream-Engine ein: ADRESSE ist die öffentliche IP oder der Name, unter dem Load Balancer diesen Server erreichen (Standard: die Domain des Panels, sonst die eigene Adresse dieses Servers). Startet das Panel neu, registriert den Agenten dieses Servers als **Main** und prüft beides; es wird keine Datei bearbeitet |
| `iptvos engine` / `iptvos engine off` | zeigt den Zustand der Stream-Engine / schaltet sie aus |
| `iptvos agent-sync` | bringt den Stream-Agenten auf die Version des Panels und registriert ihn als **Main**, falls das noch nicht geschehen ist; Install, Update und der Server selbst (wenn die Engine eingeschaltet wird) tun das von selbst |

Updates erklärt das Kapitel [Backups & Updates](./backups-und-updates.md).

---

## 8. Was der Installer nicht tut

- Er fragt **kein** Root-Passwort ab und speichert keines.
- Du brauchst **kein Konto bei IPTV OS**.
- Er sendet **nichts** an IPTV OS. Der Server holt nur den öffentlichen
  Release-Kanal und die Release-Dateien, bei der Installation und wenn du nach
  Updates suchst.

---

## 9. Häufige Fragen

**Der Installer lehnt das Betriebssystem ab.**
Installiere den Server mit Ubuntu 26.04 (empfohlen) oder 24.04 und starte neu.

**Er meldet, Port 80 oder 443 sei belegt.**
Auf dem Server läuft ein anderer Webserver. Nimm einen frischen Server oder
entferne den anderen Webserver vorher.

**Ich habe das Setup-Token verloren.**
Solange es kein Owner-Konto gibt, führe `sudo iptvos setup-token` aus.

**Kann ich IPTV OS selbst bauen und das installieren?**
Der Installer installiert nur von IPTV OS signierte Pakete. Selbst gebaute
Installationen werden nicht unterstützt.
