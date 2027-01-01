---
description: "Teammitglieder mit eigenen Rollen in IPTV OS anlegen, dein Konto mit 2FA und Passkeys sichern, API-Keys und Webhooks nutzen, das Audit-Log lesen."
---

# Team, Mein Konto und Audit-Log

Unter **Einstellungen › Team** legst du fest, wer außer dir im Admin-Panel
arbeitet und was er dort darf. Unter **Mein Konto** pflegt jedes Konto sein
eigenes Profil, sein Passwort, die Zwei-Faktor-Anmeldung, Passkeys, API-Keys und
Webhooks. Das **Audit-Log** zeigt dir hinterher, wer was geändert hat.

Das durchgehende Beispiel: Du bist der Owner deines Panels. Eine neue
Support-Kraft soll unter dem Benutzernamen `support1` Lines verlängern und
Problemmeldungen beantworten, aber nichts an Kanälen oder Einstellungen ändern.
Dazu sichert dein Abrechnungssystem neue Lines über einen API-Key an, und du
schaust am Ende im Audit-Log nach, was `support1` am ersten Tag getan hat.

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **Team** | Alle Konten, die im Admin-Panel arbeiten: Owner, Admin, Mitarbeiter, Betrachter. Reseller gehören nicht dazu. |
| **Rolle** | Legt grob fest, was ein Team-Konto darf. |
| **Berechtigungen** | Nur bei **Mitarbeiter**: pro Bereich **Keine**, **Lesen** oder **Bearbeiten**. |
| **Einladung** | Eine E-Mail mit einem Link, über den die Person ihr eigenes Passwort wählt. |
| **2FA** | Zwei-Faktor-Authentifizierung: nach dem Passwort noch ein Code aus einer Authenticator-App. |
| **Passkey** | Anmeldung mit Touch ID, Face ID, Windows Hello, einem Telefon oder einem Sicherheitsschlüssel. |
| **API-Key** | Ein Schlüssel, mit dem Programme (z. B. WHMCS) das Panel in deinem Namen bedienen. |
| **Webhook** | Das Panel ruft eine Adresse deines Servers auf, wenn etwas passiert, z. B. eine Line verlängert wird. |
| **Audit-Log** | Das Protokoll aller Änderungen und Anmeldungen. |

Die Kurzform:

> **Nur der Owner legt Team-Konten an. Gib jedem sein eigenes Konto mit so
> wenig Berechtigungen wie nötig, schalte 2FA oder einen Passkey ein und schau bei
> Fragen ins Audit-Log.**

---

## 2. Die Rollen

| Rolle | Was sie darf |
|---|---|
| **Owner** | alles, einschließlich Admin-Konten. Nur der Owner legt Team-Konten an, ändert Rollen und Berechtigungen, sieht **Wartung › Backups** und **Wartung › Updates** und ändert die Zugangscodes. |
| **Admin** | alles außer den Funktionen des Owners. Legt Reseller an, aber keine Team-Konten. |
| **Mitarbeiter** | nur die Bereiche, die du ihm unter **Berechtigungen** freigibst. |
| **Betrachter** | nur Lesezugriff. Sieht keine Passwörter und keine Playlist-Links. Das Audit-Log und die Logs bleiben für ihn zu. |

Ein Panel braucht immer mindestens einen aktiven Owner. Den letzten Owner kannst
du weder herabstufen noch deaktivieren oder löschen: „Mindestens ein aktiver Owner
muss erhalten bleiben.“

> **Hinweis:** Die Beschreibungen, die das Panel unter der Team-Liste zu den
> Rollen zeigt, sind kürzer. Beim Admin steht dort nur „Benutzer, Kanäle,
> Kategorien und Bouquets verwalten“; tatsächlich darf er deutlich mehr (siehe
> oben).

### Berechtigungen für Mitarbeiter

Für einen **Mitarbeiter** stellst du jeden Bereich auf **Keine**, **Lesen** oder
**Bearbeiten**:

| Bereich | Umfasst |
|---|---|
| **Lines & Pakete** | Kunden, Verlängern, Zugangsdaten |
| **Kanäle** | Kanäle, Kategorien, Bouquets, Provider, EPG |
| **Filme & Serien** | Bibliotheken, Filme, Serien, 24/7-Kanäle |
| **Anfragen & Meldungen** | Titelwünsche und Problemmeldungen von Kunden |
| **Live-Verbindungen** | Wer schaut was; Zuschauer trennen |
| **Server** | Load Balancer, Systemstatus |
| **Reseller** | Reseller-Konten und ihre Credits |
| **Zahlungen** | Bestellungen, Credit-Pakete, 11Pay-Einrichtung |
| **Shops** | Shops mit ihren Seiten und Domains |
| **Einstellungen** | Panel-Einstellungen, Benachrichtigungen, Logs |
| **Audit-Log** | Wer hat was geändert |

Dabei gilt:

- „Dashboard und Statistiken sind immer sichtbar.“
- **Bearbeiten** schließt **Lesen** ein.
- Die Berechtigung **Zahlungen** öffnet auch die Shops.
- Die Berechtigung **Reseller** zeigt auch die Team-Liste, ändern kann der Mitarbeiter
  dort nichts.
- Funktionen des Owners (Team-Konten, Backups, Updates, Zugangscodes,
  Release-Kanal usw.) öffnet keine Berechtigung.
- Neue Mitarbeiter bekommen als Vorgabe **Lines & Pakete** und
  **Anfragen & Meldungen** zum Bearbeiten und **Live-Verbindungen** zum Lesen.

Welche Berechtigungen du für die einzelnen Seiten brauchst, steht am Ende jedes Kapitels
im Abschnitt „Wer darf was?“.

---

## 3. Die Team-Liste

**Einstellungen › Team** zeigt alle Team-Konten: „Panel-Konten deines Teams:
Inhaber, Admins, Mitarbeiter mit eingeschränkten Berechtigungen und reine Betrachter.“

| Spalte | Inhalt |
|---|---|
| **Benutzername** | Dein eigenes Konto trägt das Kennzeichen **Du**. |
| **Rolle** | Owner, Admin, Mitarbeiter oder Betrachter |
| **Status** | **Aktiv**, **Deaktiviert** oder **Nicht bestätigt** |
| **2FA** | **An** oder **Aus** |
| **Letzte Anmeldung** | oder **Nie angemeldet** |
| **Aktionen** | das Menü pro Konto (Abschnitt 5) |

Oben suchst du nach Namen. Unter der Tabelle stehen die Rollen mit ihrer
Beschreibung.

---

## 4. Ein Teammitglied anlegen

Nur der Owner sieht den Button **Neues Teammitglied**. So legst du im Beispiel
`support1` an:

1. **Einstellungen › Team › Neues Teammitglied** öffnen.
2. Unter **Rolle** **Mitarbeiter** wählen (das ist die Vorgabe). Darunter steht
   die Beschreibung der gewählten Rolle.
3. **Benutzername** eingeben: `support1`. Erlaubt sind 3 bis 32 Zeichen aus
   Buchstaben, Ziffern, `_`, `.` und `-`.
4. Unter **Zugriff** wählen, wie die Person an ihr Passwort kommt:
   - **Einladung senden** (Vorgabe): „Die Person erhält eine E-Mail mit einem
     Link (72 h gültig), um ein eigenes Passwort zu wählen.“
   - **Passwort jetzt festlegen**: „Mindestens 10 Zeichen. Das Passwort gibst
     du selbst weiter.“

   Die Wahl gibt es nur, wenn der E-Mail-Versand eingerichtet ist (Kapitel
   [Einstellungen](./einstellungen.md), E-Mail). Sonst legst du das Passwort
   immer selbst fest.
5. **E-Mail** eintragen. Bei einer Einladung geht sie an diese Adresse, sonst
   dient sie „für Passwort-Zurücksetzen und Benachrichtigungen“. Die Person kann
   sich auch mit der E-Mail-Adresse statt dem Benutzernamen anmelden.
6. Unter **Berechtigungen** für `support1` einstellen:
   - **Lines & Pakete**: **Bearbeiten**
   - **Anfragen & Meldungen**: **Bearbeiten**
   - **Live-Verbindungen**: **Lesen**
   - alles andere: **Keine**
7. Optional **Notizen** eintragen, z. B. „Frühschicht“. „Sieht nur dein Team.“
8. Unten steht eine Zusammenfassung, z. B. „support1 erhält eine Einladung an
   …“. Auf **Einladung senden** bzw. **Erstellen** klicken.

