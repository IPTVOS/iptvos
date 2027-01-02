---
description: "Reseller in IPTV OS: Reseller-Gruppen und ihre Berechtigungen, ein Baum beliebiger Tiefe, Preise pro Konto, Credits, Ampel und Berichte, Unlimited-Pläne."
---

# Reseller und Credits

**Reseller** verkaufen deine Lines in ihrem eigenen Panel und bezahlen dafür
mit **Credits**. Dieses Kapitel zeigt, wie Reseller-Gruppen den Resellern ihre
Berechtigungen geben, wie du Reseller anlegst, ihre Preise festlegst, ihnen
Credits gibst, sie im Blick behältst und was beim Deaktivieren und Löschen
passiert – mit einem durchgehenden Beispiel: dem Reseller der obersten Ebene
`muster-media`, seinem Reseller `kanalwerk` und darunter `kanalwerk-ost`.

Im Menü findest du die Konten unter **Kunden & Verkauf › Reseller**. Die Gruppe
hat zwei Tabs: **Reseller** und **Reseller-Berichte**. Die Gruppen stehen unter
**Einstellungen › Reseller-Gruppen**.

Wie das Panel aus Sicht eines Resellers aussieht, steht im Kapitel
[Das Reseller-Panel](./reseller-panel.md).

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **Reseller** | Ein Konto, das in seinem eigenen Panel Lines mit Credits verkauft. Alle Reseller-Konten haben dieselbe Rolle; was eines darf, kommt aus seiner Gruppe. |
| **Reseller-Gruppe** | Ein Satz Berechtigungen, z. B. **Master Reseller**. Jeder Reseller ist in genau einer Gruppe. |
| **Berechtigungen** | Was ein Konto darf: Sub-Reseller anlegen, welche Pakete es verkauft, Testlines, eigene Marke, API-Schlüssel, Lines löschen (Abschnitt 2). |
| **Eigener Wert** | Eine Berechtigung, die für ein einzelnes Konto statt des Werts seiner Gruppe gilt. |
| **Übergeordnetes Konto** | Der Reseller, zu dem ein Konto gehört. Von dort bekommt es Credits und Preise. Konten der obersten Ebene haben keins: Sie arbeiten mit dir. |
| **Sub-Reseller** | Jedes Konto unter einem anderen Reseller. |
| **Preis** | Was eine Line eines Pakets ein Konto in Credits kostet. Das Konto darüber legt ihn fest (Abschnitt 3, Schritt 3). |
| **Credits** | Die Währung zwischen dir und deinen Resellern. Ein Konto zahlt seinen Preis, wenn es eine Line erstellt oder verlängert. |
| **Credit-Verlauf** | Jede Buchung eines Kontos: gutgeschrieben, übertragen, für Lines ausgegeben, erstattet. |
| **Unlimited-Plan** | Statt Credits pro Line zahlt das Konto einen festen Plan und erstellt Lines ohne Credits (Abschnitt 6). |

Die Kurzform:

> **Die Gruppe gibt die Berechtigungen. Das Konto darüber legt die Preise fest
> und gibt die Credits. Jeder sieht den ganzen Baum unter sich, verwaltet aber
> nur die Konten direkt darunter.**

```
Du (Team)
 └─ muster-media      Master Reseller (oberste Ebene)
     └─ kanalwerk     Reseller
         └─ kanalwerk-ost   Subreseller
             └─ …     beliebig viele weitere Ebenen
```

Der Baum hat keine Tiefengrenze. Die drei Gruppen im Beispiel sind die Vorgaben
eines neuen Panels; du benennst sie um, änderst und löschst sie oder legst
eigene an (Abschnitt 2).

**Wer ändert was, wer sieht was:**

| | Ändert | Sieht |
|---|---|---|
| **Team** (Inhaber, Admins, Mitarbeiter mit der Berechtigung **Reseller**) | Jedes Reseller-Konto: Gruppe, eigene Werte, Preise, Credits, Bearbeiten, Deaktivieren, Löschen. | Alles. |
| **Ein Reseller** | Nur die Konten **direkt** unter ihm: deren Gruppe, eigene Werte, Preise, Credits, Bearbeiten, Deaktivieren, Löschen. | Seinen ganzen Baum: die Konten auf jeder Ebene unter ihm, ihre Lines, Verbindungen, Berichte und Tickets. Berechtigungen und Preise tieferer Konten liest er nur. |

Ein Reseller ändert nie sich selbst oder das Konto über ihm.

---

## 2. Reseller-Gruppen

**Einstellungen › Reseller-Gruppen** listet die Gruppen: „Jeder Reseller ist in
einer Gruppe; die Gruppe gibt ihm seine Berechtigungen. Zieh die Zeilen, um die
Reihenfolge zu ändern.“

| Spalte | Inhalt |
|---|---|
| **Name** | Der Name der Gruppe. |
| **Konten** | Wie viele Reseller-Konten darin sind. |
| **Legt an** | Die Gruppen, in denen ihre Konten Sub-Reseller anlegen dürfen, oder **Keine**. |
| **Pakete** | **Alle Pakete** oder die Pakete, die sie verkaufen darf. |
| **Berechtigungen** | **Marke**, **API**, **Löscht Lines** und **2FA Pflicht**, wenn an, sonst **Keine**. |

**Neue Gruppe** oder ein Klick auf eine Zeile öffnet das Formular: **Name**
(höchstens 60 Zeichen) und die Berechtigungen. „Jedes Konto der Gruppe bekommt
diese Berechtigungen, sofern es keine eigenen setzt. Ein Konto bekommt nie mehr
als das Konto darüber.“

