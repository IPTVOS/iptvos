---
description: "Schütze dein IPTV OS Panel vor Bots, erratenen Passwörtern, geteilten Zugängen, VPNs und Angriffen auf den Hauptserver, und lege Zugangscodes an."
---

# Sicherheit

Unter **Einstellungen**, in der Gruppe **Sicherheit** des Menüs, schützt du dein Panel und deine Streams:
vor Bots auf den Anmeldeformularen, vor erratenen Line-Passwörtern, vor geteilten
Zugängen, vor VPNs und Rechenzentren, vor Angriffen auf den Hauptserver und vor
Clients, die du gar nicht haben willst. Dazu kommen die **Zugangscodes**, also die
geheimen Adressen deiner Panels.

Das durchgehende Beispiel: Dein Panel läuft unter `panel.example.com`. Ein
Scraper aus einem Rechenzentrum ruft ständig Playlists ab, und eine Line wird
offensichtlich in mehreren Ländern gleichzeitig genutzt. Du richtest den Schutz so
ein, dass beides aufhört, und stellst das Panel hinter Cloudflare.

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **ALTCHA** | Ein Rechenrätsel, das der Browser vor dem Absenden eines Formulars löst. Bots kostet das Zeit, Menschen merken nichts. |
| **Brute-Force-Schutz** | Sperrt eine IP für eine Weile nach zu vielen falschen Line-Passwörtern. |
| **Account-Sharing** | Eine Line wird in 24 Stunden von mehr IPs oder Ländern genutzt, als du erlaubst. |
| **VPN-Sperre** | Weist Lines ab, die über ein VPN, einen Proxy oder ein Rechenzentrum kommen. |
| **ASN** | Die Nummer eines Netzes, z. B. eines Hosters. Damit sperrst du einen ganzen Anbieter auf einmal. |
| **Origin-Schutz** | Die Adresse des Hauptservers verbergen und Playlist-Links an den Zuschauer binden. |
| **Playlist-Link** | Ein Stream-Link in einer M3U-Playlist. Auf Wunsch öffnet er sich nur am Anschluss des Zuschauers und nur für eine bestimmte Zeit. |
| **Zugangscode** | Der geheime erste Teil der Adresse eines Panels, z. B. `/k7m2q/login`. |

Die Kurzform:

> **ALTCHA und Brute-Force-Schutz anlassen, den Admin-Code geheim halten,
> das Panel hinter Cloudflare stellen und danach den Leak-Check laufen lassen.**

---

## 2. Aufbau der Seite

Die Sicherheitseinstellungen sind die Gruppe **Sicherheit** im Menü links unter
**Einstellungen** (auf kleinen Bildschirmen: Tabs über der Seite). Jeder Bereich
hat eine eigene Adresse, die du als Lesezeichen speichern kannst:

| Bereich | Adresse | Inhalt |
|---|---|---|
| **Schutz** | `/settings#protection` | ALTCHA, Brute-Force-Schutz, Abmelden nach Inaktivität, Account-Sharing, VPN-Sperre |
| **Origin-Schutz** | `/settings#origin` | Cloudflare, Playlist-Links, Leak-Check |
| **Länder** | `/settings#countries` | eine Länderregel für alle Lines |
| **Gesperrte IPs** | `/settings#blocked-ips` | IPs und CIDR-Netze, die abgewiesen werden |
| **Gesperrte Netze** | `/settings#blocked-networks` | ganze Netze über ihre AS-Nummer |
| **Nie sperren** | `/settings#never-block` | Ausnahmen, die nie gesperrt werden |
| **User-Agents** | `/settings#user-agents` | Clients, die an ihrem User-Agent erkannt werden |
| **Temporäre Sperren** | `/settings#bans` | IPs, die der Brute-Force-Schutz gerade sperrt |
| **Netze** | `/settings#networks` | die Netze, aus denen deine Lines kamen |

Neben jeder Liste steht, wie viele Einträge gerade wirken. Die alte Adresse
`/settings#security` öffnet **Schutz**. „Einstellungen durchsuchen…“ oben auf der
Seite findet auch die Sicherheitseinstellungen (Kapitel
[Einstellungen](./einstellungen.md), Abschnitt 2.1).

**Schutz** und **Origin-Schutz** speicherst du mit der Leiste unten auf der Seite
(„{n} Änderungen speichern“), wie den Rest der Einstellungen. Die Listen, der
proxycheck.io-Key und die Zugangscodes speichern sofort: „Änderungen an den Listen
gelten sofort.“

---

## 3. Schutz

### 3.1 Bot-Schutz für öffentliche Formulare (ALTCHA)

„Anmeldung, Registrierung und Passwort-Reset – Panels, Kundenbereich und
Checkout.“

- **ALTCHA verlangen** (Vorgabe an). „Aus: Die Formulare funktionieren ohne
  Prüfung (z. B. für Skripte bei Tests).“
- Geschützt sind die Anmeldung, die Registrierung, „Passwort vergessen“ und das
  Zurücksetzen im Admin- und Reseller-Panel und im Kundenbereich, dazu das
  Kontaktformular der Shops.
- Adressen, die sehr viele Rätsel anfordern oder falsche Lösungen schicken,
  bekommen 10 Minuten lang deutlich schwerere Rätsel. Jede Lösung gilt nur einmal.

Darunter zeigt **Letzte 14 Tage**, was ALTCHA getan hat:

| Kachel | Bedeutung |
|---|---|
| **Durchgelassen** | Formulare mit gültiger Lösung |
| **Abgelehnt** | Formulare ohne oder mit falscher Lösung, meist Skripte |
| **Wiederverwendete Lösungen** | Eine Lösung wurde ein zweites Mal geschickt und blockiert. |
| **Schwerere Rätsel** | So oft bekamen Adressen, die sich wie Bots verhalten, schwerere Rätsel. |

Die Empfehlung des Panels: „Lass es an.“

### 3.2 Brute-Force-Schutz

„Sperrt eine IP für eine Weile nach zu vielen falschen Line-Passwörtern“.

| Feld | Vorgabe | Bedeutung |
|---|---|---|
| **Fehlgeschlagene Logins bis zur Sperre** | 10 pro IP / 15 Min. | 0 = aus |
| **Sperrdauer** | 60 Minuten | bis zu 10 080 Minuten (7 Tage) |

