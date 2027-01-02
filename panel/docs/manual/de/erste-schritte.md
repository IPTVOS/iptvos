---
description: "Richte dein IPTV OS Panel ein, melde dich an und finde dich in der Oberfläche zurecht, mit einer Übersicht, welche Rolle was sieht und darf."
---

# Erste Schritte

Dieses Kapitel erklärt, wie du dein Panel einrichtest, dich anmeldest und dich
in der Oberfläche zurechtfindest. Am Ende steht eine Übersicht der Rollen:
wer im Panel was sieht und darf.

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **Admin-Panel** | Das Panel für dich und dein Team. Hier verwaltest du Kanäle, Lines, Pakete, Server und Einstellungen. |
| **Reseller-Panel** | Ein eigenes Panel für deine Reseller. Sie verkaufen dort Lines gegen Credits und sehen nur ihre eigenen Kunden. |
| **Zugangscode** | Der geheime Teil der Panel-Adresse, z. B. `https://panel.example.com/<code>/login`. Jedes der beiden Panels hat seinen eigenen. |
| **Owner** | Das Inhaberkonto. Es wird bei der Einrichtung angelegt und darf alles. |
| **Team** | Alle Konten, die im Admin-Panel arbeiten: Owner, Admin, Mitarbeiter, Betrachter. |

Wichtig zu wissen:

- Team-Konten melden sich **nur im Admin-Panel** an, Reseller **nur im
  Reseller-Panel**. Wer es im falschen Panel versucht, bekommt dieselbe Meldung
  wie bei einem falschen Passwort.
- Alles, was du in einem Kapitel unter **Bereich › Seite** liest, findest du so
  im Menü links.

---

## 2. Panel einrichten

Beim allerersten Aufruf zeigt das Panel die Seite **Panel einrichten**. Du legst
dort das Konto an, das dieses Panel verwaltet (den **Owner**). Weitere Admins
lädst du später unter **Einstellungen › Team** ein.

> **Setup-Token:** Der Installer zeigt es am Ende der Installation an, ein
> einziges Mal (siehe [Installation](./installation.md)). Solange es noch kein
> Owner-Konto gibt, zeigst du es auf dem Server mit `sudo iptvos setup-token`
> erneut an.

Dann gehst du so vor:

1. **Setup-Token** eintragen. Mit dem Augen-Symbol (**Anzeigen**) siehst du,
   was du eingetippt hast.
2. **Benutzername**: 3–32 Zeichen, erlaubt sind Buchstaben, Ziffern, Punkt,
   Bindestrich und Unterstrich.
3. **E-Mail**: Über diese Adresse kannst du später dein Passwort zurücksetzen.
4. **Passwort**: mindestens 10 Zeichen. Die Anzeige darunter bewertet es von
   **Schwach** bis **Stark**. Eine Passphrase aus mehreren Wörtern eignet sich gut.
5. Auf **Konto erstellen und anmelden** klicken.

Du bist danach sofort angemeldet und landest auf dem Dashboard. Die Seite
**Panel einrichten** gibt es ab jetzt nicht mehr: Wer sie noch einmal öffnet,
kommt zur Anmeldung.

> **Fehlermeldung „Das Setup-Token ist falsch“:** Prüfe das Token auf
> Tippfehler. Nach 10 Fehlversuchen in 15 Minuten musst du kurz warten.

---

## 3. Anmelden

Die Anmeldeseite liegt unter `/<Zugangscode>/login`. Gib
**Benutzername oder E-Mail** und **Passwort** ein und klicke **Anmelden**.

Je nach Einstellung siehst du außerdem:

- **„Ich bin kein Roboter“**: der Spamschutz ALTCHA. Er rechnet kurz im Browser,
  ohne Tracking und ohne fremden Dienst. Du musst nichts anklicken außer dem
  Kästchen.
- **Mit Passkey anmelden**: Anmeldung ohne Passwort mit einem Passkey (z. B.
  Fingerabdruck, Gesichtserkennung oder Sicherheitsschlüssel). Der Button
  erscheint nur, wenn dein Browser Passkeys kann.
- **Passwort vergessen?**: erscheint nur, wenn der E-Mail-Versand eingerichtet ist.

### Zwei-Faktor-Authentifizierung (2FA)

Hast du 2FA oder einen Passkey eingerichtet (unter **Mein Konto**), folgt nach
dem Passwort ein zweiter Schritt:

1. **Bestätigungscode**: den 6-stelligen Code aus deiner Authenticator-App
   eingeben, dann **Bestätigen**.
2. Oder **Passkey verwenden**.
3. Kein Zugriff auf die App? **Wiederherstellungscode verwenden** und einen
   deiner Wiederherstellungscodes eingeben. Jeder Code funktioniert nur einmal.