| Berechtigung | Wirkung |
|---|---|
| **Sub-Reseller anlegen** | „Legt Reseller-Konten unter dem eigenen an.“ |
| **Gruppen der Sub-Reseller** | „Die Gruppen, in die es einen neuen Sub-Reseller setzen darf.“ Nur mit **Sub-Reseller anlegen**. |
| **Pakete** | „Die Pakete, die es verkaufen darf (Lines, Verlängerungen, Shop).“ **Alle Pakete** oder eine Auswahl. |
| **Testlines pro Tag** | „0 = keine Testlines. Leer: Standard des Panels (Einstellungen › Allgemein).“ |
| **Höchstens laufende Testlines** | „0 = keine Grenze. Leer: Standard des Panels.“ |
| **Nötige Credits für Testlines** | „Keine Testline, solange sein Guthaben darunter liegt. Leer oder 0: keine. Gilt nicht für Konten mit Unlimited-Plan.“ |
| **Gebühr für einen Sub-Reseller** | „Credits, die es einmal für jeden Sub-Reseller zahlt, den es anlegt. Leer oder 0: nichts. Legt das Team das Konto an, auch angemeldet als der Reseller, wird nichts berechnet.“ Nur mit **Sub-Reseller anlegen**. |
| **Eigene Marke und DNS** | „Legt eigenen Namen, Logo und Domain fest; sonst gilt die Marke des übergeordneten Kontos.“ |
| **API-Schlüssel** | „Nutzt die API mit eigenen Schlüsseln (braucht auch Einstellungen › Allgemein › Reseller-API).“ |
| **Lines löschen** | „Löscht seine Lines (Credits zurück nach der Erstattungsregel).“ |
| **Line-Passwörter sehen** | „Liest die Passwörter seiner Lines und die Links, die sie enthalten. Aus: Ein Passwort wird einmal angezeigt, wenn es gesetzt wird.“ |
| **Line-Einschränkungen ändern** | „Setzt Länder, Apps, IP-Adressen und ISP-Sperre einer Line.“ |
| **Eigene Erinnerung an die Verlängerung** | „Schreibt Text und Adresse, die seine Lines in der Erinnerung auf dem Bildschirm sehen.“ Ob und wann sie gezeigt wird, legst du fest (Kapitel [Lines](./lines.md), Abschnitt 10). |
| **Zweiten Faktor verlangen** | „Muss bei der nächsten Anmeldung eine Authenticator-App oder einen Passkey einrichten, vor allem anderen. API-Schlüssel funktionieren weiter.“ |

Was die neueren Berechtigungen im Einzelnen tun:

- **Nötige Credits für Testlines**: Unter diesem Guthaben legt das Konto keine
  Testline an („Testlines brauchen ein Guthaben von mindestens {n} Credits.“),
  im Panel und über die API, und sein Shop gibt keine kostenlosen Tests. Dafür
  wird nichts abgebucht. Ein Konto, das ein Unlimited-Plan abdeckt (sein eigener
  oder der eines Kontos darüber), zahlt nicht pro Line und braucht kein
  Guthaben dafür.
- **Gebühr für einen Sub-Reseller**: Der Reseller, der das Konto anlegt, zahlt
  sie, einmal, zusammen mit dem Anlegen gebucht: Entweder gibt es das Konto und
  die Gebühr ist bezahlt, oder keines von beiden. Das Formular zeigt sie vorher
  („Dieses Konto anzulegen kostet einmalig {n} Credits. Guthaben danach:
  {after}.“). Reichen die Credits nicht, wird kein Konto angelegt. Der
  Credit-Verlauf führt sie als **Sub-Reseller angelegt**. Dein Team zahlt
  nichts, auch wenn jemand von euch das Konto anlegt, während er als der
  Reseller angemeldet ist (**Als {name} anmelden**): Das Formular zeigt dann
  keine Gebühr, und es wird nichts gebucht. Ein Konto darüber, das als der
  Reseller angemeldet ist, handelt als der Reseller, und der Reseller zahlt.
  Die Gebühr kommt nicht zurück, wenn das Konto gelöscht wird.
- **Line-Passwörter sehen** aus: Der Dialog **Zugriff** zeigt **Passwort
  verborgen** und nur Server und Benutzername, ohne das Passwort und ohne die
  Playlist-Links und den QR-Code, die es enthalten. Auch die API gibt kein
  Passwort. Setzt der Reseller ein Passwort (neue Line, **Bearbeiten**), liest
  er es einmal nach dem Speichern („Kopiere das Passwort jetzt. Es wird nicht
  noch einmal angezeigt.“). Die Portal-Adresse einer MAG-Line enthält kein
  Passwort und bleibt sichtbar. **Als Kunde ansehen** öffnet einem solchen
  Reseller weiterhin den Kundenbereich, aber ohne das Passwort, die
  Playlist-Links, den QR-Code und den Button **Im Browser ansehen** („Das
  Passwort und die Links, die es enthalten, werden in dieser Ansicht nicht
  angezeigt.“). Von der Bestellung einer neuen Line sieht er die ersten acht
  Zeichen der Referenz, die Bestellnummer, die Kunden nennen, unter
  **Bestellungen** und in den Ereignissen, die seine Webhooks erhalten: Die
  ganze Referenz öffnet die Bestellseite, die dem Käufer die Zugangsdaten
  zeigt.
- **Line-Einschränkungen ändern** aus: Der Reseller kann **Zugriff
  einschränken** (IP-Adressen, Länder, Apps) und die **ISP-Sperre** einer Line
  nicht ändern und bei einer neuen nicht setzen, ebenso wenig die
  Server-Adressen einer Restream-Line. Dasselbe gilt für **Zugriff
  einschränken** in der Massenbearbeitung und für **In MAG-Line umwandeln**,
  wenn die Line erlaubte Apps hat, die damit enden („Ihr Konto darf die
  Einschränkungen einer Line nicht ändern (Länder, Apps, Adressen, ISP-Sperre,
  VPN).“). Was an einer Line gesetzt ist, bleibt und wirkt weiter.