Gezählt werden falsche Passwörter überall, wo sich eine Line anmeldet: Playlist,
Player-API, Stream-Links, EPG und VOD, MAG-Boxen, die App und der Kundenbereich
(auch Kunden-Logins per E-Mail). Ist das Limit erreicht:

- Die IP landet unter **Temporäre Sperren** (Abschnitt 5.5) und bekommt keine
  Antwort mehr, bis die Sperrdauer vorbei ist.
- Der Benutzername ist zusätzlich 5 Minuten gesperrt, auch von anderen Adressen.
- Du bekommst eine Benachrichtigung vom Typ **Sicherheit** (Kapitel
  [Einstellungen](./einstellungen.md), Benachrichtigungen).

Bei MAG-Boxen sperrt das Panel außerdem eine IP, von der in einer Stunde 6
Anmeldungen unbekannter Boxen kommen.

IPs und Netze unter **Nie sperren** sperrt der Brute-Force-Schutz nie.

> **Hinweis:** Die Anmeldung im Admin- und Reseller-Panel zählt hier nicht mit.
> Sie hat ein eigenes, festes Limit (mehr als 10 falsche Passwörter für ein Konto
> oder 30 Versuche von einer IP in 15 Minuten, Kapitel
> [Erste Schritte](./erste-schritte.md)). Dabei wird die IP nicht gesperrt,
> sondern nur kurz abgewiesen.

### 3.3 Abmelden nach Inaktivität

Ebenfalls in dieser Karte:

| Feld | Vorgabe | Gilt für |
|---|---|---|
| **Panels nach Inaktivität abmelden** | 20 Minuten | Team und Reseller |
| **Kundenbereich nach Inaktivität abmelden** | 20 Minuten | Kunden im Kundenbereich |

„Ein Countdown zeigt die Restzeit, eine Minute vorher kommt eine Warnung. 0 =
aus.“ Die Grenze gilt auf dem Server, nicht nur im Browser: Als Aktivität zählt,
was du im Panel tust, nicht ein offener Tab.

### 3.4 Account-Sharing

„Eine Line, die innerhalb von 24 Stunden von mehr IPs oder Ländern als erlaubt
genutzt wird, wird gemeldet (Benachrichtigungen › Sicherheit) und in der
Line-Liste markiert.“

| Feld | Vorgabe | Bedeutung |
|---|---|---|
| **Max. IPs pro Line** | 10 in 24 h | 0 = aus |
| **Max. Länder pro Line** | 2 in 24 h | 0 = aus |
| **Bei Überschreitung** | **Nur melden** | **Nur melden** („Du entscheidest, was passiert.“) oder **Line deaktivieren** |

Mit **Line deaktivieren** setzt das Panel die Line sofort auf deaktiviert, ihre
Streams stoppen. Sie bleibt deaktiviert, bis du sie wieder einschaltest. Das Panel
rät dazu: „Mobile Nutzer wechseln oft die IP – setz das IP-Limit großzügig.“

Pro Line kommt höchstens alle 6 Stunden eine Benachrichtigung. Restream-Lines
prüft das Panel hier nie; für sie gibt es den Restream-Verdacht (Kapitel
[Vorfälle & Restream](./vorfaelle-und-restream.md)).

### 3.5 Sperre für VPN, Proxy und Rechenzentren

„Restreamer und Account-Sharer nutzen oft Server oder VPNs; Player zu Hause oder
mobil nicht.“ Diese Sperre schützt dein Panel vor fremden VPNs deiner Kunden.

| Feld | Vorgabe | Bedeutung |
|---|---|---|
| **VPNs, Proxys und Rechenzentren sperren** | aus | „Für Streams, Playlists und die Player-API. Einzelne Lines lassen sich ausnehmen (Line → VPN erlauben).“ |
| **Erkennung** | integriert | siehe unten |
| **Immer sperren (ASN)** | leer | Netze, die immer als VPN gelten, eines pro Zeile, z. B. `AS64500` |

Die zwei Arten der **Erkennung**:

- **Integriert (Netzwerkliste, kein externer Dienst)**: „Prüft das Netzwerk der IP
  gegen bekannte Hosting- und VPN-Anbieter. Schnell und privat; erkennt manche VPNs
  nicht.“ Grundlage ist die Netzwerkdatenbank DB-IP ASN Lite, die das Panel beim
  Start lädt.
- **proxycheck.io**: „Fragt proxycheck.io pro IP ab (einen Tag zwischengespeichert;
  ohne Key bis zu 1.000 Abfragen pro Tag). Fällt auf die integrierte Prüfung
  zurück.“ Mit einem **proxycheck.io-API-Key** gehen mehr Abfragen. Den Key
  speicherst du mit **Speichern** sofort und verschlüsselt, **Entfernen** löscht
  ihn.

Unter **IP prüfen** trägst du eine Adresse ein und klickst **Prüfen**. Das Panel
zeigt das Netz und ob es die IP als **VPN / Rechenzentrum** oder **Privat / mobil**
behandelt, mit dem Grund, z. B. „bekanntes Hosting-Netzwerk“ oder „auf deiner
Sperrliste“.

Ausnahmen:

- Einzelne Lines nimmst du mit **VPN erlauben** an der Line aus (Kapitel
  [Lines](./lines.md), **Zugriff einschränken**). Das kann nur das Team.
- IPs, Netze und ASNs unter **Nie sperren** gelten nie als VPN.

> **Achtung:** **Immer sperren (ASN)** wirkt nur, solange **VPNs, Proxys und
> Rechenzentren sperren** an ist, und nicht bei Lines mit **VPN erlauben**. Willst
> du ein Netz für alle und immer sperren, trag es unter **Gesperrte Netze** ein
> (Abschnitt 5.2).

---

## 4. Origin-Schutz

„Wer die Adresse des Hauptservers kennt, kann ihn angreifen – dann stehen Panel,
Shop, Logins und Streams still. Stell das Panel hinter Cloudflare, lass nur
Cloudflare und deine Load Balancer durch die Firewall und binde Stream-Links an den
Zuschauer. Streams laufen weiterhin direkt von den Load Balancern (keine doppelte
Bandbreite). Nichts davon ist nötig: Das Panel läuft auch ganz ohne Cloudflare.“

Jede Karte hat ein **Was ist das?** mit „Was es macht“, „Was es bringt“ und
„Empfohlen“.

