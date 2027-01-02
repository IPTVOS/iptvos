---
description: "Der Befehl iptvos auf dem Server des Panels und auf Load Balancern: jeder Befehl, was er tut und welchen nächsten Schritt er nennt."
---

# Der Befehl iptvos

Auf dem Server des Panels (Main) und auf jedem Load Balancer gibt es einen
Befehl für den Betreiber: `iptvos`. Auf Main legt ihn der Installer an; auf
einem Load Balancer der Installer des Panels, wenn er den Agent installiert
oder aktualisiert (**Server › Agent aktualisieren**). Führe ihn als root aus:
`sudo iptvos …`.

- `sudo iptvos help` zeigt alles; auf Main zeigt `sudo iptvos help <gruppe>`
  eine Gruppe (**panel**, **access**, **servers**, **maintenance**,
  **diagnostics**).
- Farben nur im Terminal; `NO_COLOR=1` schaltet sie ab, in einer Pipe oder
  einem Log gibt es keine.
- Die meisten Panel-Befehle nehmen `--json` für Skripte.
- Jeder Befehl, der etwas ändert, sagt, was er getan hat. Ein Geheimnis (ein
  neues Passwort) erscheint einmal und nur, wenn du danach gefragt hast.

Die Befehle, die das Panel betreffen (Konten, Server, Wartung), fragen das
laufende Panel über seine lokale API, mit dem eigenen Token der Installation
aus `/opt/iptvos/.env` – es wird nie ausgegeben und steht nie in einer
Befehlszeile. Sie brauchen ein laufendes Panel: Läuft es nicht, sagen sie
`sudo iptvos check`.

---

## 1. Main: das Panel

| Befehl | Was er tut |
|---|---|
| `iptvos status` | Dienste, Zustand, Version, Platte |
| `iptvos check [--wait]` | ist das Panel bereit, ist die Stream-Engine bereit – und der nächste Schritt, wenn nicht |
| `iptvos logs [dienst] [-f]` | Logs: core, agent, caddy, db, cache, stream |
| `iptvos restart [dienst…]`, `stop`, `start` | die Dienste |
| `iptvos update` (`--check`, `--channel beta`, eine Datei, `--modules`, `--open`) | Kapitel [Backups & Updates](./backups-und-updates.md) |
| `iptvos version` | das Release |

## 2. Main: Zugang

| Befehl | Was er tut |
|---|---|
| `iptvos url` | die Adressen: das Admin-Panel mit seinem Zugangspfad, das Reseller-Panel, der Kundenbereich, die Statusseite. Ohne Domain sagt er, wie du das Panel über die IP des Servers erreichst. |
| `iptvos admin list` | die Konten des Teams: Rolle, E-Mail, 2FA, Zustand, letzte Anmeldung |
| `iptvos admin password <benutzer>` | ein neues zufälliges Passwort für ein Team-Konto (per Name oder E-Mail), einmal angezeigt. Jede Sitzung und jeder API-Schlüssel des Kontos endet. Das Panel kennt kein „bei der nächsten Anmeldung ändern“: Ändere es nach der Anmeldung (dein Konto › Passwort). |
| `iptvos admin 2fa-off <benutzer>` | Zwei-Faktor-Anmeldung aus (ein verlorenes Handy): die Authenticator-App und die Passkeys werden entfernt, die Sitzungen enden |
| `iptvos admin unlock <benutzer>` | vergisst die fehlgeschlagenen Anmeldungen, die gegen das Konto zählen |
| `iptvos admin unlock <ip>` | vergisst die fehlgeschlagenen Anmeldungen der Adresse und hebt ihre Sperre auf (Einstellungen › Temporäre Sperren) |
| `iptvos setup-token` | das Token für die erste Anmeldung (bis das Panel eingerichtet ist) |
| `iptvos domain <name> [email]` | die Domain des Panels (HTTPS); `--none` entfernt sie |

## 3. Main: Server

