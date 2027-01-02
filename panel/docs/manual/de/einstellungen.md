---
description: "Einstellungen in IPTV OS: Name und Sprache, Domains, Streaming-Ausgabe, Playlist-Links, E-Mail, Warnungen, MAG-Anmeldung und wie lange Logs bleiben."
---

# Einstellungen

Unter **Einstellungen** legst du fest, wie dein Panel als Ganzes arbeitet: Name
und Sprache, Domains, wie Streams ausgeliefert werden, welche Links Playlists
enthalten, wie E-Mails verschickt werden, wohin Warnungen gehen, wie sich
MAG-Boxen anmelden und wie lange Logs bleiben. Die Bereiche der Gruppe
**Sicherheit** beschreibt ein eigenes Kapitel: [Sicherheit](./sicherheit.md).

Das durchgehende Beispiel: Dein Panel heißt „Muster TV“ und läuft unter
`panel.example.com`. Deine Kunden sollen `tv.example.com` in ihre Apps
eintragen, gestreamt wird über `live.example.com` auf einem Load Balancer, und
Serverprobleme sollen per Telegram auf dein Handy kommen.

Der Menüpunkt steht im Bereich **Einstellungen**. „Die Einstellungen des
Panels nach Thema.“

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **Panel-Domain** | Die Adresse, unter der Admin- und Reseller-Panel erreichbar sind. |
| **Login-DNS** | Die Adresse, die deine Kunden in ihren Apps eintragen. |
| **Benachrichtigungskanal** | Ein Ziel für Warnungen: ein Telegram-Chat, eine E-Mail-Adresse oder ein Webhook. |
| **Aufbewahrung** | Wie viele Tage ein Log oder Verlauf bleibt, bevor das Panel ihn löscht. |

Die Kurzform:

> **Ändern, unten „Änderungen speichern“ klicken. Karten mit eigenem Button
> speichern sofort.**

---

## 2. Das Menü, die Suche und das Speichern

Die Seite hat links ein Menü in Gruppen. Auf kleinen Bildschirmen stehen
dieselben Einträge als Tabs über der Seite.

| Gruppe | Bereich | Inhalt | In diesem Kapitel |
|---|---|---|---|
| **Panel** | **Allgemein** | Server, Zugangscodes, Lines und Reseller, Katalog | 3 |
| | **Domains** | Domains, Cloudflare DNS | 5 |
| | **Reseller-Gruppen** | Die Gruppen und ihre Berechtigungen, Kapitel [Reseller & Credits](./reseller-und-credits.md) | – |
| | **Shop & Zahlung** | Der Weg zu den Einstellungen von Shop, Zahlungen und Währungen, die im Menü unter **Shop** liegen: **Im Shop öffnen**, Kapitel [Shop, Zahlungen & Newsletter](./shop-und-zahlungen.md) | – |
| | **Integrationen** | Alle externen Dienste auf einen Blick | 4 |
| | **IPTV-OS-Konto** | Das Panel mit einem Konto auf iptv-os.com verknüpfen (nur Inhaber) | 15 |
| **Streams und Geräte** | **Streaming** | Stream-Server, Ausgabeformat, Wiedergabe-Zertifikat, Stream-Zustand, Titel-Abgleich, Status-Videos | 6 |
| | **Playlist & API** | Nachrichten an Kunden, Playlist-Links, Limits, Zugangstext | 7 |
| | **Set-Top-Boxen** | MAG-Portal und Box-Sicherheit | 10 |
| | **Logos** | Logo-Bibliothek, Kapitel [EPG & Logos](./epg-und-logos.md) | – |
| | **Transcoding** | Die Transcoding-Profile, Kapitel [Live-Streams](./live-streams.md), Abschnitt 5.6, Transcoding | – |
| **Sicherheit** | **Schutz**, **Origin-Schutz**, **Länder**, **Gesperrte IPs**, **Gesperrte Netze**, **Nie sperren**, **User-Agents**, **Temporäre Sperren**, **Netze** | Kapitel [Sicherheit](./sicherheit.md) | – |
| **Nachrichten** | **E-Mail** | Versand, Vorlagen, Ticket-Postfach | 8 |
| | **Benachrichtigungen** | Telegram, E-Mail, Webhook, Kanalbericht | 9 |
| **System** | **Status** | Panel, Hauptserver, Datenbank und Cache im Moment | 12 |
| | **Daten & Logs** | Datenbank, wie lange Logs und Verläufe bleiben | 11 |
| | **Geänderte Einstellungen** | Alles, was von einem neuen Panel abweicht | 13 |
| | **Export / Import** | Einstellungen in eine Datei und zurück | 14 |

Jeder Bereich hat eine eigene Adresse, die du als Lesezeichen speichern kannst,
z. B. `/settings#streaming`, `/settings#protection`, `/settings#system`,
`/settings#changed` oder `/settings#transfer`. Alte Links gehen weiter:
`/settings#security` öffnet **Schutz**.

Neben den Sicherheitslisten und **Geänderte Einstellungen** zeigt das Menü, wie
viele Einträge es sind.

### 2.1 Suche

Oben rechts steht das Feld „Einstellungen durchsuchen…“. Tipp mindestens zwei
Buchstaben: Das Panel listet die passenden Einstellungen nach Namen, rechts
jeweils ihren Bereich. Ein Bereich, dessen Name passt, steht mit „Bereich“ in
der Liste. Klick einen Treffer (oder drück Enter für den ersten): Das Panel
öffnet den Bereich, scrollt zur Einstellung und hebt das Feld kurz hervor.
„Keine Einstellung passt.“ heißt, es gibt keinen Treffer.

### 2.2 Speichern

Unten auf der Seite steht eine Leiste. Sobald du etwas änderst, zeigt sie
**Ungespeicherte Änderungen** und „{n} Änderungen speichern“. **Verwerfen** setzt
alles auf den gespeicherten Stand zurück. Hast du in einem anderen Bereich etwas
geändert und noch nicht gespeichert, hat dieser Bereich im Menü einen Punkt. Die
Leiste speichert alle Bereiche auf einmal.

Gespeichert werden nur die Felder, die du geändert hast. Was ein anderer Admin
inzwischen gespeichert hat, bleibt. Verlässt du die Seite mit ungespeicherten
Änderungen in der Leiste, fragt das Panel „Ohne Speichern verlassen?“.

Einige Karten haben einen eigenen Button und speichern sofort, ohne die Leiste:
**Zugangscodes**, der TMDB-Key, alles im Bereich **Domains**, der E-Mail-Versand,
die E-Mail-Vorlagen, die Benachrichtigungskanäle, der Kanalbericht, die
Stream-Server, das Wiedergabe-Zertifikat, die Status-Videos und die
Sicherheitslisten.

> **Tipp:** Drück in einem Feld einer solchen Karte nicht Enter, sondern klick
> ihren Button. Enter kann die Leiste auslösen.

---

## 3. Allgemein

### 3.1 Server

„Name, Sprache und Zeitzone des Panels. Gespeichert in der Datenbank – Teil
jedes Backups.“

| Feld | Vorgabe | Bedeutung |
|---|---|---|
| **Servername** | IPTVOS | „Erscheint in IPTV-Apps, E-Mails, Benachrichtigungen und im Kundenbereich (bis zu 60 Zeichen).“ |
| **Logo** | – | PNG (transparent) oder JPEG bis 1 MB, quadratisch 256 × 256 px oder breit 512 × 128 px. Ersetzt IPTVOS im Web-Player und im Panel. **Hochladen** lädt die Datei, übernommen wird sie erst mit der Leiste. |
| **Standardsprache** | Englisch | Für neue Besucher, E-Mails, Benachrichtigungen und die Logs. Jeder kann weiter seine eigene Sprache wählen. |
| **Zeitzone** | UTC | „Tage in Statistiken und Berichten, Datumsangaben in Apps, Support-Zeiten.“ |
| **Release-Kanal** | **Stabil** | **Stabil** (nur getestete Versionen) oder **Beta** (neue Funktionen früher). Kann nur der Inhaber ändern. |

Darunter stehen **Panel-URL** und **Stream-URL**. Sie kommen aus der
Serverkonfiguration und lassen sich hier nicht ändern: „Zum Ändern den Installer
auf dem Server erneut mit --domain &lt;name&gt; ausführen.“

### 3.2 Zugangscodes

Die geheimen Adressen von Admin- und Reseller-Panel. Beschrieben im Kapitel
[Sicherheit](./sicherheit.md), Abschnitt 6.

### 3.3 Lines und Reseller

„Tests, Registrierung, die Reseller-API und was neue Lines bekommen.“

| Feld | Vorgabe | Bedeutung |
|---|---|---|
| **Testlines pro Tag** | 5 | Wie viele Testlines ein Reseller pro Tag anlegen darf. 0 = aus. |
| **Gleichzeitig laufend** | 20 | Wie viele Testlines eines Resellers gleichzeitig laufen dürfen. 0 = kein Limit. |
| **Reseller-Registrierung** | an | „Jeder kann im Reseller-Panel ein Reseller-Konto anlegen (/&lt;reseller code&gt;/register).“ |
| **Gruppe für selbst registrierte Reseller** | **Master Reseller (Standard)** | „Ein Reseller, der sich im Reseller-Panel registriert, startet auf oberster Ebene in dieser Gruppe.“ |
| **Erstattungsfrist für Credits** | 30 Minuten | Wird eine Line so kurz nach Erstellung oder Verlängerung gelöscht, gibt es die Credits zurück. 0 = nie. |
| **Kulanzfrist für unbezahlte Pläne** | 3 Tage | So lange bleibt ein Unlimited-Plan nach einer verpassten Zahlung nutzbar. Kapitel [Reseller & Credits](./reseller-und-credits.md). |
| **Erwachsenenkanäle für neue Lines** | **Anzeigen** | **Anzeigen**, **Mit PIN sperren** oder **Komplett ausblenden**. Gilt für neu angelegte Lines; jede Line lässt sich einzeln ändern. |

Die Testline-Grenzen gelten für Reseller; das Team hat keine. Eine
Reseller-Gruppe (**Einstellungen › Reseller-Gruppen**) oder ein einzelnes Konto
(**Berechtigungen & Preise**) kann eigene setzen.

### 3.4 Katalog

„Der Programmführer für neue Kanäle und die Sprache von Filmen und Serien.“

