---
description: "Einen Stream vom eigenen Encoder (OBS, Hardware-Encoder, FFmpeg) über SRT oder RTMP an IPTV OS senden und als Quelle eines Kanals nutzen."
---

# Eigener Encoder

Die Quelle eines Kanals muss keine Adresse sein, die die Stream-Server abrufen.
Mit **Eigener Encoder** sendest du den Stream selbst: aus OBS, von einem
Hardware-Encoder oder mit FFmpeg, über **SRT** oder **RTMP**, an einen deiner
Stream-Server. Der Kanal verhält sich danach wie jeder andere: Zuschauer,
Backup-Quellen, Catch-up, Transcoding und die übrigen Stream-Server arbeiten wie
gewohnt.

Du findest alles im Kanal-Editor: **Streams › Live-Streams**, einen Kanal
öffnen, Karte **Quellen**.

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **Eigener Encoder** | Die Art der Hauptquelle eines Kanals: Es wird nichts abgerufen, dein Encoder sendet. |
| **Adresse** | Wohin der Encoder sendet: der Stream-Server des Kanals und der Port für SRT oder RTMP. |
| **Stream-ID** / **Stream-Schlüssel** | Der Schlüssel des Kanals. Alle Kanäle eines Servers teilen sich einen Port; der Schlüssel unterscheidet sie. Bei SRT heißt er Stream-ID, bei RTMP Stream-Schlüssel. |
| **Passphrase** | Nur SRT: verschlüsselt den Stream unterwegs. |

Die Kurzform:

> **Der Encoder sendet an den Quellserver des Kanals, mit dem Schlüssel des Kanals.**

---

## 2. Einen Kanal einrichten

Das Beispiel: Ein Studio sendet „Muster Live“ mit OBS.

1. Öffne den Kanal (oder **Neuer Kanal**) und gehe zu **Quellen**.
2. Wähle in Zeile 1 unter **Art der Quelle** **Eigener Encoder (SRT)** oder
   **Eigener Encoder (RTMP)**. Die Zeile hat dann keine Adresse und keinen
   Provider.
3. Unter **Server** braucht der Kanal mindestens einen Stream-Server. Der
   Encoder sendet an den **Quellserver** des Kanals: den ersten Server der
   Liste.
4. **Speichern**. Unter den Quellen erscheint die Karte **Eigener Encoder** mit
   der **Adresse** (bei RTMP heißt sie **Server**).
5. Klicke auf **Schlüssel anzeigen**. Die Karte zeigt die **Stream-ID** (SRT)
   oder den **Stream-Schlüssel** (RTMP) und die **Ganze Adresse (FFmpeg)**,
   jeweils mit **Kopieren**.
6. Trage sie in deinen Encoder ein (Abschnitt 4) und starte die Übertragung.
   Das Kennzeichen wechselt von **Wartet auf den Encoder** zu **Empfängt**.

Welches von beiden?

| | SRT | RTMP |
|---|---|---|
| Transport | UDP, Port 8890 | TCP, Port 1935 |
| Verschlüsselung | Ja, mit **Stream verschlüsseln** | Nein: Der Schlüssel geht im Klartext über die Leitung |
| Verlorene Pakete | Werden innerhalb der **Latenz** nachgeliefert | Erledigt TCP |
| Bild und Ton | MPEG-TS, gelesen wie jede andere MPEG-TS-Quelle | H.264 oder HEVC mit AAC |

Nimm SRT, wenn der Encoder über das Internet sendet. RTMP ist für Encoder da,
die nichts anderes anbieten.

::: tip Eine Backup-Quelle für die Zeit ohne Encoder
Lege eine zweite Zeile mit einer Adresse an. Solange der Encoder nicht sendet,
spielt der Kanal diese Backup-Quelle, und er kehrt von selbst zum Encoder
zurück, sobald dieser wieder sendet. Ohne Backup-Quelle bekommen Zuschauer, was
sie bei jedem Kanal ohne Quelle bekommen: das Status-Video **Kanal offline**,
wenn es eingeschaltet ist.
:::

---

## 3. Die Karte „Eigener Encoder“