| Befehl | Was er tut |
|---|---|
| `iptvos servers` | Main und die Load Balancer: Zustand (online, weg, leert sich, wartet auf Anmeldung), Adresse, Agent-Version, Zuschauer, Ping, Fehler |
| `iptvos versions` | die Version des Panels und der Agent jedes Servers dagegen, mit dem Grund, warum einer nicht aktualisiert wurde |
| `iptvos lb update <name>` / `--all` | bittet das Panel, dass sich der Load Balancer selbst auf die Version des Panels aktualisiert (sein Updater, per Übergabe: Zuschauer bleiben). Nie per SSH von Main aus. Ein Server, der es nicht kann – weg, noch kein Updater, beschäftigt –, sagt es: **Server › Agent aktualisieren** im Panel richtet den Updater einmal ein. |
| `iptvos cert status` | das Zertifikat, das Caddy für die Domain des Panels liefert (Caddy erneuert es selbst), und die Zertifikate der Stream-Server: das der Wiedergabe-Domain und die für die Adresse eines Servers, mit ihrem Ende |
| `iptvos cert renew` | lädt Caddy neu und lässt das Panel die Zertifikate der Stream-Server jetzt prüfen: fällige oder fehlgeschlagene werden erneuert |
| `iptvos engine on [adresse]`, `engine [status\|off]` | die Stream-Engine (Kapitel [Server](./server.md)) |

## 4. Main: Wartung, Statusseite, Backups

| Befehl | Was er tut |
|---|---|
| `iptvos maintenance list` | die Fenster: ID, Zustand, Beginn, Ende, angekündigt ab, Komponenten, Titel |
| `iptvos maintenance announce --title T --start "JJJJ-MM-TT HH:MM" --minutes N` | plant ein Fenster (Zeiten in der Zeitzone des Servers; `--end` statt `--minutes`). `--announce now\|1d\|3d\|7d\|"JJJJ-MM-TT HH:MM"` (Standard 3 Tage vorher), `--text T`, `--components panel,server:4` (Standard alles), `--broadcast` (die Nachricht der Apps), `--reseller-read-only` (solange es läuft, lesen Reseller nur und ändern nichts) |
| `iptvos maintenance start <id>` | beginnt ein geplantes Fenster jetzt, mit seiner geplanten Dauer |
| `iptvos maintenance start --title T [--minutes N]` | ein neues Fenster sofort (Standard 60 Minuten) |
| `iptvos maintenance end [id]` | beendet das laufende Fenster (das einzige oder das genannte) |
| `iptvos maintenance extend <id> <minuten>` | verschiebt sein Ende |
| `iptvos maintenance cancel <id>` | sagt ein Fenster ab, bevor es begonnen hat |
| `iptvos status-page on\|off\|status` | die öffentliche Statusseite; `status` listet die Komponenten mit ihrem öffentlichen Zustand und der letzten Prüfung |
| `iptvos backup now` | ein verschlüsseltes Backup jetzt (braucht die Passphrase aus Wartung › Backups) |
| `iptvos backup list` | der Zeitplan, ob eine Passphrase gesetzt ist, die Backups mit Datum und Größe |
| `iptvos restore <backup> [--force]` | Kapitel [Backups & Updates](./backups-und-updates.md) |

Die Schlüssel der Komponenten für `--components` stehen in `sudo iptvos
status-page status --json` (`panel`, `live`, `vod`, `epg`, `shop`, `servers`,
`server:<id>`). Die Fenster sind dieselben wie unter **Überwachung › Vorfälle ›
Wartung** (Kapitel [Statusseite & Wartung](./statusseite.md)).

## 5. Main: Diagnose

