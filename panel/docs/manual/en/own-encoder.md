---
description: "Send a stream from your own encoder (OBS, a hardware encoder, FFmpeg) to IPTV OS over SRT or RTMP and use it as a channel's source."
---

# Own encoder

A channel's source does not have to be an address that the stream servers
fetch. With **Own encoder** you send the stream yourself: from OBS, from a
hardware encoder or from FFmpeg, over **SRT** or **RTMP**, to one of your stream
servers. The channel then behaves like any other one: viewers, backups,
catch-up, transcoding and the other stream servers work as usual.

You find everything in the channel editor: **Streams › Live Streams**, open a
channel, card **Sources**.

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **Own encoder** | The kind of a channel's main source: nothing is fetched, your encoder sends. |
| **Address** | Where the encoder sends to: the channel's stream server and the port for SRT or RTMP. |
| **Stream ID** / **Stream key** | The channel's key. All channels of a server share one port; the key tells them apart. SRT calls it Stream ID, RTMP calls it stream key. |
| **Passphrase** | SRT only: encrypts the stream on the way. |

The short form:

> **The encoder sends to the channel's source server, with the channel's key.**

---

## 2. Set up a channel

The example: a studio sends "Muster Live" with OBS.

1. Open the channel (or **New channel**) and go to **Sources**.
2. In row 1 pick **Own encoder (SRT)** or **Own encoder (RTMP)** under
   **Source type**. The row has no address and no provider then.
3. Under **Servers** the channel needs at least one stream server. The encoder
   sends to the channel's **source server**: the first server of the list.
4. **Save**. The card **Own encoder** appears under the sources with the
   **Address** (for RTMP it is called **Server**).
5. Click **Show key**. The card shows the **Stream ID** (SRT) or the
   **Stream key** (RTMP) and the **Whole address (FFmpeg)**, each with **Copy**.
6. Enter them in your encoder (section 4) and start sending. The badge changes
   from **Waiting for the encoder** to **Receiving**.

Which of the two?

| | SRT | RTMP |
|---|---|---|
| Transport | UDP, port 8890 | TCP, port 1935 |
| Encryption | Yes, with **Encrypt the stream** | No: the key travels in the clear |
| Lost packets | Sent again within the **Latency** | Handled by TCP |
| Video and audio | MPEG-TS, read like any other MPEG-TS source | H.264 or HEVC with AAC |

Use SRT when the encoder sends over the internet. RTMP is there for encoders
that offer nothing else.

::: tip A backup for the time without the encoder
Add a second row with an address. While the encoder does not send, the channel
plays that backup, and it returns to the encoder by itself as soon as it sends
again. Without a backup viewers get what they get for any channel whose source
is down: the status video **Channel offline**, if it is switched on.
:::

---

## 3. The card "Own encoder"

| What you see | Meaning |
|---|---|
| **Receiving** | The encoder sends. Beside it: since when, from which address, video and audio codec, resolution and bit rate; with SRT also the round trip and the packets lost on the way. |
| **Waiting for the encoder** | The port is open, no encoder sends with this channel's key. |
| **No server** | The channel has no stream server. Pick one under **Servers**. |
| **Server not connected** | The channel's source server is not connected to the panel. |
| **Update the agent** | The server's agent is too old for an own encoder: **Servers → Update agent**. |
| **Port not open** | The server cannot open the port; the reason stands below. |
| **Key not readable** | The panel cannot read the stored key, for example after a restore with another secret key. **New key** makes a new one. |

The card shows **Receiving** also when nobody watches the channel. The server
then only reads as much of the stream as it needs for that; the channel itself
starts with its first viewer, or runs all the time with **Keep running** or
catch-up.

Under the card you see the **last refused attempt** with time and address: for
this channel (for example a second encoder, or a wrong passphrase), and for the
server an attempt with a key that no channel has (a mistyped or an old key).
The encoder itself is never told what was wrong.

### New key

**New key** makes a new key (and a new passphrase, if the stream is encrypted).
The old one stops working **at once**: an encoder that is sending is cut off and
needs the new key.

### Encoder settings

- **Encrypt the stream** (SRT): the panel makes a passphrase. The encoder must
  use it; AES with 128 or 256 bit, as the encoder is set.