| Was du siehst | Bedeutung |
|---|---|
| **Empfängt** | Der Encoder sendet. Daneben: seit wann, von welcher Adresse, Bild- und Ton-Codec, Auflösung und Bitrate; bei SRT auch die Laufzeit hin und zurück und die unterwegs verlorenen Pakete. |
| **Wartet auf den Encoder** | Der Port ist offen, kein Encoder sendet mit dem Schlüssel dieses Kanals. |
| **Kein Server** | Der Kanal hat keinen Stream-Server. Wähle unter **Server** einen aus. |
| **Server nicht verbunden** | Der Quellserver des Kanals ist nicht mit dem Panel verbunden. |
| **Agent aktualisieren** | Der Agent des Servers ist zu alt für einen eigenen Encoder: **Server → Agent aktualisieren**. |
| **Port nicht offen** | Der Server kann den Port nicht öffnen; der Grund steht darunter. |
| **Schlüssel nicht lesbar** | Das Panel kann den gespeicherten Schlüssel nicht lesen, zum Beispiel nach einer Wiederherstellung mit einem anderen geheimen Schlüssel. **Neuer Schlüssel** erzeugt einen neuen. |

Die Karte zeigt **Empfängt** auch, wenn niemand den Kanal schaut. Der Server
liest dann nur so viel vom Stream, wie er dafür braucht; der Kanal selbst
startet mit dem ersten Zuschauer oder läuft ständig mit **Dauerhaft laufen
lassen** oder Catch-up.

Unter der Karte siehst du den **letzten abgelehnten Versuch** mit Zeit und
Adresse: für diesen Kanal (zum Beispiel ein zweiter Encoder oder eine falsche
Passphrase) und für den Server einen Versuch mit einem Schlüssel, den kein Kanal
hat (ein vertippter oder ein alter Schlüssel). Der Encoder selbst erfährt nie,
was falsch war.

### Neuer Schlüssel

**Neuer Schlüssel** erzeugt einen neuen Schlüssel (und eine neue Passphrase,
wenn der Stream verschlüsselt ist). Der alte gilt **sofort** nicht mehr: Ein
sendender Encoder wird getrennt und braucht den neuen Schlüssel.

### Encoder-Einstellungen

- **Stream verschlüsseln** (SRT): Das Panel erzeugt eine Passphrase. Der Encoder
  muss sie verwenden; AES mit 128 oder 256 Bit, je nach Einstellung des
  Encoders.
- **Latenz (ms)** (SRT): Wie lange der Server auf verlorene Pakete wartet. Leer
  sind es 120 ms. Ein höherer Wert im Encoder gilt. Erhöhe sie bei einer
  schlechten Verbindung, zum Beispiel auf das Vierfache der Laufzeit, die die
  Karte zeigt.
- **Erlaubte Adressen**: Nur diese IP-Adressen oder Netze dürfen senden, eine
  pro Zeile. Leer: jede Adresse, die den Schlüssel hat.

### Ein Encoder pro Kanal

Solange ein Encoder sendet, wird ein zweiter mit demselben Schlüssel abgelehnt;
der erste bleibt. Nach einem Verbindungsabbruch wird der Encoder sofort wieder
angenommen.

---

## 4. Einstellungen für den Encoder

In den Beispielen ist `live.example.com` der Stream-Server aus der Karte, `KEY`
die Stream-ID oder der Stream-Schlüssel und `PASSPHRASE` die Passphrase.

### OBS Studio

**Einstellungen › Stream**, Plattform **Benutzerdefiniert…**:

| | SRT | RTMP |
|---|---|---|
| **Server** | `srt://live.example.com:8890?streamid=KEY` und, wenn verschlüsselt, `&passphrase=PASSPHRASE` am Ende | `rtmp://live.example.com:1935/live` |
| **Streamschlüssel** | leer lassen | `KEY` |

Für SRT ist das die **Ganze Adresse (FFmpeg)** der Karte. **Einstellungen ›
Ausgabe**: Video-Encoder x264 oder ein Hardware-Encoder für H.264,
Qualitätsregulierung CBR, Keyframe-Intervall 2 s, Audio AAC.

### FFmpeg

SRT, mit Verschlüsselung:

```bash
ffmpeg -re -i input.mp4 -c:v libx264 -preset veryfast -b:v 4000k -g 50 \
  -c:a aac -b:a 128k -f mpegts \
  "srt://live.example.com:8890?streamid=KEY&passphrase=PASSPHRASE"
```

RTMP:

```bash
ffmpeg -re -i input.mp4 -c:v libx264 -preset veryfast -b:v 4000k -g 50 \
  -c:a aac -b:a 128k -f flv "rtmp://live.example.com:1935/live/KEY"
```

Für das erste braucht FFmpeg SRT-Unterstützung (`ffmpeg -protocols` nennt
`srt`). `-g 50` ist ein Keyframe alle zwei Sekunden bei 25 Bildern pro Sekunde.