- **Zweiten Faktor verlangen**: Nach der nächsten Anmeldung sieht das Konto nur
  **Zweiten Faktor einrichten**, bis es eine Authenticator-App oder einen
  Passkey hat; alles andere lehnt das Panel ab. Seinen letzten zweiten Schritt
  kann es nicht wieder entfernen, weder die Authenticator-App noch seinen
  letzten Passkey („Richten Sie eine Authenticator-App ein oder fügen Sie einen
  weiteren Passkey hinzu, bevor Sie diesen entfernen.“). **2FA zurücksetzen**
  in der Liste geht weiterhin, z. B. bei verlorenem Handy: Das Konto richtet
  ihn dann bei der nächsten Anmeldung neu ein. API-Schlüssel, die es schon hat,
  funktionieren weiter; dein **Als {name} anmelden** wird nicht aufgehalten.
  Der Link **Im Panel öffnen** eines Abrechnungssystems fragt nicht nach dem
  zweiten Schritt (der API-Schlüssel steht dafür), öffnet das Panel aber nur
  für ein Konto, das einen eingerichtet hat: Das Konto meldet sich einmal mit
  Benutzername und Passwort an, richtet ihn ein, und von da an geht der Link.
  Bis dahin führt er auf eine Seite, die das sagt.

Unter den Berechtigungen hat das Formular den **Hinweis für die Gruppe**:
„Einfacher Text, den die Konten der Gruppe oben in ihrem Panel sehen. Leer:
keiner.“ Mit einem Text legst du auch **Anzeigen bis** fest („Leer: bis du ihn
entfernst.“) und **Kann ausgeblendet werden** („Jedes Konto kann ihn für sich
ausblenden. Ein geänderter Text wird wieder angezeigt.“). Nur die Konten dieser
Gruppe lesen ihn, nicht die Konten darunter in anderen Gruppen.

Die Vorgaben eines neuen Panels:

| | **Master Reseller** | **Reseller** | **Subreseller** |
|---|---|---|---|
| **Sub-Reseller anlegen** | Ja, in **Reseller** | Ja, in **Subreseller** | Nein |
| **Pakete** | Alle Pakete | Alle Pakete | Alle Pakete |
| **Testlines** | Standard des Panels | Standard des Panels | Standard des Panels |
| **Eigene Marke und DNS** | Ja | Ja | Nein |
| **API-Schlüssel** | Ja | Ja | Nein |
| **Lines löschen** | Ja | Ja | Ja |
| **Line-Passwörter sehen** | Ja | Ja | Ja |
| **Line-Einschränkungen ändern** | Ja | Ja | Ja |
| **Eigene Erinnerung an die Verlängerung** | Nein | Nein | Nein |
| **Zweiten Faktor verlangen** | Nein | Nein | Nein |

Die Vorgaben verlangen keine Credits vor Testlines und keine Gebühr für einen
Sub-Reseller. Gruppen, die du vor diesen Berechtigungen angelegt hast, verhalten
sich wie bisher.

**Löschen** im Menü **Aktionen** einer Zeile entfernt eine Gruppe; Gruppen, die
darin Konten anlegen durften, können das nicht mehr. Eine Gruppe, in der noch
Konten sind, lässt sich nicht löschen: „{name} hat noch {n} Konto/Konten.
Verschieb sie zuerst in eine andere Gruppe (Reseller › Konto › Berechtigungen &
Preise).“

**Was ein Konto am Ende hat.** Für jede Berechtigung: den eigenen Wert des
Kontos, wenn es einen hat, sonst den Wert seiner Gruppe, und **nie mehr, als das
Konto darüber hat**. Eine Paketauswahl wird auf die Pakete des Kontos darüber
gekürzt, eine Zahl auf seine Grenze, und eine Berechtigung, die das Konto
darüber nicht hat, ist aus. Änderst du eine Gruppe, ändern sich sofort alle
Konten darin, außer wo ein Konto einen eigenen Wert hat.

Drei Berechtigungen sind Pflichten und wirken umgekehrt: **Zweiten Faktor
verlangen** gilt, sobald das Konto oder ein Konto darüber sie hat, und bei
**Nötige Credits für Testlines** und **Gebühr für einen Sub-Reseller** zählt der
höchste Wert des Kontos und der Konten darüber. Der eigene Wert eines Kontos
kann mehr verlangen als seine Gruppe, egal wer ihn setzt. Weniger, als die
Gruppe verlangt, setzt nur dein Team: Setzt ein Reseller für einen seiner
Sub-Reseller einen niedrigeren Wert, gilt weiter der Wert der Gruppe
(„Niedriger setzt sie nur das Team des Panels.“). Ein niedrigerer Wert, den
dein Team gesetzt hat, bleibt, bis dein Team oder der Reseller diesen Wert
ändert.

Eine Berechtigung gilt ab dem nächsten Klick oder der nächsten API-Anfrage.
Verliert eine Gruppe eine, ändert sich an Bestehendem nichts: Lines behalten
ihre Einschränkungen und Passwörter, Sub-Reseller bleiben, API-Schlüssel
arbeiten im verbliebenen Rahmen weiter.

---

## 3. Die Liste und das Beispiel

### Die Liste

**Kunden & Verkauf › Reseller** zeigt alle Reseller-Konten. Oben filterst du
nach Gruppe (**Alle** und ein Tab pro Gruppe, je mit Anzahl), wechselst
zwischen **Liste** und **Baum** und suchst nach Benutzername, E-Mail oder
Firma.

