---
description: "Das IPTV-OS-Panel (Main) Schritt für Schritt auf einen anderen Server umziehen: Backup, einmaliger Umzugscode, Installation mit --restore, Übergabe an die Load Balancer, DNS und der Weg zurück."
---

# Main umziehen

Dieses Kapitel erklärt, wie du dein Panel – den Server, den IPTV OS **Main**
nennt – auf einen neuen Server umziehst: eine größere Maschine, ein anderes
Rechenzentrum, ein frisches Ubuntu. Deine Lines, Reseller, Einstellungen und
Schlüssel kommen mit, deine Load Balancer folgen von selbst, nichts wird neu
hinzugefügt oder neu angemeldet.

Im Menü findest du alles unter **Wartung › Main umziehen** (nur Inhaber).
Dieselben Schritte gehen auf der Kommandozeile des Servers mit
`sudo iptvos move`.

---

## 1. Der Umzug in einem Absatz

Das alte Main erstellt ein verschlüsseltes Backup und einen einmaligen
**Umzugscode**. Du installierst den neuen Server mit diesem Backup. Das neue
Main **übernimmt** dann mit dem Code: Das alte Main prüft den Code und ob der
neue Server seine Schlüssel hat, teilt seinen Load Balancern die neue Adresse
mit und hält an – keine Zuschauer, keine Änderungen, keine Hintergrundarbeit
(keine E-Mails, Rechnungen, Downloads oder Backups). Du stellst die
DNS-Einträge um und entfernst IPTV OS vom alten Server, sobald alles läuft.

> **Das alte Main bleibt, bis das neue läuft. Übernahme mit dem Code. DNS zuletzt.**

Was umzieht und was nicht:

| Kommt mit dem Backup | Bleibt auf dem alten Server |
|---|---|
| Die Datenbank: Lines, Reseller, Pakete, Kanäle, Einstellungen, das Team | Aufnahmen, Catch-up und die VOD-Bibliothek auf der Platte von Main |
| Der geheime Schlüssel des Panels, Zugangspfad und Domain | Das Release-Token (seine Datei kopierst du selbst, siehe Schritt 3) |
| Die Link-Schlüssel der Stream-Engine: Jeder Load Balancer behält sein Zertifikat | Die Verknüpfung mit dem IPTV-OS-Konto (das neue Panel unter **Einstellungen › IPTV-OS-Konto** neu verknüpfen) |
| Der Datenordner des Panels (Logos, Storefronts, Status-Clips …) | Der eigene Stream-Agent von Main: Der neue Server meldet seinen eigenen an |

---

## 2. Bevor du anfängst

Du brauchst:

- **Einen neuen Server** mit Ubuntu 26.04 (empfohlen) oder 24.04, mindestens
  2 GB Arbeitsspeicher, ohne andere Installation, Ports **80, 443, 8444 und
  8445** offen.
- **Seine öffentliche IP-Adresse.** Der alte Server und jeder Load Balancer
  müssen ihn auf Port 8444 erreichen.
- **Die Backup-Passphrase** (**Wartung › Backups**). Der Assistent fragt
  danach, damit sicher ist, dass du sie hast: Ohne sie kann der neue Server das
  Backup nicht öffnen.
- **SSH-Zugang** als root auf beide Server.

Vorbereiten:

- **Die DNS-TTL einen Tag vorher senken.** Wenn die Domain des Panels oder eine
  Play-Domain auf den alten Server zeigt, setze die TTL dieser Einträge einen
  Tag vor dem Umzug auf 300 Sekunden. Dann wirkt die Umstellung in Schritt 5
  in Minuten.
- **Eine ruhige Zeit wählen und ankündigen.** Änderungen im alten Panel nach
  dem Backup kommen nicht auf den neuen Server. Kündige ein Wartungsfenster an
  (**Überwachung › Vorfälle › Wartung**; der Button **Wartungsfenster
  ankündigen** im Assistenten führt dorthin) und ändere in der Zeit nichts –
  keine neuen Lines, keine Bestellungen.