| Feld | Vorgabe | Bedeutung |
|---|---|---|
| **Neue Kanäle automatisch mit dem Guide verknüpfen** | an | Nach jedem EPG- und Kanal-Import bekommen Kanäle ohne Guide einen. Kapitel [EPG & Logos](./epg-und-logos.md). |
| **Standard-Inhaltssprache** | **Sprache der Bibliothek** | Die TMDB-Sprache einer neuen Film- oder Serienkategorie ohne Sprachkürzel im Namen (`DE …`). Jede Kategorie kann ihre eigene haben (**Streams › Kategorien**). |
| **Titel in mehreren Sprachen** | **Jede Sprache** | **Jede Sprache**: „Player listen jede Sprache eines Films oder einer Serie als eigenen Eintrag, wie bisher.“ **Einmal pro Titel**: „Player listen einen Film oder eine Serie einmal, in der Sprache der Line. Die anderen Sprachen bleiben abspielbar und werden von Playern, die sie anzeigen, als Versionen angeboten.“ Eine Line kann ihre eigene Einstellung haben. Kapitel [Bibliothek](./bibliothek.md), Abschnitt 5.5. |
| **Land der Altersfreigaben** | **Nach der Sprache des Panels** | „Titel bekommen die Altersfreigabe dieses Landes von TMDB. Ein Titel, den das Land nicht eingestuft hat, bekommt die des nächstbesten Landes. Gilt für Titel, die ab jetzt geladen werden; lade die Details älterer Titel neu.“ **Nach der Sprache des Panels** nimmt das Land der **Standard-Inhaltssprache**, sonst das der Panel-Sprache. Kapitel [Bibliothek](./bibliothek.md), Abschnitt 5.5. |

---

## 4. Integrationen

„Externe Dienste, mit denen das Panel arbeitet. Schlüssel und Passwörter werden
verschlüsselt in der Datenbank gespeichert und nie wieder angezeigt.“

Jeder Dienst ist eine Karte mit Status (**Konfiguriert**, **Fehler** oder
**Nicht konfiguriert**) und dem Button **Einrichten**, der dich an die Stelle
führt, wo du ihn einrichtest:

| Dienst | Wo du ihn einrichtest |
|---|---|
| **E-Mail-Versand** | **E-Mail** (Abschnitt 8) |
| **Ticket-Postfach** | **E-Mail**, Kapitel [Tickets & Problemmeldungen](./tickets-und-meldungen.md) |
| **TMDB** | direkt auf der Karte (unten) |
| **OpenSubtitles** | direkt auf der Karte (unten) |
| **Cloudflare** | **Domains** (Abschnitt 5.2) |
| **proxycheck.io** | **Sicherheit › Schutz**, Kapitel [Sicherheit](./sicherheit.md) |
| **11Pay-Zahlungen (Beta)** | **Shop**, Kapitel [Shop, Zahlungen & Newsletter](./shop-und-zahlungen.md) |
| **Benachrichtigungskanäle** | **Benachrichtigungen** (Abschnitt 9) |

Bei E-Mail, TMDB, OpenSubtitles, Cloudflare und proxycheck.io steht auf der Karte auch, wann der
Dienst zuletzt funktioniert hat oder, wenn der letzte Aufruf fehlschlug, der Fehler
und seit wann. Bei Cloudflare nennt sie, was dem Token fehlt, zum Beispiel die
Berechtigung Zone › DNS › Edit; bei E-Mail, ob der Server nicht erreichbar ist,
nicht verschlüsselt, die Anmeldung oder eine Adresse ablehnt. Den Fehler im
Wortlaut sieht nur der Inhaber.

**TMDB** liefert Poster und Beschreibungen für Filme und Serien. Den
**TMDB-API-Key (v3)** trägst du direkt auf der Karte ein und klickst
**Speichern**; das Panel prüft ihn bei TMDB. Ist schon einer gespeichert, heißt
der Button **Key ersetzen**, **Entfernen** löscht ihn.

Unter dem Key: **Anfragen pro Sekunde** (Vorgabe 10, höchstens 40) legt fest,
wie schnell Metadaten geholt werden; weniger schont TMDB, eine große Bibliothek
dauert dann länger. **Metadaten erneuern alle** (Vorgabe 0 = aus) holt jeden
Titel nach so vielen Tagen neu; ist es aus, bekommt ein Titel seine Metadaten
einmal, und die Schaltfläche **TMDB** auf **Bibliothek › Filme** und **Serien**
holt sie von Hand neu.

**Zuordnungsregeln** helfen, wenn eine Datei oder ein Playlist-Eintrag einen
Titel hat, den TMDB nicht findet. Trag den **Titel der Datei oder des
Playlist-Eintrags** so ein, wie er im Dateinamen oder in der Playlist steht: Das
Panel liest ihn wie beim Import, `Quiet Valley (2018)`,
`Quiet.Valley.2018.1080p.mkv` und `DE | Quiet Valley (2018)` sind also dieselbe
Regel, und bei einer Serie genügt der Name einer ihrer Folgen. Eine Regel mit
Jahr gilt nur für den Titel dieses Jahres, ohne Jahr für jedes. Groß- und
Kleinschreibung, Akzente und Satzzeichen spielen keine Rolle. Wähle unter
**Suchen nach** entweder **Suchtitel** und trag den Titel ein, nach dem
stattdessen gesucht wird (er darf eine Zahl sein, etwa `1917`), oder **TMDB-ID**
und trag die Nummer des richtigen Titels ein. Wähle **Film** oder **Serien** und
klick **Regel hinzufügen**. Ein Name, in dem kein Titel steht, wird abgelehnt.
Eine Regel wirkt, wenn ein neuer Titel zugeordnet wird; bereits zugeordnete
Titel bleiben, wie sie sind.

**OpenSubtitles** liefert Untertitel für Filme und Episoden (Kapitel
[Bibliothek](./bibliothek.md), Abschnitt 5.2). Das Panel benutzt dein eigenes
Konto bei opensubtitles.com; ohne eines bleibt die Karte **Nicht konfiguriert**
und der Dienst wird nie angefragt.

So bekommst du Schlüssel und Konto:

1. Leg bei opensubtitles.com ein Konto an und bestätige seine E-Mail-Adresse.
2. Öffne dort angemeldet im Profilmenü **API consumers** und leg einen Consumer
   an. Er zeigt einen API-Schlüssel.
3. Klick im Panel auf der Karte **Einrichten** und trag den **API-Schlüssel**,
   den **Benutzername** und das **Passwort** dieses Kontos ein. **Speichern**
   meldet sich einmal an, um sie zu prüfen.

Schlüssel und Passwort werden verschlüsselt gespeichert und nie wieder
angezeigt; um eines zu ersetzen, füll nur dieses Feld aus. **Testen** liest,
was das Konto laden darf, mit der Anmeldung, die das Panel hat; neu meldet es
sich nur an, wenn der Dienst diese nicht mehr annimmt. **Entfernen** im Fenster
vergisst Schlüssel und Konto; vorhandene Untertitel bleiben.

Die Karte zeigt das **Konto**, unter **Downloads**, wie viele der Downloads des
Kontos in 24 Stunden übrig sind und wann es wieder voll ist, die **Gewünschte
Sprachen** und was das Panel **Von selbst** holt. Wie viele Downloads ein Konto
hat, legt OpenSubtitles fest (ein kostenloses Konto hat wenige, ein VIP-Konto
viele); das Panel liest die Zahl aus dem Konto und geht nie darüber. Suchen
kostet keinen Download. Jeder Untertitel wird einmal geladen und auf deinem
Server gespeichert; Zuschauer lösen nie einen Download aus.

Ein Fehler verbraucht die Downloads des Kontos nie:

- **Jede Datei wird einmal angefragt.** OpenSubtitles zählt einen Download,
  wenn es den Download-Link herausgibt, nicht wenn die Datei ankommt. Kommt die
  Datei dann nicht, behält das Panel den Link (er gilt drei Stunden) und liest
  denselben Link erneut, nach 10 Minuten und dann in wachsenden Abständen; das
  kostet nichts. Von selbst fragt es dieselbe Datei nie ein zweites Mal an; das
  tut nur **Nehmen** auf der Seite des Titels.
- **Drei Fehler in Folge halten es an.** Was immer der Fehler ist (Dateien, die
  nicht ankommen, Dateien, die keine Untertitel sind, Fehler des Dienstes): Nach
  drei in Folge holt das Panel sechs Stunden lang nichts von selbst, und die
  Karte sagt es: „Das Holen von selbst ist nach mehreren Fehlern in Folge bis …
  angehalten: …“. Mit **Testen** versucht es das Panel sofort wieder; ist der
  Fehler noch da, hält der nächste es erneut an.
- **Anmeldungen werden gezählt.** Nimmt OpenSubtitles die Anmeldung an, lehnt
  aber ihr Token ab, fragt das Panel den Dienst eine Stunde lang nicht. Von Hand
  und von selbst zusammen meldet es sich höchstens zehnmal pro Stunde an (der
  Dienst erlaubt 30).
- **Es gelten die Zahlen des Dienstes.** Was übrig ist und wann das Konto wieder
  voll ist, kommt aus den Antworten von OpenSubtitles, auch wenn die Uhr deines
  Servers falsch geht. Solange das Panel nicht weiß, was übrig ist, fragt es
  (das ist kostenlos), bevor es etwas nimmt. Nur Downloads, die der Dienst
  gezählt hat, zählen für **Downloads pro Tag von selbst**.
- **Zwei Panel-Prozesse** an einer Datenbank erledigen die Arbeit einmal.

Untertitel liegen komprimiert in der Datenbank des Panels und gehören zu ihrem
Backup. Ein Untertitel eines ganzen Films (etwa 100 KB Text) belegt dort etwa
40 KB; 1.000 Untertitel vergrößern Datenbank und Backup also um etwa 40 MB,
50.000 um etwa 2 GB.

Im Fenster:

| Feld | Vorgabe | Wirkung |
|---|---|---|
| **Gewünschte Sprachen** | keine | Höchstens 8, in Reihenfolge: Die erste wird zuerst geholt. **Sprache hinzufügen …** fügt eine hinzu, die Pfeile ändern die Reihenfolge. |
| **Fehlende Untertitel von selbst holen** | aus | „Neue Filme und Episoden auf deinen Stream-Servern bekommen die Untertitel, die ihnen in den gewünschten Sprachen fehlen. Vorhandene Titel bleiben, wie sie sind; Zuschauer lösen nie einen Download aus.“ |
| **Bibliotheken** | keine | „Nur neue Titel dieser Bibliotheken.“ |
| **Downloads pro Tag von selbst** | 0 | „0 = die Hälfte dessen, was das Konto in 24 Stunden laden darf.“ |
| **Für Handarbeit aufgehoben** | 0 | „Das Panel holt von selbst nichts mehr, wenn nur noch so viele Downloads übrig sind. 0 = ein Zehntel der Downloads des Kontos, mindestens 5.“ |
| **Auch maschinelle Übersetzungen** | aus | „Aus: Als maschinell übersetzt markierte Untertitel werden nie von selbst geholt.“ |

Von selbst sucht das Panel nach der TMDB- oder IMDb-Nummer des Titels und nimmt
die beste Datei, die es für eine Sprache findet: zuerst Uploads
vertrauenswürdiger Uploader, dann die am häufigsten geladene. Es nimmt nur den
ganzen Text einer Sprache: Ein Untertitel mit **Erzwungen** (nur die
fremdsprachigen Stellen), in der Datei oder hinzugefügt, gilt nicht als
vorhandene Sprache, und eine solche Datei wird dafür nicht geholt. Ein Titel
ohne solche Nummer wird nicht gesucht. Hat das Konto keine Downloads mehr,
wartet es, bis das Limit wieder da ist. Nach einem Titel, zu dem nichts
gefunden wurde, fragt es nach einem Tag wieder, dann nach 3, 7, 14 und alle 30
Tage. Titel aus Erwachsenen-Bibliotheken werden nie an den Dienst geschickt.

