---
description: "WHMCS mit dem IPTV-OS-Modul 1.0 an dein IPTV-OS-Panel anbinden: installieren, den Einrichtungsassistenten durchlaufen, WHMCS und Panel mit IPTV OS Manager abgleichen, vorhandene Lines importieren, mit einem Klick aktualisieren und zurückrollen, der Kundenbereich, wer kassiert, die Reseller-API v1."
---

# API & WHMCS

Rechnest du deine Kunden in WHMCS ab, übernimmt WHMCS mit dem **IPTV-OS-Modul
für WHMCS** die Arbeit im Panel: Bestellt ein Kunde, legt WHMCS die Line an.
Bleibt eine Rechnung offen, setzt es sie aus. Ist eine Rechnung bezahlt,
verlängert es sie. Wird ein Dienst gekündigt, löscht es sie. Deine Kunden
finden ihre Zugangsdaten, Playlist-Links und einen QR-Code im
WHMCS-Kundenbereich.

Das Modul kommt in einem Zip mit zwei Teilen:

- **IPTV OS**, das Provisioning-Modul. Es macht aus WHMCS-Aktionen Aufrufe an
  das Panel und zeigt den Kundenbereich.
- **IPTV OS Manager**, das Addon. Es bringt den **Einrichtungsassistenten**,
  eine Übersicht deiner Panels, den Abgleich von WHMCS mit den Panels, den
  Import vorhandener Lines, das Aktivitätsprotokoll und die Update-Hinweise.
  Das Provisioning-Modul funktioniert auch ohne, der Assistent braucht es.

Das Modul zeigt seine Texte in der Sprache deines WHMCS: Deutsch, Englisch,
Türkisch, Französisch oder Spanisch. Hier stehen die deutschen. Die Menüs von
WHMCS selbst stehen hier auf Englisch.

Dahinter steckt die **Reseller-API v1**, eine feste Schnittstelle des Panels
unter `/api/v1`. Das Modul nutzt sie, deine eigenen Programme können es auch.

Das durchgehende Beispiel: Du bist der Reseller `kanalwerk-ost` und rechnest
deine Kunden in WHMCS unter `billing.example.com` ab. Dein WHMCS-Server ruft
von der Adresse `203.0.113.10` aus. Du willst deine Pakete aus dem Panel in
WHMCS verkaufen, und dein Shop soll Käufer in den WHMCS-Warenkorb schicken
statt in den Checkout des Panels.

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **Reseller-API v1** | Die feste Schnittstelle für Abrechnungssysteme unter `/api/v1`. Sie ändert sich nicht; Inkompatibles kommt als neue Version. |
| **API-Key** | Der Schlüssel, mit dem sich WHMCS anmeldet (`ipk_…`). Er handelt als dein Konto, mit deinen Lines und deinen Credits. |
| **Scope** | Was ein Key darf, z. B. `lines:write` = Lines anlegen, ändern, verlängern und löschen. Das Modul nennt Scopes „Berechtigungen“. |
| **WHMCS / Provisioning** | Die Key-Vorlage für ein Abrechnungssystem: Lines, Pakete und Credit-Stand, sonst nichts. |
| **Erlaubte IP-Adressen** | Die Adressen, von denen aus ein Key benutzt werden darf. Aufrufe von anderswo werden abgelehnt. |
| **IPTV OS** (Modul) | Das Provisioning-Modul für WHMCS 9. Es macht aus WHMCS-Aktionen API-Aufrufe. |
| **IPTV OS Manager** (Addon) | Das Addon unter **Addons › IPTV OS Manager**: Einrichtungsassistent, Übersicht, Abgleich, Import, Aktivität, Einstellungen und Updates. |
| **Abgleich** | IPTV OS Manager vergleicht die Services in WHMCS mit den Lines im Panel und listet jede Abweichung mit einer Korrektur. |
| **Idempotency-Key** | Ein Name für jeden schreibenden Aufruf. Wiederholt WHMCS einen Aufruf, antwortet das Panel mit dem ersten Ergebnis und bucht nichts ein zweites Mal. |
| **external_ref** | Die WHMCS-Dienst-ID, an der Line gespeichert. Damit findet WHMCS seine Line wieder, und das Panel rechnet so eine Line nie selbst ab. |

Die Kurzform:

> **Leg einen Key mit der Vorlage WHMCS / Provisioning an und beschränke ihn
> auf die IP deines WHMCS-Servers. Entpack das Modul in WHMCS, aktivier IPTV OS
> Manager und lass den Assistenten Server, Produkte, Willkommens-E-Mail und
> Abrechnung einrichten. Halte genug Credits vor; ohne Credits schlagen
> WHMCS-Bestellungen fehl.**

---

## 2. Bevor du anfängst

- **WHMCS 9.0 oder 9.1** auf **PHP 8.2, 8.3 oder 8.4** mit cURL. Ältere
  Versionen werden nicht unterstützt: Unter WHMCS 9.0 oder PHP 8.2 lässt sich
  IPTV OS Manager nicht aktivieren, und **Test Connection** schlägt fehl,
  jeweils mit dem Grund (Abschnitt 16).
- **Das Modul als Zip**, `iptvos-whmcs-<version>.zip`. Dein Panel bietet die
  passende Version unter **Mein Konto › API-Keys** bei **WHMCS-Modul** an
  (Abschnitt 3).
- **Die API muss für dein Konto erlaubt sein.** Für das Team ist sie das immer.
  Bei Resellern entscheiden zwei Dinge (Abschnitt 13): die Einstellung des
  Betreibers „Reseller dürfen die API nutzen“ und die Berechtigung
  **API-Schlüssel** des Kontos und jedes Kontos darüber. Ist einer aus, zeigt **API-Keys**: „Die
  API ist für dein Konto ausgeschaltet, deine Keys funktionieren deshalb nicht.
  Frag das Konto über dir oder das Team des Panels.“
- **Pakete**, die du verkaufen darfst. Ein Reseller sieht nur die
  eingeschalteten.
- **Credits** bei einem Reseller-Konto ohne Unlimited-Plan: Jede Line, die
  WHMCS anlegt oder verlängert, kostet wie im Panel die Credits des Pakets
  (Abschnitt 7).
- **Einen Full Administrator in WHMCS.** Nur ein Full Administrator kann den
  Assistenten ausführen und das Modul aktualisieren.

---

## 3. Das Modul installieren

### Den API-Key anlegen

1. Im Panel **Mein Konto** öffnen, Karte **API-Keys**. „Für deinen Shop, dein
   Abrechnungssystem (z. B. WHMCS) oder Skripte. Ein Key hat nie mehr Berechtigungen
   als dein Konto.“
2. **Neuer API-Key** klicken.
3. **Name**: `WHMCS`. „Wo der Key verwendet wird, damit du ihn später
   wiedererkennst.“
4. Unter **Was der Key darf** **WHMCS / Provisioning** wählen: „Für ein
   Abrechnungssystem: Lines anlegen, ändern, verlängern und löschen, Pakete
   und Credit-Stand lesen. Keine Unterkonten, Credit-Überweisungen oder
   Webhooks.“
5. Hak zwei weitere Scopes an, wenn du willst, was sie bringen. **WHMCS /
   Provisioning** hat keinen davon (`storefront:write` steckt nur in **Voll**,
   `panel:login` in keiner Vorlage); der Key zeigt dann **Eigene** statt
   **WHMCS / Provisioning**:
   - `storefront:write`: „Die Adressen des externen Shops deiner Storefronts
     lesen und setzen (der Einrichtungsassistent eines Abrechnungssystems
     trägt seine Bestelllinks ein)“. Der Assistent braucht ihn, um deinen Shop
     auf WHMCS umzustellen (Schritt 5).
   - `panel:login`: „Das Panel mit Einmal-Links als dein Konto angemeldet
     öffnen („Im Panel öffnen“ in WHMCS); nie Teil einer Vorlage“.
6. Unter **Erlaubte IP-Adressen** deinen WHMCS-Server eintragen:
   `203.0.113.10`. „Eine IP oder ein CIDR-Bereich pro Zeile, z. B. dein
   WHMCS-Server. Leer = jede Adresse. Aufrufe von anderen Adressen werden
   abgelehnt und im Audit-Log vermerkt.“ Kennst du die Adresse nicht, lass die
   Liste erst leer: Der Assistent zeigt sie dir (Schritt 1).
7. **Erstellen** und den Key kopieren: „Kopiere den Key jetzt – er wird nur
   einmal angezeigt. Behandle ihn wie ein Passwort.“