### 4.1 Cloudflare vor dem Panel

Der Hauptserver kann hinter dem Proxy von Cloudflare laufen, muss es aber nicht.
Ohne Cloudflare funktioniert alles wie bisher; auf dieser Seite muss dann nichts
eingeschaltet werden. Streamserver laufen nie hinter Cloudflare: Ihre Einträge
bleiben auf „DNS only“.

**Wie das Panel die Adresse des Besuchers erfährt.** Cloudflare meldet sie in
einem Header (CF-Connecting-IP). Der Header zählt nur, wenn die Anfrage aus
einem der Netze von Cloudflare kommt, über IPv4 oder IPv6:

- Ist der **Cloudflare-Modus** an, zählt er für jede Anfrage aus diesen Netzen.
- Ist der Modus aus, zählt er nur für eine Anfrage an einen der eigenen Namen
  des Panels, den das Panel selbst als „Proxied“ gefunden hat. Das Panel schlägt
  seine Namen im Hintergrund alle zwei Minuten nach und nach jeder Änderung an
  einer Domain.
- Ein Header, der eine private, lokale oder eine Adresse von Cloudflare nennt,
  zählt nie.

In jedem anderen Fall gilt die Adresse, die sich verbunden hat. Bei einer
Anfrage aus den Netzen von Cloudflare, die keinen Besucher nennt, ist das eine
Adresse von Cloudflare, die sich viele teilen: Für so eine Adresse schreibt das
Panel keine Sperre. Es hält diese Anfragen stattdessen zurück, auf 30 pro Minute
und Adresse, und für 15 Minuten, nachdem falsche Anmeldungen das Limit erreicht
haben.

Über die Netze von Cloudflare läuft der Verkehr aller seiner Kunden, nicht nur
deiner. Dass nur deine Zone den Server erreicht, wird außerhalb des Panels
sichergestellt: durch die Firewall des Servers, die die Ports 80 und 443 nur für
die Netze von Cloudflare öffnet, zusammen mit **Authenticated Origin Pulls** bei
Cloudflare (SSL/TLS › Origin Server), womit der Server nur Verbindungen annimmt,
die das Zertifikat deiner Zone vorzeigen. Richte beides ein, bevor du dich auf
die Adressen verlässt.

Ein Kennzeichen auf der Karte zeigt, ob du die Seite gerade über Cloudflare oder
direkt aufrufst.

- **Cloudflare-Modus** (Vorgabe aus): „Main läuft hinter Cloudflare: Das Panel
  übernimmt die Adresse des Besuchers von Cloudflare für jede Anfrage aus dessen
  Netzen und erneuert die Liste der Netze täglich. Aus: nur für deine eigenen
  Namen, die das Panel als proxied gefunden hat.“ Ist der Modus aus, nutzt das
  Panel seine eingebaute Liste und fragt Cloudflare nicht an.
- Darunter steht, welche Adresse das Panel von dir sieht und wie viele
  Cloudflare-Netze es kennt.

**Das Panel merkt es von selbst.** Zwei Hinweise erscheinen auf dieser Seite und
bei den Hinweisen zum Zustand auf dem Dashboard. Sie zählen die Anfragen der
letzten zwei Stunden; Anfragen aus den Netzen von Cloudflare, die einen anderen
Namen als einen deiner Namen mit Proxy verlangen, zählen für keinen von beiden:

| Hinweis | Was er bedeutet | Was du tust |
|---|---|---|
| **Besucher kommen über Cloudflare, aber der Cloudflare-Modus ist aus** | Ein Name des Panels ist „Proxied“, oder mindestens 100 Anfragen kamen über Cloudflare zu so einem Namen. | **Cloudflare-Modus einschalten** im Hinweis. |
| **Der Cloudflare-Modus ist an, aber niemand kommt über Cloudflare** | Kein Name des Panels ist „Proxied“; mindestens 300 Anfragen kamen direkt zum Server und keine über Cloudflare. | Den Eintrag bei Cloudflare auf „Proxied“ stellen oder **Cloudflare-Modus ausschalten**. |

Beide Schaltflächen öffnen einen Dialog, der sagt, was sich ändert, bevor etwas
gespeichert wird. Das Umschalten des Modus nimmt keine Adresse für Zuschauer
weg: Ein Name von Main, der nicht über Cloudflare läuft, bedient sie weiter. Die
eigene Adresse von Main ist nur so lange seine Adresse für Zuschauer, wie dieser
Name nicht „Proxied“ ist; ist er es, gib Main eine Wiedergabe-Adresse auf „DNS
only“ (**Server**, Main, **Adressen**) oder gib den Kanälen Streamserver.

**Main hinter Cloudflare, Schritt für Schritt.** Die Karte zeigt sieben Schritte.
Jeder zeigt von selbst, ob er **Erledigt**, **Offen** oder **Optional** ist oder
einen **Fehler** hat:

| Schritt | Erledigt, wenn |
|---|---|
| **Domain bei Cloudflare** | Ein Name des Panels die Nameserver von Cloudflare nutzt. |
| **Einträge** | Ein Name von Main „Proxied“ ist und kein Name eines Streamservers. |
| **SSL/TLS-Modus** | Die Cloudflare-Prüfung die Verschlüsselung in Ordnung fand. Stell „Full (strict)“ ein, wenn der Server ein gültiges Zertifikat für den Namen hat, sonst „Full“; nie „Flexible“. |
| **API-Token** | Unter **Einstellungen › Domains** ein Token verbunden ist. Optional. |
| **Cloudflare-Modus** | Der Modus an ist. |
| **Cloudflare-Prüfung** | Die letzte Prüfung aller Domains keinen schweren Fehler fand. |
| **Leak-Check** | Der Leak-Check (4.3) gelaufen ist und nichts zu warnen fand. |

#### Cloudflare-Prüfung