Für diesen Schritt hast du 5 Minuten. Danach heißt es „Der Anmeldeschritt ist
abgelaufen“ und du meldest dich neu an.

### Passwort vergessen

1. Auf der Anmeldeseite **Passwort vergessen?** klicken.
2. Die E-Mail-Adresse deines Kontos eingeben und **Link senden** klicken.
3. In der E-Mail den Link öffnen (30 Minuten gültig), **Neues Passwort** und
   **Passwort wiederholen** eingeben, **Passwort festlegen**.

Das Panel antwortet immer mit „Prüfe dein Postfach“, auch wenn es zu der Adresse
kein Konto gibt. So kann niemand ausprobieren, welche Adressen existieren.

### Zu viele Versuche

Nach mehr als 10 falschen Passwörtern für ein Konto (oder 30 Versuchen von
einer IP-Adresse) innerhalb von 15 Minuten sperrt das Panel vorübergehend:
„Zu viele Versuche. Bitte warten Sie einige Minuten und versuchen Sie es erneut.“

### Automatisch abgemeldet

Ohne Aktivität meldet dich das Panel nach einiger Zeit ab (Standard: 20 Minuten,
einstellbar unter **Einstellungen › Sicherheit › Schutz**,
**Panels nach Inaktivität abmelden**, Kapitel [Sicherheit](./sicherheit.md)). Kurz vorher fragt es **Noch da?**:
**Angemeldet bleiben** oder **Jetzt abmelden**.

---

## 4. Die Oberfläche

### Das Menü links

Das Menü ist in Bereiche gegliedert. Im Admin-Panel sind das:

| Bereich | Was du dort findest |
|---|---|
| **Überwachung** | Dashboard, Server, Vorfälle (mit dem Reiter Restream-Verdacht), Live-Verbindungen, Abweisungen, Statistiken |
| **Kunden & Verkauf** | Kunden, Lines, Pakete, Bestellungen, Shop, Reseller, Einblendungen, Massenbearbeitung |
| **Streams** | Live-Streams, Ereignisse, Eigene Kanäle, Provider, EPG, Kategorien, Bouquets, Reihenfolge |
| **Bibliothek** | VOD OS, Filme, Serien, Anfragen, Bibliotheken |
| **Support & Meldungen** | Tickets, Problemmeldungen |
| **Einstellungen** | Einstellungen, Team, Wartung, Audit-Log |

Du siehst nur die Einträge, die du mit deiner Rolle öffnen darfst. Manche
erscheinen außerdem nur mit dem passenden Plan. Zahlen neben einem Eintrag
(z. B. bei **Lines** oder **Tickets**) zählen live mit.

Auf dem Handy öffnest du das Menü über das Symbol **Menü** oben links.

### Unten im Menü

Unter den Bereichen stehen:

- **Neuigkeiten** mit der installierten Version daneben (siehe
  [Backups und Updates](./backups-und-updates.md)). Ist ein Update verfügbar,
  sieht der Owner darunter „IPTVOS {v} ist verfügbar“.
- **Statusseite**: öffnet die Statusseite deines Panels in einem neuen Tab
  (fehlt, wenn die Statusseite ausgeschaltet ist).
- Dein Name und deine Rolle: führt zu **Mein Konto**.

Mit **Menü auf Symbole einklappen** wird das Menü zu einer schmalen Leiste aus
Symbolen; zeigst du auf ein Symbol, erscheint sein Name. **Menü ausklappen**
holt das volle Menü zurück.

### Gruppen mit Tabs

Einige Einträge fassen mehrere Seiten zusammen, z. B. **Shop** (Shops, Zahlungen,
Shop-Statistik, Newsletter), **Reseller** (Reseller, Reseller-Berichte) und
**Wartung** (Werkzeuge, Backups, Updates, Logs, Support-Paket). Ein Klick öffnet die erste Seite.
Die anderen erreichst du über die Tabs oben auf der Seite.

### BETA und ALPHA

- **Beta**: funktioniert, ist aber noch nicht voll erprobt.
- **Alpha**: früh, ändert sich noch.

Die Kennzeichen stehen im Menü neben dem Eintrag.

### Suche

Oben auf jeder Seite steht **Suchen…**, oder du drückst **Strg K** (Mac: **⌘ K**).
Ohne Eingabe stehen dort **Zuletzt geöffnet**, die Aktionen und die Seiten. Die
Suche findet, was dein Konto öffnen darf:

- **Seiten** des Menüs,
- **Aktionen** wie **Neue Line**, **Neuer Kanal**, **M3U importieren**,
  **Neues Ticket** oder **Helles / dunkles Design umschalten**,