Auch die Liste zeigt den Baum: Jedes Konto steht direkt unter dem Konto über
ihm, eingerückt mit einer Baumlinie. Ein neues Konto erscheint unter seinem
übergeordneten Konto. Sortierst du nach einer Spalte, ordnet das die Konten
unter ihren Geschwistern; der Baum bleibt. Eine Suche oder ein Gruppenfilter
zeigt jeden Treffer mit den Konten über ihm (diese sind ausgegraut). Die Seiten
enthalten ganze Zweige: Ein Konto der obersten Ebene wird nie von den Konten
unter ihm getrennt (**Zeilen pro Seite** 25 bis 200). Filter, Suche, Sortierung
und Seite stehen in der Adresse, ein Link oder ein Neuladen behält sie.

| Spalte | Inhalt |
|---|---|
| **Benutzername** | Name, darunter Firma und E-Mail. |
| **Gruppe** | Die Reseller-Gruppe des Kontos. |
| **Credits** | Das aktuelle Guthaben. |
| **Lines** | Lines, die dem Konto direkt gehören (ohne die der Konten darunter). |
| **DNS** | Die eigene DNS, sonst die des übergeordneten Kontos, sonst „–“. |
| **Status** | **Aktiv**, **Deaktiviert** oder **Nicht bestätigt** (Einladung noch nicht angenommen). |
| **2FA** | **An** oder **Aus**. |
| **Letzte Anmeldung** | Wann sich das Konto zuletzt angemeldet hat, oder **Nie angemeldet**. |

Das Menü am Zeilenende (**Aktionen**):

| Aktion | Wirkung |
|---|---|
| **Bearbeiten** | Firma, DNS, Abrechnungsmodell, Branding, Notizen (Schritt 5). |
| **Berechtigungen & Preise** | Gruppe, Berechtigungen und Preise des Kontos (Schritt 3). |
| **Als {name} anmelden** | Öffnet das Reseller-Panel so, wie der Reseller es sieht. Nur für Inhaber und Admins und nur bei aktiven Konten. |
| **Credits** | Credits buchen und den Credit-Verlauf ansehen (Abschnitt 4). |
| **Einladung senden** | Schickt erneut einen Link zum Passwort-Festlegen. Nur mit eingerichtetem E-Mail-Versand. |
| **2FA zurücksetzen** | Entfernt 2FA und die Passkeys des Kontos, z. B. bei verlorenem Handy, und meldet es ab. |
| **Alle Lines pausieren** / **Alle Lines fortsetzen** | Siehe Abschnitt 7. |
| **Konto deaktivieren** / **Konto aktivieren** | Siehe Abschnitt 7. |
| **Löschen** | Siehe Abschnitt 7. |

Unter der Tabelle führt ein Link zu den **Reseller-Gruppen**.

### Schritt 1 – Den Reseller der obersten Ebene anlegen

1. **Neuer Reseller**.
2. **Übergeordnetes Konto**: **Keines (oberste Ebene)**. „Der Reseller, zu dem
   es gehört und von dem es seine Credits bekommt. Keines: Es arbeitet direkt
   mit dir.“
3. **Gruppe**: **Master Reseller**. „Die Gruppe gibt dem Konto seine
   Berechtigungen. Sie gehen nie über die des übergeordneten Kontos hinaus.“
4. **Benutzername**: `muster-media`. Damit meldet sich das Konto an; es
   kann ihn später unter **Mein Konto** ändern.
5. **Zugriff**: wähle, wie das Konto zu seinem Passwort kommt:
   - **Einladung senden**: Die Person bekommt eine E-Mail mit einem Link
     (72 h gültig) und wählt ihr Passwort selbst. Geht nur, wenn der
     E-Mail-Versand unter **Einstellungen › E-Mail** eingerichtet ist.
   - **Passwort jetzt festlegen**: mindestens 10 Zeichen. Das Passwort gibst du
     selbst weiter.
6. **E-Mail**: Pflicht. Dorthin gehen Einladung, Passwort-Zurücksetzen und
   Benachrichtigungen.
7. **Details** (optional):
   - **Firma**: `Muster Media`.
   - **DNS**: die Domain, die die Kunden des Resellers nutzen, z. B.
     `http://tv.example.com`. Leer = die Server-URL. Playlist-Links seiner
     Lines beginnen dann mit dieser Domain. Nur bei Konten der obersten Ebene.
     Der Reseller richtet diese Domain per CNAME-Eintrag auf den Main-Server
     (den Namen sieht er unter **Mein Konto › Deine Domain**); danach läuft
     alles darüber, auch die Streams. Reseller richten nie eine Domain auf
     einen Load Balancer oder Proxy-Server. Sollen die Lines eines Resellers
     unter einem eigenen Namen über einen Load Balancer laufen, trag diesen
     Namen im Tab **Adressen** des Servers mit **Für** auf **Leitungen eines
     Resellers** ein.
8. **Notizen**: sieht nur dein Team.
9. **Einladung senden** bzw. **Erstellen**.

Ein Startguthaben gibt es im Formular nicht. Credits buchst du danach
(Schritt 4).

### Schritt 2 – Ein Konto darunter anlegen

1. **Neuer Reseller**.
2. **Übergeordnetes Konto**: `muster-media`. Die Auswahl zeigt alle Reseller in
   Baumreihenfolge, mit ihrer Gruppe.
3. **Gruppe**: Das Feld bietet die Gruppen an, in denen `muster-media`
   Sub-Reseller anlegen darf, hier **Reseller**: „Die Gruppen, in denen
   muster-media Sub-Reseller anlegen darf. Die Gruppe gibt dem Konto seine
   Berechtigungen, nie mehr als die von muster-media.“ Das Team kann es mit
   **Alle Gruppen zeigen** auch in jede andere Gruppe setzen.