Klappt der Versand, meldet das Panel „Einladung an {email} gesendet.“ Steht
stattdessen nur „Gespeichert.“, ist die E-Mail nicht angekommen. Das Konto gibt
es dann trotzdem, aber ohne Passwort. Schick die Einladung über das Menü des
Kontos erneut (Abschnitt 5), sobald der E-Mail-Versand läuft.

Ein Passwort muss 10 bis 72 Zeichen lang sein und darf nicht dem Benutzernamen
oder der E-Mail-Adresse entsprechen. Der Link aus einer Einladung gilt 72
Stunden und nur einmal.

---

## 5. Konten verwalten

Das Menü **Aktionen** eines Kontos hat diese Einträge. Für dein eigenes Konto
gibt es keine; das bearbeitest du unter **Mein Konto**.

| Aktion | Was passiert |
|---|---|
| **Bearbeiten** | **Notizen**, der Schalter **Konto deaktivieren** und bei Mitarbeitern die **Berechtigungen** |
| **Zu {role} machen** | ändert die Rolle sofort, ohne Rückfrage. Nur der Owner. |
| **Einladung senden** | schickt einen neuen Link zum Passwort-Setzen (nur mit E-Mail-Versand). Funktioniert auch bei aktiven Konten, z. B. wenn jemand sein Passwort vergessen hat. |
| **2FA zurücksetzen** | „Entfernt die Zwei-Faktor-Authentifizierung von {name} (z. B. bei verlorenem Handy) und meldet das Konto ab.“ Dabei werden auch alle Passkeys des Kontos gelöscht. Erscheint nur, wenn 2FA an ist. |
| **Konto deaktivieren** | „{name} wird sofort abgemeldet und kann sich erst nach erneuter Aktivierung wieder anmelden.“ Rückgängig mit **Konto aktivieren**. |
| **Löschen** | „Das Konto kann sich nicht mehr anmelden. Das kann nicht rückgängig gemacht werden.“ |

Gut zu wissen:

- Dein eigenes Konto kannst du weder herabstufen noch deaktivieren oder löschen:
  „Diese Aktion ist für das eigene Konto nicht möglich.“
- Setzt jemand über eine Einladung ein neues Passwort, meldet das Panel alle
  seine Sitzungen ab und **löscht alle seine API-Keys**. Programme, die mit
  diesen Keys arbeiten, brauchen danach neue.
- Machst du ein Konto zum **Mitarbeiter**, prüfe danach unter **Bearbeiten** die
  **Berechtigungen** und speichere sie bewusst (Abschnitt 9).
- Wer das Team verlässt, bekommt besser **Konto deaktivieren** als **Löschen**:
  Seine Einträge im Audit-Log bleiben so eindeutig zuzuordnen, und du kannst es
  bei Bedarf wieder aktivieren.

---

## 6. Mein Konto

**Mein Konto** erreichst du unten im Menü links über deinen Namen und deine Rolle
und oben rechts über deinen Namen. Jedes Konto bearbeitet hier nur sich selbst, auch Reseller. Die
Seite besteht aus Karten, nicht aus Tabs.

### 6.1 Profil

| Feld | Bedeutung |
|---|---|
| **Benutzername** | „Dein Name im Panel. Du kannst dich auch mit deiner E-Mail-Adresse anmelden.“ |
| **E-Mail** | für Passwort-Links und Benachrichtigungen |
| **Sprache** | „Wird auch für E-Mails verwendet, die du vom Panel erhältst.“ Wird sofort gespeichert. |

Benutzername und E-Mail änderst du nur mit deinem Passwort (Feld **Aktuelles
Passwort**). Dazu
siehst du deine Rolle, die letzte Anmeldung und seit wann es das Konto gibt.

### 6.2 Passwort

**Passwort ändern** fragt nach **Aktuelles Passwort**, **Neues Passwort** und
**Passwort wiederholen**. „Mindestens 10 Zeichen. Eine Passphrase
aus mehreren Wörtern eignet sich gut.“ Eine Anzeige zeigt, wie stark das Passwort
ist.

„Eine Änderung meldet dich auf allen anderen Geräten ab.“ Deine API-Keys bleiben
dabei erhalten.

### 6.3 Zwei-Faktor-Authentifizierung (2FA)

„Schütze dein Konto mit einem Code aus Google Authenticator, Authy, 1Password und
ähnlichen Apps.“