**Cloudflare prüfen** fragt jede Domain des Panels über Cloudflare so, wie
Browser, Apps und Boxen es tun, und liest die Einstellungen der Zone, wenn der
API-Token es darf. Sie ändert nichts. Die Namen werden nebeneinander gefragt;
die ganze Prüfung dauert weniger als eine Minute, und ein Name, der in dieser
Zeit nicht fertig wurde, sagt das. Dieselbe Prüfung für eine einzelne Domain
findest du unter **Einstellungen › Domains**, **Aktionen**, **Cloudflare prüfen**.
Die volle Prüfung gibt es für die Namen, unter denen das Panel antwortet. Beim
Namen eines Streamservers und bei einem ausgeschalteten Namen heißt der Eintrag
**Prüfen: über Cloudflare-Proxy?** und sagt nur das. Zu jedem Fehler steht da,
was falsch ist, was er für Kunden bedeutet (**Für Kunden**) und die Stelle bei
Cloudflare, an der du ihn änderst (**Wo du es änderst**):

| Fehler | Für Kunden | Wo bei Cloudflare |
|---|---|---|
| SSL/TLS-Modus Flexible (oder Off) | Umleitungsschleife im Browser, Anmeldungen abgelehnt | SSL/TLS › Overview › Configure: Full (strict), oder Full ohne gültiges Zertifikat auf dem Server |
| Kein gültiges Zertifikat von diesem Server (Fehler 525, 526) | Fehlerseite von Cloudflare über HTTPS | Eintrag auf „DNS only“, bis **Domains** das Zertifikat zeigt, dann wieder „Proxied“ |
| Cloudflare hat kein Zertifikat für den Namen | Verbindung über HTTPS abgelehnt | SSL/TLS › Edge Certificates |
| Cloudflare erreicht diesen Server nicht (Fehler 520 bis 530) | Panel, Shop und Player-API aus | Der Eintrag und die Firewall des Servers, Port 80 und 443 |
| Always Use HTTPS | Alte Set-Top-Boxen und viele Apps bleiben stehen | SSL/TLS › Edge Certificates › Always Use HTTPS: aus |
| Einfaches HTTP antwortet nicht | Boxen und Apps mit http:// verbinden sich nicht | Port 80 in der Firewall, Regeln bei Cloudflare |
| Die Zertifikatsprüfung wird umgeleitet oder geprüft | Das Zertifikat dieses Servers erneuert sich vielleicht nicht | Security › Security rules, Rules › Redirect Rules |
| Besucherprüfung oder Sperre vor Player-API, Playlist, Guide oder Portal | Apps und Boxen bekommen keine Playlist, keinen Guide, keine Anmeldung | Security › Settings › Bot traffic: Bot Fight Mode aus; Security › Security rules |
| Antworten aus dem Cache von Cloudflare | Alte Playlists, abgelaufene Links, die Antwort eines anderen Kunden | Caching › Cache Rules |
| Cloudflare verändert die Seiten (Rocket Loader) | Panel, Kundenbereich oder Shop bleiben leer | Speed › Settings › Content Optimization |
| Cloudflare gibt die Adresse des Besuchers nicht weiter | Sperren und Limits treffen die Falschen | Rules › Settings › Managed Transforms |
| Under Attack Mode | Apps und Boxen kommen an der Prüfseite nicht vorbei | Overview der Zone › Quick Actions |
| Der Name eines Streamservers läuft über den Proxy | Die Bedingungen von Cloudflare erlauben kein Video über den Proxy; die Zone kann eingeschränkt werden | DNS › Records: „DNS only“ |
| Main liefert Kanäle unter einem Namen mit Proxy aus | Dasselbe | Streamserver für die Kanäle oder eine Wiedergabe-Adresse auf „DNS only“ |

Den Cache-Fehler belegt das Panel mit zwei Anfragen an dieselbe Adresse und den
Antwort-Headern von Cloudflare selbst. Seine eigenen Antworten tragen `no-store`,
wo immer sie Daten einer Line oder eine Anmeldung enthalten; mit den
Standardeinstellungen von Cloudflare landet keine davon im Cache.

**Beheben…** erscheint dort, wo der API-Token die Einstellung ändern darf
(Verschlüsselungsmodus, Always Use HTTPS, Rocket Loader, Under Attack Mode, Bot
Fight Mode), und nur bei einem Namen, unter dem das Panel antwortet. Eine
Einstellung bei Cloudflare gehört zur ganzen Zone. Der Dialog **Eine Einstellung
der Zone … bei Cloudflare ändern?** nennt die Zone, den alten und den neuen Wert
und was die Änderung für die anderen Namen dieser Zone bedeutet; erst nach
**Ändern** ändert das Panel genau diese eine Einstellung und schreibt sie ins
Audit-Log. Es ändert nie etwas von selbst. Das kann nur der Inhaber. Fehlt die
Berechtigung, nennt die Prüfung sie, und du änderst die Einstellung von Hand;
die Berechtigungen stehen im Kapitel [Einstellungen](./einstellungen.md),
Abschnitt 5.2.

Für den Verschlüsselungsmodus macht das Panel zuerst einen TLS-Handshake mit
diesem Server auf Port 443 für den Namen und zeigt das Ergebnis unter
**Zertifikat dieses Servers**:

| Dieser Server antwortet mit | Das Panel bietet an |
|---|---|
| einem gültigen Zertifikat für den Namen | Full (strict) |
| einem Zertifikat, das eine strenge Prüfung ablehnen würde (selbst signiert, anderer Name, abgelaufen) | Full |
| keinem HTTPS für den Namen | nichts: Der Server muss zuerst sein Zertifikat holen |

Ein Cloudflare-Origin-Zertifikat zählt als zweiter Fall: Das Panel kann es nicht
von einem selbst signierten unterscheiden. Stell „Full (strict)“ dann von Hand
ein.

Zwei Grenzen von Cloudflare, die die Prüfung nicht testen kann:

- **Zeit.** Cloudflare beendet eine Anfrage, deren Antwort nach 125 Sekunden
  noch nicht begonnen hat (Fehler 524). Das Panel erledigt lange Aufgaben im
  Hintergrund. Eine Guide-Datei, die nach 90 Sekunden nicht fertig ist,
  antwortet einem Player hinter Cloudflare mit „in einer Minute noch einmal“,
  statt ihn in diesen Fehler laufen zu lassen; die Datei wird für die nächste
  Anfrage weitergebaut.