- **Lines** nach Benutzername,
- **Kanäle** nach Name, jeweils auch mit **Neu starten: …**. Oder tippe
  `neu starten` und den Namen. Schaut gerade jemand, fragt das Panel zuerst,
- **Filme und Serien** nach Titel,
- **Konten** von Resellern nach Name oder Firma,
- **Einstellungen**: einen Abschnitt oder eine einzelne Einstellung; die Seite
  öffnet sich an der Stelle.

Mit ↑ ↓ wählst du aus, ↵ öffnet, Esc schließt.

### Oben rechts

- **Sprache**: Deutsch, English, Español, Français oder Türkçe. Die Wahl gilt
  auch für die E-Mails, die du vom Panel bekommst.
- **Design**: **Hell**, **Dunkel** oder **System** (folgt deinem Gerät).
- **Web-Player**: öffnet den Web-Player in einem neuen Tab.
- Dein Name: öffnet ein Menü mit deinem Konto (führt zu **Mein Konto**) und
  **Abmelden**.

Reseller sehen dort außerdem ihr Credit-Guthaben.

---

## 5. Rollen: wer sieht was?

### Das Team (Admin-Panel)

| Rolle | Was sie darf |
|---|---|
| **Owner** | alles, einschließlich Admin-Konten. Nur der Owner sieht **Wartung › Backups** und **Wartung › Updates** und ändert die Zugangscodes. Andere Team-Konten, die die Adresse der Seite direkt öffnen, sehen nur einen Hinweis. |
| **Admin** | alles außer den Funktionen des Owners. Legt Reseller an, aber keine Team-Konten. |
| **Mitarbeiter** | Teammitglied mit Berechtigungen, die du pro Bereich festlegst (z. B. Support: nur Lines und Anfragen). |
| **Betrachter** | nur Lesezugriff, z. B. für Support-Mitarbeiter. Sieht keine Passwörter und keine Playlist-Links. |

Für **Mitarbeiter** stellst du pro Bereich **Keine**, **Lesen** oder
**Bearbeiten** ein:

| Bereich | Umfasst |
|---|---|
| **Lines & Pakete** | Kunden, Verlängern, Zugangsdaten |
| **Kanäle** | Kanäle, Kategorien, Bouquets, Provider, EPG |
| **Filme & Serien** | Bibliotheken, Filme, Serien, 24/7-Kanäle |
| **Anfragen & Meldungen** | Titelwünsche und Problemmeldungen von Kunden |
| **Live-Verbindungen** | Wer schaut was; Zuschauer trennen |
| **Server** | Load Balancer, Systemstatus |
| **Reseller** | Reseller-Konten und ihre Credits |
| **Zahlungen** | Bestellungen, Credit-Pakete, 11Pay-Einrichtung; öffnet auch die Shops |
| **Shops** | Shops mit ihren Seiten und Domains |
| **Einstellungen** | Panel-Einstellungen, Benachrichtigungen, Logs |
| **Audit-Log** | Wer hat was geändert |

Dashboard und Statistiken sieht jedes Team-Konto. **Mein Konto** kann jeder
für sich selbst bearbeiten. Wie du Team-Konten anlegst, steht im Kapitel
[Team, Mein Konto und Audit-Log](./team-und-konto.md).

### Die Reseller (Reseller-Panel)

Alle Reseller haben dieselbe Rolle. Was ein Reseller darf, kommt aus seiner
**Reseller-Gruppe** (**Einstellungen › Reseller-Gruppen**). Ein neues Panel hat
drei Gruppen, die du ändern, löschen oder ergänzen kannst:

| Gruppe | Vorgabe |
|---|---|
| **Master Reseller** | arbeitet direkt mit dir, darf Konten in **Reseller** anlegen, eigene Marke und DNS, API-Schlüssel. |
| **Reseller** | darf Konten in **Subreseller** anlegen, eigene Marke und DNS, API-Schlüssel. |
| **Subreseller** | verkauft Lines unter Marke und DNS des Kontos darüber, legt keine Konten an. |

Der Baum ist beliebig tief. Ein Reseller verwaltet nur die Konten direkt unter
ihm, sieht seinen ganzen Baum und legt für die Konten darunter den
Credit-Preis jedes Pakets fest. Reseller erstellen Lines immer aus einem
**Paket** (siehe Kapitel [Pakete](./pakete.md)).

---

## 6. Vom leeren Panel zum ersten Stream