### Hardware-Encoder

| Einstellung | Wert |
|---|---|
| Protokoll | SRT, Modus **Caller** |
| Adresse und Port | der Server und 8890 |
| Stream-ID | `KEY` |
| Verschlüsselung | AES-128 oder AES-256 mit der `PASSPHRASE`, oder aus |
| Latenz | 120 ms oder mehr |
| Nutzdaten | MPEG-TS |

Ein Encoder, der nur RTMP senden kann, bekommt
`rtmp://live.example.com:1935/live` als Adresse und `KEY` als Stream-Schlüssel.

---

## 5. Server und Ports

- Der Encoder sendet an **einen** Server: den Quellserver des Kanals, den
  ersten seiner Liste unter **Server** (**Zum Quellserver machen** setzt einen
  anderen dorthin). Die anderen Server des Kanals holen ihn von dort.
  **Mehrere Quellserver** wirkt bei einem solchen Kanal nicht.
- **Wird ein anderer Server zum Quellserver, ändert sich die Adresse.** Der
  Editor fragt vor dem Speichern nach, und **Seine Kanäle verschieben nach …**
  auf der Seite eines Servers zählt die Kanäle, deren Encoder umgestellt werden
  muss. Bis der Encoder an die neue Adresse sendet, spielt der Kanal seine
  Backup-Quellen.
- Die Ports sind **8890/udp** (SRT) und **1935/tcp** (RTMP). **IPTV OS öffnet
  sie nicht von selbst**, auf keinem Server: Du lässt Encoder dort herein, wo
  du sie haben willst. Auf dem Server, an den der Encoder sendet, mit `ufw`
  an:

  ```bash
  sudo iptvos firewall encoders on
  ```

  `sudo iptvos firewall encoders off` schließt sie wieder, und kein Update
  bringt eine Regel zurück, die du entfernt hast. Eine Firewall deines Hosters
  öffnest du dort. `sudo iptvos firewall status` zeigt, was `ufw` durchlässt.
  Solange die Karte **Wartet auf den Encoder** zeigt, nennt sie den Server,
  den Port und diesen Befehl.
- Ein Server lauscht nur auf einem Port, solange einer seiner Kanäle ihn
  braucht. Seine Seite zeigt die Ports unter **Eigene Encoder** und sagt, wenn
  sich einer nicht öffnen lässt.
- Die Adresse in der Karte ist der Name des Servers aus seiner Abspieladresse.
  Zeigt dieser Name auf einen Proxy oder ein CDN, gib dem Encoder stattdessen
  die eigene IP-Adresse des Servers.

---

## 6. Häufige Fragen

**Die Karte bleibt auf „Wartet auf den Encoder“.**
Sieh dir den letzten abgelehnten Versuch unter der Karte an. Gar kein Versuch:
Der Stream erreicht den Server nicht; prüfe Adresse, Port und Firewalls (SRT
ist UDP). Ein Versuch „mit einem Schlüssel, den kein Kanal hat“: Die Stream-ID
oder der Stream-Schlüssel im Encoder ist vertippt oder veraltet. „falsche oder
fehlende Passphrase“: die Passphrase im Encoder. „Adresse nicht erlaubt“: Die
Adresse des Encoders steht nicht unter **Erlaubte Adressen**.

**Nach mehreren falschen Versuchen wird der Encoder auch mit den richtigen Einstellungen abgelehnt.**
Nach vielen abgelehnten Versuchen in einer Minute bekommt eine Adresse für den
Rest dieser Minute keine Antwort. Korrigiere die Einstellung und warte eine
Minute.

**Können zwei Encoder denselben Kanal als Reserve senden?**
Nicht mit demselben Schlüssel zur selben Zeit. Lege für die Reserve einen
zweiten Kanal an oder gib dem Kanal eine Backup-Quelle.

**Das Bild ruckelt mit SRT.**
Die Karte zeigt die verlorenen und die nicht nachgelieferten Pakete. Erhöhe die
**Latenz**, im Panel oder im Encoder.

**Geht „Direkter Stream“?**
Nein: Bei einem direkten Stream liest jeder Zuschauer die Quelle für sich, und
ein Encoder ist ein einziger Sender. Der Kanal wird auf dem normalen Weg
ausgeliefert.

**Kann der Encoder HEVC über RTMP senden?**
Ja, in der erweiterten RTMP-Form, die neuere Encoder für HEVC verwenden. Ältere,
herstellereigene Formen werden nicht gelesen; nimm dafür SRT.