---

## 5. Domains

### 5.1 Domains

„Deine eigenen Domains und die dieser Installation, jeweils mit ihrem Zweck.“

Die Tabelle zeigt **Domain**, **Verwendet für** und **Status**. Das
Panel prüft jede Domain von selbst: gesunde alle 15 Minuten, fehlerhafte alle 2
Minuten.

| Status | Bedeutung |
|---|---|
| **OK** | Dieses Panel antwortet unter der Domain über HTTPS, direkt oder über Cloudflare. |
| **Kein DNS-Eintrag** | Für die Domain gibt es keinen DNS-Eintrag. |
| **Zeigt woandershin** | Der Eintrag zeigt auf einen anderen Server, und dort antwortet nicht dieses Panel. |
| **Zertifikatsproblem** | HTTPS funktioniert nicht oder das Zertifikat läuft ab. |
| **Nicht erreichbar** | Unter dieser Domain antwortet niemand, oder Cloudflare erreicht diesen Server nicht. |
| **Ein anderer Dienst antwortet** | Es antwortet etwas, aber nicht dieses Panel, zum Beispiel ein anderer Webserver oder nach einem Umzug der alte Server. |
| **Noch nicht geprüft** | Die erste Prüfung steht noch aus. |

Über **Aktionen** pro Zeile: **Jetzt prüfen**, **Cloudflare prüfen** (was der
Proxy von Cloudflare vor dieser Domain für Kunden bedeutet;
[Sicherheit](./sicherheit.md), Abschnitt 4.1), **DNS-Eintrag aktualisieren** (nur
mit Cloudflare DNS), **Bearbeiten** und **Löschen**. Bei der Domain eines Streamservers
und bei einer ausgeschalteten Domain heißt der Eintrag **Prüfen: über
Cloudflare-Proxy?**: Unter so einem Namen antwortet das Panel nicht, deshalb
sagt er nur, ob Cloudflare ihn als Proxy bedient.

**Domain hinzufügen** (nur Inhaber):

| Feld | Bedeutung |
|---|---|
| **Domain** | „Nur der Name, z. B. cms.example.com – ohne https:// und ohne Pfad.“ |
| **Verwendet für** | ein oder mehrere Zwecke, siehe unten |
| **Notiz** | frei, bis zu 300 Zeichen |
| **Aktiviert** | Eine deaktivierte Domain nutzt das Panel nicht. |
| **DNS-Eintrag über Cloudflare verwalten** | Das Panel legt den Eintrag an (Abschnitt 5.2). |

Die Zwecke:

| Zweck | Bedeutung |
|---|---|
| **Panel** | „Admin- und Reseller-Panel. Sobald gesetzt, antworten die Panels nur auf Panel-Domains. Wird von Suchmaschinen nicht indexiert.“ |
| **Kundenbereich** | „Kundenbereich und Web-Player (/account).“ |
| **Shop** | „/“ öffnet den Shop; die Panels sind auf dieser Domain nicht erreichbar. Geht nicht zusammen mit **Panel**. |
| **Login-DNS** | „Die Adresse, die Kunden in ihren Apps eingeben.“ |

> **Hinweis:** Ohne Panel-Domain antworten Admin- und Reseller-Panel auf jeder
> Domain (hinter ihrem Zugangscode). Sobald eine Domain den Zweck **Panel** hat,
> antworten sie nur noch auf Panel-Domains, „und immer auf {public} und der IP des
> Servers, damit du dich nie aussperrst.“ Reseller nutzen zusätzlich ihre eigenen
> Domains. Die Domain, über die du gerade angemeldet bist, trägt „du bist hier“.

### 5.2 Cloudflare DNS

„Lass das Panel die DNS-Einträge deiner Domains anlegen und aktualisieren. Ein
neuer Eintrag ist „DNS only“; stellst du ihn in Cloudflare auf „Proxied“, bleibt es
dabei.“ Nur der Inhaber richtet das ein:

1. Bei Cloudflare unter My Profile › API Tokens einen Token mit der Berechtigung
   Zone › DNS › Edit für deine Zonen anlegen. Wenn du dort **Client IP Address
   Filtering** ausfüllst, erlaube die Adresse des Hauptservers.
   Optional, für die Cloudflare-Prüfung ([Sicherheit](./sicherheit.md),
   Abschnitt 4.1): Zone Settings und Bot Management mit Edit, damit das Panel die
   Einstellungen der Zone lesen und einen Fehler mit einem Klick beheben kann,
   und Cache Rules und Zone WAF mit Read. Ohne sie reicht der Token weiterhin
   für die DNS-Einträge; die Prüfung nennt dann, was sie nicht lesen konnte.
2. Ihn unter **API-Token** eintragen und **Verbinden** klicken. Das Panel prüft, ob
   der Token deine Zonen und die DNS-Einträge mindestens einer davon sieht. Die
   Karte zeigt **Verbunden** und die gefundenen Zonen. Sie nennt die Zonen (von den
   ersten 50), deren Einträge der Token nicht lesen darf: Domains darin lassen sich
   hier nicht verwalten. Ob er Einträge auch ändern darf, zeigt sich bei der
   ersten Änderung; wenn nicht, nennt die Karte die fehlende Berechtigung.
3. Unter **IP des Hauptservers** die öffentliche Adresse des Hauptservers
   eintragen. Leer = die Adresse aus der Serverkonfiguration.

**Verbindungsproblem** auf der Karte heißt: Der Token ist gespeichert, geht aber
nicht mehr. Der Grund steht darunter.

Danach kannst du bei jeder Domain **DNS-Eintrag über Cloudflare verwalten**
ankreuzen. **Trennen** löst die Verbindung.

Nimmst du den Haken weg oder löschst die Domain, löscht das Panel den Eintrag bei
Cloudflare nur, wenn es ihn angelegt hat. Ein Eintrag, den es schon gab, wird auf
den Hauptserver gerichtet und bleibt. Bei Einträgen, die schon vor Version 2.0.4
verwaltet wurden, weiß das Panel das nicht: Es lässt sie stehen, und du löschst sie
bei Cloudflare, wenn du sie nicht mehr brauchst. Lehnt Cloudflare das Löschen ab,
steht es nach dem Löschen der Domain auf der Seite; lösche den Eintrag dann dort.

Den Cloudflare-Proxy vor dem Panel (orange Wolke) richtest du davon getrennt ein,
siehe [Sicherheit](./sicherheit.md), Origin-Schutz.

### Beispiel: Domains für „Muster TV“

1. **Domain hinzufügen**: `panel.example.com`, **Verwendet für** **Panel** und
   **Kundenbereich**.
2. `tv.example.com`, **Login-DNS**.
3. Warten, bis beide auf **OK** stehen, oder **Jetzt prüfen** klicken.

Die Adresse, von der Zuschauer abspielen, ist die Wiedergabe-Domain der
Stream-Server (Abschnitt 6.3).

### 5.3 Öffentliche Statusseite

Unter **Panel › Öffentliche Statusseite** (vorher ein Schalter unter
**Allgemein**): die Seite unter `/status` an oder aus, **Prüfen alle** (1–15
Minuten, Standard 5), **Öffentlich nach** (5–60 Minuten, Standard 10),
**Stream-Server als eine Zeile** und für jede Komponente der öffentliche Name,
der Platz und ob sie angezeigt wird. Kapitel [Statusseite &
Wartung](./statusseite.md).

---

## 6. Streaming

Die Karten **Stream-Server** und **Wiedergabe-Zertifikat** erscheinen nur,
solange die Stream-Engine 2.0 auf deinem Panel läuft (Kapitel
[Server](./server.md)).

### 6.1 Stream-Server

„Wie neue Zuschauer auf die Server eines Kanals verteilt werden.“

| Feld | Wirkung |
|---|---|
| **Zuschauerverteilung** | **Nach freier Kapazität** oder **Der Reihe nach** (Kapitel [Server](./server.md), Abschnitt 7). Gilt für jeden Kanal, der keine eigene hat. |
| **Zuschauer ohne das Panel** | **Sofort beenden (0)** oder 1 bis 10 Minuten, Vorgabe **5 Min.** „Ein Load Balancer, der das Panel verliert, lässt niemanden Neuen herein. Wer gerade schaut, sieht so lange weiter, damit ein Neustart oder Update des Panels niemanden trennt; danach endet die Wiedergabe. 0 beendet sie sofort.“ |
| **Backup früh öffnen** | Schalter, an. „Startet ein Kanal und seine Hauptquelle sendet 1,2 Sekunden lang nichts, wird das erste Backup daneben geöffnet; wer zuerst ein Bild hat, läuft. Nur wenn beim Anbieter dafür eine Verbindung frei ist.“ |
| **Quelle wechseln, wenn das Bild steht** | Schalter, an. „Steht bei einem laufenden Kanal etwa eine halbe Minute lang das Bild oder fehlt der Ton, wird die nächste Quelle daneben geöffnet. Sie übernimmt nur, wenn sich ihr Bild bewegt und sie Ton hat. Nur wenn beim Anbieter dafür eine Verbindung frei ist. Dasselbe gilt für eine Quelle, die dauernd beschädigte Daten liefert (in 10 von 60 Sekunden): Die nächste übernimmt nur, wenn ihre Daten deutlich sauberer sind.“ |
| **Startpuffer** | **Automatisch** (Vorgabe), **Aus** oder **2**, **3**, **5** oder **8 Sekunden**. „Ein neuer Zuschauer eines laufenden Kanals bekommt so viele Sekunden auf einmal. Ein Player, der vor dem Abspielen erst seinen Puffer füllt, zeigt das Bild dadurch sofort und behält diese Reserve. Der Zuschauer bleibt etwa so weit hinter dem Live-Bild. Automatisch: 3 Sekunden, 5 für Player auf FFmpeg-Basis, keine für VLC. Aus: Ein Zuschauer startet beim neuesten Keyframe. Ein Kanal kann in seinen erweiterten Optionen einen eigenen Wert haben. Aktualisiere dafür deine Stream-Server.“ Mehr in Kapitel [Live-Streams](./live-streams.md), Abschnitt 5.6. |
| **Live-Bilder** | Schalter, an. „Zeigt in der Liste der Live-Streams und im Kanal-Editor ein kleines Standbild jedes laufenden Kanals, etwa alle 45 Sekunden neu, auf einem Server mit vielen Kanälen seltener. Es entsteht aus dem, was der Server ohnehin gerade abspielt: Dafür wird keine Provider-Verbindung geöffnet und kein Kanal gestartet. Erwachsenenkanäle und Kanäle mit der Auslieferung ‚Direkter Stream‘ haben keins.“ Mehr dazu in Kapitel [Live-Streams](./live-streams.md), Abschnitt 3. |
| **Auslieferungstempo von Filmen und Folgen** | **So schnell, wie der Player liest** (die Vorgabe auf jedem Panel), **3 × Bitrate**, **5 × Bitrate** oder **8 × Bitrate**. „Verhindert, dass ein Programm, das ganze Dateien herunterlädt, die Netzwerkleitung deiner Server füllt, und macht das Kopieren der Bibliothek langsam. Mit einem Vielfachen startet ein Film weiterhin sofort, und ein Sprung ist so schnell wie bisher: Seine ersten drei Minuten gehen so schnell raus, wie der Player liest, danach wird er mit diesem Vielfachen seiner eigenen Bitrate gesendet, pro Zuschauer. Gebremst werden nur Dateien, die in deine Bibliothek importiert wurden, weil das Panel ihre Bitrate gemessen hat; Titel, die von einem Provider durchgereicht werden, nicht. Nie gebremst werden: Vorschauen im Panel, Restream-Lines und Kopien zwischen deinen eigenen Servern.“ Mehr in Kapitel [Bibliothek](./bibliothek.md), Abschnitt 4.2. |