1. **2FA aktivieren** klicken.
2. „Installiere eine Authenticator-App“.
3. „Scanne diesen QR-Code mit der App“. Geht das nicht: „Scannen nicht möglich?
   Gib diesen Schlüssel manuell ein:“
4. „Gib den 6-stelligen Code aus der App ein“ und **Aktivieren** klicken. Für
   die Schritte hast du 10 Minuten.
5. Das Panel zeigt 10 **Wiederherstellungscodes**: „Speichere diese Codes jetzt
   (Passwortmanager oder Ausdruck). Sie werden nur einmal angezeigt und
   funktionieren jeweils einmal.“ Kopiere oder lade sie herunter und klicke
   **Ich habe sie gespeichert**.

Ist 2FA an, zeigt die Karte, wie viele Codes noch übrig sind. **Neue
Wiederherstellungscodes** ersetzt alle alten, **Ausschalten** schaltet 2FA ab;
beides fragt nach deinem Passwort.

Hast du Handy und Codes verloren, setzt der Owner unter **Einstellungen › Team**
deine 2FA zurück (Abschnitt 5).

### 6.4 Passkeys

„Touch ID, Face ID, Windows Hello, ein Telefon oder ein Sicherheitsschlüssel –
einer pro Gerät.“ Ein Passkey meldet dich ohne Passwort an oder ersetzt den Code
nach dem Passwort.

1. Bei **Passkeys** auf **Verwalten** klicken.
2. **Passkey hinzufügen**, im Feld **Name** einen Namen wählen („Damit du
   weißt, welches Gerät es ist“), dein Passwort eingeben und **Passkey
   erstellen**.
3. Dein Gerät fragt nach Fingerabdruck, Gesicht oder PIN.

Hast du noch keine Wiederherstellungscodes, bekommst du mit dem ersten Passkey
10 Stück. **Entfernen** löscht einen Passkey, ebenfalls mit Passwort. Umbenennen
lässt sich ein Passkey im Panel nicht.

### 6.5 Andere Sitzungen

**Andere Sitzungen abmelden** „Melde alle anderen Browser und Geräte ab, die dein
Konto nutzen.“ „Auf diesem Gerät bleibst du angemeldet.“ Eine Liste der
Sitzungen gibt es nicht.

### 6.6 API-Keys

„Für deinen Shop, dein Abrechnungssystem (z. B. WHMCS) oder Skripte. Ein Key hat
nie mehr Berechtigungen als dein Konto.“ Daneben öffnet **API-Dokumentation** die
Beschreibung aller Schnittstellen im Panel.

Im Beispiel legst du einen Key für dein Abrechnungssystem an:

1. **Neuer API-Key** klicken.
2. **Name** eingeben, z. B. `Abrechnung`: „Wo der Key verwendet wird, damit du
   ihn später wiedererkennst.“
3. Unter **Was der Key darf** eine Vorlage wählen (Tabelle unten). Für WHMCS
   ist das **WHMCS / Provisioning**.
4. Optional unter **Erlaubte IP-Adressen**: „Eine IP oder ein CIDR-Bereich pro
   Zeile, z. B. dein WHMCS-Server. Leer = jede Adresse. Aufrufe von anderen
   Adressen werden abgelehnt und im Audit-Log vermerkt.“
5. Unter **Läuft ab** wählen, wie lange der Key funktioniert: **Nie** (Standard),
   **30 Tage**, **60 Tage**, **90 Tage** oder **1 Jahr**. „Danach funktioniert der
   Key nicht mehr, und Aufrufe damit werden abgelehnt. Du bekommst eine E-Mail,
   wenn ein genutzter Key in 7 Tagen abläuft.“
6. **Erstellen** und den Key kopieren: „Kopiere den Key jetzt – er wird nur
   einmal angezeigt. Behandle ihn wie ein Passwort.“

| Vorlage | Was der Key darf |
|---|---|
| **Voll** (Standard) | „Alles, was dein Konto darf, auch Unterkonten, Credit-Überweisungen und Webhooks.“ |
| **WHMCS / Provisioning** | „Für ein Abrechnungssystem: Lines anlegen, ändern, verlängern und löschen, Pakete und Credit-Stand lesen. Keine Unterkonten, Credit-Überweisungen oder Webhooks.“ |
| **Nur lesen** | „Liest alles, was dein Konto sehen darf, ändert nichts.“ |
| **Eigene** | „Nur die unten angehakten Scopes.“ |