Scopes und Adressen änderst du später mit dem Stift (**Key bearbeiten**); der
Key selbst bleibt gleich. Mehr zu den Vorlagen in
[Team & Konto](./team-und-konto.md#_6-6-api-keys).

> **Tipp:** Die IP-Liste ist der billigste Schutz, den es gibt. Gerät der Key
> einmal in falsche Hände, nützt er von jeder anderen Adresse aus nichts.
> Bekommt dein WHMCS-Server eine neue Adresse, ändere zuerst die Liste, sonst
> scheitert jede Bestellung mit „Dieser API-Key darf nicht von {ip} aus
> benutzt werden.“

### Herunterladen und entpacken

Auf der Karte **API-Keys** steht im Abschnitt **WHMCS-Modul**: „Rechnest du
schon mit WHMCS ab? Entpacke dieses Zip in den WHMCS-Ordner und leg
das Panel als Server an, mit einem Schlüssel der Vorlage „WHMCS /
Provisioning“. WHMCS legt deine Lines dann selbst an, sperrt, verlängert und
löscht sie. Diese Version passt zu diesem Panel.“ Klick **Herunterladen**.
Neben dem Button stehen Dateiname, Version, Größe und die SHA-256-Prüfsumme
(ein Klick kopiert sie). Ohne Modul steht dort: „Dieser Build des Panels
enthält kein WHMCS-Modul. Jedes Release bringt es mit.“

Entpacke `iptvos-whmcs-<version>.zip` in deinen WHMCS-Ordner. Es enthält zwei
Ordner, `modules/servers/iptvos/` und `modules/addons/iptvos/`; sonst wird in
WHMCS nichts berührt.

### IPTV OS Manager aktivieren

1. In WHMCS: **System Settings › Addon Modules**, bei **IPTV OS Manager** auf
   **Activate** klicken. Das Addon prüft zuerst die Versionen von WHMCS und
   PHP und legt dann seine Tabellen an: „IPTV OS Manager ist aktiv: Seine
   Aktivitätstabelle ist bereit.“
2. **Configure** klicken. Unter **Access Control** die Admin-Rollen anhaken,
   die IPTV OS Manager öffnen dürfen. Auf derselben Seite stehen drei
   Einstellungen:

| Einstellung | Was sie tut |
|---|---|
| **Akzentfarbe im Kundenbereich** | „Optional, z. B. #0f766e: die Farbe der Buttons und Tabs im Kundenbereich. Nur für Bootstrap-3-Themes wie Six nötig; Twenty-One nutzt die Farbe des Themes.“ |
| **Powered by IPTV OS** | „„Powered by IPTV OS“ unter dem Kundenbereich anzeigen.“ Standardmäßig aus. |
| **E-Mail bei neuen Versionen** | „Eine E-Mail an die Admins (Systemmails von WHMCS) für jede neue Version des IPTV-OS-Moduls.“ |

Öffne dann **Addons › IPTV OS Manager**. Solange WHMCS noch keinen
IPTV-OS-Server hat, öffnet sich der Einrichtungsassistent von selbst.

---

## 4. Der Einrichtungsassistent

Der Assistent (**IPTV OS Manager › Einrichtung**) richtet alles in sechs
Schritten ein: **Verbinden**, **Server**, **Produkte**, **E-Mails**,
**Abrechnung** und **Checkliste**. „Jeder Schritt zeigt zuerst, was er anlegt.
Sie können den Assistenten jederzeit erneut starten; was schon da ist, wird
aktualisiert, nicht doppelt angelegt.“ Jeder Schritt listet seinen Plan unter
„Der Assistent ändert in WHMCS Folgendes:“ mit den Marken **Anlegen**,
**Ändern** und **Bleibt**. Schritt 4 hat **Schritt überspringen**.

Später startest du ihn mit **Einrichtung starten** auf der Seite von IPTV OS
Manager erneut. Nur ein Full Administrator kann ihn ausführen: „Nur ein Full
Administrator kann die Einrichtung ausführen.“ Was der Assistent geändert hat,
steht im Admin-Aktivitätsprotokoll von WHMCS, als „IPTV OS Manager setup: …“.

### Schritt 1 – Verbinden

![Assistent Schritt 1: verbunden, mit „Was das Panel sagt“ und der Prüfung der Allow-List (englische Oberfläche)](/whmcs/wizard-step1-connect.png)

**Panel verbinden**: **Adresse des Panels** („Die Adresse, unter der Sie sich
im Panel anmelden.“) und den **API-Key** aus Abschnitt 3 eintragen, dann
**Verbinden** klicken. Der Assistent fragt das Panel und zeigt **Was das Panel
meldet**:

- **Konto** mit seiner Rolle und **Credits** („Credits übrig“ oder „nicht in
  Credits abgerechnet (das Team des Panels)“),
- **API-Version** und **Version des Panels**,
- **Key darf**: die Scopes des Keys mit ihren Namen, z. B. `lines:write`. Ein
  Scope, den WHMCS nicht braucht, ist mit „Braucht WHMCS nicht“ markiert; ein
  fehlender zeigt „– fehlt“.

Fehlt dem Key ein Scope, den WHMCS braucht, hält der Assistent an: „Dem Key
fehlt {scopes}. Legen Sie einen Key mit der Vorlage „WHMCS“ an und verbinden
Sie erneut.“ Darf der Key mehr, als WHMCS braucht (`account:read`,
`account:admin`), warnt er: „Dieser Key darf mehr, als WHMCS braucht.“ Ohne
`storefront:write` weist er darauf hin, dass Schritt 5 deinen Shop nicht
umstellen kann; ohne `panel:login`, dass **Im Panel öffnen** ein einfacher
Link bleibt. Ist die API des Panels zu alt, steht dort „Erst das Panel
aktualisieren“.

Darunter steht der Kasten **IP-Freigabeliste**: „Dieser WHMCS-Server ruft das
Panel von dieser Adresse auf. Tragen Sie sie im Panel in die Freigabeliste des
Keys ein und prüfen Sie es dann hier.“ Er zeigt die **Ausgehende IP dieses
WHMCS-Servers**. Trag sie im Panel unter **Erlaubte IP-Adressen** des Keys
ein und klick **Freigabeliste prüfen**:

| Antwort | Bedeutung |
|---|---|
| „Funktioniert: Das Panel sah {ip}, und der Key erlaubt nur seine {n} eingetragene(n) Adresse(n)“ | Alles richtig. |
| „Der Key funktioniert von jeder Adresse. Tragen Sie {ip} in seine Freigabeliste ein.“ | Die Liste ist leer. Es geht, aber beschränke ihn. |
| „Das Panel sah {ip}, die nicht auf der Liste des Keys steht; prüfen Sie Ihren Proxy oder NAT.“ | Die Adresse auf der Liste ist nicht die, von der WHMCS aufruft. |

„In WHMCS wird erst im nächsten Schritt etwas gespeichert. Der Key liegt
verschlüsselt im Server-Eintrag von WHMCS.“ Weiter mit **Weiter: Server**.

Hat WHMCS schon IPTV-OS-Server, listet der Schritt sie unter **Bereits
eingerichtete Panels**; **Mit diesem Panel weiter** führt den Assistenten für
eines davon aus.

### Schritt 2 – Server

Der Plan zeigt den Server „IPTV OS – panel.example.com“ mit dem Modul IPTV OS,
der Adresse und dem API-Key aus Schritt 1, verschlüsselt, und die Servergruppe
„IPTV OS“ (Füllart: der am wenigsten volle Server zuerst). Klick **Server
anlegen und weiter**. Ein Server, den es schon gibt, bekommt Key und Adresse
neu (**Server ändern und weiter**).

„Mehr als ein Panel? Schließen Sie dieses ab und starten Sie den Assistenten
mit Adresse und Key des anderen Panels erneut. Jedes Panel bekommt einen
eigenen Server in derselben Gruppe.“

### Schritt 3 – Produkte

![Assistent Schritt 3: Pakete zum Verkauf wählen (englische Oberfläche)](/whmcs/wizard-step3-products.png)

**Wählen Sie, was Sie verkaufen**: Der Assistent lädt die Pakete des Panels mit
**Laufzeit**, **Verbindungen** und **Preisvorschlag**. Hak die Pakete an, die
du verkaufen willst, und wähl, wie:

| Wahl | Was du bekommst |
|---|---|
| **Ein Produkt je Paket** | „z. B. „Family · 12 Monate“, einmal je Laufzeit abgerechnet“. Ein Paket von einem Monat, Quartal, halben Jahr oder Jahr (z. B. 30, 90, 180 oder 365 Tage) wird in diesem Zeitraum abgerechnet, jede andere Laufzeit **einmalig**, ein Testpaket als **kostenloser Test**. |
| **Ein Produkt, ein Paket je Abrechnungszeitraum** | „monatlich, vierteljährlich, halbjährlich, jährlich“: ein Produkt, und für jeden Zeitraum das Paket, das es verkauft. Ein Zeitraum hat nur ein Paket; Testpakete lassen sich hier nicht wählen. |

Der **Preisvorschlag** ist Credits × dein Faktor, in der Standardwährung von
WHMCS: „Nur ein Vorschlag für neue Produkte. WHMCS behält den Preis, den Sie
festlegen.“ Im Beispiel setzt du den Faktor auf `0,45`: Ein Paket mit 10
Credits wird mit 4,50 vorgeschlagen.

Für jedes Paket kannst du den **Name des Produkts** und die **Art** (**Line**
oder **MAG-Box**) ändern. Dann **Produkte anlegen und ändern** klicken. Was
passiert:

- Neue Produkte kommen in die Produktgruppe „IPTV“, **versteckt**: „Nichts ist
  im Verkauf, bis Sie in Schritt 6 auf Veröffentlichen klicken.“
- Ein Produkt aus einem früheren Lauf „Bekommt Paket, Art und Servergruppe;
  Name, Preis und Sichtbarkeit bleiben“.
- Jedes Produkt bekommt das benutzerdefinierte Feld **Line ID**, nur für
  Admins; es verbindet den Service mit seiner Line im Panel. MAG-Produkte
  bekommen zusätzlich **MAC address**, das der Kunde bei der Bestellung
  ausfüllt.

### Schritt 4 – E-Mails

**Willkommens-E-Mail**: Der Assistent installiert die E-Mail-Vorlage für
Produkte **IPTV access details** auf Englisch, Deutsch, Türkisch, Französisch
und Spanisch. Eine Sprache, die du in WHMCS schon bearbeitet hast, bleibt, wie
sie ist. Die Vorlage wird die Willkommens-E-Mail der Produkte des Assistenten,
die noch keine haben; die eigene Wahl eines Produkts bleibt. Der Schritt zeigt
eine **Vorschau** mit Beispieldaten.

Das Modul füllt diese Platzhalter: `{$iptv_server}`, `{$iptv_line_type}`,
`{$iptv_m3u}` und `{$iptv_portal}`. Die Zugangsdaten kommen von WHMCS:
`{$service_username}` und `{$service_password}`. „Die E-Mail enthält nie das
Passwort: Ihre Kunden finden es im Kundenbereich.“ Das gilt auch für Playlist
und Portal-Adresse. Die Vorlage bearbeitest du später unter **System Settings ›
Email Templates**.

Klick **E-Mail installieren und weiter** oder **Schritt überspringen**.

### Schritt 5 – Abrechnung

„Wer rechnet mit Ihren Kunden ab? Nur eine Stelle nimmt das Geld ein.“

| Wahl | Was sie tut |
|---|---|
| **Mein Panel** | „Der Storefront des Panels bleibt, wie er ist. WHMCS rechnet nur die Services ab, die Sie in WHMCS verkaufen.“ |
| **WHMCS** | „Der Storefront des Panels schickt Käufer zu WHMCS und nimmt keine Zahlungen an: Jede Bestellung und Verlängerung läuft über WHMCS.“ |

Bei **WHMCS** wählst du den **Storefront**, also deinen Shop im Panel. Der
Assistent zeigt je Paket den **Bestelllink im Storefront** (den
WHMCS-Warenkorb seines Produkts; bei einem Paket, das du nicht in WHMCS
verkaufst, steht „nicht in WHMCS verkauft · bleibt, wie es ist“) und die Adresse für **Verlängerungen und
Kundenbereich**, deinen WHMCS-Kundenbereich. Unter **Anmeldung der Kunden im
Panel** wählst du:

- **Nur lesen**: „Kunden sehen im Panel weiter ihre Lines, Zugangsdaten und
  Geräte und öffnen Tickets, zahlen dort aber nichts.“
- **Aus**: „Das Panel lehnt die Anmeldung ab und verlinkt auf Ihren
  WHMCS-Kundenbereich. Kostenlose Tests im Panel enden.“

Hat der Shop unbezahlte Checkout-Bestellungen, sagt der Assistent es: „{n}
unbezahlte Bestellung(en) aus dem Checkout des Panels bleiben offen, aber
Kunden sehen nicht mehr, wie sie sie bezahlen.“ Klick **Speichern und weiter**.

**WHMCS** braucht zweierlei: den Scope `storefront:write` („Dem Key fehlt die
Berechtigung storefront:write. Geben Sie sie dem Key im Panel (Konto ›
API-Keys) oder wählen Sie „Mein Panel“.“) und eine https-Adresse für WHMCS:
„Stellen Sie die System URL von WHMCS zuerst auf ihre https://-Adresse (System
Settings › General Settings).“ Was die Umstellung für deine Kunden bedeutet,
steht in Abschnitt 12.