| Befehl | Was er tut |
|---|---|
| `iptvos doctor` | jede Prüfung in einem Lauf, jede mit dem nächsten Schritt: die Dienste, die Datenplatte, der Speicher, die Uhr, das DNS der Domain, das Zertifikat des Panels, die Firewall, der Release-Kanal, die Stream-Engine, dann die eigene Zustandsseite des Panels und seine offenen Vorfälle. Exit 1, wenn etwas fehlschlug. |
| `iptvos firewall status` | ob ufw an ist und die Ports des Panels durchlässt: 80 (HTTP, Zertifikate), 443 (HTTPS), 8444 (die Verbindung der Stream-Server), 8445 (Relays zum Agent von Main), und ob eigene Encoder hereinkommen |
| `iptvos firewall encoders on` (oder `off`) | lässt eigene Encoder durch ufw herein: 8890/udp (SRT) und 1935/tcp (RTMP), oder schließt sie wieder. Nichts anderes öffnet diese Ports (Kapitel **Eigener Encoder**) |
| `iptvos ports [--json]` | was auf diesem Server lauscht, welcher Dienst es ist und ob es von außen erreichbar ist |
| `iptvos support-bundle` | eine Datei `/root/iptvos-support-<zeit>.tar.gz` (nur root darf sie lesen) mit Version, Status, Doctor, Ports, Firewall, den Namen der Einstellungen in `.env` (ohne Werte), der Konfiguration des Agents und den letzten Logzeilen der Dienste. Passwörter, Schlüssel, Tokens und Line-Logins in Stream-Adressen werden entfernt; die Logs nennen weiter IP-Adressen von Zuschauern – schicke sie nur an jemanden, dem du vertraust. |

---

## 6. Auf einem Load Balancer

Derselbe Name, für das, was ein Load Balancer hat: seinen Agent, seine
Verbindung zum Panel, seinen Updater. Kanäle, Zuschauer und Zertifikate kommen
vom Panel; der Befehl ändert nichts davon.

| Befehl | Was er tut |
|---|---|
| `iptvos status [--json]` | der Dienst des Agents, seine Version, die Verbindung zum Panel und die Version des Panels, wen er zulässt, die Brücke, Zuschauer, Kanäle, Leeren, die Zertifikate, die Ports 80 und 443, der Updater |
| `iptvos check` (oder `doctor`) | jede Prüfung mit dem nächsten Schritt: der Agent, die Verbindung, Versionen, das Zertifikat, die Ports, die Firewall, die Platte, die Uhr, der Updater |
| `iptvos logs [-f]` | das Log des Agents |
| `iptvos restart` | startet den Agent per Übergabe neu (Zuschauer bleiben); `--hard`: ein echter Neustart (sie verbinden sich neu) |
| `iptvos update` | aktualisiert den Agent über seinen Updater auf die Version des Panels (signiertes Release, per Übergabe) und wartet auf das Ergebnis. Er braucht den Updater (**Server › Agent aktualisieren** richtet ihn einmal ein) und ein Panel, das seine Version mitgeteilt hat. |
| `iptvos drain on\|off` | nimmt keine neuen Zuschauer – das Panel schickt sie zu den anderen Servern, wer schaut, bleibt – oder nimmt sie wieder |
| `iptvos cert status` | das Wiedergabe-Zertifikat (Namen, Ende) und das Verbindungszertifikat |
| `iptvos cert renew` | sagt, wo: Die Zertifikate kommen vom Panel (`sudo iptvos cert renew` auf Main) |
| `iptvos enroll <code> [--url https://<panel>:8444]` | verbindet sich mit einem neuen Code wieder mit dem Panel (**Server** › der Server › neuer Code); die Adresse kommt aus der letzten Anmeldung, wenn es eine gab |
| `iptvos firewall status` | ufw und die Ports 80, 443, und ob eigene Encoder hereinkommen |
| `iptvos firewall encoders on` (oder `off`) | lässt eigene Encoder durch ufw herein (8890/udp, 1935/tcp), oder schließt sie wieder |
| `iptvos ports` | was auf diesem Server lauscht |
| `iptvos test <kanal>` | der Zustand des Kanals auf diesem Server (`c12` oder `12`): läuft, Zuschauer, seine Quellen; und ob die Ports 80 und 443 antworten. Abspielen braucht das Token des Panels: teste den Link einer Line im Panel. |
| `iptvos support-bundle` | `/root/iptvos-lb-support-<zeit>.tar.gz`, ohne Schlüssel oder Tokens |
| `iptvos uninstall [--purge] [--yes]` | entfernt den Agent und seinen Updater; `--purge` auch seine Daten. Entferne den Server auch im Panel. |

Ein Load Balancer bekommt den Befehl, wenn der Installer des Panels dort läuft:
neue mit ihrer Installation, bestehende mit ihrem nächsten **Agent
aktualisieren** per SSH (ein Update durch den eigenen Updater behält den Befehl,
den er hat).