4. Benutzername `kanalwerk`, Zugriff, E-Mail und Firma wie oben. Das Feld
   **DNS** fehlt: „Lines nutzen die Domain und Marke von muster-media, bis eine
   eigene erlaubt wird.“

In der Praxis legt meist `muster-media` sein Konto `kanalwerk` selbst im
Reseller-Panel an (**Sub-Reseller › Neuer Sub-Reseller**), in einer seiner
Sub-Reseller-Gruppen. Du musst das nicht für ihn tun.

### Ein Konto verschieben

**Aktionen › Verschieben** legt einen Reseller unter ein anderes Konto oder auf
die oberste Ebene (**Keines (oberste Ebene)**). Das kann nur das Team. Die Konten
darunter, seine Lines und seine Credits ziehen mit um, die Gruppe bleibt.

- Die für das Konto gesetzten Preise werden gelöscht. Es zahlt die Credits des
  Pakets, bis du oder das neue übergeordnete Konto neue Preise setzt.
- Berechtigungen, Marke und DNS, die von oben kommen, ändern sich sofort, ebenso
  eine Pause aller Lines.
- Ein Konto mit eigenem Unlimited-Plan bleibt auf der obersten Ebene. Beende
  zuerst den Plan. Unter einem Konto mit Plan kosten seine Lines keine Credits.

### Mehrere Konten verschieben

Hake in der Liste die Konten an und klicke in der Leiste unten **Verschieben…**.
Wähle das **Übergeordnete Konto** (oder **Keines (oberste Ebene)**). Bevor etwas
verschoben wird, listet der Dialog jedes angehakte Konto mit dem, was mit
umzieht, z. B. „Konten: 3 · Lines: 12 · Credits: 40“, und wie viele Sonderpreise
gelöscht werden. Ein Konto, das nicht dorthin kann, ist mit dem Grund markiert
und bleibt, wo es ist: **Ist schon dort**, **Hat einen eigenen Unlimited-Plan**,
**Kann nicht unter sich selbst oder ein Konto unter ihm**.

**Verschieben ({n})** verschiebt die übrigen in einem Schritt: alle oder keines.
Es gelten die Regeln des einzelnen Verschiebens. Hakst du ein Konto und ein
Konto darunter an, liegen danach beide direkt unter dem neuen Konto.

### Reseller, die sich selbst registrieren

Auf der Anmeldeseite des Reseller-Panels steht „Noch kein Konto? **Als Reseller
registrieren**“. Wer sich dort registriert, wird Reseller der obersten Ebene
bei dir, ohne Credits, in der Gruppe aus **Einstellungen › Allgemein › Gruppe
für selbst registrierte Reseller** (Vorgabe **Master Reseller**). Ist der
E-Mail-Versand eingerichtet, muss die Person zuerst ihre E-Mail bestätigen; bis
dahin steht das Konto in der Liste als **Nicht bestätigt**.

Willst du das nicht, schalte unter **Einstellungen › Allgemein** die
**Reseller-Registrierung** aus. Sie ist anfangs an.

### Schritt 3 – Berechtigungen & Preise

**Aktionen › Berechtigungen & Preise** (oder **Öffnen** im Dialog
**Bearbeiten**) öffnet eine Seite für das Konto. Neben seinem Namen stehen die
Gruppe und das Konto darüber („unter muster-media“ oder „Keines (oberste
Ebene)“).

Karte **Berechtigungen**: „Die Gruppe gibt jede Berechtigung; ein eigener Wert
überschreibt sie nur für dieses Konto. Ein Konto bekommt nie mehr als das Konto
darüber.“

- **Gruppe**: verschiebt das Konto in eine andere Gruppe. „Eine andere Gruppe
  ändert jede Berechtigung, die das Konto nicht selbst setzt.“ Das Konto darüber
  bekommt nur seine Sub-Reseller-Gruppen angeboten; das Team bekommt hier jede
  Gruppe angeboten, auch eine, in der das Konto darüber keine Sub-Reseller
  anlegen darf.
- Eine Zeile pro Berechtigung (Abschnitt 2). Darunter stehen **Gruppe: …** (der
  Wert der Gruppe) und **Wirksam: …** (was das Konto am Ende hat). Begrenzt das
  Konto darüber den Wert, erscheint **Begrenzt durch {name}**.
- **Wert der Gruppe** / **Eigener Wert**: Mit **Eigener Wert** setzt du einen
  Wert nur für dieses Konto, z. B. darf `kanalwerk` keine Testlines erstellen,
  obwohl seine Gruppe es darf (**Testlines pro Tag** `0`).

Karte **Preise**: „Was eine Line jedes Pakets {name} in Credits kostet. Leer:
die Credits des Pakets.“ Eine Zeile pro Paket, das das Konto verkaufen darf:

| Spalte | Inhalt |
|---|---|
| **Paket** | Name und Laufzeit. |
| **Credits des Pakets** | Der eigene **Preis (Credits)** des Pakets. |
| **{name} zahlt** | Was das Konto darüber dafür zahlt (nur bei Konten mit einem Konto darüber). |
| **Preis für {name}** | Der Preis, den du festlegst. Leer = die Credits des Pakets. |

Preise gehen den Baum hinunter: Du legst sie für die Konten der
obersten Ebene fest, `muster-media` für `kanalwerk`, `kanalwerk` für
`kanalwerk-ost`. Die Marge eines Kontos ist der Unterschied zwischen dem, was es
selbst zahlt, und dem Preis, den es darunter festlegt. Ein Preis unter dem, was
das Konto darüber selbst zahlt, ist erlaubt; die Zeile zeigt dann „Unter dem,
was {name} zahlt: Jede Line kostet {n} Credits Verlust“, und Speichern geht
trotzdem.