---

## 3. Schritt für Schritt

Öffne **Wartung › Main umziehen**. Die Seite zeigt sechs Schritte; jede Karte
sagt **Erledigt**, **Jetzt** oder **Später**.

### Schritt 1 – Vorbereiten

Lies die Liste noch einmal. Der Kasten **Was Zuschauer merken** sagt, was die
Umstellung für Zuschauer bedeutet (Abschnitt 5).

### Schritt 2 – Backup für den Umzug

1. Trage die **IP-Adresse des neuen Servers** ein – seine öffentliche IP, ohne
   `http://` und ohne Port.
2. Gib die **Backup-Passphrase** ein.
3. Klicke **Umzugs-Backup erstellen**.

Das Panel zeigt jetzt den **Umzugscode**, zum Beispiel
`K7QM-2XTA-9WBN-RD4F-HZ6P-3CVE`:

> **Notiere ihn sofort.** Er wird nur dieses eine Mal angezeigt. Er gilt
> einmal, nur auf dem neuen Server, 24 Stunden lang. Fünf falsche Versuche
> machen ihn ungültig.

Das Backup entsteht im Hintergrund; sobald es fertig ist, zeigt die Karte die
Datei mit **Herunterladen**. Es liegt außerdem unter **Wartung › Backups**.

Code verloren oder die 24 Stunden vorbei? **Umzug abbrechen…** und das
Umzugs-Backup neu erstellen: Der alte Code gilt dann nicht mehr, das Backup
bleibt.

> **Die Server bleiben, wie sie sind.** Vom Umzugs-Backup bis zur Übergabe
> oder zu **Umzug abbrechen…** fügt das alte Panel keinen Load Balancer hinzu,
> installiert, kündigt oder entfernt keinen: Das Backup enthält sie so, wie sie
> sind, und das neue Main übernimmt nur diese. Ändern sie sich trotzdem, wird
> die Übergabe abgelehnt – brich den Umzug ab und erstelle das Umzugs-Backup
> neu.

### Schritt 3 – Neuen Server installieren

Die Karte zeigt zwei Befehle, jeweils mit **Kopieren**:

1. **Backup auf den neuen Server kopieren** – auf dem alten Server ausführen:

   ```bash
   scp /var/lib/iptvos/core/backups/iptvos-20261219-201500-manual.iptvos-backup root@203.0.113.10:/root/
   ```

2. **Mit dem Backup installieren** – auf dem neuen Server ausführen:

   ```bash
   curl -fsSL https://raw.githubusercontent.com/IPTVOS/iptvos/main/panel/deploy/install-panel.sh | sudo bash -s -- --ip 203.0.113.10 --restore /root/iptvos-20261219-201500-manual.iptvos-backup
   ```

Der Installer fragt nach der Backup-Passphrase, stellt Datenbank,
Einstellungen und Schlüssel wieder her, startet das Panel und meldet den
eigenen Stream-Agenten des neuen Servers an. Melde dich dort mit deinen
gewohnten Konten und Passwörtern an.

**Solange das Repository privat ist**, werden die Releases mit einem
Release-Token gelesen. Die Befehle nehmen es dann mit: Der Kopierbefehl
kopiert `/etc/iptvos/release-token` mit, der Installationsbefehl bekommt
`--release-token-file /root/release-token`. Das Token selbst zeigt das Panel
nie an.

> **Warum `--ip`?** Das neue Main braucht für die Load Balancer eine eigene
> Adresse – die Domain zeigt bis Schritt 5 noch auf den alten Server. Mit
> `--ip` verbinden sich die Load Balancer mit der IP des neuen Servers und
> bleiben auch nach der DNS-Umstellung dabei.

### Schritt 4 – Übergeben

Führe auf dem neuen Server aus:

```bash
sudo iptvos move finish
```