- **Uploads.** Cloudflare reicht Uploads bis zum Limit der Zone durch: 100 MB im
  Free- und Pro-Plan, 200 MB im Business-Plan, mehr im Enterprise-Plan. Öffnest
  du das Panel über Cloudflare und wählst eine größere Datei (Guide-Datei,
  Playlist, Aufnahme für den Fingerprint, Backup für einen Import, Film), nennt
  der Dialog **Diese Datei ist größer, als Cloudflare durchreicht** das Limit;
  es ist das deiner Zone, wenn der API-Token die Einstellungen der Zone lesen
  darf. **Trotzdem senden** sendet die Datei; sicher geht es, wenn du das Panel
  unter einer Adresse öffnest, die nicht über Cloudflare läuft, oder die Datei
  als URL angibst, wo die Seite das anbietet.

> **Achtung:** Die Wiedergabe-Domain der Stream-Server, über die das Video
> läuft, nie über Cloudflare leiten (Kapitel [Einstellungen](./einstellungen.md),
> Abschnitt 6.3).

Das Panel richtet die Firewall des Hauptservers nicht für dich ein. Nur
Cloudflare und deine Load Balancer durchzulassen, stellst du bei deinem Hoster
oder auf dem Server selbst ein.

### 4.2 Playlist-Links an den Zuschauer gebunden

„Die Stream-Links einer M3U-Playlist öffnen sich nur von der Adresse, die sie
geladen hat, und nur für die Gültigkeit unten.“

| Feld | Vorgabe | Bedeutung |
|---|---|---|
| **Playlist-Links an die Adresse des Zuschauers binden** | aus | Die Stream-Links einer Playlist öffnen sich nur an dem Anschluss, der sie geladen hat. Eine weitergegebene Playlist spielt anderswo nicht. |
| **Gültigkeit der Playlist-Links** | 24 Stunden | Wie viele Stunden sich die Links öffnen lassen, 1 bis 720. Ein laufender Stream läuft weiter. |

Das Update von 2.0.3 oder älter schaltet beides einmal aus, auch wenn ein Wert
gespeichert war: Diese Optionen hatten vorher keine Wirkung. Auch **Verschlüsselt,
ablaufend** unter **Playlist & API** geht auf die verschlüsselten Links zurück.
Schalte wieder ein, was du möchtest.

Gut zu wissen, bevor du es einschaltest:

- Es gilt für M3U-Playlists, die **ab jetzt** geladen werden. Playlists, die deine
  Kunden schon haben, funktionieren, bis ihre App sie neu lädt.
- Bei IPv6 zählt das ganze Heimnetz (/64) als eine Adresse. Ein Gerät mit IPv4 und
  IPv6 spielt über beide.
- Hinter Cloudflare wird der Link an den Besucher gebunden, den Cloudflare nennt
  (4.1), und er bleibt mit dem **Cloudflare-Modus** gebunden. Nur eine Anfrage
  aus den Netzen von Cloudflare, die keinen Besucher nennt, während der Modus
  aus ist, wird nicht gebunden; dann zählt nur die Gültigkeit.
- Hinter einem anderen Proxy oder CDN als Cloudflare lass es aus: Dort sieht das
  Panel die Adresse des Proxys, und wenn sie wechselt, werden Kunden abgewiesen.
- Wechselt ein Kunde den Anschluss, etwa von zu Hause ins Mobilfunknetz, muss die
  App die Playlist neu laden. Bis dahin werden die Links abgewiesen, mit dem
  Hinweis, die Playlist neu zu laden.
- Wähle eine Gültigkeit, die länger ist als der Abstand, in dem die Apps deiner
  Kunden die Playlist neu laden, oft 24 Stunden.
- Apps, die die Playlist über einen eigenen Server holen, können sie nicht
  abspielen.
- Filme und Folgen aus einer entfernten Quelle, die das Panel selbst durchreicht,
  bekommen einen Link derselben Art, auch in Apps mit Anmeldung. In einem laufenden
  Film lässt sich noch zwölf Stunden nach Ende der Gültigkeit spulen.
- Verkürzt du die Gültigkeit, müssen Playlists, die älter sind, sofort neu geladen
  werden. Was ein Kunde in den letzten zwölf Stunden geöffnet hat, läuft weiter.
- Sonst nicht erfasst sind Apps, die sich mit dem Benutzernamen anmelden (Xtream Codes
  API), und die Kanäle in den Listen von Receivern (**Weitere Geräte**,
  Enigma2-Bouquets): Ein Receiver lädt seine Liste einmal, ihre Links bleiben
  deshalb. Filme und Serien in einer solchen Liste sind erfasst.
- Mit **Legacy (Benutzername/Passwort im Link)** unter **Playlist & API** hat die
  Option keine Wirkung; die Seite sagt es dann.

Schaltest du es wieder aus, sind die schon verteilten Links sofort frei.

### 4.3 Leak-Check

„Sucht Stellen, die die Adresse des Hauptservers verraten“: Domains, die nicht
über Cloudflare laufen, Reseller-DNS, die öffentlichen URLs und Kanäle, die der
Hauptserver selbst streamt. **Check starten** führt ihn aus; „Nach jeder Änderung
an Domains, Cloudflare oder Load Balancern ausführen.“

Mögliche Ergebnisse und was du tust:

| Meldung (gekürzt) | Was du tust |
|---|---|
| Die öffentliche Adresse des Hauptservers ist unbekannt | Unter **Einstellungen › Domains** bei Cloudflare DNS die IP des Hauptservers eintragen. |
| {host} zeigt direkt auf den Hauptserver | Den Eintrag in Cloudflare auf "Proxied" stellen. |
| {host} hat keinen DNS-Eintrag | Den Eintrag anlegen oder die Domain entfernen. |
| {host} zeigt auf eine andere Adresse | Prüfen, ob die Adresse stimmt. Ist es eine Adresse des Hauptservers, die das Panel nicht kennt, sie unter **IP des Hauptservers** eintragen. |
| Live-Kanäle haben den Hauptserver in ihrer Serverliste | Diesen Kanälen nur Load Balancer geben (Kanal, Abschnitt **Server**). |
| Domains laufen über Cloudflare, aber der Cloudflare-Modus ist aus | Den **Cloudflare-Modus** einschalten: Die Liste der Netze von Cloudflare wird dann täglich erneuert. |
| Playlist-Links sind nicht an die Adresse des Zuschauers gebunden | Wenn Playlists weitergegeben werden: **Playlist-Links an die Adresse des Zuschauers binden** einschalten. |