**Speichern** sichert Gruppe, eigene Werte und Preise zusammen; **Verwerfen**
verwirft die Änderungen. Verlässt du die Seite mit ungespeicherten Änderungen,
fragt das Panel nach. Diese Seite ändern das Team und das Konto direkt
darüber; Konten weiter oben lesen sie nur („Nur {name} und das Team ändern
Berechtigungen und Preise dieses Kontos; du siehst sie, wie sie sind.“).

### Schritt 4 – Credits geben

1. In der Zeile von `muster-media` **Aktionen › Credits**.
2. **Betrag**: `100`. Positive Werte fügen Credits hinzu, negative ziehen sie ab.
3. **Notiz**: z. B. `Rechnung 2026-104`.
4. **Erhaltener Betrag (optional)**: Hat dir der Reseller bar oder per
   Überweisung gezahlt, trägst du hier den Geldbetrag ein. Er wird mit der
   Buchung gespeichert.
5. **Buchen**. Das Panel meldet „100 Credits für muster-media gebucht.“

`muster-media` überträgt nun im Reseller-Panel selbst Credits an `kanalwerk`
und kann sie bis zu dessen Guthaben zurücknehmen. Credits wandern nur zwischen
einem Konto und den Konten direkt darunter. Direkt zwischen zwei Resellern
verschieben kannst du als Team nicht: Du buchst bei einem ab und beim anderen
dazu.

### Schritt 5 – Bearbeiten: Firma, DNS, Branding, Notizen

**Aktionen › Bearbeiten** öffnet einen Dialog. Benutzername, E-Mail, Passwort,
Gruppe und übergeordnetes Konto lassen sich hier nicht ändern.

| Feld | Wirkung |
|---|---|
| **Firma** | Nur zur Anzeige. |
| **DNS** | Nur wenn das Konto die Berechtigung **Eigene Marke und DNS** hat. |
| **Abrechnungsmodell** | Credits pro Line oder ein Unlimited-Plan (Abschnitt 6). |
| **Berechtigungen & Preise** | „Gruppe {group}: Berechtigungen, eigene Werte und der Credit-Preis jedes Pakets.“ **Öffnen** führt zu Schritt 3. |
| **Branding (White Label)** | **Markenname**, **Farbe**, **Logo** (max. 1 MB) und **Support-Kontakt**. Nur mit **Eigene Marke und DNS**; ohne zeigt der Dialog die Marke des Kontos darüber. |
| **Notizen** | Sieht nur dein Team. |
| **Alle Lines pausieren** | Siehe Abschnitt 7. |
| **Konto deaktivieren** | Siehe Abschnitt 7. |

Testlines, API und eigene Marke sind Berechtigungen (Schritt 3), keine Schalter
in diesem Dialog.

---

## 4. Credits

### Was Credits kostet

| Vorgang | Credits |
|---|---|
| Reseller erstellt eine Line | Sein **Preis** für das Paket (Schritt 3), abgebucht beim Konto, das die Line erstellt. |
| Reseller verlängert eine Line | Wieder sein Preis. Bei einem größeren Paket auch die Differenz für die Restzeit ([Lines](./lines.md), Abschnitt 6). |
| Reseller wechselt das Paket einer Line | Größeres Paket: die Differenz für die Restzeit. Kleineres: kostenlos, keine Erstattung. |
| Line wird kurz danach gelöscht | Zurück, innerhalb der **Erstattungsfrist für Credits** (siehe unten). |
| Testpaket | Nur wenn sein Preis mehr als 0 Credits ist. |
| Team erstellt oder verlängert | Kostenlos. |
| Reseller mit Unlimited-Plan | Kostenlos; er zahlt den Plan. |

Das handelnde Konto zahlt immer seinen eigenen Preis: Erstellt `muster-media`
selbst eine Line, zahlt es seinen Preis, nicht den von `kanalwerk`. Ein Reseller
erstellt Lines nur aus den Paketen, die er verkaufen darf.

Ein Guthaben kann **nie unter 0** fallen. Reicht es nicht, heißt es „Nicht
genügend Credits.“ Das gilt auch für deine Korrekturen: Ziehst du mehr ab, als
das Konto hat, lehnt das Panel ab. Team-Konten haben keine Credits.

**Erstattungsfrist:** unter **Einstellungen › Allgemein › Erstattungsfrist für
Credits**. Wird eine Line innerhalb so vieler Minuten nach Erstellung oder
Verlängerung gelöscht, gehen die Credits zurück. Standard 30 Minuten, 0 = nie,
höchstens 1440 (ein Tag). Ein Reseller löscht Lines nur mit der Berechtigung
**Lines löschen**.

### Der Credit-Verlauf

Im Dialog **Credits** steht unten der **Credit-Verlauf** mit den letzten 200
Buchungen. Jede Zeile zeigt Betrag, Grund, Notiz, Zeit, wer gebucht hat, und
den Stand danach („= …“). Die Gründe:

| Eintrag | Bedeutung |
|---|---|
| **Credits gutgeschrieben** | Du hast Credits gebucht. |
| **Manuelle Korrektur** | Du hast Credits abgezogen. |
| **Von {name} erhalten** / **An {name} übertragen** | Übertrag zwischen einem Konto und dem direkt darunter. |
| **Bei {name} zurückgenommen** / **Von {name} zurückgenommen** | Das Konto darüber hat Credits vom Konto direkt darunter zurückgenommen. |
| **Neue Line {line}** / **Line {line} verlängert** | Für eine Line ausgegeben. |
| **Paketwechsel der Line {line}** | Die Differenz für ein größeres Paket. Eine Verlängerung mit einem größeren Paket bucht zwei Zeilen: die Verlängerung und diese. |
| **Erstattung für Line {line}** | Zurück nach Löschen in der Erstattungsfrist. Die ursprüngliche Buchung trägt dann **Erstattet**. |
| **Credits gekauft** / **Von {name} gekauft** / **An {name} verkauft** | Kauf über ein Credit-Paket im Shop. |
| **Unlimited-Plan** | Monatsbetrag eines Unlimited-Plans. |
| **Konto gelöscht – Guthaben ausgebucht** | Restguthaben beim Löschen (Abschnitt 7). |
| **Übertragenes Guthaben** | Startwert aus einer Übernahme. |