**Speichern** fragt „Zuschauerverteilung ändern?“: „Neue Zuschauer
folgen sofort der neuen Einstellung; laufende Zuschauer werden nicht
verschoben.“ Hast du nur **Live-Bilder**, den **Startpuffer** oder das
**Auslieferungstempo von Filmen und Folgen** geändert, kommt keine Frage; der
Startpuffer gilt ab dem nächsten Zuschauer. Ein neuer Wert für **Zuschauer
ohne das Panel** oder für das Auslieferungstempo erreicht die Load Balancer
innerhalb einer Sekunde; das Tempo gilt auch für Filme, die in diesem Moment
gesendet werden. Standardserver gibt es nicht: Jeder Live-Kanal nennt seine eigenen
(Kapitel [Live-Streams](./live-streams.md), Abschnitt 5.7).

### 6.2 Ausgabeformate

„Was Player bekommen. Apps wählen .ts oder .m3u8 selbst (in ihren Einstellungen
oder der Playlist); hier legst du fest, was jede davon erhält.“

| Feld | Vorgabe | Auswahl |
|---|---|---|
| **Apps, die .ts anfordern, bekommen** | MPEG-TS | **MPEG-TS-Stream** oder **HLS (wie unten eingestellt)**. „Wechsle nur zu HLS, wenn ein Player damit Probleme hat.“ |

### 6.3 Wiedergabe-Zertifikat

Damit Zuschauer die Stream-Server per HTTPS unter einem eigenen Namen
erreichen, holt das Panel ein Zertifikat bei Let's Encrypt und schickt es an
jeden Server.

| Feld | Wirkung |
|---|---|
| **Wiedergabe-Domain** | Die Namen, unter denen Zuschauer die Stream-Server erreichen, durch Leerzeichen getrennt, z. B. `play.example.com`. Keine Platzhalter (`*.`) und keine IP-Adressen. Leer: kein Zertifikat. |
| **Zertifizierungsstelle** | **Let's Encrypt** oder **Let's Encrypt Staging (Testzertifikate, nicht vertrauenswürdig)**. Steht dort **Auf dem Server festgelegt (ENGINE_ACME_DIRECTORY)**, ist sie in der Konfiguration des Panels fest eingestellt. |

**Speichern** fragt „Wiedergabe-Zertifikat ändern?“; das Panel fragt das Zertifikat
sofort an. Der Stand: **Gültig** (mit „Läuft ab {when}“), **Erneuerung
fehlgeschlagen** (mit „Letzter Versuch {when}: {error}“), **Wartet auf einen
Server** (kein Stream-Server verbunden) oder **Aus**.

Damit es klappt:

1. Lege bei deinem DNS-Anbieter für jeden Namen A-Einträge auf deine
   Stream-Server an, z. B. `play.example.com` auf `203.0.113.10` und
   `203.0.113.11`.
2. Port **80** jedes Servers muss vom Panel und aus dem Internet erreichbar
   sein: Die Zertifizierungsstelle prüft den Namen über Port 80, und das Panel
   prüft vorher selbst, dass jeder verbundene Server die Antwort zeigt.
3. Steht ein Server hinter NAT oder einem Proxy, gib ihm eine eigene
   **Wiedergabe-Adresse** mit seinem Namen oder seiner IP-Adresse.

Das Panel erneuert das Zertifikat 30 Tage vor dem Ablauf. Schlägt das fehl,
wenn noch 21 Tage oder weniger übrig sind, meldet es einmal am Tag „Das
Wiedergabe-Zertifikat für {domain} konnte nicht erneuert werden …“ an deine
Benachrichtigungen; das Dashboard zeigt die Restlaufzeit unter 30 Tagen gelb
und unter 21 Tagen rot. Ein neu verbundener Server bekommt das Zertifikat sofort.

### 6.4 Stream-Zustand

Wann ein Kanal als instabil gilt. Beschrieben im Kapitel
[Vorfälle & Restream](./vorfaelle-und-restream.md), Abschnitt 4.

### 6.5 Titel-Abgleich

**Provider-Namen prüfen** (Vorgabe: jede Stunde): Wie oft das Panel die Namen der
Kanäle beim Provider abruft, um Umbenennungen zu übernehmen. **Aus** oder alle 1,
3, 6, 12 oder 24 Stunden. „Abgerufen werden nur Provider mit Kanälen, bei denen
der Titel-Abgleich aktiv ist.“ Kapitel [Live-Streams](./live-streams.md).

### 6.6 Status-Videos

„Was ein Player statt eines Fehlers zeigt: ein kurzes Video, das dem Zuschauer
sagt, was los ist. Ausgeschaltet: der Fehler wie bisher.“

Es gibt je ein Video für **Abo abgelaufen**, **Line gesperrt**, **Zu viele
Geräte**, **Hier nicht erlaubt**, **Kanal offline** und **Wartung**. Jedes lässt
sich einzeln ein- und ausschalten. **Vorschau** spielt es ab, **Hochladen** ersetzt es
durch ein eigenes, **Standard** stellt das mitgelieferte wieder her.

**Kanal offline** läuft, wenn seit 20 Sekunden keine Quelle eines Kanals
funktioniert oder kein Stream-Server den Zuschauer aufnehmen kann. Während einer
angekündigten Wartung der Live-Kanäle oder Stream-Server läuft stattdessen
**Wartung**. Kanäle, die funktionieren, laufen wie immer. Von Zeit zu Zeit und
sobald der Kanal wieder da ist, endet das Video und der Player verbindet sich neu. Restream-Lines bekommen
den Fehler, damit der Server dahinter auf seine Ersatzquelle wechseln kann.

Eigene Videos: MPEG-TS (.ts) mit H.264 und AAC, am besten 10–30 Sekunden, bis 30
MB. Die Standard-Videos sprechen Englisch, Deutsch und Türkisch.

### 6.7 Erreichbarkeit beobachten

„Merkt, wenn Zuschauer eines Netzes nicht mehr bei einem Stream-Server ankommen,
während andere es noch tun.“ Die Befunde stehen unter **Überwachung ›
Erreichbarkeit** (Kapitel [Server](./server.md), Abschnitt 11).

| Feld | Standard | Bedeutung |
|---|---|---|
| **Erreichbarkeit der Server beobachten** | an | Aus: Ankünfte werden weiter gezählt, aber es gibt keine Befunde und keine Meldungen. |
| **Einbruch: beobachtet ab** | 20 | Zuschauer, die ein Land oder Netz auf dem Server sonst hat, bevor ein Einbruch bei denen zählt, die gerade schauen. |
| **Einbruch** | 90 % | Wie weit die letzten 5 Minuten unter dem üblichen Wert liegen müssen, während die übrigen Zuschauer des Servers bleiben. |
| **Ankünfte: bewertet ab** | 10 | Lines eines Netzes, die in zehn Minuten zum Server geschickt wurden, bevor es bewertet wird. |
| **Ankünfte: fehlend** | 50 % | Anteil dieser Lines, der nicht ankam. |
| **Ankünfte: fehlende Lines** | 5 | Mindestens so viele Lines müssen fehlen. |

Kleinere Zahlen finden kleinere Netze, und mit ihnen mehr Zufall.

---

## 7. Playlist & API

### 7.1 Nachrichten an Kunden

„Wird von IPTV-Apps angezeigt (Kontoinfo / Nachricht), als Banner im Web-Player
und je Text einmal auf dem Bildschirm von Set-Top-Boxen.“

| Feld | Vorgabe | Bedeutung |
|---|---|---|
| **Nachricht an alle Lines** | leer | Z. B. Wartung oder neue Kanäle, bis zu 500 Zeichen. Leer = keine Nachricht. |
| **Ablaufhinweis** | 7 Tage | So viele Tage vor dem Ablauf sehen Lines einen Hinweis. 0 = aus. |
| **Reseller per E-Mail über ablaufende Lines informieren** | an | „Täglich um 09:00 bekommt jeder Reseller die Liste seiner Lines im Hinweiszeitraum (benötigt SMTP).“ War das Panel da aus, später am selben Tag, bis 20:00 |

Eine Set-Top-Box zeigt die **Nachricht an alle Lines** und den Ablaufhinweis je
einmal, den Ablaufhinweis in der Sprache der Line. Erst ein geänderter Text oder
ein neues Ablaufdatum erscheint wieder. Eine Nachricht nur an bestimmte Boxen:
Kapitel [Lines](./lines.md), „Nachricht an die Box“.

**Reseller-Erinnerungen jetzt senden** schickt diese E-Mails sofort, auch wenn der
Schalter aus ist.

### 7.2 Playlist- & API-Sicherheit

„Limits für M3U-Downloads, die Xtream-Codes-API und Stream-Links.“

| Feld | Vorgabe | Bedeutung |
|---|---|---|
| **M3U-Download erlauben (/playlist/… und get.php)** | an | Aus: Lines melden sich nur über die Xtream-Codes-API an. „Komplette M3U-Dateien lassen sich am einfachsten teilen und weiterverkaufen.“ |
| **Filme und Serien in der M3U-Playlist** | an | Die Playlist enthält nach den Kanälen und VOD-Streams auch die Filme der Bibliothek und jede Folge ihrer Serien, jeweils unter ihrer Kategorie. Aus: nur Kanäle und VOD-Streams; die Xtream-Codes-API listet die Bibliothek in jedem Fall. |
| **Radiosender den Apps als Radio melden** | aus | Die Player-API gibt Kanälen, die als **Radiosender** markiert sind, den Typ `radio_streams` statt `live`. Apps mit einem Radio-Bereich zeigen sie dort; Apps ohne einen führen sie dann nicht mehr auf. |
| **Stream-Links in Playlists** | **Verschlüsselt (empfohlen)** | siehe unten |
| **Format der Playlist-Links** | **Neues Format (Standard)** | Wie die ausgegebenen Links aussehen. „Der Server beantwortet beide Formate, egal was du wählst.“ |
| **M3U-Downloads** | 30 pro Line / Stunde | Gilt auch für EPG-Downloads. 0 = aus. |
| **Player-API-Anfragen** | 300 pro IP / Minute | 0 = aus. |

Die drei Arten von **Stream-Links in Playlists**:

| Auswahl | So sieht ein Link aus | Wofür |
|---|---|---|
| **Verschlüsselt (empfohlen)** | `/play/<token>/m3u8` | Kein Benutzername oder Passwort im Link, nicht erratbar. Wird ungültig, wenn sich das Line-Passwort ändert. |
| **Legacy (Benutzername/Passwort im Link)** | `/live/<user>/<password>/<id>.m3u8` | Für jeden lesbar, der die Playlist sieht. Nur für alte Player. |
| **Verschlüsselt, ablaufend** | `/play/<token>/m3u8` | Wie die verschlüsselten Links, sie lassen sich aber nur für die **Gültigkeit der Playlist-Links** öffnen (Kapitel [Sicherheit](./sicherheit.md)). Danach muss der Player die Playlist neu laden. Ausnahme: Die Kanäle in den Listen von Receivern (**Weitere Geräte**, Enigma2) behalten Links, die weder ablaufen noch an eine Verbindung gebunden sind, weil ein Receiver seine Liste nur einmal lädt. |

Bei **Format der Playlist-Links** wählst du **Neues Format (Standard)**
(`/playlist/<user>/<password>/m3u_plus`) oder **Legacy (get.php)**
(`/get.php?username=…`). Das zweite nur für Player, die das neue Format nicht
öffnen können.

#### Adressen älterer Panels

„Receiver, Enigma2-Plugins und alte Apps, die an einem anderen Panel eingerichtet
wurden, fragen weiter unter diesen Adressen an. Schalte nur ein, was noch benutzt
wird: Jede ist eine weitere Adresse, die Benutzername und Passwort einer Line
annimmt.“

| Schalter | Vorgabe | Bedeutung |
|---|---|---|
| **/panel_api.php** | aus | „Line, Server und der ganze Katalog in einer Antwort, für alte Apps. Jede Anfrage zählt als Playlist-Download.“ Das Limit ist **M3U-Downloads**. |
| **/enigma2.php** | aus | „Kanal- und Filmlisten für Enigma2-Plugins. Antwortet nur, solange der M3U-Download erlaubt ist.“ |
| **/epg/&lt;user&gt;/&lt;password&gt;** | aus | „Der EPG (xmltv.php) mit den Zugangsdaten in der Adresse; mit /gz am Ende als gepackte Datei.“ |
| **/player_api/&lt;user&gt;/&lt;password&gt;/&lt;action&gt;** | aus | „Die Player-API (player_api.php) mit den Zugangsdaten in der Adresse.“ |

Alle vier sind nach der Installation und nach dem Update aus: Ein Panel, das nie
Kunden eines anderen Panels hatte, braucht keine davon. Unter jedem Schalter
siehst du, wie oft die Adresse angefragt wurde, zum Beispiel „12 Anfragen in den
letzten 30 Tagen“ oder „Keine Anfragen in den letzten 30 Tagen“. „Gezählt werden
Anfragen von Lines, die sich angemeldet haben, auch solange eine Adresse
ausgeschaltet ist.“ So siehst du nach einem Umzug in wenigen Tagen, welche deine
Kunden noch brauchen, und später, welche du wieder ausschalten kannst.

Eine Anfrage über eine dieser Adressen wird behandelt wie eine über die Adresse,
für die sie steht: Es gelten dieselbe Anmeldung, dieselben Sperren, Limits,
Regeln für Erwachseneninhalte und Einschränkungen der Line. Solange eine Adresse
aus ist, antwortet sie jedem mit „Diese Adresse ist auf diesem Server
ausgeschaltet.“, und ein Receiver, der dort mit einem alten Passwort weiter
anfragt, sperrt keine Line und lässt keine Adresse sperren.

`epg` und `player_api` lassen sich nicht als neuer Zugangscode wählen. Ein Panel,
dessen Zugangscode schon einer davon ist, behält ihn, und er öffnet weiter das
Panel; die gleichnamige Adresse lässt sich auf diesem Panel dann nicht nutzen.

### 7.3 Zugangstext

„Was Zugang kopieren an einer Line zum Weitergeben an den Kunden liefert, ein
Text je Sprache der Line. Reseller können eigene schreiben. Das Panel verschickt
nichts.“

| Feld | Bedeutung |
|---|---|
| **Sprache** | Die Sprache, für die du den Text schreibst. „Eine Line bekommt den Text ihrer eigenen Sprache.“ Eine Sprache ohne eigenen Text nutzt den eingebauten Text. |
| **Text** | Reiner Text, bis zu 2000 Zeichen, mit den Platzhaltern unten. |
| **App-Links** | Bis zu 500 Zeichen. „Wofür {apps} in jedem Text steht, auch in den eigenen der Reseller.“ |
| **Vorschau** | Der Text, „Ausgefüllt für eine Line, die es nicht gibt.“ Sie folgt dem, was du tippst. |

| Platzhalter | Steht für |
|---|---|
| `{server}` | Die Adresse, mit der sich der Kunde verbindet (bei Lines eines Resellers dessen DNS). |
| `{username}`, `{password}` | Der Login der Line. Leer bei MAG-Lines. |
| `{m3u}` | Der M3U-Plus-Link. Leer bei MAG-Lines und solange Playlists aus sind. |
| `{portal}` | Die Portal-Adresse einer MAG-Line. Leer bei anderen Lines. |
| `{expiry}` | Der Tag, an dem die Line endet. Leer bei einer Line, die nie abläuft. |
| `{package}` | Der Name des Pakets der Line. |
| `{apps}` | Die **App-Links**. |

Eine Zeile des Textes, deren Platzhalter für eine Line alle leer sind, wird
weggelassen; so passt ein Text für Lines mit Login und für MAG-Lines.
**Eingebauten Text verwenden** leert das Feld; **Speichern** stellt dann für
diese Sprache den eingebauten Text wieder her.

Den Text nutzen **Zugang kopieren** und **Teilen** im Dialog **Zugriff** einer
Line (Kapitel [Lines](./lines.md), Abschnitt 4). Ein Reseller schreibt seinen
eigenen unter **Mein Konto › Zugangstext**; ohne eigenen nutzen seine Lines
deinen.

---

## 8. E-Mail

Der Bereich hat drei Teile: **Ausgehende E-Mails**, **E-Mail-Vorlagen** und
**Eingehende E-Mails**. Die eingehenden E-Mails (das Ticket-Postfach) beschreibt
das Kapitel [Tickets & Problemmeldungen](./tickets-und-meldungen.md).

### 8.1 Ausgehende E-Mails

Den E-Mail-Versand richtet nur der Inhaber ein. „Der Mailserver, über den das
Panel alle E-Mails verschickt.“ Ohne ihn gibt es keine Bestätigungs- und
Passwort-Mails, keine Reseller-Erinnerungen und keine Benachrichtigungen per
E-Mail.

| Feld | Bedeutung |
|---|---|
| **Anbieter** | **Eigener SMTP-Server**, Resend, Mailgun, Brevo oder Amazon SES |
| **SMTP-Server**, **Port** | Adresse und Port deines Mailservers (Vorgabe 587) |
| **Verschlüsselung** | **STARTTLS (Port 587, empfohlen)**, **SSL/TLS (Port 465)** oder **Keine (nur lokale Testserver)** |
| **Benutzername**, **Passwort / API-Key** | Zugang zum Mailserver. Ein gespeichertes Passwort bleibt, wenn du das Feld leer lässt. |
| **Absender** | Die Adresse, von der die E-Mails kommen |

Bei Resend gibt es statt der SMTP-Felder nur einen **API-Key**. **Speichern**
übernimmt die Einstellungen.

Mit **Test-E-Mail** prüfst du sie: Adresse unter **Senden an** eintragen, **Test-E-Mail
senden**. Das geht auch vor dem Speichern. Darunter steht, wofür das Panel die
E-Mails verwendet.

**Nicht gesendete E-Mails** listet die letzten 30 Tage (höchstens 500): **Wann**,
**Empfänger**, **E-Mail** und **Grund**, die Antwort des Mailservers. Das Panel
sendet sie nicht noch einmal; **Liste leeren** leert die Liste. Die eines
Newsletters stehen beim Newsletter.

### 8.2 E-Mail-Vorlagen

„Die E-Mails, die deine Kunden erhalten – Text pro Sprache ändern, mit
Platzhaltern, in deinem Logo und deiner Farbe.“

| Vorlage | Wann |
|---|---|
| **E-Mail-Adresse bestätigen** | nach der Registrierung im Kundenbereich |
| **Passwort zurücksetzen** | ein Kunde hat sein Passwort vergessen |
| **Einladung** | du hast im Panel ein Kundenkonto angelegt |
| **Zugangsdaten nach der Zahlung** | eine Bestellung im Shop ist bezahlt |
| **Line läuft bald ab** | Erinnerung vor dem Ablauf |
| **Nicht abgeschlossene Bestellung** | ein Kunde hat den Kauf abgebrochen |
| **Prämie erhalten** | ein geworbener Kunde hat zum ersten Mal bestellt |

Jede Karte zeigt **Standard** oder **Geändert: {langs}**. **Bearbeiten** öffnet
den Editor:

1. **Sprache** wählen.
2. **Betreff**, **Text** und **Button-Beschriftung** ändern. „Eine Leerzeile
   beginnt einen Absatz; Links werden anklickbar; {{link}} allein in einem Absatz
   wird zum Button.“
3. Platzhalter wie den Namen des Kunden fügst du per Klick ein.
4. Die **Vorschau (Beispielwerte)** zeigt die E-Mail auf Desktop und Handy.
5. **Test an mich** schickt sie dir, **Speichern** übernimmt sie, **Zurück zum
   Standard** verwirft deine Fassung. Wählst du vor dem Speichern eine andere
   Sprache oder schließt den Editor, fragt das Panel „Ohne Speichern verlassen?“.

Logo und Farbe der E-Mails kommen aus der Karte **Eigenes Portal für MAG und Smart
STB** im Bereich **Set-Top-Boxen** (Abschnitt 10.1), nicht aus dem Logo im
Bereich **Allgemein**.

---

## 9. Benachrichtigungen

„Erhalte Probleme und Ereignisse per Telegram, E-Mail oder Webhook. Probleme
werden gemeldet, sobald sie andauern (CPU 5 Min., offline 2 Min.), und erneut,
wenn sie behoben sind.“

### 9.1 Einen Kanal hinzufügen

**Kanal hinzufügen**, dann den **Typ** wählen:

| Typ | Felder |
|---|---|
| **Telegram** | **Bot-Token**: „Erstelle in Telegram einen Bot mit @BotFather und füge sein Token ein.“ **Chat-ID**: deine Benutzer-, Gruppen- oder Kanal-ID. „Schick dem Bot zuerst eine Nachricht.“ |
| **E-Mail** | **Empfänger**. Braucht den E-Mail-Versand (Abschnitt 8.1). |
| **Webhook** | **URL**: „Erhält für jedes Ereignis einen JSON-POST.“ **Signatur-Secret (optional)**: signiert den Body im Header `X-IPTVOS-Signature: sha256=<HMAC>`. |

Dazu ein **Name** und die **Ereignisse**, die der Kanal bekommt:

| Ereignis | Wann |
|---|---|
| **Serverprobleme** | Offline, CPU, Arbeitsspeicher, Festplatte, Stream-Server, EPG, Provider, und wenn es behoben ist (Vorgabe an) |
| **Kanalausfälle** | Ein Kanal schaltet auf eine Backup-Quelle um, oder alle Quellen sind ausgefallen (Vorgabe an) |
| **Zahlungen** | Zahlung erhalten; bezahlte Bestellungen, die nicht ausgeliefert werden konnten |
| **Support-Tickets** | Ein Reseller hat ein Ticket eröffnet oder geantwortet. |
| **Neue Anfragen** | Ein Reseller oder Kunde hat einen Film oder eine Serie angefragt. |
| **Problemmeldungen** | Jemand hat ein Problem mit einem Kanal oder Titel gemeldet. |
| **Sicherheit** | Eine IP wurde nach fehlgeschlagenen Logins gesperrt. Auch Account-Sharing und verdächtige MAG-Boxen kommen hierüber. |
| **Ablaufende Lines** | Täglich um 09:00: Lines, die innerhalb von 3 Tagen ablaufen; war das Panel da aus, später am selben Tag, bis 20:00 |

Jede Zeile zeigt, wie viele Ereignisse der Kanal bekommt und wann er die letzte
Nachricht geschickt hat. **Test senden** schickt eine Probe. Beim Bearbeiten
schaltest du einen Kanal mit **An** aus und wieder ein.

### 9.2 Kanalbericht

„Probleme einzelner Kanäle (eingefroren, Schleife, Ersatzquelle, ausgefallen)
werden gesammelt und als ein Bericht gesendet – eine Nachricht und ein Vorfall –
statt einer Nachricht pro Kanal. Serverprobleme und Massenausfälle werden
weiterhin sofort gesendet.“

- **Bericht alle** 15, 30 (Vorgabe), 60 oder 120 Minuten, oder **Aus**.
- **Probleme, bis ein Kanal aufgeführt wird** (Vorgabe 5): Ein Kanal kommt in den
  Bericht, wenn er in der letzten Stunde so viele Probleme hatte. Ein
  ausgefallener Kanal steht immer darin. Diese Zahl speicherst du mit dem Button
  der Karte.

### Beispiel: Telegram für Serverprobleme

1. In Telegram mit @BotFather einen Bot anlegen, das Token kopieren, dem Bot eine
   Nachricht schicken.
2. **Kanal hinzufügen**, **Typ** **Telegram**, **Name** „Handy“, **Bot-Token** und
   **Chat-ID** eintragen.
3. Unter **Ereignisse** **Serverprobleme**, **Kanalausfälle** und **Sicherheit**
   ankreuzen, **Erstellen**.
4. **Test senden**. Kommt die Nachricht an, ist der Kanal fertig.

---

## 10. Set-Top-Boxen

### 10.1 Eigenes Portal für MAG und Smart STB

„Live-TV mit Guide und Catch-up, Filme und Serien mit Weiterschauen – für die
Fernbedienung gemacht und mit deinem Namen gebrandet.“

Oben steht die **Portal-URL** zum Kopieren. „Trage diese Adresse als "Portal 1"
auf der Box ein (Einstellungen › Server › Portale) oder in Smart STB.“ Ist
**Eigene Portal-URL pro Line** an (10.2), steht hier die **Gemeinsame
Portal-URL**; die Adresse für eine Box findest du dann an ihrer Line (Kapitel
[Lines](./lines.md)).

| Feld | Bedeutung |
|---|---|
| **Name** | Name im Portal, bis zu 60 Zeichen |
| **Akzentfarbe** | Vorgabe `#3b82f6` |
| **Portal-Host** | „Host in MAG-Portal-URLs statt der Panel-Adresse, z. B. mag.example.com. Leer = die Panel-Adresse.“ |
| **Logo-URL** | `http(s)://…` oder ein Pfad, der mit `/` beginnt |
| **Eigenes Design (CSS)** | eigenes CSS für das Portal |

Logo und Farbe nutzen auch die E-Mail-Vorlagen und der Newsletter.

#### Suche, Einstellungen und Tonspuren im Portal

Die Startseite des Portals hat neben Live-TV, Filmen, Serien und Favoriten
**Suche** und **Einstellungen**.

- **Suche** findet Kanäle, Filme und Serien nach dem Namen. Der Zuschauer tippt
  auf einer Tastatur auf dem Bildschirm (die Ziffern der Fernbedienung tippen
  auch, die rote Taste löscht); ab zwei Zeichen kommen die Ergebnisse beim
  Tippen, bis zu 8 je Art. Erwachseneninhalte erscheinen nur bei Lines, die sie
  ohne PIN sehen, Titel unter der Alterssperre der Line, sobald ihre PIN
  eingegeben ist.
- **Einstellungen** gehören zur Box und liegen auf deinem Panel, sie sind also
  nach einem Neustart noch da: **Sprache**, **Bevorzugte Tonsprache**,
  **Bevorzugte Untertitel**, **Kanalliste** (**Normal** oder **Groß**), **Uhr**
  (**24 Stunden** oder **12 Stunden**), **Zeitzone** (**Der Box** oder **Des
  Anbieters**, das ist die deines Panels), **Bild** (**Einpassen**, **Zoom**,
  **Optimal**, **Strecken**) und, bei Lines mit PIN-geschützten
  Erwachseneninhalten oder einer Alterssperre, **PIN für gesperrte Inhalte** zum
  Ändern. Eine erste PIN
  setzt du im Panel, nicht an der Box.
- Während etwas läuft, öffnet die blaue Taste **Ton, Untertitel, Bild**: die
  Tonspur und die Untertitel unter denen, die der Stream hat, und das Bild.
- Ein Film, den es in mehreren Sprachen gibt, hat eine Zeile **Sprache** auf
  seiner Seite und als erste Zeile hinter der blauen Taste. Änderst du sie,
  während der Film läuft, geht er in der anderen Sprache an derselben Stelle
  weiter. Serien haben diese Zeile noch nicht.

Die Wahl von Ton und Untertiteln und **Bild** nutzen den Player einer
MAG-kompatiblen Box; in einem Emulator oder Browser hängen sie davon ab, was er
anbietet.

#### Emulatoren und ältere Boxen

Emulatoren und Apps melden sich genauso an wie eine MAG-Box: mit der
**Portal-URL dieser Line** und der MAC der MAG-Line. Ein Passwort gibt es nicht.

- **Portal-URL:** die Adresse aus **Zugriff** an der MAG-Line,
  `http://<panel>/s/<schlüssel>/c/`. `…/s/<schlüssel>/stalker_portal/c/` geht
  auch. Die gemeinsame Adresse `http://<panel>/c/` (oder `…/stalker_portal/c/`)
  geht nur, solange **Eigene Portal-URL pro Line** (10.2) aus ist.
- **MAC:** die an der MAG-Line hinterlegte MAC-Adresse, z. B.
  `00:1A:79:12:34:56`.

Dieselbe URL bedient zwei Arten von Clients:

| Art | Clients | Was der Kunde sieht |
|---|---|---|
| HTML-Portal | MAG- und TVIP-Boxen, Stb Emulator for Windows, StbEmu (Android), Smart STB | Dein eigenes Portal (Name, Logo, Farbe aus 10.1) im Browser der Box oder des Emulators |
| Stalker-Protokoll | Formuler / MYTVOnline im Portal-Modus, TiviMate (Playlist „Stalker portal“), OTT Navigator, IPTV Smarters (Stalker-Login), StbEmu im Modus „internes Portal“ | Die eigene Oberfläche der App; sie hängt den API-Pfad selbst an die URL an |

In **Stb Emulator for Windows** legt der Kunde mit „+“ ein Portal an, trägt
Portal-URL und MAC ein und wählt ein MAG-Geräteprofil (z. B. MAG250). In
TiviMate legt er eine Playlist „Stalker portal“ mit URL und MAC an.

**Welche MAC das Portal nimmt.** Das HTML-Portal nimmt die MAC von der Box
selbst; meldet die Box oder der Emulator sie nicht, aus dem Cookie `mac`, das
Boxen und Emulatoren mitschicken; im Desktop-Browser aus `?mac=` in der Adresse
(`…/c/?mac=00:1A:79:XX:XX:XX`).

**Bindung.** Bei der ersten Anmeldung wird die Line an Seriennummer und
Hardware-ID der Box oder des Emulators gebunden (**Jede MAC an ihre erste Box
binden**, 10.2). Ein anderer Emulator mit derselben MAC wird danach abgelehnt.
Soll die Line auf eine neue Box oder einen neuen Emulator, klick im Dialog
**Zugriff** der Line unter **Geräte** auf **Lösen** (Kapitel
[Lines](./lines.md)). Ist **Nur echte Set-Top-Boxen** an, lehnt das HTML-Portal
Emulatoren und Browser ohne Seriennummer ab; Apps mit dem Stalker-Protokoll
betrifft das nicht.

**„Gerät nicht freigeschaltet“ mit `?` statt einer MAC.**
Das Portal hat keine MAC gefunden. Meist ist die URL falsch: Trag die
Portal-URL der Line (`…/s/<schlüssel>/c/`) dieses Panels ein. Stimmt die URL,
aktualisiere das Panel: Ältere Versionen fanden die MAC in manchen Emulatoren
nicht.

**„Gerät nicht freigeschaltet“ mit einer MAC.**
Keine MAG-Line hat diese MAC, oder die Line hat eine andere Portal-URL.
Vergleiche MAC und Portal-URL unter **Zugriff** an der Line.

**„Diese Portal-Adresse gilt nicht für Ihre Box.“**
Die Box nutzt das gemeinsame `…/c/`, während **Eigene Portal-URL pro Line** an
ist. Trag die Portal-URL der Line (`…/s/<schlüssel>/c/`) ein.

Vor der Anmeldung zeigt das Portal diese Meldungen in der **Standardsprache**
des Panels; auf Englisch heißen sie „Device not activated“ und „This portal
address is not valid for your box.“

### 10.2 Box-Sicherheit

„Wie sich MAG-Boxen anmelden und an ihre Line gebunden bleiben.“

| Schalter | Vorgabe | Bedeutung |
|---|---|---|
| **Nur echte Set-Top-Boxen** | aus | „Das Portal meldet nur Boxen an, die ihre Seriennummer und Hardware-ID übermitteln; Desktop-Browser werden abgewiesen.“ |
| **Jede MAC an ihre erste Box binden** | an | „Nach der ersten Anmeldung kann nur diese Box (Seriennummer und Hardware-ID) die MAC nutzen. Kopien auf anderen Boxen oder Emulatoren werden abgelehnt.“ |
| **Eigene Portal-URL pro Line** | an | „Jede MAG-Line bekommt eine geheime Portal-Adresse (…/s/&lt;Schlüssel&gt;/c/), ihre Boxen melden sich nur dort an: eine erratene oder kopierte MAC ist ohne die URL wertlos.“ |

Die Empfehlung des Panels für **Nur echte Set-Top-Boxen** lautet „An.“, die
Vorgabe ist aber aus. Schalte es ein, wenn deine Kunden nur echte Boxen nutzen.

---

## 11. Daten & Logs

Der Bereich hat zwei Karten: **Datenbank** und **Protokolle**.