Hinter den Vorlagen stehen die Scopes, die du auch einzeln anhaken kannst:

| Scope | Erlaubt |
|---|---|
| `lines:read` | „Lines auflisten, Details und Zugangsdaten lesen“ |
| `lines:write` | „Lines anlegen, ändern, verlängern und löschen (bucht Credits ab)“ |
| `packages:read` | „Pakete lesen“ |
| `credits:read` | „Credit-Stand lesen“ |
| `account:read` | „Alles andere lesen, was dein Konto sehen darf: Statistiken, Verbindungen, Audit-Log, Tickets …“ |
| `account:admin` | „Alles andere ändern: Unterkonten, Credit-Überweisungen, Webhooks und der Rest des Panels, den dein Konto nutzen darf (schließt das Lesen ein)“ |

Die Liste zeigt pro Key den Anfang, seine Vorlage, **IP-beschränkt ({n})**, wenn
er eine IP-Liste hat, **Läuft ab am {date}**, wenn er ein Ende hat (gelb in der
letzten Woche, rot **Abgelaufen**, wenn es vorbei ist), und „zuletzt verwendet
{time} von {ip}“ oder „nie verwendet“. Der Stift (**Key bearbeiten**) ändert
Scopes, Adressen und das Ende (**Beibehalten** lässt es, wie es ist; eine neue
Laufzeit zählt ab heute); der Key bleibt derselbe. **Widerrufen** sperrt einen Key sofort: „Programme, die diesen
Key nutzen, funktionieren sofort nicht mehr.“

Keys aus der Zeit vor den Scopes funktionieren weiter: Ein früherer Nur-lesen-Key
ist jetzt **Nur lesen**, jeder andere **Voll**.

Gut zu wissen:

- Ein abgelaufener Key bekommt „Dieser API-Key ist abgelaufen. Gib ihm unter Mein
  Konto › API-Keys eine neue Laufzeit oder leg einen neuen an.“ (in der API: `key_expired`). Gib ihm unter
  **Key bearbeiten** eine neue Laufzeit, dann funktioniert er wieder.
- Ruft ein Key etwas außerhalb seiner Scopes auf, bekommt er „Dieser API-Key
  darf das nicht: Er braucht den Scope {scope}.“ Ein Aufruf von einer Adresse
  außerhalb der Liste bekommt „Dieser API-Key darf nicht von {ip} aus benutzt
  werden.“ und wird im Audit-Log vermerkt.