Ein neues Panel zeigt dem Owner und den Admins auf dem **Dashboard** die Karte
**Panel einrichten**. Sie führt die folgenden Schritte in dieser Reihenfolge
auf, öffnet zu jedem die passende Seite (**Öffnen**) und hakt einen Schritt von
selbst ab. Die Karte verschwindet, sobald alle Schritte erledigt sind, oder
über ihr **X** (**Checkliste ausblenden**).

Die Reihenfolge ist wichtig, weil jeder Schritt auf dem vorigen aufbaut:

| # | Schritt | Wo | Warum an dieser Stelle |
|---|---|---|---|
| 1 | **Kategorien** | **Streams › Kategorien** | Wo ein Kanal im Player erscheint. Jeder Stream gehört in eine. |
| 2 | **Bouquets** | **Streams › Bouquets** | Was eine Line sehen darf. Pakete bestehen aus Bouquets. |
| 3 | **Provider** | **Streams › Provider** | Die Quelle mit ihrem Verbindungslimit: Das Panel öffnet nie mehr Streams, als der Provider erlaubt. |
| 4 | **Streams** | **Streams › Live-Streams › M3U importieren** | Ein neuer Kanal startet mit seinem ersten Zuschauer (**Auf Abruf**); im Modus **Live** läuft er ständig. |
| 5 | **Paket** | **Kunden & Verkauf › Pakete** | Was eine Line bekommt: Bouquets, Laufzeit, Verbindungen. |
| 6 | **Erste Line** | **Kunden & Verkauf › Lines** | Für den Anfang genügt eine Test-Line. |
| 7 | **Testwiedergabe** | Ein beliebiger Player | Öffne die Line und spiele einen Sender ab. Der Schritt hakt sich wenige Minuten nach dem ersten Abspielen selbst ab. |
| 8 | **Domain** (Owner) | **Einstellungen › Domains** | Kunden und Reseller melden sich unter einem Namen an statt an einer IP-Adresse. |
| 9 | **E-Mail** (Owner) | **Einstellungen › E-Mail** | Passwort-Zurücksetzung, Einladungen und Bestellbestätigungen brauchen ihn. |
| 10 | **Dein eigenes Konto** | **Mein Konto** | Zwei-Faktor-Authentifizierung oder ein Passkey für das Konto, mit dem du angemeldet bist. |
| 11 | **Backups** (Owner) | **Wartung › Backups** | Automatische Backups. Sie bleiben auf diesem Server, lade also ab und zu eines herunter. |

> **Kategorie oder Bouquet?** Eine Kategorie ordnet die Kanäle für den
> Zuschauer: Sie ist der Ordner im Player. Ein Bouquet bestimmt, was eine Line
> sehen darf: Nur du siehst es, im Panel. Siehe
> [Bouquets & Kategorien](./bouquets-und-kategorien).

> **Ein Bouquet, das du später anlegst:** Setze unter **Neues Bouquet** den
> Haken **Zu allen Paketen hinzufügen**. Dann enthält jedes Paket das Bouquet,
> und die Lines dieser Pakete bekommen es ebenfalls. Lines folgen ihrem Paket
> generell: Ein Bouquet, das du einem Paket hinzufügst, bekommen seine Lines
> dazu, ein entferntes wird ihnen genommen. Siehe [Pakete](./pakete).

---

## 7. Häufige Fragen

**Ich habe die Adresse des Panels vergessen.**
Die Adresse enthält den Zugangscode (`/<code>/login`). Frag den Owner deines
Panels. Die Codes stehen unter **Einstellungen › Allgemein** im Bereich
**Zugangscodes**; ändern kann sie nur der Owner.

**Beim Anmelden steht „Ungültiger Benutzername oder ungültiges Passwort“, obwohl
alles stimmt.**
Prüfe, ob du im richtigen Panel bist: Team-Konten nur im Admin-Panel, Reseller
nur im Reseller-Panel. Das Panel unterscheidet das absichtlich nicht in der Meldung.

**„Passwort vergessen?“ fehlt auf der Anmeldeseite.**
Der E-Mail-Versand ist nicht eingerichtet. Wer die Einstellungen bearbeiten
darf, richtet ihn unter **Einstellungen › E-Mail** ein. Danach erscheint der Link.

**Ich habe mein Handy mit der Authenticator-App verloren.**
Melde dich mit einem Wiederherstellungscode oder einem Passkey an. Hast du
beides nicht mehr, kann der Owner unter **Einstellungen › Team** bei deinem
Konto **2FA zurücksetzen** wählen.

**Ein Menüeintrag aus diesem Handbuch fehlt bei mir.**
Deine Rolle oder deine Berechtigungen reichen nicht dafür, der Bereich gehört
zu einem kostenpflichtigen Modul, das das Panel nicht hat, oder (im
Reseller-Panel) deine Reseller-Gruppe erlaubt ihn nicht.