### 11.1 Datenbank

„PostgreSQL {version}, läuft seit {since}“. Oben stehen drei Werte:

| Wert | Bedeutung |
|---|---|
| **Gesamtgröße** | Wie viel Platz die ganze Datenbank belegt. |
| **Verbindungen** | Offene Verbindungen und wie viele die Datenbank höchstens zulässt, z. B. `12 / 100`. |
| **Davon Protokolle** | Wie viel davon die Logs unten zusammen belegen. |

Darunter listet das Panel unter **Die größten Tabellen** die Tabellen, die am
meisten Platz brauchen, jeweils mit Balken, Größe und Anzahl der Einträge.

### 11.2 Protokolle

„Wie lange Logs und Verläufe aufbewahrt werden. Ältere Einträge werden alle 6
Stunden automatisch gelöscht.“

| Log | Vorgabe |
|---|---|
| **Audit-Log** | 90 Tage |
| **Erledigte Anfragen** | 180 Tage |
| **Geschlossene Problemmeldungen** | 90 Tage |
| **Wiedergabe-Verlauf der Lines** | 7 Tage, aus |
| **IP-Verlauf der Lines** | 30 Tage |
| **Abweisungen** | 30 Tage |
| **Ereignisse** | 14 Tage |
| **Statistiken (Server)** | 400 Tage |
| **Statistiken (Kanäle)** | 400 Tage |
| **Statistiken (Filme und Serien)** | 400 Tage |

Pro Zeile stehen Anzahl, Größe und der älteste Eintrag. Unter **Aufbewahren**
stellst du 0 bis 3650 Tage ein; „0 Tage = für immer behalten.“ Die drei
Statistik-Zeilen teilen sich einen Wert: Änderst du eine, ändern sich die anderen
mit. **Abweisungen** (Kapitel [Sicherheit](./sicherheit.md), Abschnitt 5.9) nimmt
1 bis 365 Tage, **Ereignisse** (Kapitel
[Ereignisse, Alarmschwellen, Logs](./ereignisse-und-logs.md)) 1 bis 90 Tage.

**Wiedergabe-Verlauf der Lines** hat einen Schalter, **Aufzeichnen**, und ist
zuerst aus. Ist er an, zeichnet das Panel auf, welchen Sender, Film oder welche
Folge jede Line sieht, wann es begann und wie lange. IP-Adressen stehen nicht
darin, ebenso keine Sender aus Kategorien für Erwachsene und keine Titel aus
Bibliotheken für Erwachsene oder mit so einer zugewiesenen Kategorie. Du stellst 1 bis 365 Tage ein. Du
findest ihn im Menü **Aktionen** der Line. Schaltest du ihn aus, kommt nichts
Neues dazu; was da ist, verschwindet nach den eingestellten Tagen oder sofort mit
**Dieses Log leeren**. Was deine Kunden sehen, sind personenbezogene Daten:
Zeichne es nur auf, wenn du es brauchst und darfst, und sage es ihnen.

- **Jetzt bereinigen** löscht sofort alles, was älter als eingestellt ist.
- **Dieses Log leeren** (nur Inhaber) löscht ein Log komplett.

---

## 12. Status

Der Zustand des Panels selbst, auf vier Karten. Die Werte werden alle 15
Sekunden neu geladen. Jede Karte, die etwas prüft, zeigt **OK** oder **Antwortet
nicht** (oder den Fehler, den sie bekommen hat).

| Karte | Zeigt |
|---|---|
| **Panel** | **Version**, **Läuft seit**, die Go-Version |
| **Hauptserver** | **CPU ({n} Kerne)**, **Arbeitsspeicher**, **Festplatte** (jeweils als Balken mit Prozent), **Last (1 Min.)**, **Läuft seit**. „Noch keine Werte für den Server.“, solange es keine gibt. |
| **Datenbank** | **Gesamtgröße**, **Verbindungen**, die PostgreSQL-Version, **Läuft seit**. „Tabellen und Protokolle →“ öffnet **Daten & Logs**. |
| **Cache (Redis)** | **Arbeitsspeicher**, **Schlüssel**, die Redis-Version, **Läuft seit** |

Die Balken werden ab 75 % orange und ab 90 % rot. Load Balancer stehen nicht auf
dieser Seite: „Load Balancer und ihre Werte:“ verlinkt auf **Server** (Kapitel
[Server](./server.md)).

---

## 13. Geänderte Einstellungen

„Alles, was von einem neuen Panel abweicht, mit dem Standardwert.“ Jede Zeile
zeigt den Namen der Einstellung, ihren Bereich (ein Klick öffnet ihn), den
aktuellen Wert und „Standard: …“. Der Menüeintrag zeigt, wie viele Einstellungen
geändert sind. Ist nichts geändert: „Alle Einstellungen haben ihren
Standardwert.“

- **Zurücksetzen** neben einer Einstellung trägt ihren Standard ein.
- **{n} auf Standard zurücksetzen** oben trägt für alle aufgeführten
  Einstellungen auf einmal den Standard ein.

„Zurücksetzen trägt den Standard ein; er gilt mit Speichern. Servername,
Sprache, Zeitzone, Release-Kanal und Zugangscodes werden nicht gemeinsam
zurückgesetzt.“ Diese Einstellungen haben hier auch keinen Button
**Zurücksetzen**; du änderst sie unter **Allgemein**.

---

## 14. Export / Import

### 14.1 Einstellungen exportieren

„Eine JSON-Datei mit den Einstellungen dieser Seite, zum Aufheben oder um ein
anderes Panel gleich einzurichten. Zugangscodes und Logo bleiben hier.
E-Mail-Konten, Benachrichtigungskanäle und Sicherheitslisten sind nicht
enthalten.“ Auch der Release-Kanal ist nicht enthalten. **Herunterladen**
speichert die Datei als `iptvos-settings-<datum>.json`.

### 14.2 Einstellungen importieren

„Eine exportierte Datei wählen: Du siehst, was sich ändern würde, und wählst,
was übernommen wird.“

1. **Datei wählen** klicken und eine exportierte Datei wählen.
2. Das Panel listet jede Einstellung, die die Datei ändern würde („{name} ändert
   {n} Einstellungen:“), jeweils mit dem aktuellen und dem neuen Wert.
   **Servername**, **Standardsprache** und **Zeitzone** sind anfangs nicht
   angehakt.
3. Nimm den Haken bei allem weg, was du nicht übernehmen willst.
4. **{n} übernehmen** klicken. Die Werte stehen jetzt im Formular, gespeichert
   sind sie noch nicht.
5. Unten in der Leiste „{n} Änderungen speichern“ klicken.

Eine Datei, die kein Export ist, lehnt das Panel ab: „Das ist keine IPTV OS
Einstellungsdatei.“ Weicht nichts ab, sagt es das: „{name}: alle Einstellungen
sind gleich wie hier.“

### Beispiel: ein zweites Panel wie „Muster TV“

1. Im Panel von „Muster TV“ **System › Export / Import**, **Herunterladen**.
2. Im neuen Panel derselbe Bereich, **Datei wählen**, die Datei wählen.
3. **Servername** nicht anhaken, **{n} übernehmen**, dann mit der Leiste
   speichern.
4. E-Mail, Benachrichtigungskanäle und Sicherheitslisten neu einrichten; sie
   stehen nicht in der Datei.

---

## 15. IPTV-OS-Konto

„Verknüpf dieses Panel mit deinem Konto auf iptv-os.com.“ Nur der Inhaber sieht
diesen Bereich (**Panel › IPTV-OS-Konto**, Adresse `/settings#account`).

Das Verknüpfen ist freiwillig: Das Panel funktioniert ohne Konto vollständig.
Der Modul-Store von IPTV OS braucht ein verknüpftes Panel. **Ein nicht
verknüpftes Panel sendet nichts an IPTV OS** – nicht beim Start, nicht einmal
am Tag, nicht beim Öffnen dieser Seite. Direkt nach der Installation zeigt das
Dashboard **Verknüpf dieses Panel mit deinem IPTV-OS-Konto** mit demselben
Knopf; **Ausblenden** (×) entfernt den Hinweis.

### 15.1 Verknüpfen

1. Klick **Mit deinem Konto verknüpfen**. Das Panel holt bei iptv-os.com einen
   Code und zeigt ihn unter **Code** (8 Buchstaben, z. B. `BCDF-GHJK`), 10 Minuten
   gültig.