Der Check sieht sich deine Domains, das Reseller-DNS, die öffentliche URL und die
Server der Kanäle an. Alles sieht er nicht: Selbst verschickte E-Mails oder alte
DNS-Einträge zum Beispiel prüft er nicht.

---

## 5. Listen

Hier sperrst du Adressen, Netze und Clients von Hand. Die Listen gelten für alles,
was Lines und Kunden nutzen: Player-API, Playlists, Streams, EPG, VOD, MAG-Portal,
App, Kundenbereich und Shop. Das Admin- und Reseller-Panel sperren sie nicht.

### 5.1 Gesperrte IPs

„Einzelne IPs oder CIDR-Netze; ihre Anfragen werden abgewiesen.“ Oben steht deine
eigene IP. Einen Eintrag, der deine eigene IP sperren würde, lehnt das Panel ab.

### 5.2 Gesperrte Netze

„Ganze Provider über ihre AS-Nummer (z. B. ein Hoster): Jede Anfrage von ihren
Adressen wird abgewiesen.“ Die AS-Nummer gibst du mit oder ohne „AS“ ein. Hier
prüft das Panel nicht, ob deine eigene IP im Netz liegt.

### 5.3 Nie sperren

„Hier eingetragene IPs, Netze und ASNs werden nie gesperrt – weder durch die
Listen, Sperren, den Brute-Force-Schutz, die VPN-Sperre noch die Länderregel.“ Beim Hinzufügen
wählst du den **Typ**: **IP / Netz** oder **ASN**. Hierhin gehören z. B. dein
Büro, deine eigenen Server oder ein Partner, der viele Lines über eine Adresse
nutzt.

### 5.4 User-Agents

„Clients, deren User-Agent einen Eintrag enthält oder als Ganzes einem Eintrag
vom Typ „Genau“ entspricht, werden abgewiesen (ohne Groß-/Kleinschreibung);
&lt;empty&gt; sperrt Clients ohne User-Agent.“

Beim Hinzufügen wählst du den **Typ**:

- **Enthält**: Der Eintrag ist ein Teil des User-Agents. `curl/` weist jeden
  Client ab, dessen User-Agent irgendwo `curl/` enthält.
- **Genau**: Der Eintrag ist der ganze User-Agent, so wie der Client ihn sendet.
  Nimm ihn, wenn ein Teil auch Player treffen würde, die du behalten willst.

Neben jedem Eintrag steht sein Typ. Einträge aus der Zeit vor dieser Wahl sind
**Enthält** und wirken wie bisher.

Über der Liste steht der Schalter **Clients ohne User-Agent abweisen**: „Apps und
Player senden einen; Skripte oft nicht. Adressen auf der Liste „Nie sperren“
werden nicht abgewiesen.“ Er ist zunächst aus. Der Eintrag `<empty>` bewirkt
dasselbe und gilt weiter.

**Empfohlene Liste hinzufügen** trägt typische Skript-Werkzeuge ein, z. B. `curl/`,
`wget`, `python-requests` und `<empty>`. Prüfe vorher, ob einer deiner Kunden
einen Player nutzt, der sich so meldet.

### 5.5 Temporäre Sperren

Die Karte **Gesperrte IPs** zeigt, wen der Brute-Force-Schutz gerade sperrt:
„Nach zu vielen fehlgeschlagenen Logins vorübergehend gesperrt. Sie werden
automatisch wieder freigegeben.“ Spalten sind **IP-Adresse**, **Grund** (z. B.
„Zu viele fehlgeschlagene Logins“) und **Läuft ab**.

- **Entsperren** gibt eine IP sofort frei und setzt ihren Fehlerzähler zurück.
- **Liste leeren** hebt alle temporären Sperren auf.

Von Hand trägst du hier nichts ein. Benachrichtigungen über Sperren verlinken
direkt auf diesen Abschnitt.

### 5.6 Einträge hinzufügen, ändern, entfernen

In den Listen 5.1 bis 5.4:

1. **Hinzufügen** öffnet „Hinzufügen zu: {name}“.
2. Unter **Einträge** einen Wert pro Zeile (auch durch Kommas getrennt, außer
   bei User-Agents). Zeilen, die mit `#` beginnen, ignoriert das Panel.
3. Optional eine **Notiz**, z. B. „Scraper, Abuse-Meldung“.
4. **Läuft ab**: **Nie** oder nach einer Stunde bis 90 Tagen. „Danach wirkt der
   Eintrag nicht mehr (er bleibt als abgelaufen gelistet).“

Die Tabelle zeigt **Eintrag**, **Notiz**, **Hinzugefügt von**, **Hinzugefügt** und
**Läuft ab**. Über das Menü der Zeile **Bearbeiten** (nur Notiz und Ablauf; **Unverändert** behält
den Ablauf, jede andere Auswahl zählt ab jetzt) oder **Löschen**. Mehrere Zeilen markierst du und
entfernst sie auf einmal, **Liste leeren** entfernt alles.

Neue Einträge wirken nach spätestens etwa 30 Sekunden auf allen Servern.
Abgelaufene bleiben mit dem Kennzeichen **Abgelaufen** stehen, bis du sie löschst;
fügst du einen solchen Eintrag erneut hinzu, wirkt er wieder.

### 5.7 Länder

„Von wo Zuschauer schauen dürfen, für jede Line. Die eigenen erlaubten Länder
einer Line und die Liste „Nie sperren“ gehen vor. Zuschauer, deren Land unbekannt
ist, kommen durch.“

Unter **Regel** wählst du:

| Regel | Wirkung |
|---|---|
| **Aus** | Keine Länderregel für das Panel. |
| **Nur diese erlauben** | Zuschauer aus jedem anderen Land werden abgewiesen. |
| **Diese sperren** | Zuschauer aus diesen Ländern werden abgewiesen. |

Unter **Länder** wählst du die Länder. Eine Regel ohne Länder weist niemanden ab.
Die Regel gilt für alles, was eine Line nutzt: Player-API, Playlists, EPG,
Live-Streams, Filme, Serien, Catch-up und das Portal. Ein abgewiesener Zuschauer
sieht das Statusvideo „blocked“; die Abweisung hat den Grund „Land nicht
erlaubt“.

Drei Dinge gehen der Regel vor:

- Eine Line mit eigenen **Erlaubten Ländern** (Kapitel [Lines](./lines.md))
  folgt nur ihrer eigenen Liste.