Buchungen lassen sich nicht ändern oder löschen. Einen Fehler korrigierst du mit
einer Gegenbuchung. Alle Buchungen aller Konten sieht der Inhaber unter
**Kunden & Verkauf › Bestellungen › Credit-Journal**.

---

## 5. Im Blick behalten

### Die Baum-Ansicht mit Ampel

**Baum** zeigt den ganzen Baum zum Auf- und Zuklappen. Jede Zeile zeigt:

- einen farbigen Punkt (die **Ampel**) und darunter die Gründe,
- Gruppe, Status und „{n} darunter“,
- wann das Konto sich zuletzt angemeldet hat,
- **Credits** mit der Schätzung „≈ {n} Tage“, wie lange das Guthaben reicht,
- Lines als **aktiv / Lines**,
- **Credits / 30 Tage**: in 30 Tagen verbraucht und weitergegeben,
- Knöpfe für Credits und Bearbeiten.

Die Ampel vergleicht das Guthaben mit den in den letzten 30 Tagen verbrauchten
und weitergegebenen Credits und prüft Anmeldungen und ablaufende Lines. Oben
filterst du nach Farbe:

| Ampel | Wann |
|---|---|
| **Handeln** (rot) | Konto deaktiviert, die Credits reichen keine 3 Tage mehr, oder der Unlimited-Plan ist gesperrt (Lines gestoppt). |
| **Beobachten** (gelb) | Credits für weniger als 14 Tage, keine Credits bei laufenden Lines, Plan nicht bezahlt, seit 30 Tagen keine Anmeldung, oder viele Lines laufen diese Woche ab (mindestens 3 und mindestens ein Viertel der aktiven). |
| **Okay** (grün) | Nichts davon. |

Die Ansicht aktualisiert sich jede Minute.

### Reseller-Berichte

**Kunden & Verkauf › Reseller › Reseller-Berichte** zeigt Credits und Lines pro
Reseller in einem Zeitraum. Wähle **Von** und **Bis** (Vorgabe: der laufende
Monat bis heute, das Bis-Datum zählt mit). Tage und Monate richten sich nach der
Zeitzone des Panels.

- Kacheln: **Credits erhalten**, **Credits verbraucht**, **Lines erstellt** (mit
  „{n} verlängert“) und **Bezahlt (Pakete)**.
- Diagramm **Letzte 12 Monate**: erhaltene und verbrauchte Credits pro Monat.
- Tabelle pro Konto: **Credits erhalten**, **Credits verbraucht**, **An
  Sub-Reseller**, **Lines erstellt**, **Verlängert**, **Aktive Lines**
  (aktiv / gesamt) und das aktuelle Guthaben (**Credits**). Sortiert ist nach
  **Credits verbraucht**; ein Klick auf eine Spaltenüberschrift sortiert um.
- **CSV** lädt die Tabelle herunter. Hat ein Konto in mehreren Währungen
  bezahlt, steht es mit einer Zeile je Währung darin; die übrigen Zahlen stehen
  in der ersten.

So werden die Zahlen gezählt:

| Wert | Enthält |
|---|---|
| **Credits erhalten** | Von dir gebucht, gekauft und vom Konto darüber übertragen. |
| **Credits verbraucht** | Für Lines und Unlimited-Plan ausgegeben, abzüglich Erstattungen. |
| **Lines erstellt**, **Verlängert** | Was das Konto selbst erstellt und verlängert hat (Testlines eingeschlossen), auch ohne Credits: im Unlimited-Plan oder mit einem Paket für 0 Credits. Lines ohne Abbuchung zählen ab Version 2.0.7. |
| **An Sub-Reseller** | An Konten darunter übertragen oder verkauft. |
| **Bezahlt (Pakete)** | Bezahlte Shop-Bestellungen im Zeitraum. Geldbeträge, die du beim Buchen von Hand einträgst, zählen hier nicht. Verschiedene Währungen stehen nebeneinander und werden nicht zusammengezählt. |

> **Hinweis:** Weil Credits den Baum hinunter weitergegeben werden, erscheint
> derselbe Credit auf mehreren Ebenen unter **Credits erhalten**. Die Summe in
> der Kachel ist deshalb größer als das, was du selbst gebucht hast.

---

## 6. Credits oder Unlimited-Plan

Im Dialog **Bearbeiten** steht unter **Abrechnungsmodell**, wie ein Konto
zahlt. Standard ist „Credits pro Line (kein Unlimited-Plan).“

Ein **Unlimited-Plan** ist eine Monatsgebühr in Credits statt Credits pro
Line: Das Konto erstellt Lines beliebiger Laufzeit kostenlos, bis zur Zahl
**Aktive Lines** des Plans. Diese Zahl gilt für den ganzen Baum, also eigene
Lines und die aller Unterkonten. Die Gebühr wird jeden Monat am Starttag des
Plans vom Guthaben des Kontos gebucht (in kürzeren Monaten am letzten Tag); sie
zahlt das Konto mit dem Plan, die Konten darunter zahlen nichts.

So kommt ein Konto zu einem Plan:

- **Plan zuweisen** im Dialog **Bearbeiten** (nur bei Konten der obersten
  Ebene). **Ersten Monat jetzt buchen** zieht den ersten Monat sofort
  vom Guthaben ab; aus = der erste Monat ist kostenlos.
- Oder der Reseller der obersten Ebene wählt einen aktivierten Plan selbst in
  seinem Panel.