### Schritt 6 – Checkliste

![Assistent Schritt 6: die Checkliste nach dem Veröffentlichen (englische Oberfläche)](/whmcs/wizard-step6-checklist.png)

Die **Checkliste** zeigt den Stand jedes Schritts („{n} von {m} erledigt“);
ein offener Schritt zeigt **Noch nicht erledigt** und führt zu ihm zurück.

**Testbestellung**: **Testbestellung ausführen** „Legt eine Line mit
„{package}“ an und löscht sie sofort wieder.“ Dafür braucht es ein kostenloses
Testpaket im Panel; ohne ist der Button aus: „Die Testbestellung braucht ein
kostenloses Testpaket im Panel.“ Klappt es: „Line {line} mit „{package}“
angelegt und in {seconds} s wieder gelöscht. Keine Credits verbraucht.“

**{n} Produkt(e) veröffentlichen** macht die versteckten Produkte im
Bestellformular von WHMCS sichtbar. Erst jetzt ist etwas im Verkauf. **IPTV OS
Manager öffnen** führt zur Übersicht (Abschnitt 9).

---

## 5. Von Hand einrichten

Ohne das Addon, oder für ein Produkt, das der Assistent nicht angelegt hat,
richtest du Server und Produkt in WHMCS selbst ein.

**Server**: **System Settings › Servers › Add New Server**.

| Feld in WHMCS | Was du einträgst |
|---|---|
| **Module** | **IPTV OS** |
| **Hostname** | Die Adresse des Panels, z. B. `panel.example.com`. Mit Schema, Port oder Pfad wie `https://panel.example.com:8443` geht es auch. |
| **Password** | Der API-Key. Alternativ in **Access Hash**. |
| **Username** | Optional: der Zugangscode des Panels, der Teil nach der Domain in der Panel-Adresse (`https://panel.example.com/x7k2/` → `x7k2`). Nur für den Link **Im Panel öffnen** ohne `panel:login`. |
| **Secure** | An (https). |

**Test Connection** fragt das Panel, wer der Key ist, und prüft, ob er Lines
lesen und schreiben und Pakete lesen darf und ob die API des Panels nicht zu
alt ist (Abschnitt 16). Leg den Server wie in WHMCS üblich in eine
Servergruppe.

**Produkt**: Leg ein Produkt vom Typ *Other* an, wähl im Tab **Module
Settings** **IPTV OS** und die Servergruppe. WHMCS lädt die Pakete des Panels
und zeigt jedes z. B. als „Premium – 30 Tage, 2 Verbindungen, 10 Credits“.

| Einstellung | Was sie tut |
|---|---|
| **Paket** | „Das Paket im Panel für eine neue Line und jede Verlängerung.“ Pflicht. |
| **Paket (monatlich)**, **(vierteljährlich)**, **(halbjährlich)**, **(jährlich)** | „Optional: wenn der Service so abgerechnet wird.“ Ein Produkt verkauft dann alle Laufzeiten. Leer („— wie „Paket“ —“) = **Paket**. |
| **Line-Typ** | **Line (M3U / Xtream)** oder **MAG-Box**. |
| **Benutzername** | **Der WHMCS-Benutzername des Service**, **Zufällig** oder **Der Teil der Kunden-E-Mail vor dem @**. Ist dieser Teil vergeben, heißt die Line `präfix.<Dienst-ID>`. |
| **Testprodukt** | „Ein Testpaket: Die Line wird nicht verlängert.“ |

Für eine **MAG-Box** gibst du dem Produkt eine konfigurierbare Option oder ein
benutzerdefiniertes Feld mit genau dem Namen **MAC address**. Ohne MAC
scheitert das Anlegen: „Eine MAG-Line braucht die MAC-Adresse der Box
(konfigurierbare Option oder benutzerdefiniertes Feld „MAC address“).“

Das Panel nimmt Benutzernamen aus Buchstaben, Ziffern und `_ . @ -` (bis
64 Zeichen) und Passwörter mit 4 bis 72 Zeichen ohne `/ ? # &` oder
Leerzeichen. Enthält das von WHMCS erzeugte Passwort eines davon, macht das
Modul ein neues und speichert es in WHMCS, bevor es das Panel aufruft.

---

## 6. Was WHMCS im Panel tut

| In WHMCS | Im Panel | Gut zu wissen |
|---|---|---|
| **Create** | Legt die Line mit dem Paket des Produkts an. | Die WHMCS-Dienst-ID wird als `external_ref` an der Line gespeichert, die Line-ID im Feld **Line ID** des Service. |
| **Suspend** | Setzt die Line aus (sie spielt nicht mehr). | Kostenlos; das Ablaufdatum bleibt. |
| **Unsuspend** | Schaltet die Line wieder ein. | Kostenlos; das Ablaufdatum bleibt. Eine gesperrte Line bleibt gesperrt (`line_banned`). |
| **Terminate** | Löscht die Line. | Credits kommen nur innerhalb der Erstattungsfrist zurück (Abschnitt 7). Eine im Panel schon gelöschte Line gilt als erledigt. |
| **Renew** | Hängt die Tage des Pakets an das Ablaufdatum. | Das Paket des Abrechnungszeitraums. Eine Verlängerung je bezahlter Rechnung (Abschnitt 8). Bei einem Testprodukt abgelehnt. |
| **Change Package** (Upgrade/Downgrade) | Verschiebt die Line in das Paket des neuen Produkts. | Das Ablaufdatum bleibt; ein Upgrade kostet den anteiligen Unterschied (Abschnitt 7). |
| **Change Password** | Setzt das neue Passwort im Panel. | |
| **Aus dem Panel abgleichen** (Button im Admin-Bereich) | Liest die Line und übernimmt ihren Benutzernamen in WHMCS. | Findet auch eine Line, deren ID verloren ging. |
| **Passwort zurücksetzen** (Button im Kundenbereich) | Ein neues Passwort im Panel und in WHMCS. | |

Fehlt die gespeicherte Line-ID, sucht das Modul die Line zuerst über ihre
`external_ref`. Kennt auch das Panel sie nicht, scheitern **Suspend**,
**Unsuspend**, **Renew**, **Change Package**, **Change Password** und
**Passwort zurücksetzen** mit „Das Panel hat keine Line für diesen Service
(erst anlegen oder „Aus dem Panel abgleichen“).“ **Terminate** zählt das als
erledigt.

Lehnt das Panel etwas ab, zeigt WHMCS die Meldung des Panels und ihren festen
Code, z. B. `Not enough credits. [insufficient_credits]`. Die Codes stehen in
Abschnitt 14.

> **Hinweis:** Eine Line, die das Team des Panels **gesperrt** hat, lässt sich
> über die API nicht wieder einschalten, auch nicht mit einem Key des
> Betreibers. Unsuspend antwortet `line_banned`; die Sperre hebt man nur im
> Panel auf.