Der Befehl fragt nach dem Umzugscode. (Oder melde dich im neuen Panel an,
öffne dort **Wartung › Main umziehen**, gib den Code unter **Umzugscode** ein
und klicke **Übernehmen**.)

Was passiert:

1. Das neue Main verbindet sich auf Port 8444 mit dem alten – mit einem
   Zertifikat, das nur ein Server mit den Schlüsseln des Panels ausstellen kann.
2. Das alte Main prüft den Code und ob der neue Server mit seinen Schlüsseln
   antwortet.
3. Das alte Main teilt jedem Load Balancer die neue Adresse mit. Jeder prüft
   sie selbst und verbindet sich in Sekunden dorthin – mit seinem alten
   Zertifikat.
4. Das alte Main schaltet auf **umgezogen**: Es nimmt keine Zuschauer und
   keine Änderungen mehr an, und jede Seite zeigt **Dieses Panel ist auf einen
   anderen Server umgezogen** mit **Neues Panel öffnen**.

Im neuen Panel zeigt **Wartung › Main umziehen** jetzt **Dieses Panel ist das
neue Main** und die Tabelle **Load Balancer**: für jeden **Verbunden** oder
**Noch nicht**.

**Das neue Main erreicht das alte nicht** (eine Firewall, Port 8444 des alten
Servers zu)? Öffne im alten Panel in Schritt 4 **Das neue Main erreicht diesen
Server nicht?**, trage die **Adresse des neuen Panels** ein und klicke **Als
umgezogen markieren…**. Das alte Main teilt seinen Load Balancern die neue
Adresse trotzdem mit und hält an.

### Schritt 5 – DNS umstellen

Setze bei deinem DNS-Anbieter den A-Eintrag (und AAAA, wenn du IPv6 nutzt)
jeder Domain, die auf den alten Server zeigte, auf die IP des neuen Servers:

- die Domain des Panels (zum Beispiel `panel.example.com`): Der neue Server
  holt sein HTTPS-Zertifikat, sobald der Eintrag dorthin zeigt;
- Play-Domains, die auf den eigenen Server von Main zeigen
  (**Einstellungen › Streaming**).

Die Seite listet auch die DNS-Einträge, die das Panel bei Cloudflare verwaltet,
mit der Adresse, auf die jeder zeigt, und **Zu ändern** oder **Aktuell**. Von
selbst ändert das Panel sie nicht. Öffne im neuen Panel **Einstellungen ›
Domains**, trag in der Karte **Cloudflare DNS** die IP des neuen Servers als
**IP des Hauptservers** ein und klick **Speichern**. Wähle dann im Menü jeder
Domain **DNS-Eintrag aktualisieren**.

Load Balancer behalten ihre eigenen Adressen; ihre Play-Domains bleiben, wie
sie sind.

### Schritt 6 – Alten Server stilllegen

Behalte den alten Server, bis das neue Main läuft, jeder Load Balancer
**Verbunden** zeigt und das DNS auf den neuen Server zeigt. Er ist dein Weg
zurück (Abschnitt 6). Entferne dann IPTV OS davon:

```bash
sudo iptvos uninstall
```

Ein letzter Datenbank-Dump bleibt in `/root/iptvos-final-<Zeit>/`. Im neuen
Panel entfernt **Umzug schließen** den Hinweis aus **Wartung › Main umziehen**.

---

## 4. Auf der Kommandozeile

Alles, was die Seite tut, geht auch mit `iptvos`:

| Wo | Befehl | Was er tut |
|---|---|---|
| altes Main | `sudo iptvos move start 203.0.113.10` | fragt nach der Backup-Passphrase, bereitet den Umzug vor, zeigt den Umzugscode einmal, wartet auf das Backup und zeigt die Befehle aus Schritt 3 |
| altes Main | `sudo iptvos move status` | wo der Umzug steht und der nächste Schritt |
| altes Main | `sudo iptvos move cancel` | bricht einen vorbereiteten Umzug ab; der Code gilt nicht mehr |
| neues Main | `sudo iptvos move finish` | fragt nach dem Umzugscode und übernimmt |
| altes Main | `sudo iptvos move mark-moved https://panel.example.com` | hält das alte Main von Hand an (das neue erreicht es nicht) |
| Load Balancer | `sudo iptvos main-address 203.0.113.10` | stellt den Load Balancer von Hand auf das neue Main um |
| Load Balancer | `sudo iptvos main-address --show` | die Main-Adresse, die er gerade nutzt |

Passphrase und Umzugscode tippst du an der Eingabeaufforderung (oder sie
kommen über die Standardeingabe), nie als Argument: So landen sie nicht in
der Shell-History.

---

## 5. Was Zuschauer merken

- **Zuschauer auf den Load Balancern schauen weiter.** Ein Load Balancer, der
  sein Main verliert, lässt seine Zuschauer für die **Überbrückung** weiter
  schauen (**Einstellungen › Streaming**, standardmäßig 5 Minuten). Der Wechsel
  zum neuen Main dauert Sekunden.
- **Neue Zuschauer warten kurz.** Ein Player, der während des Wechsels einen
  Stream startet, bekommt einen Fehler und versucht es erneut.
- **Zuschauer auf dem eigenen Server von Main stoppen.** Der Stream-Agent des
  alten Servers endet mit dem alten Panel; plane den Umzug für eine ruhige Zeit.
- **Load Balancer mit älterem Agent** (vor Protokoll 24; die Prüftabelle sagt
  es) folgen nicht von selbst. Das alte Main antwortet ihnen nicht mehr: Ihre
  Zuschauer schauen für die Überbrückung weiter und stoppen dann, und neue
  Zuschauer nehmen sie erst wieder an, wenn du sie mit
  `sudo iptvos main-address <neue IP>` zum neuen Main umstellst. Aktualisiere
  alte Agents vor dem Umzug.
- **Player, die die Domain des Panels nutzen**, erreichen das neue Panel,
  sobald der DNS-Eintrag umgestellt und die alte TTL abgelaufen ist. Bis dahin
  antwortet ihnen das alte Panel ohne Stream – deshalb wird die TTL vorher
  gesenkt.

---

## 6. Der Weg zurück

- **Vor der Übergabe (Schritt 4)** hat sich nichts geändert: Klicke im alten
  Panel **Umzug abbrechen…** und arbeite dort weiter. Entferne den neuen Server.
- **Nach der Übergabe** ist das neue Main das Panel. Der alte Server bleibt
  eine unberührte Kopie vom Zeitpunkt des Backups, nur lesbar, bis du ihn
  entfernst: Er nimmt keine Änderungen an, verschickt keine E-Mails oder
  Rechnungen und führt keine Downloads, Backups oder andere Hintergrundarbeit
  aus; sein Kundenbereich sagt nur, wohin das Panel umgezogen ist.
  `sudo iptvos restore` stellt nicht über ihm wieder her (nur mit
  `--force-moved`, wenn das neue Main endgültig weg ist). Behebe Probleme auf dem neuen Main; läuft es gar nicht, installiere
  einen weiteren Server aus demselben Backup und stelle die Load Balancer mit
  `sudo iptvos main-address <seine IP>` dorthin um.

---

## 7. Wenn etwas nicht klappt