Zurück auf Credits stellen kann das Konto selbst nicht, nur der Inhaber mit
**Zurück zu Credits**. Die Lines bleiben dabei, wie sie sind.

Reicht das Guthaben am Fälligkeitstag nicht, ist der Plan **Überfällig**. Nach
der Kulanzfrist (Standard 3 Tage) wird er **Gesperrt**: Die Lines des Kontos
**und aller Konten darunter** stoppen, bis er bezahlt ist. Die Pläne selbst
legst du im Shop unter **Unlimited-Pläne** an (Kapitel
[Shop, Zahlungen & Newsletter](./shop-und-zahlungen.md)).

---

## 7. Deaktivieren und Löschen

| | **Konto deaktivieren** | **Löschen** |
|---|---|---|
| Anmelden | Sofort abgemeldet, Anmelden gesperrt bis zur erneuten Aktivierung. | Nicht mehr möglich, endgültig. |
| Lines des Kontos | **Laufen weiter.** | Löschen geht erst, wenn das Konto keine Lines mehr hat. |
| Konten darunter | Bleiben aktiv. | Löschen geht erst, wenn kein Konto mehr darunter ist. |
| Credits | Bleiben auf dem Konto. | Das Restguthaben wird ausgebucht und ist weg. |
| Branding, DNS, Shop | Eigene Marke und Domain gelten nicht mehr, der Shop des Kontos verkauft nicht mehr. | – |
| Verlauf | Bleibt. | Bleibt im Credit-Journal. |

Hat das Konto noch Lines, meldet das Panel: „Diesem Konto gehören noch Lines.
Bitte diese zuerst löschen oder verschieben.“ Verschieben geht in **Lines** per
Massenaktion **Besitzer** (siehe Kapitel [Lines](./lines.md)).

> **Tipp:** Willst du einen Reseller nur stoppen, deaktiviere ihn. Seine Kunden
> schauen dann weiter, und du kannst ihn jederzeit wieder aktivieren.

Sollen auch die Kunden eines Resellers nicht mehr schauen, wählst du im Menü
**Aktionen** des Kontos **Alle Lines pausieren** (oder den Schalter unter
**Bearbeiten**). Dann spielt keine Line des Kontos und keines Kontos darunter, bis
du **Alle Lines fortsetzen** wählst; Player zeigen „Diese Line ist pausiert. Bitte
wenden Sie sich an Ihren Anbieter.“ Die Lines behalten ihren eigenen Status und
ihre Laufzeit läuft weiter, Fortsetzen schaltet also genau die Lines wieder ein,
die vorher an waren. Die Liste zeigt **Lines pausiert** beim Konto und
**Pausiert** bei seinen Lines. Pausieren wirkt unabhängig von **Konto
deaktivieren**; du kannst eines oder beides nutzen. Eine Pause, die das Team
setzt, hebt nur das Team auf: Das Konto darüber kann sie nicht fortsetzen (das Konto zeigt „Vom Panel-Team pausiert“).

---

## 8. Häufige Fragen

**Ich kann einem Reseller keine Credits abziehen.**
Ein Guthaben kann nicht unter 0 fallen. Ziehe höchstens so viel ab, wie das
Konto hat.

**Ein Reseller sagt, er hat Credits bezahlt, sie sind aber nicht da.**
Kauft er über einen Shop, kommen die Credits erst, wenn die Bestellung bezahlt
ist (siehe **Kunden & Verkauf › Bestellungen**). Bei Barzahlung oder Überweisung buchst du
sie selbst über **Credits**.

**Kann ich einen Reseller in eine andere Gruppe verschieben?**
Ja: **Berechtigungen & Preise › Gruppe**. Das Team darf jede Gruppe wählen, ein
Konto darüber nur die Gruppen, in denen es Sub-Reseller anlegen darf.

**Kann ich einen Reseller unter ein anderes Konto verschieben?**
Nein. Das übergeordnete Konto steht beim Anlegen fest. Lege bei Bedarf ein
neues Konto an und verschiebe die Lines dorthin.

**Ein Konto darunter soll eine eigene Domain bekommen.**
Gib ihm die Berechtigung **Eigene Marke und DNS**: als **Eigener Wert** auf
seiner Seite **Berechtigungen & Preise** oder in seiner Gruppe. Das Konto
darüber muss sie auch haben. Dann erscheinen DNS und Branding.

**Ein Reseller soll nur einige Pakete verkaufen.**
Setze **Pakete** in seiner Gruppe oder als **Eigener Wert** für dieses Konto.
Sein Shop verkauft dann auch nur diese Pakete.

**Warum zeigt ein Konto „Begrenzt durch {name}“?**
Das Konto darüber hat weniger von dieser Berechtigung. Ein Konto bekommt nie
mehr als das Konto darüber; gib zuerst dem Konto darüber mehr.

**Bekommt ein Reseller Credits zurück, wenn ich seine Line lösche?**
Nur innerhalb der **Erstattungsfrist für Credits** nach Erstellen oder
Verlängern (Standard 30 Minuten). Der Löschdialog zeigt, wie viele Credits
zurückgehen.

**Was sieht ein Reseller von den Konten unter ihm?**
Den ganzen Baum: ihre Lines, Verbindungen, Credits, Berichte und Tickets und
ihre Berechtigungen und Preise, nicht aber die anderer Zweige. Ändern kann er
nur die Konten direkt unter ihm. Mehr im Kapitel
[Das Reseller-Panel](./reseller-panel.md).

**Wie hole ich Reseller aus XUI herüber?**
Der XUI-Import übernimmt die Reseller-Gruppen, den Baum in jeder Tiefe und die
Credits. Siehe Kapitel [Umzug von XUI.one](./umzug-von-xui.md).