- **Latency (ms)** (SRT): how long the server waits for lost packets. Empty is
  120 ms. A higher value set in the encoder wins. Raise it on a poor
  connection, for example to four times the round trip the card shows.
- **Allowed addresses**: only these IP addresses or networks may send, one per
  line. Empty: any address that has the key.

### One encoder per channel

While an encoder is sending, a second one with the same key is refused; the
first one stays. After the connection dropped, the encoder is let in again at
once.

---

## 4. Settings for the encoder

In the examples `live.example.com` is the stream server from the card,
`KEY` the Stream ID or stream key and `PASSPHRASE` the passphrase.

### OBS Studio

**Settings › Stream**, Service **Custom…**:

| | SRT | RTMP |
|---|---|---|
| **Server** | `srt://live.example.com:8890?streamid=KEY` and, when encrypted, `&passphrase=PASSPHRASE` at the end | `rtmp://live.example.com:1935/live` |
| **Stream Key** | leave empty | `KEY` |

For SRT it is the **Whole address (FFmpeg)** of the card. **Settings › Output**:
video encoder x264 or a hardware H.264 encoder, rate control CBR, keyframe
interval 2 s, audio AAC.

### FFmpeg

SRT, with encryption:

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

FFmpeg needs SRT support for the first one (`ffmpeg -protocols` lists `srt`).
`-g 50` is a keyframe every two seconds at 25 pictures per second.

### Hardware encoders

| Setting | Value |
|---|---|
| Protocol | SRT, mode **Caller** |
| Address and port | the server and 8890 |
| Stream ID | `KEY` |
| Encryption | AES-128 or AES-256 with the `PASSPHRASE`, or off |
| Latency | 120 ms or more |
| Payload | MPEG-TS |

An encoder that can only send RTMP gets `rtmp://live.example.com:1935/live` as
the address and `KEY` as the stream key.

---

## 5. Servers and ports

- The encoder sends to **one** server: the channel's source server, the first
  of its list under **Servers** (**Make source server** puts another one
  there). The channel's other servers pull the channel from there. **Several
  source servers** has no effect on such a channel.
- **When another server becomes the source server, the address changes.**
  The editor asks before it saves, and **Move its channels to…** on a server's
  page counts the channels whose encoder must be changed. Until the encoder
  sends to the new address, the channel plays its backups.
- The ports are **8890/udp** (SRT) and **1935/tcp** (RTMP). **IPTV OS does
  not open them by itself**, on no server: you let encoders in where you want
  them. On the server the encoder sends to, with `ufw` on:

  ```bash
  sudo iptvos firewall encoders on
  ```

  `sudo iptvos firewall encoders off` closes them again, and no update brings
  a rule back that you removed. A firewall of your hosting provider you open
  there. `sudo iptvos firewall status` shows what `ufw` lets in. While the
  card says **Waiting for the encoder**, it names the server, the port and
  this command.
- A server listens on a port only while one of its channels uses it. Its page
  shows the ports under **Own encoders** and says when one cannot be opened.
- The address in the card is the server's name from its play address. If that
  name points to a proxy or a CDN, give the encoder the server's own IP
  address instead.

---

## 6. Frequently asked questions

**The card stays on "Waiting for the encoder".**
Look at the last refused attempt under the card. No attempt at all: the stream
does not reach the server, check the address, the port and the firewalls (SRT
is UDP). An attempt "with a key that no channel has": the Stream ID or stream
key in the encoder is mistyped or an old one. "wrong or missing passphrase":
the encoder's passphrase. "address not allowed": the encoder's address is not
in **Allowed addresses**.

**After several wrong attempts the encoder is refused even with the right settings.**
After many refused attempts in a minute an address is not answered for the rest
of that minute. Correct the setting and wait a minute.

**Can two encoders send the same channel as a reserve?**
Not with the same key at the same time. Make a second channel for the reserve,
or give the channel a backup address.

**The picture stutters with SRT.**
The card shows the packets lost and those that were not recovered. Raise the
**Latency**, in the panel or in the encoder.

**Does Direct stream work?**
No: a Direct stream lets every viewer read the source for itself, and an
encoder is one sender. The channel is delivered in the normal way.

**Can the encoder send HEVC over RTMP?**
Yes, in the enhanced RTMP form that newer encoders use for HEVC. Older,
vendor-specific forms are not read; use SRT for those.