| Was du siehst | Warum | Was zu tun ist |
|---|---|---|
| **Das ist nicht die Passphrase der Backups.** | Die in Schritt 2 eingegebene Passphrase ist nicht die aus **Wartung › Backups**. | Die richtige eingeben oder dort eine neue setzen – dann das Umzugs-Backup neu erstellen. |
| `move finish`: **wrong move code** | Ein Tippfehler. | Erneut eingeben; Leerzeichen, Bindestriche und Groß-/Kleinschreibung spielen keine Rolle. Nach fünf Fehlversuchen ist der Umzug ungültig: im alten Panel abbrechen und neu vorbereiten. |
| `move finish`: **the old Main cannot be reached** | Port 8444 des alten Servers ist für den neuen zu, oder der alte Server ist aus. | Den Port öffnen oder im alten Panel **Als umgezogen markieren…** nutzen (Schritt 4). Ist der alte Server weg: jeden Load Balancer mit `sudo iptvos main-address <neue IP>` umstellen. |
| `move finish`: **the new Main has this Main's link address** | Der neue Server wurde ohne `--ip` installiert und nutzt die Domain, die noch auf den alten zeigt. | Auf dem neuen Server: `sudo iptvos engine on <seine IP>`, dann erneut `sudo iptvos move finish`. |
| `move finish`: **the old Main cannot reach the new one** | Port 8444 des neuen Servers ist für den alten zu. | Öffnen (`sudo iptvos firewall status` auf dem neuen Server) und erneut versuchen. |
| Ein Load Balancer bleibt bei **Noch nicht** | Er war bei der Übergabe offline, oder sein Agent ist älter (er kann nicht selbst folgen; die Tabelle sagt es). | Auf ihm: `sudo iptvos main-address <neue IP>`. Er prüft die Schlüssel des neuen Main und verbindet sich. |
| `main-address`: **does not hold this server's link CA** | Die Adresse führt zu einem Panel, das nicht aus deinem Backup stammt. | Die IP prüfen; nur ein Main aus deinem Backup wird angenommen. |
| **Ein Umzug von Main ist vorbereitet. Server können erst wieder …** | Das alte Panel hält seine Server so, wie das Umzugs-Backup sie enthält. | Den Umzug abschließen oder **Umzug abbrechen…**, die Server ändern und das Umzugs-Backup neu erstellen. |
| `move finish`: **the stream servers changed after the move's backup** | Nach dem Backup wurde ein Load Balancer hinzugefügt, registriert, gekündigt oder entfernt. | Im alten Panel **Umzug abbrechen…**, das Umzugs-Backup neu erstellen und den neuen Server damit installieren. |
| `move finish`: **the new Main's address is not the one entered** | Der neue Server antwortet unter einer anderen Adresse als der **IP-Adresse des neuen Servers** aus Schritt 2 oder unter einer internen. | Mit `--ip <der eingetragenen Adresse>` installieren (oder dort `sudo iptvos engine on <diese Adresse>`) oder den Umzug abbrechen und die richtige Adresse eintragen. |
| Das alte Panel zeigt **Dieses Panel ist auf einen anderen Server umgezogen** | Das ist der Umzugsmodus nach der Übergabe. | Im neuen Panel arbeiten (**Neues Panel öffnen**). |

---

## 8. Warum niemand deine Load Balancer übernehmen kann

- Der **Umzugscode** ist zufällig (120 Bit), wird einmal angezeigt, gilt
  24 Stunden und nur einmal; das Panel speichert nur einen Hash davon. Er gehört
  zu genau diesem Umzug: Das Backup trägt die Nummer des Umzugs, ein späterer
  Umzug macht den früheren Code ungültig.
- Die Übernahme wird nur von einem Server angenommen, der die **Link-Schlüssel**
  des Panels hat – die kommen nur mit deinem Backup und seiner Passphrase –,
  und nur für die Adresse aus Schritt 2 (oder einen Namen, der zu ihr führt).
  Eine interne Adresse (dieser Rechner, ein privates Netz) zählt nur, wenn du
  genau sie eingetragen hast.
- Ein Load Balancer nimmt eine neue Main-Adresse nur an, wenn sie von seinem
  Main **signiert** ist und die neue Adresse mit **denselben Link-Schlüsseln**
  antwortet, denen er schon vertraut. `iptvos main-address` prüft dasselbe. Ein
  Server mit anderen Schlüsseln wird abgelehnt, was immer er behauptet.