---

## 7. Was Credits kostet

WHMCS bucht deine Credits genauso, wie du es im Panel tust. Das Team (Keys des
Betreibers) und Reseller mit Unlimited-Plan zahlen keine Credits.

| Aktion | Credits |
|---|---|
| **Create** | Die Credits des Pakets. Zu wenig: Es wird nichts angelegt, WHMCS meldet die Aktion mit `insufficient_credits` als fehlgeschlagen. |
| **Renew** | Noch einmal die Credits des Pakets. Bringt die Verlängerung die Line auch auf ein größeres Paket, kommt wie beim Upgrade die Differenz für die Restzeit dazu. Zu wenig: Es wird nichts verlängert. |
| **Suspend** / **Unsuspend** | Kostenlos. Das Ablaufdatum wird nicht angefasst; wann verlängert wird, entscheidet WHMCS. |
| **Terminate** | Kostenlos. Credits kommen nur zurück, wenn die Line innerhalb der **Erstattungsfrist für Credits** nach dem Anlegen, Verlängern oder Paketwechsel gelöscht wird (Standard 30 Minuten, siehe [Reseller & Credits](./reseller-und-credits.md#_4-credits)). |
| **Change Package** – Upgrade | Der Unterschied, anteilig für die Restlaufzeit, aufgerundet auf die nächste 0,1 Credit. Das Ablaufdatum bleibt. |
| **Change Package** – Downgrade | Kostenlos, und es wird nichts erstattet. |
| **Import** (Abschnitt 9) und **Neu verknüpfen** | Kostenlos. |

**Das Upgrade in Zahlen.** Bei zwei Paketen gleicher Laufzeit:
`(neue Credits − alte Credits) × Resttage / Pakettage`.

Beispiel: Eine Line auf „Basic“ (30 Tage, 10 Credits) hat noch 15 Tage. Der
Kunde wechselt auf „Premium“ (30 Tage, 16 Credits). Kosten: (16 − 10) × 15 / 30
= 3 Credits. Die Line behält ihr Ablaufdatum.

Haben die Pakete verschiedene Laufzeiten, vergleicht das Panel die Credits pro
Tag: (neue Credits / neue Tage − alte Credits / alte Tage) × Resttage,
aufgerundet auf die nächste 0,1 Credit. Kostet das neue Paket pro Tag weniger, zählt es als Downgrade und
ist kostenlos. Auch eine abgelaufene Line zahlt für einen Wechsel nichts. Im
Credit-Verlauf heißt die Buchung **Paketwechsel der Line {line}**.

Im Panel wechselst du das Paket mit **Paket wechseln…** ([Lines](./lines.md),
Abschnitt 6), zum selben Preis. Testlines und Testpakete können das
Paket nicht wechseln; eine Testline wird zur bezahlten, wenn man sie mit einem
bezahlten Paket verlängert.

### Warnung bei wenig Credits

Damit WHMCS-Bestellungen nicht plötzlich fehlschlagen, stell eine Warnung ein.
Reseller finden sie unter **Mein Konto › API-Keys** bei **Warnung bei wenig
Credits**: „Wenn eine Line, die du anlegst, verlängerst oder in ein anderes
Paket verschiebst – im Panel oder über die API –, dein Guthaben unter diese Zahl
bringt, bekommst du eine E-Mail und den Webhook credits.low, damit
Bestellungen deines Abrechnungssystems nicht plötzlich fehlschlagen. 0 = aus.“

Im Beispiel setzt du **Warnen unter** auf `50` Credits und klickst
**Speichern**. Bestellungen in deinen Shops lösen die Warnung nicht aus.

Auch IPTV OS Manager kann in WHMCS warnen: **Einstellungen › Warnung bei
Guthaben unter** („Credits; 0 = die Schwelle aus dem Panel (Konto ›
API-Schlüssel).“) und **Warnungen gehen an**. Der tägliche Cron schickt dann
„IPTV OS: wenig Credits auf {panel}“, und die Übersicht zeigt die Credits
gegen die Warnschwelle.

---

## 8. Keine doppelten Buchungen

Netze fallen aus: WHMCS schickt eine Verlängerung, die Antwort geht verloren,
WHMCS versucht es noch einmal. Damit dich das nicht doppelt kostet, schickt das
Modul bei jedem schreibenden Aufruf einen Namen mit, den **Idempotency-Key**
(`whmcs:<Dienst-ID>:<Aktion>:<Rechnung oder Zeit>`). Das Panel merkt ihn sich
48 Stunden lang. Ein zweiter Aufruf mit demselben Namen bekommt die erste
erfolgreiche Antwort und wird weder ausgeführt noch berechnet. Ein
fehlgeschlagener Aufruf wird nicht gemerkt: Es hat sich nichts geändert, also
läuft derselbe Aufruf noch einmal, etwa nachdem du Credits aufgeladen hast. Hat
das Panel den Aufruf gebucht und ging nur die Antwort verloren, gilt er als
erledigt.

- **Renew** hängt an der neuesten bezahlten Rechnung des Dienstes. Eine zweite
  Verlängerung derselben Rechnung, ob Wiederholung oder zweiter Klick, bucht
  und verlängert nichts. Sie gilt trotzdem als Erfolg, damit ein Renew, den
  WHMCS nach einer verlorenen Antwort in die Warteschlange gestellt hat,
  abgeschlossen werden kann. Im Aktivitätsprotokoll steht „Für Rechnung #N
  schon verlängert“. Dasselbe gilt für **Im Panel verlängern** im Abgleich.
- Innerhalb eines Aufrufs wiederholt das Modul Zeitüberschreitungen und
  vorübergehende Fehler (502–504) mit demselben Namen. Ein 429 wird nur
  wiederholt, wenn das Panel höchstens 5 Sekunden Wartezeit verlangt. Ist die
  Minute des Keys aufgebraucht (das Panel nennt 60 Sekunden), schlägt der
  Aufruf mit `rate_limited` fehl; starte ihn nach dieser Minute erneut.
- Führt WHMCS ein **Create** erneut aus, dessen Antwort verloren ging,
  antwortet das Panel `external_ref_taken`. Das Modul übernimmt dann die beim
  ersten Mal angelegte Line, statt eine zweite anzulegen.

---

## 9. IPTV OS Manager

**Addons › IPTV OS Manager** hat die Tabs **Übersicht**, **Abgleich**,
**Import**, **Aktivität** und **Einstellungen**. Wer ihn öffnen darf, stellst
du in WHMCS ein (**System Settings › Addon Modules › IPTV OS Manager › Access
Control**).

### Übersicht

![IPTV OS Manager: Übersicht mit Panels, Abgleich und letzter Aktivität (englische Oberfläche)](/whmcs/manager-dashboard.png)

Oben: **Erreichbare Panels** (mit der langsamsten Antwort), **Niedrigstes
Guthaben** (mit der Warnschwelle), **Offene Abweichungen** (mit der letzten
Prüfung) und **Aktive Services** (mit der Zahl der gesperrten).

Die Tabelle **Panels** listet jeden IPTV-OS-Server von WHMCS:

| Spalte | Was sie zeigt |
|---|---|
| **Panel** | Den Server, seine API-Version; „Panel aktualisieren“, wenn sie zu alt ist. |
| **Status** | **Erreichbar**, **Nicht erreichbar** oder **In WHMCS deaktiviert**. |
| **Antwortzeit** | Wie schnell das Panel geantwortet hat. |
| **Schlüssel** | **WHMCS-Vorgabe**, oder was fehlt („fehlt: …“) bzw. zu viel ist („1 Berechtigung zu viel“). |
| **Erlaubte IPs** | Die IP-Liste des Keys oder „jede Adresse“. |
| **Credits** | Das Guthaben gegen die Warnschwelle oder „nicht in Credits abgerechnet“. |
| **Letzter Fehler** | Der letzte fehlgeschlagene Aufruf oder „keiner in 7 Tagen“. |

**Testen** fragt ein Panel erneut: „{panel} hat in {ms} ms geantwortet.“
**Panel hinzufügen** öffnet die Serverliste von WHMCS; für ein zweites Panel
ist der Assistent einfacher (Schritt 2). Darunter: die offenen Abweichungen
und **Letzte Aktivität**.

### Abgleich

Der Abgleich vergleicht die Services in WHMCS mit den Lines im Panel, über die
`external_ref` und das Feld **Line ID** des Service. Er läuft mit **Jetzt
prüfen** und, wenn in den **Einstellungen** eingeschaltet, täglich mit dem Cron
von WHMCS, der eine Zusammenfassung schickt, wenn etwas abweicht („IPTV OS: {n}
Abweichungen zwischen WHMCS und dem Panel“).

| Problem | Was es heißt | Korrektur |
|---|---|---|
| **Keine Line** | Ein laufender Service hat keine Line im Panel. | **Neu verknüpfen** mit einer Line desselben Benutzernamens, sonst **Im Panel anlegen** (kostet Credits). |
| **Kein Service** | Eine Line ist mit einem WHMCS-Service verknüpft, den es nicht gibt oder der auf einem anderen WHMCS-Server liegt. | **Importieren** |
| **Verknüpfung** | Die gespeicherte Line hat keine Verknüpfung oder die eines anderen Service. | **Neu verknüpfen** / **Abgleichen** |
| **Status** | In WHMCS gesperrt, im Panel aktiv, oder umgekehrt; ein Service im Status Terminated, Cancelled oder Fraud, dessen Line noch aktiv ist; ein aktiver Service, dessen Line gebannt ist. | **Im Panel sperren** / **Im Panel entsperren**; WHMCS behält seinen Status. Für eine gebannte Line gibt es keine automatische Korrektur: prüfen, dann **Als geprüft markieren**. |
| **Ablauf** | Der Ablauf im Panel weicht um mehr als die Toleranz vom Fälligkeitsdatum ab. | **Im Panel verlängern**, wenn die Line zuerst endet; einmal pro bezahlter Rechnung. |
| **Paket** | Die Line hat ein anderes Paket als das Produkt. | **Paket wechseln** (ein Upgrade anteilig). |
| **Panel-Zahlung auf WHMCS-Line** | Das Panel hat eine Bestellung auf einer Line angenommen, die WHMCS abrechnet. | Keine: Bestellung im Panel prüfen, dann **Als geprüft markieren**. |

Korrekturen, die Credits kosten können, fragen vorher, z. B. „Für Service
#{service} eine neue Line im Panel anlegen? Dabei werden die Credits des Pakets
berechnet.“ **Auswahl korrigieren** führt eine Art Korrektur für viele Zeilen
aus („alle brauchen dieselbe Korrektur“); **Auswahl als geprüft markieren**
blendet geprüfte Zeilen aus. **Geprüfte zeigen** holt sie zurück.

Unter den Abweichungen steht die Liste **Services** mit den Sammelaktionen
**Aus dem Panel abgleichen**, **Willkommens-E-Mail erneut senden** und
**Passwort zurücksetzen** (**Auf Auswahl anwenden**).

### Import

![IPTV OS Manager: Import, der Plan eines Probelaufs (englische Oberfläche)](/whmcs/manager-import-dry-run.png)

**Lines aus einem Panel importieren**: „Übernimmt die vorhandenen Lines des
Panels als Services in WHMCS, ohne Rechnungen, E-Mails oder Kosten. Ein
Probelauf zeigt zuerst den Plan.“ So holst du Kunden, die du schon im Panel
hast, nach WHMCS.

- Der Kunde wird über die E-Mail des Kundenkontos der Line gefunden oder über
  die erste Adresse in ihren Notizen. **Für eine E-Mail, die WHMCS nicht
  kennt, einen Kunden anlegen** legt neue Kunden an; **Lines ohne E-Mail gehen
  an Kunde** nimmt eine Kunden-ID (leer = überspringen).
- Das Produkt ist das Produkt des Moduls, das das Paket der Line verkauft. Für
  **Lines, deren Paket kein Produkt hat**, wählst du **Überspringen** oder eines
  der Produkte des Moduls.
- Restream-Lines werden übersprungen: „Restream-Lines richtet das Modul nicht
  ein“.

Klick **Probelauf**, prüf den Plan (**Geplant**, **Übersprungen** mit Grund),
dann **{n} Lines importieren**. Der Import läuft mit 25 Lines je Anfrage:
„Lassen Sie diese Seite offen, bis der Import fertig ist.“ **Plan verwerfen**
wirft den Plan weg.

Auch der **Server Sync** von WHMCS (System Settings › Servers › der Server ›
Sync) funktioniert: Er ordnet Lines nach Benutzername zu, und der Abgleich
verknüpft sie danach.

### Aktivität

Jeder Aufruf des Moduls, jede Korrektur, jeder Import und jeder Anmeldelink,
durchsuchbar nach Service-Nr., Idempotency-Key oder Fehlercode, nach Aktion,
Ergebnis, Panel und Tag, und als CSV. Meldungen sind wie im Modul-Log
unkenntlich gemacht. Daneben landet jeder Aufruf auch in WHMCS unter **System
Logs › Module Log** (wenn es eingeschaltet ist), mit unkenntlich gemachtem
API-Key, Line-Passwörtern und MAG-Portal-Adressen.

### Einstellungen

![IPTV OS Manager: Einstellungen (englische Oberfläche)](/whmcs/manager-settings.png)

| Gruppe | Einstellungen |
|---|---|
| **Produkte und Kundenbereich** | **Benutzername neuer Lines** und **Line-Typ** (die Vorgaben neuer Produkte), **Paketliste aufbewahren (Minuten)**, **Sprache des Kundenbereichs** (**Die Sprache des Kunden** oder eine feste). |
| **Warnungen und Abgleich** | **Warnung bei Guthaben unter**, **Warnungen gehen an**, **Abgleich** (**Täglich mit dem WHMCS-Cron** oder **Nur von Hand**), **Toleranz beim Ablauf (Tage)**. |
| **Wer was darf** | **Darf Korrekturen, Sammelaktionen und „Im Panel öffnen“ ausführen**, **Darf Lines importieren**: „Full Administrators dürfen es immer.“ |

Nur Full Administrators ändern diese Einstellungen.

### Widget und Service-Tab

![Das Widget IPTV OS auf der Startseite des WHMCS-Admin-Bereichs (englische Oberfläche)](/whmcs/admin-widget.png)

Das Widget **IPTV OS** auf der Startseite des WHMCS-Admin-Bereichs zeigt die
Credits je Panel, offene Abweichungen, fehlgeschlagene Aufrufe heute, den
letzten Fehler und den Update-Hinweis.

Der Tab des Service in WHMCS zeigt die Line im Panel (ID, Benutzername, Typ),
ihren aktuellen Status, Ablauf, Paket und Verbindungen und die API-Version des
Panels. Ist IPTV OS Manager aktiv, zeigt er auch, ob der Service **Stimmt
überein**, und die Aktionen **Passwort zurücksetzen** und
**Willkommens-E-Mail erneut senden**.

![Der Tab des Service in WHMCS mit der Line im Panel (englische Oberfläche)](/whmcs/service-tab.png)

**Im Panel öffnen** „Meldet Sie mit einem Einmal-Link, der 60 Sekunden gilt, im
Panel an“, wenn der Key den Scope `panel:login` hat und deine Admin-Rolle
Korrekturen ausführen darf. Ohne den Scope bleibt der Button ein einfacher
Link, und den gibt es nur, wenn im **Username** des Servers der Zugangscode des
Panels steht (Abschnitt 5). Verlangt die Reseller-Gruppe des Kontos den zweiten
Faktor, öffnet der Link das Panel erst, wenn das Konto ihn in seiner eigenen
Anmeldung eingerichtet hat; vorher zeigt das Panel, wie das geht.

---

## 10. Updates und Zurückrollen

Von neuen Versionen erfährt das Modul **von dem Panel, mit dem es verbunden
ist**, nie von iptv-os.com: Dein Panel meldet, welche Modulversion es
mitbringt, also ist ein Modul nie neuer als sein Panel. IPTV OS Manager fragt
jedes Panel höchstens alle 12 Stunden.

**Wo es erscheint:** ein Banner auf **Addons › IPTV OS Manager**
(„IPTV-OS-Modul {new} ist verfügbar (Sie haben {have}).“) mit **Was ist neu**,
das Widget **IPTV OS**, die Zeile **Modul-Update** im Service-Tab und ein
fehlgeschlagenes **Test Connection**. Ist **E-Mail bei neuen Versionen** an,
schickt der tägliche Cron von WHMCS den Admins eine E-Mail je Version.

**Mit einem Klick:** **Auf {new} aktualisieren**: „Beide Modulordner werden
vorher gesichert, und Sie können zurückrollen.“ Das darf nur ein Full
Administrator. Das Addon:

1. lädt das Zip von der eigenen Adresse deines Panels,
2. nimmt es nur, wenn die Release-Signatur von IPTV OS und die
   SHA-256-Prüfsumme passen,
3. entpackt es nur in die beiden Modulordner und behält die alten Ordner als
   Sicherung,
4. aktualisiert die Tabellen des Addons und zeigt das Ergebnis: „Das
   IPTV-OS-Modul wurde von {from} auf {to} aktualisiert.“

![Nach dem Update mit einem Klick, mit Zurückrollen (englische Oberfläche)](/whmcs/update-done.png)

Scheitert ein Schritt, stellt es zurück, was es geändert hat: „Das Update ist
nicht gelaufen: {reason}. Das Modul ist unverändert.“

**Auf {from} zurückrollen** steht im Ergebnis und danach in der Statustabelle
unten auf den Seiten von IPTV OS Manager, in der Zeile **Sicherung** („Version
{version}, vom {at}“). „Zurückrollen stellt beide Modulordner so wieder her,
wie sie vor dem Update waren. Die Tabellen des Addons bleiben, wie sie sind;
die ältere Version arbeitet mit ihnen.“ Es bleibt nur die neueste Sicherung.

**Von Hand:** Kann dieses WHMCS nicht mit einem Klick aktualisieren, nennt das
Banner den Grund („Dieses WHMCS kann nicht mit einem Klick aktualisieren:“),
z. B. „PHP kann nicht in … schreiben“, „dieses PHP kann die Release-Signatur
nicht prüfen (dafür braucht es PHPs Erweiterung sodium)“ oder „nur ein Full
Administrator darf das Modul aktualisieren“. Darunter stehen unter **Von Hand
aktualisieren** die Schritte:

1. Im Panel **Mein Konto › API-Keys › WHMCS-Modul** öffnen und das Zip
   herunterladen.
2. Prüfen, dass sein SHA-256 der ist, den das Banner zeigt.
3. Die Ordner `modules/servers/iptvos` und `modules/addons/iptvos` sichern.
4. Das Zip in den WHMCS-Ordner entpacken und die Dateien ersetzen.
5. **Addons › IPTV OS Manager** öffnen: WHMCS aktualisiert dann die Tabellen
   des Addons.

**Erst das Panel aktualisieren:** Eine neue Modulversion, die ein neueres
Panel braucht, wird angezeigt, aber nicht installiert: „IPTV-OS-Modul {new}
braucht Panel-API v{need}, Ihr Panel spricht aber v{api}: Aktualisieren Sie
zuerst Ihr Panel.“ Panel-Updates: [Backups & Updates](./backups-und-updates.md).

---

## 11. Kundenbereich und Willkommens-E-Mail

![Der Kundenbereich (Twenty-One): Zugang und Geräte einrichten (englische Oberfläche)](/whmcs/client-area.png)

Auf der Seite des Service im WHMCS-Kundenbereich sieht der Kunde **Ihr
TV-Zugang** in zwei Karten.

**Die Übersicht:** der Zustand (**Aktiv**, **Test**, **Pausiert**,
**Gesperrt**, **Abgelaufen**), das Paket, der Ablauf mit „in N Tagen“ und einem
Balken der genutzten Laufzeit (gelb in den letzten 7 Tagen, rot nach dem
Ablauf) und die Verbindungen. Die Buttons führen zu den eigenen Seiten von
WHMCS: **Verlängern** (bei einem aktiven Service mit wiederkehrender
Abrechnung), **Upgrade** (wenn das Produkt Upgrades hat) und **Rechnung
bezahlen** statt Verlängern, wenn eine Rechnung offen ist.

**Gerät einrichten:** Tabs mit den Zugangsdaten für jedes Gerät:

| Tab | Was er enthält |
|---|---|
| **Smart TV / IPTV-Apps** | Den Xtream-Login: Server, Benutzername, Passwort, mit Schritten. |
| **M3U** | Die Links für M3U Plus und M3U. |
| **Android & iOS** | Den Login und einen QR-Code für die Player-App. |
| **Enigma2** | Den Installationsbefehl und den Playlist-Link. |
| **MAG** (nur MAG-Produkte) | Die Portal-URL und die hinterlegte MAC-Adresse. |

Jeder Wert hat einen Kopieren-Button, das Passwort **Anzeigen** /
**Ausblenden**, und der QR-Code entsteht in WHMCS; kein fremder Dienst sieht
die Zugangsdaten. Ist die Line pausiert oder abgelaufen, steht statt der
Zugangsdaten ein Hinweis, z. B. „Dieser Dienst ist pausiert.“ mit **Rechnung
ansehen** oder „Ihr Dienst ist abgelaufen.“ mit **Jetzt verlängern**.
**Passwort zurücksetzen** im Menü gibt der Line ein neues Passwort.

Von sich aus trägt der Kundenbereich keinen IPTV-OS-Namen (**Powered by
IPTV OS**, Abschnitt 3). Er sieht in den Themes
Twenty-One, Six und Nexus gleich aus, hell und dunkel, auch auf dem
Smartphone. Er nimmt die Akzentfarbe des Themes; für Six stellst du die
**Akzentfarbe im Kundenbereich** ein (Abschnitt 3). Die Texte gibt es auf
Deutsch, Englisch, Türkisch, Französisch und Spanisch; sie folgen der
WHMCS-Sprache des Kunden, außer **Sprache des Kundenbereichs** legt eine fest.
Die Vorlage `modules/servers/iptvos/templates/overview.tpl` kannst du
umgestalten; ein Update überschreibt sie, heb also eine Kopie auf.

**Die Willkommens-E-Mail** „IPTV access details“ (Schritt 4) hat den Betreff
„Ihre TV-Zugangsdaten“. Sie nennt Server und Benutzernamen und verweist für
Passwort, Playlist-Links und QR-Code auf den Kundenbereich.

---

## 12. Shop: in WHMCS kaufen

Dein Shop kann Käufer statt in den Checkout des Panels in deinen
WHMCS-Warenkorb schicken. WHMCS nimmt dann die Zahlung an und legt die Line wie
oben über die API an. Der Assistent richtet das in Schritt 5 ein. Von Hand:
Im Editor des Shops, Tab **Rechtliches & Support**, Karte **Über einen anderen
Shop verkaufen**, schaltest du **Externer Shop (z. B. WHMCS)** ein, trägst je
Tarif den Bestelllink ein (z. B.
`https://billing.example.com/cart.php?a=add&pid=12&billingcycle=monthly`) und
als **Adresse zum Verlängern** deinen WHMCS-Kundenbereich (z. B.
`https://billing.example.com/clientarea.php?action=services`).

Alle Einstellungen stehen im Kapitel
[Shop, Zahlungen & Newsletter](./shop-und-zahlungen.md#uber-einen-anderen-shop-verkaufen-z-b-whmcs).

### Wer kassiert: Panel oder WHMCS

Eine Line rechnet immer nur eine Stelle ab, nie zwei:

- **Der Shop:** Einen Shop mit eingeschaltetem **Externer Shop (z. B. WHMCS)**
  rechnet allein WHMCS ab. Sein Checkout verkauft nichts, und das Panel nimmt
  für seine Lines keine Verlängerungen, Tarifwechsel, Zusatzverbindungen,
  Restream-Bestellungen oder Gutscheine an. Wird so eine Zahlung trotzdem
  versucht, lehnt das Panel sie ab: „Das wird in unserem Abrechnungsbereich
  bezahlt, nicht hier.“
- **Die Line:** Eine Line, die WHMCS angelegt hat (sie trägt eine
  `external_ref`), rechnet das Panel nie ab, egal zu welchem Shop sie gehört.
  Ihre Kontoseite verlinkt stattdessen auf den Shop. Hat das Panel auf so einer
  Line doch eine Bestellung angenommen, zeigt der Abgleich sie als
  **Panel-Zahlung auf WHMCS-Line** (Abschnitt 9).

Was deine Kunden sehen, hängt am Schalter **Kunden dürfen sich im Panel
anmelden (nur lesen)** (im Assistenten: **Anmeldung der Kunden im Panel**):

| Schalter | Was Kunden sehen |
|---|---|
| **An** (Standard; **Nur lesen**) | Sie melden sich wie bisher an, sehen ihre Lines, Zugangsdaten und Geräte, ändern ihr Passwort und eröffnen Tickets. Statt der Verlängerung zeigt das Konto die Karte **Verlängern und verwalten**: „Diese Line wird in unserem Shop abgerechnet. Verlängern, Tarif wechseln oder Verbindungen hinzufügen können Sie dort.“ Der Button **Im Shop verwalten** öffnet deinen WHMCS-Kundenbereich. |
| **Aus** | Anmelden, Registrieren, E-Mail bestätigen, Passwort vergessen und Passwort zurücksetzen werden alle abgelehnt: „Bitte melden Sie sich in unserem Abrechnungsbereich an, um Ihren Dienst zu verwalten.“ Der Button **Zum Abrechnungsbereich** öffnet deinen WHMCS-Kundenbereich. Noch offene Sitzungen enden. |

Die Adresse des WHMCS-Kundenbereichs ist die **Adresse zum Verlängern** des
Shops. Sie ist Pflicht, sobald der Shop über WHMCS verkauft.

Kostenlose Tests:

- Ist die Anmeldung **an**, können die kostenlosen Tests im Panel bleiben:
  **Kostenlose Tests im Panel lassen**. Der Test wird im Shop angefordert, und
  die Line wird sofort angelegt.
- Ist die Anmeldung **aus**, bietet das Panel keine kostenlosen Tests an, denn
  ein Test braucht ein Kundenkonto im Panel. **Kostenlose Tests im Panel
  lassen** geht dann aus, und Editor und API lehnen es ab, das wieder
  einzuschalten. Biete den Test stattdessen in WHMCS an, als Testprodukt: Der
  Test-Button des Shops verlinkt auf die Adresse des Testpakets in deinem Shop.
- Eine Test-Line bleibt eine eigene Line. Kauft der Kunde danach in WHMCS, legt
  WHMCS über die API eine neue Line an (Abschnitt 6); aus der Test-Line wird
  nicht die gekaufte Line.

Bestellungen, die vor der Umstellung im Checkout des Panels aufgegeben wurden,
bleiben offen; nichts wird storniert. Kunden sehen statt **Jetzt bezahlen**
„Wird hier nicht mehr bezahlt“. Stellst du einen Shop um, sagt dir der Editor,
wie viele solche Bestellungen es gibt.

Ein Einrichtungsprogramm kann dieselben Werte über die API lesen und setzen:
`GET` / `PUT /api/v1/storefront/external-urls` mit `renew_url`,
`panel_trials`, `panel_login` (`readonly` oder `off`) und der Zahl der offenen
Checkout-Bestellungen (`open_orders`). `panel_login: off` zusammen mit
`panel_trials: true` wird abgelehnt.

---

## 13. Die API ein- und ausschalten

| Wo | Schalter | Wirkung |
|---|---|---|
| **Einstellungen › Allgemein** (Team) | **Reseller dürfen die API nutzen** | „Reseller und Sub-Reseller können API-Keys anlegen, etwa um WHMCS anzubinden. Aus: Ihre Keys funktionieren nicht mehr, die Keys des Teams schon. Jedes Konto lässt sich auch einzeln ausschalten.“ Standardmäßig an. |
| **Berechtigungen & Preise** eines Resellers oder seine Reseller-Gruppe | **API-Schlüssel** | „Nutzt die API mit eigenen Schlüsseln (braucht auch Einstellungen › Allgemein › Reseller-API).“ Aus: Seine Keys und die aller Konten darunter funktionieren nicht mehr; ein Konto hat nie mehr als das Konto darüber. |
| **Shop › Shops**, **Shops der Reseller** (Team) | **Reseller dürfen über einen anderen Shop verkaufen** | Reseller-Shops dürfen auf ihren eigenen Shop verlinken. Aus: Ihre Tarife laufen wieder über den Checkout. |

Die Berechtigung **API-Schlüssel** setzen das Team und das Konto direkt darüber
(als **Eigener Wert** oder über die Gruppe); niemand schaltet sein eigenes
Konto. Die Keys des Teams funktionieren immer.

Eine ausgeschaltete API löscht keine Keys. Wieder eingeschaltet, funktionieren
sie wieder.

---

## 14. Die API für eigene Programme

Die vollständige Referenz steht im Panel: **API-Dokumentation** auf der Karte
**API-Keys** öffnet die Seite `/api-docs`. Oben steht die **Reseller-API v1**,
gelesen aus ihrer OpenAPI-Datei, mit Scope, Inhalt, Fehlercodes und einem
curl-Beispiel je Endpunkt. Die Datei selbst kannst du dort herunterladen; sie
liegt auch unter `/api/v1/openapi.json`. Die Beschreibungen der Endpunkte sind
auf Englisch. Darunter steht die **Panel-API**: „Die eigene API des Panels unter
/api/admin. Sie ändert sich mit dem Panel; für Abrechnungssysteme ist die
Reseller-API v1 besser geeignet.“

Das Wichtigste:

- Anmeldung: `Authorization: Bearer ipk_…`. Höchstens 300 Anfragen pro Minute
  und Key. Jede Antwort sagt, wo der Key steht: `X-RateLimit-Limit`,
  `X-RateLimit-Remaining` und `X-RateLimit-Reset` (Sekunden, bis die Minute um
  ist). Darüber kommt 429 mit `Retry-After`, den Sekunden, die du warten sollst.
- „v1 ändert sich nicht: Unbekannte Felder einer Anfrage werden ignoriert,
  Fehler tragen einen festen Code, und Inkompatibles kommt als neue Version.“
- Schick bei jedem schreibenden Aufruf einen `Idempotency-Key`-Header mit
  (Abschnitt 8). Derselbe Key mit anderem Inhalt wird abgelehnt
  (`idempotency_key_reused`). Das Panel bewahrt die erste Antwort verschlüsselt
  auf und wiederholt sie nur für den API-Schlüssel, der den Aufruf gemacht hat;
  ein anderer Schlüssel des Kontos erhält 200 mit
  `"idempotent_replay": "other_key"`:
  Der Aufruf ist erledigt und läuft nicht noch einmal.
- `GET /api/v1/ping` nennt Konto, Rolle, Credits, die Scopes des Keys, die
  Panel-Version und `api_version`, die IP-Liste des Keys und die Adresse, von
  der das Panel dich aufrufen sah, und das WHMCS-Modul, das dieses Panel
  mitbringt (`whmcs_module`).

Endpunkte:

| Endpunkt | Scope | Was er tut |
|---|---|---|
| `ping` | – | Wer der Key ist (siehe oben). |
| `packages`, `credits` | `packages:read`, `credits:read` | Die Pakete und der Credit-Stand. |
| `lines` | `lines:read` / `lines:write` | Lines suchen (über `external_ref` oder `username`), eine Line anlegen. |
| `lines/{id}` | `lines:read` / `lines:write` | Lesen, löschen. |
| `lines/{id}/suspend`, `/unsuspend`, `/renew`, `/change-package`, `/password` | `lines:write` | Wie in Abschnitt 6. `renew` antwortet mit der Line und `charged`, den abgebuchten Credits; eine Line, die nie abläuft, wird mit `line_never_expires` abgelehnt. |
| `addons`, `lines/{id}/addons`, `lines/{id}/addons/{addon}` | `packages:read`, `lines:read` / `lines:write` | Die Zusatzpakete, die das Konto des Schlüssels verkaufen darf; was eine Line hat und bekommen kann, mit dem Preis für die Tage, die sie noch läuft; hinzufügen (`addon_ids`) und entfernen. Die Zusatzpakete einer Line werden mit ihr verlängert: `renew` nennt ihren Preis getrennt als `addons_charged`, zusätzlich zu `charged`. Ohne sie verlängerst du mit `addon_ids: []` oder mit den Ids, die verlängert werden sollen. Kapitel [Pakete](./pakete.md), Abschnitt 7. |
| `lines/{id}/extend` | `lines:write` | Verlängert um `days` (1–3660), ohne Paket und ohne Buchung: für das Team und für Reseller mit einem Unlimited-Plan. Alle anderen verlängern mit einem Paket. |
| `lines/{id}/access` | `lines:read` | Die Zugangsdaten. |
| `lines/{id}/external-ref` | `lines:write` | Verknüpft eine Line mit einem anderen Service, ohne zu buchen. |
| `lines/panel-orders` | `lines:read` | Die offenen und bezahlten Bestellungen des Panels auf Lines mit `external_ref` (für den Abgleich). |
| `storefront/external-urls` | `storefront:write` | Liest und setzt die Shop-Links des Shops (Abschnitt 12). |
| `sso` | `panel:login` | Ein Einmal-Anmeldelink ins Panel, 60 Sekunden gültig. |
| `whmcs-module/download` | `lines:read` | Das Modul-Zip, das dieses Panel mitbringt. |
| `lines/{id}/activity` | `lines:read` | Die Adressen, von denen die Line genutzt wurde: IP, Land, Player, erstes und letztes Mal (höchstens 200). |
| `connections` | `account:read` | Wer gerade schaut: Line, Kanal oder Titel, IP, Land, Server. `?line_id=` für eine Line. |
| `connections/{id}` | `account:admin` | `DELETE` beendet eine Verbindung; der Player darf sich neu verbinden. |
| `channels` | `account:read` | Die Live-Kanäle, seitenweise: Name, Nummer in den Apps, Kategorie, EPG-ID, Catch-up-Tage. Filter `category` und `search`. Für das Team auch `state` und `viewers`, mit dem Filter `status`. |
| `bouquets`, `categories` | `account:read` | Die Bouquets und die Kategorien und wie viel darin ist. |
| `titles` | `account:read` | Filme und Serien, seitenweise. Filter `type` (`movie`, `series`), `search`, `category` und `updated_since` (was seitdem neu ist). |
| `stats` | `account:read` | Lines (aktiv, Test, abgelaufen, ausgesetzt, online) und Zuschauer jetzt; für das Team auch die Kanäle nach Zustand. |
| `servers` | `account:read` | Nur für das Team: jeder Stream-Server mit Zustand, Zuschauern, Last, Bandbreite, Version und Problemen, ohne Adressen. |
| `resellers` | `account:read` / `account:admin` | Die Reseller-Konten unter dir auflisten (`parent_id`, `username`, Seiten mit `after`), eines anlegen. |
| `resellers/{id}` | `account:read` / `account:admin` | Lesen; `PATCH` ändert `disabled` (keine Anmeldung), `lines_paused`, `group_id`, `company`, `notes` (die des Teams), `parent_notes` (die eigenen eines Resellers; jeder liest nur seine). |
| `resellers/{id}/credits` | `account:admin` | `amount` über 0 gibt deine Credits weiter, unter 0 holt sie zurück (höchstens den Stand), mit `note`. |
| `resellers/{id}/prices` | `account:read` / `account:admin` | Der Preis des Kontos je Paket; `PUT` ersetzt alle (je mindestens 0,1 Credit). |

**Kanäle und Titel über die API.** Das Team bekommt alles. Ein Reseller bekommt,
was seine Lines enthalten dürfen: die Bouquets der Pakete, die er verkaufen
darf, und die seiner Lines und der Lines darunter. Ein Paket oder eine Line ohne
Bouquets enthält alles. Quelladressen, Provider und Server stehen in keiner
Antwort, und wie es einem Kanal geht, sieht nur das Team (`status` wird mit
`forbidden` abgelehnt). Ein Staff-Konto braucht das Recht des Bereichs:
**Kanäle**, **Filme & Serien** oder **Server**. Die Seiten funktionieren wie bei
`lines`: `limit` bis 500, und `next_after` der einen Seite ist `after` der
nächsten.

**Reseller über die API.** Es gelten dieselben Regeln wie im Panel: Ein
Reseller sieht seinen ganzen Baum, ändert aber nur die Konten direkt unter ihm
(`direct` in der Antwort), legt Konten nur an, wenn seine Gruppe es darf
(`create_resellers_off`), und nur in den Gruppen, die seine Gruppe anlegen darf
(`group_not_allowed`). Das Team sieht und ändert jedes Reseller-Konto; ein
Staff-Konto braucht das Recht **Reseller**. Einstellungen, Backups, Updates, der
Umzug des Main und die Sicherheit sind nicht in der API: Sie brauchen eine
angemeldete Sitzung.

Fehlercodes:

| Gruppe | Codes |
|---|---|
| Key und Zugang | `unauthorized`, `key_expired`, `forbidden`, `scope_missing`, `ip_not_allowed`, `api_disabled`, `rate_limited` |
| Anfrage | `bad_request`, `not_found`, `conflict`, `idempotency_key_invalid`, `idempotency_key_reused`, `idempotency_in_progress` |
| Lines und Credits | `insufficient_credits`, `package_disabled`, `package_not_allowed`, `delete_lines_off`, `line_banned`, `line_never_expires`, `username_taken`, `mac_taken`, `external_ref_taken`, `trials_off`, `trial_limit`, `trial_min_credits`, `restrictions_off`, `plan_overdue`, `plan_line_limit`, `maintenance_read_only` |
| Reseller | `account_exists`, `create_resellers_off`, `group_not_allowed`, `group_not_found`, `email_disabled` (kein Passwort und das Panel verschickt keine E-Mails), `invalid_amount`, `price_too_low`, `lines_paused_by_team` |
| Panel | `internal_error`, `public_url_missing` (keine PUBLIC_URL für den Anmeldelink von `sso`), `stream_server_unavailable` |

**Webhooks** für Abrechnungssysteme: Neben `line.updated` schickt das Panel
`line.suspended` und `line.unsuspended`, und `credits.low`, wenn das Guthaben
nach einer Line-Buchung unter die Warnschwelle fällt (Abschnitt 7).
Line-Ereignisse tragen die `external_ref`. In `order.*`-Ereignissen und im
`order` eines Line-Ereignisses erhält ein Konto ohne die Berechtigung
**Line-Passwörter sehen** von der Bestellung einer neuen Line die
Bestellnummer (die ersten acht Zeichen) statt der Referenz. Für ein Helpdesk oder ein
Monitoring gibt es `ticket.created` und `ticket.answered`, und für das Team
`channel.down`, `channel.up`, `server.down` und `server.up`. Webhooks einrichten:
[Team & Konto](./team-und-konto.md#_6-7-webhooks).

---

### Überwachung mit Prometheus

`GET /api/admin/engine/metrics` liefert den Zustand aller Stream-Server und
Kanäle in dem Format, das Prometheus und Grafana lesen. Das Panel antwortet aus
den Meldungen, die es ohnehin hat; deine Stream-Server öffnen dafür keinen Port.
Nimm einen Key, der nur liest, angelegt von einem Konto deines Teams, und lege
ihn in die unten genannte Datei:

```yaml
scrape_configs:
  - job_name: iptvos
    scheme: https
    metrics_path: /api/admin/engine/metrics
    authorization:
      credentials_file: /etc/prometheus/iptvos.key
    static_configs:
      - targets: ["panel.muster-tv.example"]
```

Je Server gibt es unter anderem `iptvos_server_up`, Zuschauer, laufende Kanäle,
gesendete Daten, die Auslastung von Prozessor, Speicher und Festplatte und die
Zahl der Probleme; je Kanal `iptvos_channel_up` und seine Zuschauer. Kanäle,
die niemand schaut, werden nur gezählt. Bei sehr vielen laufenden Kanälen lässt
`params: {channels: ["0"]}` die einzelnen Kanäle weg.

### Einblendungen über dem Bild, für eigene Apps

Eine App, die Live-Sender abspielt, kann die [Einblendungen](./lines.md) selbst
zeichnen, so wie der Web-Player. Sie fragt mit den Zugangsdaten der Line, einige
Sekunden nach dem Start eines Senders und dann einmal in der Minute:

```
GET /api/line/cards?username=…&password=…&channel=<ID des Senders>
{"card": {"id": 4, "text": "Wartung am Sonntag", "seconds": 10, "position": "bottom"}}
```

`card` ist `null`, wenn nichts zu zeigen ist. Mit einer Adresse zum Verlängern
steht auch `address` darin. `position` ist `bottom`, `top`, `center`,
`bottom-left`, `bottom-right`, `top-left` oder `top-right`. Eine Einblendung wird
einmal ausgegeben und zählt dann als gesehen. Frag nur, wenn die App sie auch
zeigt: Solange die App einer Line fragt, zeichnen die Stream-Server nichts in das
Bild dieser Line, außer Ankündigungen für ausgewählte Server.

## 15. Wer darf was?

Im Panel:

| Aktion | Team | Reseller |
|---|---|---|
| API-Keys mit Scopes und IP-Liste anlegen | ✓ | ✓ (mit der Berechtigung **API-Schlüssel**) |
| WHMCS anbinden | ✓ (Lines kostenlos) | ✓ (zahlt seinen Preis in Credits) |
| **Warnung bei wenig Credits** | – | ✓ |
| **Reseller dürfen die API nutzen** | Owner und Admin, Mitarbeiter mit **Einstellungen** bearbeiten | – |
| Berechtigung **API-Schlüssel** eines Kontos | ✓ (nicht Betrachter; Mitarbeiter mit **Reseller** auf **Bearbeiten**) | für die Konten direkt darunter |
| **Reseller dürfen über einen anderen Shop verkaufen** | Owner und Admin, Mitarbeiter mit **Shops** oder **Zahlungen** auf **Bearbeiten** | – |

Ein Key hat nie mehr Berechtigungen als sein Konto: Der Key eines Resellers sieht und
ändert nur dessen Lines.

In WHMCS:

| Aktion | Wer |
|---|---|
| IPTV OS Manager öffnen | Die unter **Access Control** angehakten Admin-Rollen |
| Den Assistenten ausführen, **Einstellungen** ändern, das Modul aktualisieren und zurückrollen | Full Administrators |
| Korrekturen und Sammelaktionen, **Jetzt prüfen**, **Testen**, **Als geprüft markieren**, **Im Panel öffnen** | Full Administrators und die Rollen unter **Darf Korrekturen, Sammelaktionen und „Im Panel öffnen“ ausführen** |
| Lines importieren | Full Administrators und die Rollen unter **Darf Lines importieren** |

Jede Aktion in IPTV OS Manager ist mit dem Formular-Token von WHMCS
geschützt: „Das Formular ist abgelaufen. Öffnen Sie die Seite neu und
wiederholen Sie die Aktion.“

---

## 16. Fehlersuche und häufige Fragen

**IPTV OS Manager lässt sich nicht aktivieren.**
WHMCS oder PHP ist zu alt: „Das IPTV-OS-Modul braucht WHMCS 9.0 oder neuer;
das hier ist WHMCS {version}.“ oder „Das IPTV-OS-Modul braucht PHP 8.2 oder
neuer; dieser Server hat PHP {version}.“ Aktualisiere WHMCS auf 9.0 oder 9.1,
PHP auf 8.2, 8.3 oder 8.4.

**Test Connection meldet „Aktualisieren Sie zuerst Ihr Panel“.**
Die API des Panels ist älter, als das Modul braucht. Aktualisiere das Panel
oder nimm das Modul, das das Panel anbietet (**Mein Konto › API-Keys ›
WHMCS-Modul**).

**Test Connection oder der Assistent meldet, dem Key fehlen Scopes.**
Der Key wurde mit **Nur lesen** oder mit **Eigene** ohne die Line-Scopes
angelegt. Öffne im Panel **Key bearbeiten** und wähl **WHMCS /
Provisioning**, oder leg damit einen neuen Key an.

**Jede Bestellung scheitert mit „Dieser API-Key darf nicht von … aus benutzt
werden.“**
WHMCS ruft von einer Adresse aus an, die nicht in der Liste des Keys steht.
Trag die gezeigte Adresse unter **Erlaubte IP-Adressen** ein oder prüf sie im
Schritt 1 des Assistenten (**Freigabeliste prüfen**). Die abgelehnten Aufrufe
stehen im Audit-Log des Panels.

**Bestellungen scheitern mit „Die API ist für dieses Konto ausgeschaltet.“**
Die Einstellung **Reseller dürfen die API nutzen** des Betreibers oder die
Berechtigung **API-Schlüssel** deines Kontos oder eines Kontos darüber ist aus
(Abschnitt 13).

**Der Assistent kann den Shop nicht auf WHMCS umstellen.**
Entweder fehlt dem Key `storefront:write` (mit **Key bearbeiten** ergänzen),
oder die **System URL** von WHMCS ist keine https-Adresse (**System Settings ›
General Settings**).

**Testbestellung ausführen ist aus.**
Das Panel hat für dieses Konto kein kostenloses Testpaket. Leg eines an (siehe
[Pakete](./pakete.md)) oder lass den Test weg.

**Eine Verlängerung scheiterte mit `insufficient_credits`.**
Lade Credits auf und führe im Dienst noch einmal **Renew** aus. Weil die
Verlängerung an der bezahlten Rechnung hängt, läuft sie genau einmal, auch wenn
du mehrmals klickst.

**Ich habe eine Line im Panel von Hand gelöscht. Was macht WHMCS?**
**Renew** oder **Suspend** scheitern dann, und **Terminate** zählt die fehlende
Line als erledigt. Der Abgleich zeigt den Service als **Keine Line**: **Im
Panel anlegen** legt eine neue Line an (kostet Credits).

**Der Abgleich zeigt „Panel-Zahlung auf WHMCS-Line“.**
Jemand hat im Panel für eine Line bezahlt, die WHMCS abrechnet, z. B. eine
Bestellung von vor der Umstellung des Shops. Prüf die Bestellung im Panel,
erstatte sie dort, wenn nötig, und klick dann **Als geprüft markieren**.

**Das Update mit einem Klick ist nicht gelaufen.**
Die Meldung nennt den Grund, z. B. „die Release-Signatur passt nicht zum
Release-Key von IPTV OS“ oder „der Download hat nicht den signierten
SHA-256“. Das Modul ist unverändert. Installier dieses Zip nicht von Hand;
frag das Team des Panels.

**Ändert ein Upgrade das Ablaufdatum?**
Nein. Nur **Renew** hängt Tage an. **Change Package** bucht nur den Unterschied
für die Restlaufzeit.

**Was gibt es in dieser Version nicht?**
Erwachseneninhalte und zusätzliche Verbindungen als konfigurierbare Optionen:
Die Reseller-API v1 hat dafür noch kein Feld.

**Kann ich die API ohne WHMCS nutzen?**
Ja. Jedes Abrechnungssystem und jedes Skript kann die Reseller-API v1 mit
demselben Key nutzen; die Referenz steht unter `/api-docs` (Abschnitt 14).