2. Klick **iptv-os.com öffnen** und melde dich an. Wenn du die Website separat
   öffnest, geh zu [Dein Konto](https://iptv-os.com/marketplace/account) › **Deine Panels**
   › **Panel verknüpfen**, gib den Code ein und klick **Weiter**.
3. Vergleich den Code und die **Panel-ID** mit den Angaben in deinem Panel.
   Prüfe Version und Herkunftsadresse. Bestätige nur selbst gestartete Anfragen.
   Klick **Panel verknüpfen** oder **Ablehnen**. Bestätige vorher deine E-Mail-Adresse.
4. Diese Seite aktualisiert sich selbst und zeigt **Verknüpft**, das **Konto**,
   seit wann, die **Letzte Meldung** und die **Panel-ID**.

Dein Passwort gibst du nie im Panel ein. **Abbrechen** verwirft einen offenen
Code.

### 15.2 Was ein verknüpftes Panel sendet

Die Meldung enthält nur diese Felder; sie geht einmal am Tag und wenn du
**Jetzt melden** klickst, über https:

| Feld | Was es ist |
|---|---|
| **Panel-ID** | Eine zufällige ID, die für diese Installation erzeugt wurde |
| **Version** | Die installierte IPTV-OS-Version |
| **Module** | Die auf diesem Panel aktiven kostenpflichtigen Module |
| **Linien** | Wie viele Linien es gibt und wie viele davon aktiv sind |
| **Reseller** | Wie viele Reseller-Konten |
| **Stream-Server** | Wie viele aktive Stream-Server |
| **Zuschauer** | Wie viele Zuschauer gerade schauen |

Nie gesendet: Namen, E-Mail-Adressen, Benutzernamen oder Passwörter von Linien,
Kanäle, Inhalte, Zuschauerdaten oder die Adresse des Panels. Beim Verknüpfen
gehen außerdem der öffentliche Schlüssel des Panels und eine Signatur mit (sie
belegt, dass die Anfrage von diesem Panel kommt). IPTV OS sieht wie jede Website
die IP-Adresse, von der eine Anfrage kommt, und zeigt sie beim Bestätigen des
Codes. IPTV OS verbindet sich nie mit dem Panel. Die Karte **Was ein verknüpftes
Panel sendet** zeigt dasselbe.

### 15.3 Trennen

**Trennen** (mit Rückfrage) beendet die Verknüpfung hier und auf iptv-os.com:
Das Token des Panels wird widerrufen, das Panel sendet nichts mehr. Ist
iptv-os.com nicht erreichbar, wird das Panel hier trotzdem getrennt; trenn es
dann auch in deinem Konto (*Deine Panels › Trennen*).

Ein im Konto (oder von IPTV OS) getrenntes Panel merkt es bei seiner nächsten
Meldung und zeigt **Das Panel wurde im Konto getrennt**. Mit einem neuen Code
verknüpfst du es jederzeit wieder.

Die Verknüpfung bleibt bei ihrem Server: Das Panel bewahrt sie in seinem
Datenordner (`hq-link`) auf, außerhalb seiner Backups. Ein auf einem anderen
Server zurückgespieltes Backup ist nicht verknüpft; verknüpf es dort neu. Hat
sich der `SECRET_KEY` des Servers geändert, sagt die Seite, dass sich die
Verknüpfung nicht öffnen ließ: Verknüpf neu und trenn den alten Eintrag in
deinem Konto.

### 15.4 Kostenpflichtige Module

> Der [Marketplace](https://iptv-os.com/marketplace) zeigt die Module. Was du gerade testen oder kaufen kannst, zeigt die Store-Seite (Abschnitt 15.5); die folgenden Abschnitte beschreiben, wie das Panel damit umgeht.

Kostenpflichtige Module kaufst du auf iptv-os.com (*Module*), jedes für ein
verknüpftes Panel. Ein verknüpftes Panel fragt IPTV OS einmal am Tag – und wenn
du **Jetzt melden** klickst –, welche Module es nutzen darf, und bekommt ein von
IPTV OS signiertes Dokument nur für dieses Panel zurück. Das Panel behält das
letzte:

- Ein Modul läuft bis zu seinem bezahlten Ende, höchstens bis das Dokument
  abläuft, 14 Tage nach seiner Ausstellung.
- Konnte das Panel IPTV OS 7 Tage lang nicht erreichen, sagt es das.
- Nach 14 Tagen ohne neues Dokument stoppen alle Module, auch nachdem du das
  Panel getrennt hast; ein neues Dokument schaltet sie wieder ein.
- Ein auf ein anderes deiner Panels verschobenes Modul läuft dort ab dessen
  nächster Abfrage; dieses Panel behält es, bis sein letztes Dokument abläuft.

Das Dokument liegt bei der Verknüpfung (`hq-link`, außerhalb der Backups). Ein
nicht verknüpftes Panel fragt nichts.

### 15.5 Der IPTV-OS-Store

Die Store-Seite zeigt, was IPTV OS diesem Panel gerade anbietet.
Der Store hat einen eigenen
Menüeintrag, **Einstellungen › IPTV-OS-Store** (Adresse `/store`, nur der
Inhaber); die Karte des verknüpften Kontos hat ebenfalls einen Knopf
**IPTV-OS-Store**.

**Nicht verknüpft.** Die Seite erklärt nur den Store und zeigt **Mit deinem
Konto verknüpfen** (öffnet Abschnitt 15) und **Marketplace öffnen**. Sie
fragt IPTV OS nichts. Wartet eine Verknüpfung auf ihre Bestätigung, heißt der
Knopf **Verknüpfung fortsetzen**.

**Verknüpft.** Jeder Besuch fragt IPTV OS einmal, welche Module es diesem Panel
anbietet. Namen, Texte und Preise kommen von IPTV OS und werden so gezeigt; wer
welches Modul sieht, entscheidet IPTV OS. Drei Kacheln oben fassen es zusammen: **Laufen auf diesem
Panel** (und wie viele davon im Test), **Wartet auf ein Panel** und **Letzte
Prüfung mit IPTV OS** mit dem Datum, bis zu dem die Module bestätigt sind. Dann
hat die Seite drei Teile:

- **Auf diesem Panel** – die kostenpflichtigen Module dieses Panels, wie zuletzt
  von IPTV OS bestätigt (das signierte Dokument aus 15.4): das Modul, **Aktiv**
  mit „Bezahlt bis …“ oder **Test** mit „Kostenloser Test bis …“, und seine
  Zahlen (z. B. `apps: 5`). Ein für dieses Panel bestelltes, noch nicht bezahltes
  Modul zeigt **Zahlung ausstehend** mit **Auf iptv-os.com bezahlen**; ein
  bezahltes, das noch nicht im Dokument des Panels steht, zeigt **Aktualisieren
  nötig**.
- **Wartet auf ein Panel** – in deinem Konto gekaufte Module, die auf keinem
  Panel laufen. **Auf dieses Panel verschieben** (mit Rückfrage) lässt eines ab
  sofort hier laufen. Ein Modul von einem anderen Panel nimmst du in deinem Konto
  auf iptv-os.com weg.
- **Module für dieses Panel** – eine Karte je Modul mit seinen Texten, dem Preis
  pro Monat und pro Jahr und seinem Zustand. **N Tage kostenlos testen** (N: die
  Testdauer des Moduls, von IPTV OS festgelegt; nur wenn das Modul einen kostenlosen Test hat und er für dein Konto und dieses Panel
  noch offen ist) startet den Test nach einer Rückfrage sofort. **Auf iptv-os.com
  kaufen** öffnet in deinem Konto auf iptv-os.com die Kasse für dieses Modul und
  dieses Panel (melde dich dort an, falls nötig); das Modul läuft hier, sobald die
  Zahlung eingegangen ist und das Panel erneut geprüft hat. **Auf iptv-os.com
  verwalten** öffnet deine Module dort. Gibt es ein Modul in mehreren Plänen (z. B.
  Apps für 1, 5 oder 30 Apps), zeigt der gekaufte Plan **Aktiv** und die anderen
  **Anderer Plan läuft**; den Plan änderst du in deinem Konto. Ein laufendes IPTV OS EPG hat
  **Streams › EPG öffnen**; dort fügst du seine Länder hinzu (Kapitel [EPG und Logos](./epg-und-logos.md)).

**Aktualisieren** sendet die Meldung und holt sofort ein neues Dokument (wie
**Jetzt melden**). **Marketplace öffnen** öffnet die Vorschau des Marketplace.

**Wenn IPTV OS nicht erreichbar ist**, sagt die Seite das über den Modulen:

| Hinweis | Bedeutung |
|---|---|
| **IPTV OS nicht erreichbar: Module laufen bis …** | Das Panel hat IPTV OS gerade nicht erreicht. Die Module laufen bis zum gezeigten Datum weiter (Ende des letzten Dokuments); das Panel versucht es stündlich erneut. |
| **IPTV OS seit 7 Tagen nicht erreicht: Module enden am …** | Seit 7 Tagen kein neues Dokument. Prüf die Internetverbindung des Servers und klick auf **Aktualisieren**. |
| **Kostenpflichtige Module sind aus** | Seit 14 Tagen kein neues Dokument: Alle kostenpflichtigen Module wurden angehalten. Die nächste erfolgreiche Prüfung schaltet sie wieder ein. |

Hat IPTV OS gar nicht geantwortet, zeigt die Seite den Stand der letzten Prüfung
oder nur **Auf diesem Panel**.

| Meldung | Was tun |
|---|---|
| Der kostenlose Test dieses Moduls wurde mit diesem Konto bereits genutzt | Einen Test gibt es einmal je Konto, je Panel und je E-Mail-Adresse. Kauf das Modul stattdessen. |
| Bestätige zuerst die E-Mail-Adresse deines Kontos | Bestätige sie auf iptv-os.com und versuch es erneut. |
| Dieses Modul wurde kürzlich verschoben | Ein Modul kann alle 14 Tage einmal verschoben werden. |
| Dieses Modul läuft auf einem anderen Panel | Verschieb es in deinem Konto auf iptv-os.com. |
| Diese Panel-Version kann Module von IPTV OS noch nicht prüfen | Dem Panel fehlt der Schlüssel, um die Dokumente von IPTV OS zu prüfen; darauf läuft kein kostenpflichtiges Modul. Der Store zeigt trotzdem, was du kaufen kannst. |

---

## 16. Wer darf was?

| Aktion | Inhaber | Admin | Mitarbeiter | Betrachter |
|---|---|---|---|---|
| Einstellungen ansehen | ✓ | ✓ | Bereich **Einstellungen** | ✓ |
| Einstellungen ändern (Leiste) | ✓ | ✓ | Bereich **Einstellungen**, schreiben | – |
| Zugangscodes, Release-Kanal | ✓ | – | – | – |
| Mit einem IPTV-OS-Konto verknüpfen, trennen | ✓ | – | – | – |
| IPTV-OS-Store: ansehen, Test starten, Modul hierher verschieben | ✓ | – | – | – |
| Domains anlegen, ändern, löschen; Cloudflare DNS verbinden | ✓ | – | – | – |
| E-Mail-Versand einrichten | ✓ | – | – | – |
| E-Mail-Vorlagen | ✓ | ✓ | Bereich **Einstellungen**, schreiben | – |
| Benachrichtigungskanäle | ✓ | ✓ | – | – |
| Ein Log komplett leeren | ✓ | – | – | – |
| **Geänderte Einstellungen**: zurücksetzen; **Export / Import**: importieren | ✓ | ✓ | Bereich **Einstellungen**, schreiben | – |
| Bereich **Logos** | ✓ | ✓ | Bereich **Kanäle** | ✓ |
| Bereich **Transcoding** | ✓ | ✓ | Bereich **Kanäle** | ✓ |

Betrachter sehen die meisten Bereiche nur zum Lesen. **Integrationen**,
**Status**, **Daten & Logs** und die E-Mail-Vorlagen zeigen ihnen keine Daten. Reseller sehen die
Einstellungen nicht.

---

## 17. Häufige Fragen

**Ich habe etwas geändert, aber es wirkt nicht.**
Prüfe, ob unten noch „{n} Änderungen speichern“ steht. Erst mit der Leiste ist
die Änderung gespeichert. Einstellungen im Bereich **Streaming** gelten außerdem erst
für Zuschauer, die einen Kanal neu starten.

**Wie ändere ich die Adresse meines Panels?**
Die **Panel-URL** kommt aus der Serverkonfiguration. Weitere Domains legst du
unter **Domains** an; die Adresse selbst änderst du, indem du den Installer auf
dem Server mit `--domain` erneut ausführst.

**Telegram bekommt keine Nachrichten.**
Hast du dem Bot zuerst selbst eine Nachricht geschickt? Ohne die darf er dir nicht
schreiben. Prüfe die **Chat-ID** und klicke **Test senden**; die Zeile zeigt den
letzten Fehler.

**Meine Kunden bekommen keine E-Mails.**
Richte unter **E-Mail** den Versand ein und schick eine **Test-E-Mail**. Kommt sie
nicht an, prüfe Port und **Verschlüsselung**.

**Eine MAG-Box meldet sich nicht mehr an.**
Ist **Jede MAC an ihre erste Box binden** an, kann eine neue Box die MAC einer
alten nicht übernehmen. Gib dem Kunden die Portal-Adresse seiner Line und prüfe
die Box an der Line (Kapitel [Lines](./lines.md)).

**Ich finde eine Einstellung nicht.**
Tipp einen Teil ihres Namens oben rechts in „Einstellungen durchsuchen…“. Das
Panel öffnet den richtigen Bereich und hebt das Feld hervor.

**Wo stelle ich ein, dass das Panel mich nach einer Weile abmeldet?**
Unter **Sicherheit › Schutz**, Kapitel [Sicherheit](./sicherheit.md).