- IPs, Netze und ASNs auf **Nie sperren** kommen immer durch.
- Ein Zuschauer, dessen Land das Panel nicht erkennt, kommt durch, ebenso jeder,
  solange die Länderdatenbank nicht geladen ist.

Vor dem Speichern zählt das Panel aus dem IP-Verlauf der Lines: „{refused} von
{active} Lines, die in den letzten 7 Tagen genutzt wurden, wären abgewiesen
worden.“ Eine Line zählt, wenn eine ihrer Adressen abgewiesen worden wäre. Dann
drückst du **Speichern**. Wer in diesem Moment schaut, behält seine laufende
Verbindung; die Regel gilt ab seiner nächsten Anfrage.

### 5.8 Netze, aus denen deine Lines kamen

„Die Netze, aus denen in den letzten 30 Tagen die meisten Lines genutzt wurden,
aus dem IP-Verlauf der Lines.“ Die Tabelle hat die Spalten **Netz** (Name und
AS-Nummer), **Lines** und **Abweisungen** (abgewiesene Anfragen aus diesem Netz
im selben Zeitraum). **Hosting** kennzeichnet ein Rechenzentrums- oder
Hosting-Netz laut der Liste des Panels; Zuschauer zu Hause kommen selten aus
einem solchen. Die Tabelle wird alle fünf Minuten neu berechnet.

Das Menü am Ende einer Zeile hat **Sperren** (trägt das Netz unter **Gesperrte
Netze** ein) und **Nie sperren**. Ein Netz, das auf einer der Listen steht, zeigt
**Gesperrt** oder **Nie gesperrt**.

Das Netz einer Adresse ist bekannt, sobald die Netzdatenbank geladen ist.
Adressen der letzten 30 Tage, die vorher erfasst wurden, erhalten ihr Netz im
Hintergrund.

### 5.9 Abweisungen

**Überwachung › Abweisungen** zeigt die Anfragen, die das Panel abgewiesen hat,
über alle Lines: „eine Zählung pro Stunde, Grund, Line und Adresse“. Eine Zeile
steht für alle abgewiesenen Anfragen einer Line von einer Adresse mit einem Grund
innerhalb einer Stunde; eine Flut von Anfragen ist also eine Zeile mit einer
hohen Zahl unter **Versuche**.

- Die Kacheln oben zählen nach Grund; ein Klick filtert die Tabelle.
- Filter: das Suchfeld („Adresse, AS-Nummer oder Benutzername“), der Grund und
  der Zeitraum (**Diese Stunde**, **Letzte 24 Stunden**, **Letzte 7 Tage**,
  **Letzte 30 Tage**). Gezählt wird pro voller Stunde: Ein Zeitraum umfasst die
  laufende Stunde und die vollen Stunden davor. Bis 24 Stunden aktualisiert
  sich die Seite von selbst; längere Zeiträume werden gelesen, wenn du sie
  wählst.
- **Häufigste Adressen** und **Häufigste Netze** zeigen, woher im gewählten
  Zeitraum die meisten abgewiesenen Anfragen kamen.
- Das Menü einer Zeile hat **IP sperren**, **Nie sperren** und **Line öffnen**.
- Eine IPv6-Adresse zählt als ihr /64-Netz (ein Anschluss zu Hause), und
  **IP sperren** sperrt dann dieses Netz.
- Teammitglieder ohne Zugriff auf **Lines** sehen die Nummer einer Line statt
  ihres Benutzernamens und können nicht nach Benutzernamen suchen.

Gezählt wird, was das Panel selbst dort abweist, wo Zuschauer hereinkommen
(Player-API, Playlists, EPG, Portal, Kundenbereich, Streams und verschlüsselte
Links):

- eine gesperrte Adresse, ein gesperrtes Netz oder ein gesperrter User-Agent
  und zu viele Anfragen;
- ein falsches Passwort, ein unbekannter Benutzername und ein Benutzername, der
  nach zu vielen falschen Passwörtern gesperrt ist;
- eine Line, die abgelaufen oder deaktiviert ist oder an ihren eigenen Regeln
  oder der Länderregel scheitert;
- eine Set-Top-Box, die nicht angenommen wird;
- mehr Playlists oder EPG-Abrufe pro Stunde als erlaubt;
- ein Link, der nicht öffnet.

Benutzernamen, die zu keiner Line passen, Links und Passwörter werden nie
gespeichert.

Nicht gezählt: was ein Stream-Server von sich aus abweist (ein Zuschauer-Link,
der zweimal benutzt wurde, abgelaufen ist oder von einer anderen Adresse kam)
und Anmeldungen am Admin- und Reseller-Panel.

Abweisungen werden 30 Tage aufbewahrt (**Einstellungen › Daten & Logs**, Zeile
**Abweisungen**). Eine Stunde fasst höchstens 10.000 verschiedene Zeilen; weitere
werden nur nach ihrem Grund gezählt. Reseller sehen diese Seite nicht.

### Beispiel: den Scraper und die geteilte Line stoppen

1. In der Benachrichtigung zum Account-Sharing siehst du die Line. Unter
   **Schutz › Account-Sharing** lässt du **Max. Länder pro Line** auf 2 und stellst
   **Bei Überschreitung** auf **Line deaktivieren**, **Max. IPs pro Line** lässt du
   großzügig bei 10. Dann unten mit der Leiste speichern.
2. Der Scraper kommt aus einem Rechenzentrum. Unter **IP prüfen** trägst du seine
   Adresse ein: „VPN / Rechenzentrum“, mit der AS-Nummer des Hosters.
3. Unter **Listen › Gesperrte Netze** **Hinzufügen**, die AS-Nummer eintragen,
   **Notiz** „Scraper“, **Läuft ab** 30 Tage.
4. Dein eigenes Monitoring läuft beim selben Hoster: dessen IP trägst du unter
   **Nie sperren** ein.

---

## 6. Zugangscodes

Die Zugangscodes stehen nicht in der Gruppe Sicherheit, sondern unter **Einstellungen ›
Allgemein** in der Karte **Zugangscodes**. „Die Panels liegen unter einer eigenen
geheimen Adresse. Team-Konten melden sich nur im Admin-Panel an, Reseller nur im
Reseller-Panel.“