- Bei Resellern kann der Betreiber oder das Konto darüber die API ausschalten.
  Die Karte zeigt dann „Die API ist für dein Konto ausgeschaltet, deine Keys
  funktionieren deshalb nicht. Frag das Konto über dir oder das Team des
  Panels.“ Mehr im Kapitel
  [API & WHMCS](./api-und-whmcs.md#_13-die-api-ein-und-ausschalten).
- Reseller finden auf dieser Karte auch die **Warnung bei wenig Credits**:
  Unter der dort eingestellten Zahl Credits bekommen sie eine E-Mail und den
  Webhook `credits.low`. Mehr im Kapitel
  [API & WHMCS](./api-und-whmcs.md#warnung-bei-wenig-credits).
- Bis zu 20 Keys pro Konto, jeder mit höchstens 300 Anfragen pro Minute.
- Keys laufen nicht ab. Widerrufe sie, wenn du sie nicht mehr brauchst.
- Was ein Programm mit einem Key ändert, steht im Audit-Log unter deinem Namen
  mit dem Zusatz „(API: Name des Keys)“.
- Keys legst du nur im Browser an, nicht mit einem anderen Key.
- Setzt du dein Passwort über einen Link aus einer E-Mail neu, sind alle Keys
  weg (Abschnitt 5).

### 6.7 Webhooks

„Dein Server wird aufgerufen, wenn Lines erstellt, verlängert werden oder
ablaufen, Bestellungen bezahlt werden … (signiert mit HMAC-SHA256).“

1. **Webhook hinzufügen** klicken.
2. Die **URL** deines Servers eintragen: „Eine öffentliche http(s)-Adresse;
   Adressen im eigenen Netzwerk des Servers werden abgelehnt.“
3. Optional eine **Notiz**.
4. Unter **Ereignisse** wählen, wofür das Panel anruft. „Keines ausgewählt = alle
   Ereignisse.“
5. **Aktiviert** anlassen und speichern.
6. Das **Signatur-Secret** wird nur einmal angezeigt. Kopiere es in dein
   Programm.

Die Ereignisse:

| Ereignis | Wann |
|---|---|
| `line.created` | eine Line wurde erstellt, auch durch einen Kauf im Shop (dann mit der Referenz der Bestellung in `order`) |
| `line.updated` | eine Line wurde geändert |
| `line.extended` | eine Line wurde verlängert; bei einem Kauf im Shop steht in `order` die Bestellung |
| `line.deleted` | eine Line wurde gelöscht |
| `line.expiring` | eine Line läuft in 7, in 3 und in 1 Tag ab (`days_left`); jeweils einmal, und keins in der ersten Hälfte der Laufzeit |
| `line.expired` | eine Line ist abgelaufen |
| `line.suspended` | eine Line wurde ausgesetzt |
| `line.unsuspended` | eine ausgesetzte Line wurde wieder eingeschaltet |
| `credits.low` | eine Line-Buchung (Anlegen, Verlängern oder Paketwechsel, im Panel oder über die API) brachte das Guthaben unter die Warnschwelle; einmal je Unterschreiten, nicht bei Shop-Bestellungen oder Credit-Überweisungen |
| `order.paid` | eine Bestellung wurde bezahlt |
| `order.pending` | eine manuelle Bestellung wartet auf Zahlung |
| `customer.registered` | ein Kunde hat sich registriert |
| `ticket.created` | ein Support-Ticket wurde eröffnet |
| `ticket.answered` | ein Support-Ticket wurde beantwortet (nicht bei internen Notizen) |
| `channel.down` | ein Kanal ist ausgefallen; einmal je Ausfall, zusammen mit dem Alarm, ein kurzer Aussetzer schickt also nichts |
| `channel.up` | der Ausfall ist vorbei; `reason` sagt, wie: `playing` (er läuft wieder), `off` (gestoppt, abgeschaltet oder gelöscht) oder `quiet` (seit einem Tag kein neuer Fehler) |
| `server.down` | ein Stream-Server antwortet nicht, zusammen mit dem Alarm |
| `server.up` | der Stream-Server antwortet wieder oder wurde aus dem Panel entfernt |

Jeder Aufruf trägt die Kopfzeilen `X-IPTVOS-Event`, `X-IPTVOS-Delivery` und
`X-IPTVOS-Signature` (HMAC-SHA256 mit dem Secret). Antwortet dein Server nicht
erfolgreich, versucht das Panel es noch zweimal, nach 30 Sekunden und nach
5 Minuten. Ein wiederholter Aufruf kann deshalb nach einem späteren Ereignis
ankommen: `created` im Aufruf sagt, wann es passiert ist, und
`X-IPTVOS-Delivery` bleibt bei jedem Versuch gleich. Ist der Webhook inzwischen
abgeschaltet oder gelöscht oder sein Konto deaktiviert, folgt kein weiterer
Versuch. Ein Server, der langsam antwortet, hält die anderen Webhooks nicht
auf; je Webhook warten bis zu 5.000 Ereignisse.

Wartende Ereignisse und Versuche überstehen einen Neustart des Panels; was älter
als 24 Stunden ist, verfällt. Einen Aufruf, den der Neustart unterbrochen hat,
macht das Panel noch einmal, dasselbe Ereignis kann also doppelt ankommen:
Vergleiche `X-IPTVOS-Delivery`.

Pro Webhook gibt es:

- **Testen**: schickt ein Ereignis `ping` und meldet „Zugestellt (HTTP
  {status})“ oder „Nicht zugestellt: …“.
- **Zustellungen**: die letzten 50 Aufrufe mit Ergebnis.
- **Neues Secret**: erzeugt ein neues Secret, das alte gilt dann nicht mehr.
- **Löschen**.

Jedes Konto kann bis zu 20 Webhooks anlegen. Die Webhooks eines deaktivierten
Kontos bekommen keine Ereignisse. Die Webhooks eines Resellers bekommen die
Ereignisse seiner eigenen Lines und der Lines darunter und der Tickets, die er
lesen darf; die Webhooks des Teams bekommen alle. Die Kanal- und
Server-Ereignisse sind nur für das Team und werden Resellern nicht angeboten.
Ein Staff-Konto bekommt Kanal-, Server- und Ticket-Ereignisse nur mit dem Recht
**Kanäle**, **Server** oder **Anfragen & Meldungen**. Ein Ticket-Ereignis enthält Betreff und
Status, nicht das Geschriebene. Das Team sieht in dieser Karte auch die Webhooks der Reseller, die Rolle
**Viewer** nicht.

Die Karte lädt die Liste über den Bereich **Einstellungen**. Ein Mitarbeiter ohne
diese Berechtigung kann hier keine Webhooks anlegen.

### 6.8 Für Reseller

Reseller sehen dieselben Karten und dazu ihre Geschäftsdaten (Firma, DNS), ihre
Credits mit Verlauf und ihr Branding. Mehr dazu im Kapitel
[Das Reseller-Panel](./reseller-panel.md).

---

## 7. Das Audit-Log

**Einstellungen › Audit-Log**: „Jede Änderung im Panel und jede Anmeldung: wer,
was, wann, von wo. Passwörter und Keys werden nie gespeichert.“

Aufgezeichnet werden:

- jede Änderung, die über das Panel oder die API läuft,
- Anmeldungen, fehlgeschlagene Anmeldungen und fehlgeschlagene 2FA-Codes,
  Abmeldungen sowie hinzugefügte und entfernte Passkeys.

Nicht aufgezeichnet wird reines Ansehen, also z. B. das Öffnen einer Liste.

Über der Liste zeigt eine Karte das Log als Ganzes:

| Wert | Bedeutung |
|---|---|
| **Einträge** | Wie viele Einträge das Log enthält. |
| **Größe** | Wie viel Platz es in der Datenbank belegt. |
| **Älteste** | Das Datum des ältesten Eintrags. |
| **Aufbewahrt** | Wie lange Einträge bleiben, z. B. „90 Tage“ oder „unbegrenzt“. **Ändern** öffnet **Einstellungen › Daten & Logs**. |

Jeder Eintrag zeigt Benutzer, Rolle, Aktion, Ziel und Zeit. Hat ein Eintrag nur
die Nummer des Ziels gespeichert, zeigt die Liste den heutigen Namen des Ziels
kursiv („Sein heutiger Name (der Eintrag hatte nur die Nummer)“). Eine Änderung
an vielen Einträgen auf einmal zeigt, wie viele es waren, z. B. „(25 Einträge)“.

Ein Klick öffnet die Details:

- die geschickten Daten; Felder wie Passwörter erscheinen dort als `***`,
- Datum und Uhrzeit, IP und HTTP-Status („IP {ip} · HTTP {status}“),
- die Anfrage, also Methode und Pfad, z. B. `POST /api/admin/lines`,
- der Browser oder die App, von der sie kam, z. B. „Chrome · Windows“.

So findest du im Beispiel heraus, was `support1` getan hat:

1. **Einstellungen › Audit-Log** öffnen.
2. Unter **Alle Benutzer** `support1` wählen.
3. Im Zeitraum-Feld (anfangs **Beliebig**) **Letzte 24 h** wählen.
4. Optional unter **Alle Bereiche** z. B. **Lines** wählen oder oben „Benutzer,
   Aktion, Ziel, IP suchen“ nutzen.

Pro Seite stehen 100 Einträge, mit **Neuer** und **Älter** blätterst du.
Dazwischen steht „Seite {page} von {pages} · {n} Einträge“; {n} zählt die
Einträge, die zu deinen Filtern passen.

### Wie lange Einträge bleiben

Unter **Einstellungen › Daten & Logs** stellst du bei **Audit-Log** ein, wie
viele Tage die Einträge aufbewahrt werden. Die Vorgabe ist 90 Tage, „0 Tage = für
immer behalten.“ Ältere Einträge löscht das Panel alle 6 Stunden. **Dieses Log
leeren** kann nur der Owner. Mehr dazu im Kapitel
[Einstellungen](./einstellungen.md), Abschnitt 11.

Der Owner kann Einträge auch direkt auf der Seite **Audit-Log** löschen: Im Feld
neben den Werten **Älter als 30 Tage**, **Älter als 90 Tage**, **Älter als 180
Tage**, **Älter als 365 Tage** oder **Alle Einträge** wählen, dann **Löschen**
klicken und bestätigen. „Die Einträge werden endgültig gelöscht. Ein Eintrag über
die Bereinigung bleibt stehen.“

---

## 8. Wer darf was?

| Aktion | Owner | Admin | Mitarbeiter | Betrachter |
|---|---|---|---|---|
| Team-Liste ansehen | ✓ | ✓ | Bereich **Reseller**, lesen | ✓ |
| Team-Konten anlegen, Rollen und Berechtigungen ändern | ✓ | – | – | – |
| Team-Konten deaktivieren, löschen, **2FA zurücksetzen** | ✓ | – | – | – |
| **Mein Konto**: Profil, Passwort, 2FA, Passkeys, API-Keys | ✓ | ✓ | ✓ | ✓ |
| **Mein Konto**: Webhooks | ✓ | ✓ | Bereich **Einstellungen**, schreiben | – |
| Audit-Log ansehen | ✓ | ✓ | Bereich **Audit-Log** | – |
| Aufbewahrung einstellen | ✓ | ✓ | Bereich **Einstellungen**, schreiben | – |
| Audit-Log leeren, alte Einträge löschen | ✓ | – | – | – |

Ein API-Key hat nie mehr Berechtigungen als das Konto, zu dem er gehört; seine Scopes
können sie nur einschränken (mit **Nur lesen** nur die Leserechte).

---

## 9. Häufige Fragen

**Die neue Kollegin hat keine Einladung bekommen.**
Prüfe unter **Einstellungen › E-Mail**, ob der Versand funktioniert, und wähle
dann im Menü ihres Kontos **Einladung senden**. Der Link gilt 72 Stunden. Hast du
beim Anlegen nur „Gespeichert.“ gesehen, ist die erste E-Mail nicht rausgegangen.

**Ein Mitarbeiter sieht einen Menüpunkt nicht.**
Ihm fehlt die Berechtigung für diesen Bereich. Öffne bei seinem Konto **Bearbeiten** und
stell den Bereich auf **Lesen** oder **Bearbeiten**.

**Ich habe ein Konto zum Mitarbeiter gemacht. Welche Berechtigungen hat es jetzt?**
Nach einem Rollenwechsel hat das Konto meist noch keine gespeicherten Berechtigungen und
damit keinen Bereich. Der Dialog **Bearbeiten** zeigt aber
die Vorgabe für neue Mitarbeiter (Lines & Pakete und Anfragen & Meldungen
bearbeiten, Live-Verbindungen lesen) an. Erst wenn du speicherst, gelten diese
Berechtigungen. Stell sie also bewusst ein und speichere.

**Ein Teammitglied hat sein Handy mit der Authenticator-App verloren.**
Es meldet sich mit einem Wiederherstellungscode oder einem Passkey an. Geht beides
nicht, wählst du als Owner bei seinem Konto **2FA zurücksetzen**. Danach richtet
es 2FA unter **Mein Konto** neu ein. Seine Passkeys sind dabei ebenfalls gelöscht.

**Ein Konto nutzt nur Passkeys und hat das Gerät verloren.**
Mit dem ersten Passkey hat das Konto 10 Wiederherstellungscodes bekommen; damit
meldet es sich nach dem Passwort an. **2FA zurücksetzen** erscheint nur bei
Konten mit eingeschalteter 2FA, für reine Passkey-Konten gibt es den Eintrag im
Panel nicht.

**Mein Programm kommt mit seinem API-Key plötzlich nicht mehr rein.**
Der API-Key wurde widerrufen, oder das Passwort des Kontos wurde über einen Link
aus einer E-Mail neu gesetzt. Leg unter **Mein Konto › API-Keys** einen neuen Key
an.

**Ein Betrachter bekommt beim Audit-Log „Ihre Rolle erlaubt diese Aktion
nicht.“**
Das Audit-Log ist für Betrachter gesperrt, auch wenn der Menüpunkt erscheint. Gib
dem Konto die Rolle **Mitarbeiter** mit der Berechtigung **Audit-Log**.

**Wer hat diesen Kanal gelöscht?**
Öffne das Audit-Log, wähle unter **Alle Bereiche** **Kanäle** und such nach dem
Namen des Kanals. Der Eintrag zeigt Benutzer, Zeit und IP.