| Feld | Bedeutung |
|---|---|
| **Admin-Panel** | „Halte ihn geheim, wie ein zweites Passwort.“ Der Würfel daneben erzeugt einen zufälligen Code. |
| **Reseller-Panel** | „Deine Reseller nutzen diese Adresse; sie darf bekannt sein.“ |

Darunter stehen zum Kopieren die **Adresse des Admin-Panels** und die **Adresse
des Reseller-Panels**. Regeln: „3–40 Zeichen: Kleinbuchstaben, Ziffern, - und _;
beide Codes verschieden; kein reserviertes Wort (api, account, shop …).“

Beim Speichern fragt das Panel „Zugangscodes ändern?“: „Die alten Adressen
funktionieren sofort nicht mehr; informiere dein Team und deine Reseller.“ Danach
springt dein Browser auf die neue Adresse.

- Ändern kann die Codes nur der Inhaber.
- Nutzt das Admin-Panel noch die Adresse `/admin`, warnt das Panel: „Wähle einen
  eigenen Code, damit Bots die Anmeldung nicht finden.“
- Wer sich im falschen Panel anmeldet, bekommt dieselbe Meldung wie bei einem
  falschen Passwort.
- Adresse vergessen? Führe auf dem Server `iptvos access-path rotate` aus: Der
  Befehl legt eine neue Adresse des Admin-Panels an und zeigt sie einmal. Die alte
  gilt dann nicht mehr.

---

## 7. Empfohlene Grundeinstellungen

Diese Liste stützt sich auf die Empfehlungen, die das Panel selbst gibt:

- [ ] **ALTCHA verlangen** anlassen.
- [ ] Unter **Zugangscodes** einen eigenen Code für das **Admin-Panel** wählen und
      ihn geheim halten.
- [ ] Panel-, Login- und Shop-Domains über Cloudflare leiten (Free-Plan reicht),
      dann den **Cloudflare-Modus** einschalten und **Cloudflare prüfen** starten.
- [ ] Werden Playlists weitergegeben: **Playlist-Links an die Adresse des
      Zuschauers binden** einschalten (Abschnitt 4.2).
- [ ] Nach jeder Änderung an Domains, Cloudflare oder Load Balancern den
      **Leak-Check** laufen lassen.
- [ ] Bei **Account-Sharing** mit **Line deaktivieren** das IP-Limit großzügig
      setzen.
- [ ] Optional unter **User-Agents** die **Empfohlene Liste hinzufügen**.

---

## 8. Wer darf was?

| Aktion | Inhaber | Admin | Mitarbeiter | Betrachter |
|---|---|---|---|---|
| Sicherheit ansehen | ✓ | ✓ | Bereich **Einstellungen** | ✓ (ohne ALTCHA-Zahlen, **IP prüfen** und **Leak-Check**) |
| Schutz und Origin-Schutz ändern | ✓ | ✓ | Bereich **Einstellungen**, schreiben | – |
| Listen und Sperren bearbeiten | ✓ | ✓ | Bereich **Einstellungen**, schreiben | – |
| **IP prüfen**, **Leak-Check** | ✓ | ✓ | Bereich **Einstellungen** | – |
| Zugangscodes ändern | ✓ | – | – | – |
| **VPN erlauben** an einer Line | ✓ | ✓ | Bereich **Lines & Pakete**, schreiben | – |

Reseller sehen die Einstellungen nicht.

---

## 9. Häufige Fragen

**Ein Kunde sagt, er komme plötzlich nicht mehr rein.**
Schau unter **Temporäre Sperren**, ob seine IP gesperrt ist, und klicke
**Entsperren**. Hat er nach einem Passwortwechsel noch alte Daten im Player, wird
er wieder gesperrt; dann muss er die Zugangsdaten im Player korrigieren.

**Ich habe mich selbst gesperrt.**
Das Admin-Panel sperren die Listen nicht, du kommst also weiter hinein. Lösche den
Eintrag oder trag deine IP unter **Nie sperren** ein.

**Seit Cloudflare werden plötzlich viele Kunden gleichzeitig gesperrt.**
Starte **Cloudflare prüfen** unter **Origin-Schutz**. Entweder gibt Cloudflare
die Adresse des Besuchers nicht weiter, oder die Anfrage kam über ein Netz von
Cloudflare, das das Panel noch nicht kennt: Schalte den **Cloudflare-Modus** ein,
er erneuert die Liste täglich. Ist der Modus aus, zählen Kunden, die einen Namen
nutzen, den das Panel nicht als einen seiner eigenen Namen mit „Proxied“ kennt,
alle als Adresse von Cloudflare und werden gemeinsam zurückgehalten: Trag den
Namen unter **Einstellungen › Domains** ein oder schalte den Modus ein.

**Ein Kunde nutzt bewusst ein VPN. Wie lasse ich ihn durch?**
Schalte an seiner Line **VPN erlauben** ein (Kapitel [Lines](./lines.md)).

**Kann jemand mit einer Line meine ganze Bibliothek kopieren?**
Das Panel macht es langsamer und leichter sichtbar, es verhindert es nicht.
**Einstellungen › Streaming › Auslieferungstempo von Filmen und Folgen** (aus,
bis du es einschaltest) sendet die Dateien deiner eigenen Bibliothek mit einem
Vielfachen ihrer Bitrate statt so schnell, wie das Netz es hergibt; Titel, die
von einem Provider durchgereicht werden, werden nicht gebremst (Kapitel
[Bibliothek](./bibliothek.md), Abschnitt 4.2). Und eine Line, die viele Titel
fast vollständig in weit weniger Zeit abholt, als das Ansehen dauert, steht im
**Restream-Verdacht** mit dem Grund **Kopiert die Bibliothek**, als Hinweis; im
Kapitel [Vorfälle & Restream](./vorfaelle-und-restream.md), Abschnitt 3.1,
steht, was das findet und was nicht. Gesperrt wird nichts von selbst.

**Eine weitergegebene Playlist funktioniert noch.**
Prüfe, ob **Playlist-Links an die Adresse des Zuschauers binden** an ist. Es gilt
für Playlists, die danach geladen werden. Apps, die sich mit dem Benutzernamen
anmelden, begrenzen die Verbindungen der Line und das **Account-Sharing**.

**Warum sehe ich die Zugangscodes, kann sie aber nicht ändern?**
Nur der Inhaber kann sie ändern.
