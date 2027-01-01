---
description: "Zahlungen per 11Pay oder manuell in IPTV OS einrichten, einen Shop bauen und veröffentlichen, Bestellungen, Kunden und Newsletter betreuen."
---

# Shop, Zahlungen und Newsletter

Im **Shop** kaufen Kunden Lines direkt bei dir: Sie wählen ein Paket, zahlen und
bekommen ihren Zugang sofort. Reseller kaufen dort Credit-Pakete. Dieses
Kapitel zeigt, wie du Zahlungen einrichtest, einen Shop baust und
veröffentlichst und danach Bestellungen, Kunden und Newsletter betreust. Das
durchgehende Beispiel: der Shop „Kanalstern“ auf `shop.kanalstern.example`,
der das Paket „Deutschland · 1 Monat“ für 9,99 € verkauft.

Im Menü findest du alles unter **Kunden & Verkauf › Shop** und
**Kunden & Verkauf › Kunden**.

Shop und Krypto-Zahlungen beschreibt auch iptv-os.com: [Shop und Krypto-Zahlungen](https://iptv-os.com/de/features/shop-payments).

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **Shop** | Eine Verkaufs-Website mit eigenem Namen, Theme, Texten, Sprachen, Währung und eigenen Domains. Du kannst beliebig viele haben. |
| **Haupt-Shop** | Der Shop, den ältere Panels schon vor den Shops hatten. Er antwortet unter der Adresse des Panels und kann nicht gelöscht werden. Neue Panels haben keinen. |
| **Entwurf** / **Veröffentlicht** / **Geschlossen** | Die drei Zustände eines Shops. Nur ein veröffentlichter Shop ist für Besucher erreichbar. |
| **Zahlungseinstellungen** | 11Pay oder manuelle Zahlung. Sie gilt für alle deine Shops. |
| **Bestellung** | Ein Kauf im Shop: neue Line, Verlängerung oder Credit-Paket. |
| **Kundenkonto** | Das Konto, mit dem sich ein Kunde im **Kundenbereich** anmeldet. Darin liegen seine Lines und Bestellungen. |

Die Kurzform:

> **Erst die Zahlung einrichten, dann den Shop bauen, dann veröffentlichen.**

---

## 2. Wo was liegt

**Kunden & Verkauf › Shop** hat drei Tabs: **Shops**, **Shop-Statistik** und
**Newsletter**. Die Bestellungen haben einen eigenen Menüpunkt, **Kunden &
Verkauf › Bestellungen** (Abschnitt 8). Die Seite **Shops** hat noch einmal
eigene Tabs:

| Tab | Inhalt |
|---|---|
| **Shops** | Deine Shops und die Shops deiner Reseller. |
| **Zahlungen** | 11Pay, manuelle Zahlungen, was bezahlt werden kann, Währungen. Ein roter Punkt zeigt, dass noch etwas fehlt. |
| **Shop-Kategorien** | Die obere Navigation der Shops und die Senderlogos. |
| **Credit-Pakete** | Credit-Mengen, die Reseller kaufen können. |
| **Unlimited-Pläne** | Monatspläne für Reseller. |
| **Gutscheine** | Rabattcodes. |
| **Prämien** | Freunde einladen und Treueguthaben. |
| **E-Mail-Schutz** | Kein kostenloser Test für Wegwerf-Adressen. |

Welche Pakete ein Shop verkauft, stellst du im Paket selbst ein (Kapitel
[Pakete](./pakete.md), Abschnitt „Verkauf an Kunden“).

---

## 3. Das Beispiel: der Shop „Kanalstern“

### Schritt 1 – Zahlungen einrichten

**Shop › Shops**, Tab **Zahlungen**. Steht oben „Zahlungen sind noch nicht
eingerichtet“, kann noch niemand bezahlen. Du kannst mehrere Zahlungsarten anbieten.

**11Pay** ist anfangs ausgeschaltet. Jeder Reseller verbindet seinen eigenen Shop.

1. Richte in 11Pay eine Wallet für den Empfang ein. Öffne dann **Developers** und wähle **Create panel key**. Die Karte **Connect your IPTV OS panel** zeigt auch die API-Adresse.
2. Gib unter **11Pay-API-Adresse** die öffentliche HTTPS-Adresse der API ohne Pfad und unter **API-Key** den `ipk_`-Schlüssel ein. Gib niemals einen Wallet-Schlüssel oder eine Wiederherstellungsphrase ein.
3. Wähle **Prüfen und verbinden**. Kontrolliere Shopname und ID. Kunden können damit noch nicht bezahlen.
4. Verwende einen dreistelligen Währungscode und wähle **11Pay aktivieren**. Falls du die Zahlungsarten im Shop einschränkst, wähle dort auch **11Pay** aus.
5. **Verbindung testen** prüft den Shop und den registrierten Webhook. Bei einer öffentlichen HTTPS-Adresse des Panels löst eine signierte Meldung die Rechnungsprüfung aus. Das Panel fragt den Status auch regelmäßig ab.

**Ausschalten** stoppt neue 11Pay-Bestellungen. Danach kannst du mit **Verbindung ändern** den Shop wechseln. Halte den bisherigen Shop und seinen Schlüssel für offene Bestellungen verfügbar. Manuelle Bestellungen behalten ihre Zahlungsart.

Unter **Credits kaufen** zeigt jedes Paket **Mit 11Pay bezahlen**, wenn diese Zahlungsart ausgewählt ist. Auch bei geschlossenem Verkauf bleiben bisherige Bestellungen unter **Meine Bestellungen** sichtbar. Prüfe dort den Status, bevor du eine weitere Zahlung startest.

Geld, das nach Ablauf der Frist eintrifft, bei Rechnungsschluss nicht reicht oder nicht zugeordnet werden kann, löst nie eine Lieferung aus. Die Bestellung wird geschlossen, du bekommst einen Hinweis und klärst es in 11Pay mit dem Käufer.

**Umstieg von BTCPay**

BTCPay Server gehört seit Version 2.0.2 nicht mehr zum Panel. Das Update löscht die gespeicherten Verbindungen mit ihren Schlüsseln. Ein Shop, der BTCPay als Zahlungsart hatte, nimmt stattdessen **11Pay**; verbinde es, damit Kunden dort wieder mit Krypto bezahlen können. Bezahlte Bestellungen bleiben in der Liste.

Offene BTCPay-Bestellungen prüft das Panel nicht mehr selbst. Sie tragen **BTCPay (entfernt)**. Sieh in BTCPay nach, ob das Geld da ist, und wähle dann im Menü der Bestellung **Zahlung erhalten** oder **Bestellung stornieren**. Den Webhook und den API-Key des Panels kannst du danach in BTCPay löschen.

**Manuelle Zahlungen** (Überweisung, PayPal, Bargeld):

1. **Manuelle Zahlung anbieten**: an.
2. **Zahlungsdaten für den Käufer**: z. B. IBAN und Empfänger. Der Käufer sieht
   sie zusammen mit dem Verwendungszweck seiner Bestellung.
3. Neue manuelle Bestellungen meldet das Panel über die Benachrichtigungen. Du
   bestätigst sie, sobald das Geld da ist (Abschnitt 8). Eine unbezahlte
   Bestellung schließt sich nach 7 Tagen.

Unter **Was bezahlt werden kann** schaltest du ein, wofür gezahlt wird:

| Schalter | Wirkung |
|---|---|
| **Reseller kaufen Credits** | Deine direkten Reseller kaufen Credit-Pakete. Sub-Reseller erhalten ihre Credits von ihrem Reseller. |
| **Kunden verlängern ihre Line** | Kunden deiner eigenen Lines verlängern im Kundenbereich. |
| **Shop für Neukunden** | Neukunden wählen ein Paket, bezahlen und erhalten sofort ihre Line. |
| **Kunden erstellen Konten** | Neukunden registrieren sich mit E-Mail und Passwort. |

Für „Kanalstern“: **Shop für Neukunden**, **Kunden verlängern ihre Line** und
**Kunden erstellen Konten** an. Sobald auf dem Tab etwas geändert ist, zeigt
die Leiste unten im Fenster „Ungespeicherte Änderungen“ mit **Verwerfen** und
**n Änderungen speichern**; ein Klick speichert alle Karten des Tabs, die
Währungen eingeschlossen.

> **Achtung:** Ohne **Shop für Neukunden** ist die Kasse deiner Shops für neue
> Kunden zu, auch wenn ein Shop veröffentlicht ist. Die Prüfung vor dem
> Veröffentlichen fragt diesen Schalter nicht ab.

Weitere Karten auf demselben Tab:

- **Verlängerungserinnerungen**: E-Mail an deine Kunden 1–30 Tage vor Ablauf,
  mit Link zum Verlängern. Braucht die E-Mail-Einrichtung. **Und noch einmal**
  schickt weitere E-Mails 7, 3 oder 1 Tag vorher; jede geht einmal hinaus, und
  eine Line, die ihrem Ende schon näher ist, bekommt nur die letzte. **Testlines** legt
  fest, ab welcher Laufzeit auch Tests sie bekommen (Standard: **Ab 24
  Stunden**), oder **Alle Testlines** oder **Keine E-Mail**. Ein Test wird
  erinnert, sobald die Hälfte seiner Laufzeit vorbei ist.
- **Restream-Pakete**: **Restream-Pakete verkaufen**. Die Pakete und ihr
  Rabatt pro Zeitraum liegen unter **Pakete › Restream-Pakete**; welche ein
  Shop verkauft, für welche Zeiträume und zu welchem Preis, in seinem Tab
  **Angebot** (Schritt 4).
- **Währungen**: die Währung deiner Preise, die weiteren Währungen, in denen
  deine Shops verkaufen können, und die **Rundung umgerechneter Preise**, z. B.
  **Auf ,99** (12,37 → 11,99).
  - **Hauptwährung**: darin gibst du alle Preise ein, anfangs `EUR`. Beim
    Wechsel rechnet das Panel Beträge **nicht** um: Aus 9,99 EUR werden
    9,99 USD, auch bei Credit-Paketen und Prämienguthaben. Prüfe danach deine
    Preise. Bereits aufgegebene Bestellungen behalten ihre Währung.
    Manuelle Kurse rechnet das Panel auf die neue Hauptwährung um. Hatte sie
    keinen Kurs, gibst du sie neu ein. Deine eigenen Shops, die in der alten
    Hauptwährung verkaufen, wechseln mit, auch ihre eigenen Preise und die
    Mindestpreise für Reseller. Ein Paket mit exaktem Preis in der neuen
    Währung übernimmt diesen Preis.
  - **Automatisch**: Das Panel liest den Kurs selbst von
    [Frankfurter](https://frankfurter.dev) und nutzt ihn mit deinem
    **Aufschlag** (z. B. `2` %). Die Karte zeigt den Marktkurs und sein Datum.
    So sind die Währungen auf einem neuen Panel eingestellt.
  - **Manuell**: Du gibst den Kurs ein (1 EUR = …). Er bleibt, wie du ihn
    eingegeben hast.
  - **Nicht angeboten**: Kein Shop kann in dieser Währung verkaufen.
  - **Automatische Kurse aktualisieren**: **Alle 12 Stunden** oder **Alle 24
    Stunden**. **Kurse jetzt abrufen** liest sie sofort neu, höchstens einmal
    pro Minute.

> **Datenschutz:** Solange eine Währung auf **Automatisch** steht, fragt das
> Panel `api.frankfurter.dev` ab. Die Anfrage enthält keine Daten von dir, der
> Dienst sieht aber die IP-Adresse deines Servers. Manuelle Kurse kontaktieren
> niemanden.

Zwei Sicherungen verhindern, dass eine Preisliste mit automatischen Kursen springt:

- Ein fehlgeschlagener Abruf behält den letzten Kurs. Die Karte meldet „Der
  letzte Abruf der Wechselkurse ist fehlgeschlagen“, das Panel schickt eine
  Benachrichtigung und versucht es einige Stunden später erneut.
- Ein Kurs, der sich seit dem letzten um mehr als **Kursbewegung
  zurückhalten ab** (Standard 5 %) bewegt hat, wird zurückgehalten. **Neuen
  Kurs übernehmen** übernimmt ihn.

Ein exakter Preis pro Währung in einem Paket (**Pakete › bearbeiten › Weitere
Währungen**) ändert sich nie, gleich wie der Kurs steht.

### Schritt 2 – Pakete und Kategorien

1. Öffne das Paket „Deutschland · 1 Monat“ und schalte **Im Shop und für
   Verlängerungen anbieten** ein, **Preis (EUR)** `9.99` (Kapitel
   [Pakete](./pakete.md)).
2. Optional: **Shop › Shops**, Tab **Shop-Kategorien**, **Neue Kategorie**,
   z. B. „Deutschland“ mit **Adresse** `deutschland`. Kategorien bilden die
   obere Navigation des Shops. Ohne Kategorie stehen alle Pakete unter
   „Tarife“. Das Paket ordnest du in seinem Formular unter **Darstellung im
   Shop › Shop-Kategorie** zu.

Unter **Senderlogos im Shop** wählst du bis zu 40 Sender für das Logo-Band
unter dem Hero. Ohne Auswahl nimmt der Shop jeden Tag andere Sender mit
https-Logo.

### Schritt 3 – Den Shop anlegen

**Shop › Shops**, **Neuer Shop**. „In drei Schritten zum Entwurf.“

1. **Theme**: z. B. „Hell und luftig, runde Karten, ein sanfter Verlauf.“
   **Weiter**.
2. **Identität**:
   - **Name**: `Kanalstern`. Jeder Shop des Panels braucht einen eigenen Namen
     (**Anderen Namen vorschlagen** würfelt einen).
   - **Hauptfarbe**, **Währung**, **Standardsprache** und **Sprachen**.
   - Optional **Für wen ist dieser Shop?** mit **Land**, **Schwerpunkt** und
     **Tonfall**.
   - **Entwurf anlegen**.
3. **Domain**: Verbinde eine freie Domain des Panels oder füge einen neuen
   Host hinzu (Schritt 5). Oder **Editor öffnen** und das später erledigen.

Der neue Shop ist ein Entwurf mit Beispielseiten. Die Beispieltexte sind
markiert; du schreibst sie vor dem Veröffentlichen um.

### Schritt 4 – Im Editor gestalten

Der Editor speichert von selbst („Alle Änderungen gespeichert“), hat
**Rückgängig** / **Wiederholen** und rechts eine Vorschau. Klickst du in der
Vorschau auf einen Abschnitt, öffnet er sich zum Bearbeiten. Die Tabs:

| Tab | Was du dort einstellst |
|---|---|
| **Marke** | Name, Logo, Browser-Symbol, Bild für geteilte Links, Theme, Farben, Schrift und Form. **Resellern als Vorlage anbieten** macht den Shop zur Vorlage für Reseller-Shops. |
| **Seiten** | Die Seiten in der Reihenfolge des Menüs (Startseite, Preise, FAQ, Geräte, Sender, Kontakt, eigene Seiten) und ihre Abschnitte. Texte mit „Vor dem Veröffentlichen umschreiben“ musst du ersetzen oder behalten. |
| **Angebot** | Welche Pakete der Shop verkauft (**Alles verkaufen, was im Shop ist** oder einzeln) und für welche **Zeiträume und Preise**, seine Restream-Pakete, **Preisanpassung**, **Kostenlose Tests**, Kategorien und **Zahlungsarten**. |
| **Sprachen & SEO** | Sprachen, Währung, **Titel der Website** und **Beschreibung der Website**. Jeder Shop braucht eigene. |
| **Rechtliches & Support** | **AGB (Link)**, **Datenschutz (Link)**, Impressum, Erstattungszeile, Support-Kontakte, **Bestellen per Nachricht** (WhatsApp/Telegram), **Über einen anderen Shop verkaufen** (z. B. WHMCS, Abschnitt 4). |
| **Optionen** | Abschnitte und Checkout: Gutscheinfeld, verkaufte Geräte, **Hinweisleiste**, **Karte für den kostenlosen Test**, Bewertungen, **Abgebrochene Checkouts**. Manche Optionen sind planabhängig. |
| **Domains** | Die Adressen des Shops (Schritt 5). |
| **Beiträge** | Blog, News, Angebote und Hilfetexte. |
| **Bewertungen** | Was Käufer geschrieben haben: veröffentlichen, ausblenden, beantworten. Bewertungen schreiben nur Käufer nach einer bezahlten Bestellung. |
| **Statistik** | Besucher, Bestellungen, Umsatz je Währung und Hero-Tests (A/B). |
| **Zustand** | „Was dieser Shop zum Verkaufen braucht.“ Mit **Alle sicheren Punkte beheben**. |

Zur **Preisanpassung** im Tab **Angebot**: Sie hebt oder senkt jeden Preis des
Shops gegenüber dem Preis im Paket, z. B. −10 = zehn Prozent günstiger. Das
Panel speichert nur Werte von −50 bis 100.

#### Zeiträume und Preise

Jeder Shop entscheidet, für welche Zeiträume er jedes Paket verkauft: 1 bis 12
Monate und 2 Jahre. **Zeiträume** in der Zeile eines Pakets öffnet sie:

- Hake die Zeiträume an, die hier verkauft werden. Ohne Auswahl wird ein
  Line-Paket für seine eigene Laufzeit verkauft (ein 30-Tage-Paket: 1 Monat)
  und ein Restream-Paket für 1–6 Monate. **Zurück zu den Standard-Zeiträumen**
  entfernt die Auswahl.
- Lass den Preis leer für den **automatischen**: der Preis des Pakets für seine
  eigene Laufzeit in diesem Shop, auf den Zeitraum umgerechnet und wie jeder
  Preis gerundet. „Deutschland · 1 Monat“ zu 9,99: 3 Monate 29,99, 12 Monate
  119,99. Der automatische Preis eines Restream-Pakets ist sein Monatspreis
  abzüglich seines **Rabatts pro Zeitraum** (Kapitel [Pakete](./pakete.md)).
- Oder gib einen eigenen Preis des Shops ein (**eigener Preis**), z. B. 12
  Monate `89.00`. Die Kachel zeigt, was das pro Monat ist.

Die Zeile zeigt die verkauften Zeiträume mit ihren Preisen („1 Monat 9,99 € ·
12 Monate 89,00 €“). Preisseite und Shop zeigen einen Tarif pro Zeitraum; mit
den Laufzeit-Tabs des Preisbereichs wechselt ein Besucher zwischen den
Zeiträumen. Der gekaufte Zeitraum bestimmt den Ablauf der Line: 12 Monate =
zwölf Kalendermonate ab der Zahlung (eine Verlängerung: ab dem bisherigen
Ablauf). Der Preis zusätzlicher Verbindungen und im Shop eines Resellers die
Credits werden genauso auf den Zeitraum umgerechnet.

**Verlängern mit einem größeren Paket:** Der Kunde zahlt den Zeitraum und dazu die
Differenz der beiden Pakete für die Zeit, die die Line noch hat. Die Verlängerung
zeigt beide Beträge und die Summe, bevor er zahlt. Ein kleineres Paket gilt, sobald
die Zahlung da ist, und es wird nichts erstattet. Bei Restream-Paketen ist es
genauso. Ein Paket ohne Preis im Shop zählt nach seinen Verbindungen: Nur ein Paket
mit mehr Verbindungen kostet dann eine Differenz. Im Shop eines Resellers zahlt der
Reseller die Differenz in Credits trotzdem ganz. Ausgeschaltete Lines und Lines,
die nie ablaufen, bekommen keine Verlängerung angeboten.

Für „Kanalstern“: Öffne **Zeiträume** bei „Deutschland · 1 Monat“, hake 3 und
12 Monate an und gib 12 Monaten den Preis `89.00`.

Im Shop eines Resellers zeigt jeder Zeitraum zusätzlich den **Mindestpreis**
(den niedrigsten Preis des Betreibers für das Paket, auf den Zeitraum
umgerechnet) und was eine Line dieses Zeitraums den Reseller an Credits
kostet. Ein Preis unter dem Mindestpreis wird nicht übernommen.

#### Kostenloser Test

Die Karte **Kostenlose Tests** enthält den kostenlosen Test des Shops: seine
**Testpakete** (leer = hier kein Test) und **Ein Test pro IP-Adresse innerhalb
von** 1–365 Tagen (Standard 30). Immer gilt: ein Test pro Kundenkonto, nur mit
bestätigter E-Mail-Adresse, keiner für Wegwerfadressen (Abschnitt 7).

> **Tipp:** Hast du noch gar keine Seiten, füllt **Mit Demo-Inhalten füllen**
> den Shop mit den Standardseiten seines Themes. Was du selbst geschrieben
> hast, bleibt.

### Schritt 5 – Die Domain

Im Tab **Domains** unter **Adresse hinzufügen**:

- **Eine freie Domain des Panels**: eine schon geprüfte Domain, die zu keinem
  Shop gehört. Auswählen und **Verbinden**.
- **Ein neuer Host**, z. B. `shop.kanalstern.example` ohne `https://`, dann
  **Host hinzufügen**.

Richte beim neuen Host einen A-Eintrag auf den Server deines Panels. Das
Zertifikat entsteht beim ersten Aufruf von selbst (**Zertifikat OK**). Ein Shop
hat bis zu 5 Domains. Die erste ist die **Hauptadresse**, die anderen leiten
dorthin weiter.

### Schritt 6 – Veröffentlichen

1. Klicke auf **Veröffentlichen**. Das Fenster **Bereit zum Veröffentlichen?**
   prüft alles auf einmal. „Was rot ist, verhindert das Veröffentlichen;
   Warnungen dürfen bleiben.“
2. Rot sind z. B.:
   - „Mit dem Shop ist keine Domain verbunden“
   - „Die Links zu AGB und Datenschutzerklärung fehlen“
   - „Hier kann kein Paket verkauft werden“ (kein Paket mit Preis in der
     Währung des Shops)
   - „Es ist keine Zahlungsart eingerichtet“
   - „In den Seiten stehen noch Beispieltexte oder kopierte Texte“
   - „Er ist einem anderen Shop zu ähnlich“
3. **Zu {tab}** springt zur passenden Stelle. Ist nichts mehr rot,
   **Veröffentlichen**. „Der Shop ist live.“

Die Prüfung **Unterscheidbarkeit** vergleicht den Shop mit deinen anderen
Shops: Texte, Titel, Name, Logo, Farbe und Aufbau. Mehrere Websites, die
dasselbe mit denselben Worten verkaufen, können bei Suchmaschinen ihr Ranking
verlieren. Mit fremden Websites vergleicht die Prüfung nicht.

**Offline nehmen** macht den Shop wieder zum Entwurf; seine Adressen zeigen
dann „Nicht verfügbar“. **Vorschau-Link kopieren** gibt dir einen Link, der eine
Stunde gilt, auch ohne Domain.

---

## 4. Shops verwalten

Auf der Karte eines Shops stehen Status, Domain und die Zahlen unter **Letzte 30
Tage** (Besucher, Bestellungen, Umsatz). Im Menü der Karte:

| Aktion | Wirkung |
|---|---|
| **Duplizieren** | Ein Entwurf mit denselben Seiten und Einstellungen und einem neuen Namen. Alle Texte sind zum Umschreiben markiert. Logo, Bilder und SEO-Texte werden nicht mitkopiert. |
| **Shop zurücksetzen** | Baut den Shop mit einem gewählten Theme neu auf: Seiten, Beiträge, Farben, Logo, Bilder. Name, Domains, Pakete, Preise, Zahlungen und Bestellungen bleiben. Zur Bestätigung tippst du den Namen ein. |
| **Shop schließen** | Die Adressen zeigen „Dieser Shop ist geschlossen“, die Kasse ist zu. Kunden, Lines und Bestellungen bleiben. Der Shop wird 30 Tage aufbewahrt. |
| **Shop löschen** | Sofort und endgültig, mit Seiten, Bildern, Beiträgen und Bewertungen. Bestellungen und Kunden bleiben. |

Geschlossene Shops stehen unter **Geschlossene Shops**. **Wiederherstellen**
holt einen als Entwurf zurück. Nach 30 Tagen löscht das Panel ihn von selbst.

Den Haupt-Shop kannst du weder schließen noch löschen, nur zurücksetzen.

### Shops der Reseller

Unter **Shops der Reseller** siehst du die Shops deiner Reseller. Du kannst sie
schließen, wiederherstellen, zurücksetzen oder löschen; bearbeiten kann sie nur
ihr Besitzer. Reseller legen so viele Shops an, wie sie möchten. Wie
Reseller ihre Shops betreiben, steht im Kapitel
[Das Reseller-Panel](./reseller-panel.md).

Oben in **Shops der Reseller** steht der Schalter **Reseller dürfen über einen
anderen Shop verkaufen**: „Reseller-Storefronts dürfen Käufer in ihren eigenen
Shop schicken (z. B. WHMCS). Ist das aus, laufen ihre Tarife wieder über den
Checkout.“ Er ist standardmäßig an; deine eigenen Shops dürfen es immer.

### Über einen anderen Shop verkaufen (z. B. WHMCS)

Rechnest du in WHMCS oder einem anderen Shop ab, kann ein Shop Käufer statt in
den Checkout in den Warenkorb dieses Shops schicken. Der andere Shop rechnet
dann jede Line dieses Shops ab und legt sie über die API an; das Panel nimmt
dort kein Geld an. Wie WHMCS das macht, steht im Kapitel
[API & WHMCS](./api-und-whmcs.md#wer-kassiert-panel-oder-whmcs).

Im Editor, Tab **Rechtliches & Support**, Karte **Über einen anderen Shop
verkaufen**: „Schickt Käufer statt in den Checkout in den Warenkorb deines
Abrechnungssystems (z. B. WHMCS).“

1. **Externer Shop (z. B. WHMCS)** einschalten: „Die Tarife verlinken auf den
   anderen Shop. Er rechnet jede Line dieser Storefront ab und legt sie über
   die API an: Das Panel nimmt hier keine Zahlungen an – keine Verlängerungen,
   Tarifwechsel, Zusatzverbindungen oder Restream.“
2. **Bestelladresse für alle Tarife**: „Gilt für jeden Tarif ohne eigene
   Adresse. Leer lassen, um je Tarif eine Adresse anzugeben.“ Zum Beispiel
   `https://billing.example.com/cart.php?a=add&pid=12&billingcycle=monthly`.
3. Unter **Adresse je Tarif** gibst du einem Tarif eine eigene Adresse, z. B.
   den Warenkorb-Link des passenden WHMCS-Produkts mit seinem
   Abrechnungszeitraum. Neben jedem Tarif steht, wo er bestellt wird: **Eigene
   Adresse**, **Die Adresse für alle Tarife** oder **Nicht angezeigt**. Ein
   Tarif ohne eine der beiden Adressen erscheint nicht im Shop.
4. **Adresse zum Verlängern** (Pflichtfeld): „Der Kundenbereich deines Shops.
   Dort verlängern und verwalten Kunden ihre Lines; der Button „Verlängern“ im
   Kundenkonto führt dorthin. Pflichtfeld.“ Zum Beispiel
   `https://billing.example.com/clientarea.php?action=services`.
5. **Kunden dürfen sich im Panel anmelden (nur lesen)** (anfangs an). An:
   „Kunden sehen hier ihre Lines, Zugangsdaten und Geräte, ändern ihr Passwort
   und eröffnen Tickets. Jede Zahlung führt zu deinem Shop.“ Aus: „Kunden
   melden sich nur in deinem Shop an: Die Anmeldung im Panel führt zu deinem
   Kundenbereich, offene Sitzungen enden. Die kostenlosen Tests des Panels
   lassen sich dann auch hier nicht anfordern.“
6. **Kostenlose Tests im Panel lassen** (anfangs an): „Der kostenlose Test
   funktioniert wie bisher: Er wird hier angefordert, und die Line wird sofort
   angelegt.“ Aus: „Der Test-Button verlinkt auf die Adresse des Testpakets in
   deinem Shop. Ohne Adresse wird kein Test angeboten.“ Die Testpakete bekommen
   dann je ein Adressfeld. Ist die Anmeldung aus (Schritt 5), geht dieses
   Häkchen aus und lässt sich nicht setzen: Ein Test im Panel braucht hier ein
   Kundenkonto.

Regeln:

- Es gehen nur vollständige Adressen, die mit `https://` beginnen: „Gib
  eine vollständige Adresse ein, die mit https:// beginnt“. Unter jedem Feld
  zeigt der Editor, wohin der Link führt („Öffnet {host}“).
- „Die Kampagnen- und Empfehlungs-Parameter des Besuchs (utm_source,
  utm_medium, utm_campaign, utm_term, utm_content, ref, aff) werden an diese
  Links angehängt.“ So weiß deine Statistik im anderen Shop noch, woher der
  Käufer kam.
- Ohne eine der Adressen lässt sich der Shop nicht speichern: „Gib die
  Adresse für alle Tarife oder mindestens eine je Tarif ein. Sonst lässt sich
  die Storefront nicht speichern.“
- Ohne **Adresse zum Verlängern** lässt er sich auch nicht speichern: „Gib die
  Adresse des Kundenbereichs deines Shops ein. Sonst lässt sich die Storefront
  nicht speichern.“
- Ist der externe Shop an, ist **Bestellen per Nachricht** aus: „Die Tarife
  werden in deinem externen Shop bestellt (siehe unten), daher ist die
  Bestellung per Nachricht aus.“
- Einen gemischten Betrieb gibt es nicht: Der Checkout dieses Shops verkauft
  nichts, und das Panel nimmt für seine Lines keine Verlängerungen,
  Tarifwechsel, Zusatzverbindungen, Restream-Bestellungen oder Gutscheine an.
  Nur die kostenlosen Tests können im Panel bleiben.
- Stellst du einen bestehenden Shop um und hat er noch unbezahlte Bestellungen
  aus dem Checkout, sagt der Editor das: „{n} offene Bestellungen dieser
  Storefront stammen aus dem Checkout des Panels. Sie bleiben offen – nichts
  wird storniert –, aber Kunden sehen nicht mehr, wie sie sie bezahlen.“ Kunden
  sehen bei so einer Bestellung statt **Jetzt bezahlen** „Wird hier nicht mehr
  bezahlt“.
- Schaltest du **Reseller dürfen über einen anderen Shop verkaufen** aus, sehen
  Reseller-Shops: „Der Betreiber hat das für Reseller-Storefronts
  abgeschaltet. Deine Tarife laufen wieder über den Checkout, bis es wieder
  eingeschaltet ist.“

---

## 5. Gutscheine

**Shop › Shops**, Tab **Gutscheine**, **Neuer Gutschein**:

| Feld | Wirkung |
|---|---|
| **Code** | 3–40 Buchstaben, Ziffern, - oder _, z. B. `WINTER10`. Groß-/Kleinschreibung egal. |
| **Rabatt** | **Prozent** (1–100) oder **Fester Betrag**. Ein fester Betrag hat eine Währung und gilt in Shops, die in dieser Währung verkaufen. |
| **Wert** | z. B. `10` für 10 %. |
| **Gültig für** | **Alles**, **Credit-Pakete (Reseller)**, **Verlängerungen** oder **Shop (neue Lines)**. |
| **Max. Nutzungen** | 0 = unbegrenzt. |
| **Gültig bis** | Leer = unbegrenzt. |
| **Einmal pro Käufer** | Vorgabe an: ein Code pro Kunde oder Reseller, für eine bezahlte Bestellung. |

Ein Gutschein gilt in allen deinen Shops. Der Rabatt ist höchstens so hoch wie
die Bestellung; ist sie dadurch kostenlos, wird sie sofort ausgeliefert. Das
Gutscheinfeld in der Kasse kannst du pro Shop unter **Optionen** ausblenden;
Gutschein-Links funktionieren dann weiter.

---

## 6. Credit-Pakete und Unlimited-Pläne

**Credit-Pakete** sind die Angebote, mit denen Reseller bei dir Credits
kaufen: **Neues Credit-Paket**, **Name**, **Credits** (z. B. 100), **Preis** in
deiner Grundwährung, **Aktiviert**. Die Tabelle zeigt auch den Preis **Pro
Credit**. Damit Reseller kaufen können, muss **Reseller kaufen Credits** an
sein (Schritt 1). Bezahlte Credits landen sofort auf dem Konto des Resellers.

**Unlimited-Pläne** sind eine Monatsgebühr in Credits statt Credits pro Line.
**Neuer Plan**:

| Feld | Wirkung |
|---|---|
| **Aktive Lines** | Obergrenze im ganzen Baum: eigene Lines und die aller Unterkonten. Vorgabe 500. |
| **Credits pro Monat** | Wird monatlich vom Guthaben des Kontos gebucht. Vorgabe 100. |
| **Inklusive Unterkonten** / **Credits pro zusätzlichem Unterkonto** | Jedes Unterkonto über die inklusiven hinaus kostet monatlich extra. |
| **Beschreibung (für Reseller sichtbar)** | Was der Reseller bei der Wahl sieht. |
| **Aktiviert** | Reseller, die direkt mit dir arbeiten, können den Plan wählen. |

Darunter zeigt **Konten mit Plan** Status (**Bezahlt**, **Überfällig**,
**Gesperrt**), Nutzung und nächste Zahlung. Einen Plan, den Konten nutzen,
kannst du erst löschen, wenn sie umgestellt sind. Wie ein Konto zu einem Plan
kommt und was bei Überfälligkeit passiert, steht im Kapitel
[Reseller & Credits](./reseller-und-credits.md), Abschnitt 6.

---

## 7. Prämien und E-Mail-Schutz

**Prämien** (Tab **Prämien**) belohnen Kunden mit
Guthaben für ihre nächsten Bestellungen:

- **Freunde einladen**: Ein Kunde teilt einen Link. Wird die erste Bestellung
  des Freundes bezahlt, erhalten **Der Einladende erhält** und **Der Freund
  erhält** ihr Guthaben. Dazu **Mindestbetrag der ersten Bestellung** und
  **Obergrenze pro Einladendem**.
- **Treue und Einlösen**: **Treueanteil** (0–50 % jeder bezahlten Bestellung
  zurück), **Anteil späterer Bestellungen des Freundes**, **Guthaben verfällt
  nach (Tagen)** und **Guthaben zahlt bis zu** (Anteil einer Bestellung).

Prämien gibt es erst nach Zahlung, nie für kostenlose oder Testbestellungen.
Guthaben wird in der Hauptwährung geführt: Eine Bestellung in einer anderen
Währung wird mit dem Kurs unter **Zahlungen** umgerechnet; ohne Kurs bringt sie
keine Prämie.
Das Guthaben einzelner Kunden passt du in **Kunden** an (Abschnitt 10).

**E-Mail-Schutz** gilt für den kostenlosen Test im Shop. Mit **Wegwerf-Adressen
ablehnen** bekommt niemand mit einer 10-Minuten-Mail einen Test. Das Panel prüft
gegen Listen, die es täglich aktualisiert (**Listen**, **Jetzt aktualisieren**),
und gegen deine eigenen Regeln (**Eigene Regeln**: **Sperren** oder
**Erlauben**; Erlauben geht jeder Liste vor). Mit **Adresse prüfen** siehst du
vorher, was mit einer Adresse passieren würde. Große Anbieter wie Gmail oder
Outlook übernimmt das Panel nie aus einer Liste.

---

## 8. Bestellungen

**Kunden & Verkauf › Bestellungen** zeigt deine Bestellungen mit
Zahlungsstatus: Shop, Verlängerungen und Credit-Käufe. Die Zahl neben dem
Menüpunkt zählt die Bestellungen, die noch warten: manuelle Zahlungen, die du
bestätigen musst, und Zahlungen, die gerade laufen (11Pay). Reseller sehen dieselbe
Zahl für ihre eigenen Verkäufe. Die
Seite hat zwei Tabs, **Bestellungen & Rechnungen** und **Credit-Journal** (nur
Inhaber); alte Links auf `/billing` führen hierher. Filter: **Alle**, **Bezahlt**, **Wartet auf
Zahlung**, **Fehlgeschlagen**. Pro Zeile siehst du Art (**Neue Line**,
**Verlängerung**, **Credits**), Käufer, Preis, einen genutzten Gutschein und die
Zahlungsart.

| Status | Bedeutung |
|---|---|
| **Wartet auf Zahlung** | Noch nicht bezahlt. Manuelle Bestellungen bleiben so, bis du sie bestätigst oder stornierst, der Kunde sie storniert oder 7 Tage vorbei sind. |
| **Bezahlt – wartet auf Bestätigung** | 11Pay hat die Zahlung gesehen, sie ist aber noch nicht bestätigt. |
| **Bezahlt** | Ausgeliefert. |
| **Nur {v} bezahlt – nicht geliefert** | Zu wenig bezahlt. Nichts wurde ausgeliefert. |
| **{v} bezahlt – mehr als bestellt** | Ausgeliefert wie bestellt; das Panel meldet die Überzahlung. |
| **Abgelaufen** | Die 11Pay-Rechnung ist abgelaufen, oder 11Pay hat 30 Tage lang keine Zahlung gemeldet. |
| **Fehlgeschlagen** | Die Auslieferung ging schief; der Grund steht unter der Beschreibung. |
| **Geschlossen** | Eine manuelle Bestellung, die storniert oder nicht innerhalb von 7 Tagen bezahlt wurde. |
| **Ungültig** | Eine Online-Zahlung, die ohne gültige Zahlung endete. |

Das Panel liefert eine bezahlte Bestellung selbst aus:

- **Neue Line**: Das Panel legt die Line mit zufälligem Benutzernamen und
  Passwort an, hängt sie an das Kundenkonto und schickt die Zugangsdaten per
  E-Mail.
- **Verlängerung**: Die Laufzeit kommt zur Line dazu, mit dem gewählten Paket.
- **Credits**: Die Credits kommen auf das Konto des Resellers.

### Beispiel: eine Überweisung bestätigen

1. Filter **Wartet auf Zahlung**. Die Zeile trägt **Manuell / Überweisung**.
2. Vergleiche Betrag und Verwendungszweck mit deinem Kontoauszug.
3. Im Menü der Zeile **Zahlung erhalten**. „Nur wenn {amount} (Verwendungszweck
   {ref}) eingegangen ist: Die Bestellung wird sofort ausgeliefert.“
4. Bestätigen. „Zahlung bestätigt – Bestellung ausgeliefert“.

Ist kein Geld gekommen, schließt **Bestellung stornieren** die Bestellung ohne
Auslieferung; sie steht dann auf **Geschlossen**. Auch der Kunde kann eine eigene
unbezahlte manuelle Bestellung im Kundenbereich stornieren, und nach 7 Tagen
schließt sie das Panel. Ein dafür benutzter Gutschein und Prämienguthaben werden
wieder frei. Kommt das Geld später doch, wähle bei der geschlossenen Bestellung
**Zahlung erhalten**: Sie wird wie sonst ausgeliefert. Bei 11Pay-Bestellungen gibt es
**Rechnung öffnen** und **Zahlung jetzt prüfen**.

### Eine bezahlte Bestellung ist fehlgeschlagen

Konnte eine bezahlte Bestellung nicht ausgeliefert werden (etwa weil ihr Paket
gelöscht wurde), steht sie mit dem Grund auf **Fehlgeschlagen**. Behebe den Grund
und wähle im Menü der Zeile **Jetzt liefern**. Eine Bestellung wird nur einmal
ausgeliefert, egal wie oft du klickst. Bei 11Pay-Bestellungen prüft das Panel
vorher noch einmal die Zahlung. Wurde die Line einer Verlängerung gelöscht, gibt es
nichts mehr zu liefern: Gib das Geld von Hand zurück und schließe eine manuelle
Bestellung mit **Bestellung stornieren**.

Eine gelbe Zeile unter einer ausgelieferten Bestellung sagt dir, was du dir ansehen
solltest, etwa dass die Line ausgeschaltet ist oder der Kunde ein Paket für die
erste Bestellung schon genutzt hatte, oder dass er zu viel bezahlt hat: Waren zwei
Verlängerungen mit einem größeren Paket offen und werden beide bezahlt, nennt die
zweite die doppelt bezahlte Differenz. Einem Reseller werden die Credits für die
Differenz nur einmal abgebucht; hat die Line mehr Zeit bekommen, während die
Bestellung wartete, kommt die Differenz für diese Zeit dazu. Das Panel liefert solche Bestellungen aus,
weil der Kunde bezahlt hat, und meldet sie über die Benachrichtigungen.

**Ältere Bestellungen** am Ende der Liste lädt die nächsten 100.

Eine Erstattung kennt das Panel nicht. Geld gibst du von Hand
zurück; die Line deaktivierst oder löschst du selbst.

### Credit-Journal (nur Inhaber)

Der Tab **Credit-Journal** zeigt jede Credit-Buchung des Panels mit
**Ausgegebene Credits**, **Für Lines verbraucht**, **Erstattet** und **Aktuell auf
Konten**. „Jede Buchung ist per Hash verkettet und kann nicht geändert oder
gelöscht werden.“ Das für
Credits erhaltene Geld wird je Währung zusammengezählt. Das Panel prüft das
Journal täglich; **Jetzt prüfen** startet
die Prüfung sofort. Fehler behebst du mit einer Korrektur beim Reseller (Kapitel
[Reseller & Credits](./reseller-und-credits.md)).

---

## 9. Shop-Statistik

**Shop › Shop-Statistik**: „Wer deine Shops besucht, was angesehen wird, woher
die Besucher kommen und was sie kaufen. Hier gemessen, ohne Dritte: keine
Cookies, kein Consent-Banner.“

Oben auf der Seite:

- Der Shop: **Alle Shops** oder einer davon. Bestellungen und Umsatz sind die
  derselben Shops.
- **{n} Besucher live**: die Besuche mit einem Lebenszeichen in den letzten
  fünf Minuten.
- Der Zeitraum: **Heute**, **Gestern**, **Letzte 7 Tage**, **Letzte 30 Tage**,
  **Letzte 90 Tage**, **Letzte 12 Monate**, **Dieser Monat**,
  **Letzter Monat**, **Dieses Jahr**, **Gesamt** oder **Eigener Zeitraum…**
  mit zwei Daten. Tage werden in der Zeitzone des Panels geschnitten.
- **CSV exportieren** speichert die Zahlen des Diagramms für den Zeitraum als
  Datei.

Darunter:

- Fünf Kennzahlen, jede mit ihrer Veränderung gegenüber dem Zeitraum davor:
  **Besucher**, **Sitzungen**, **Seitenaufrufe**, **Absprungrate** und
  **Sitzungsdauer**. Das kleine „i“ neben einer Kennzahl sagt, wie sie gezählt
  wird. Ein Monat, ein Jahr oder ein Tag, der noch läuft, wird mit derselben
  Spanne des vorherigen verglichen (1.–3. Dezember mit 1.–3. November, bis zur
  selben Uhrzeit), ein abgeschlossener mit dem ganzen Zeitraum davor, die
  Zeiträume „Letzte … Tage“ mit den Tagen direkt davor. Fahre mit der Maus über
  die Veränderung, um die Vergleichstage zu sehen.
- **Verlauf**: ein Diagramm mit zwei Reihen, die du aus den fünf Kennzahlen
  wählst.
- Karten mit Tabs. Jede zeigt die zehn stärksten Zeilen; **Details** öffnet
  die ganze Liste, die sich ebenfalls exportieren lässt.
  - **Standort**: **Land**, **Sprache**
  - **Seiten**: **Seite**, **Einstiegsseiten**, **Ausstiegsseiten**,
    **Nicht gefunden**
  - **Quellen**: **Referrer**, **Kampagne**, **Quelle**, **Medium**, **Keyword**
  - **Geräte**: **Gerät**, **Browser**, **System**
  - **Ereignisse und Conversions**: **Conversions** (bezahlte Bestellungen
    und Umsatz je Währung), **Ereignisse** (Paket gewählt, Checkout
    begonnen …) und **Pakete**

Klicke eine Zeile an, um den ganzen Bericht danach zu filtern, zum Beispiel
nach einem Land oder einer Einstiegsseite. Der Filter erscheint als Chip unter
der Kopfzeile; ein Klick auf den Chip entfernt ihn. Bezahlte Bestellungen und
Umsatz werden durch einen Filter nicht eingegrenzt.

So wird gezählt:

- Ein **Besucher** zählt einmal pro Tag und Shop. Über mehrere Tage werden die
  täglichen Besucher addiert: Wer an drei Tagen kommt, zählt dreimal. Niemand
  wird von Tag zu Tag verfolgt, keine Adresse wird gespeichert.
- Eine **Sitzung** ist ein Besuch: die Seiten und Aktionen eines Besuchers
  ohne Pause von mehr als 30 Minuten.
- **Absprungrate**: der Anteil der Sitzungen mit genau einem Seitenaufruf und
  keiner weiteren Aktion. Die **Sitzungsdauer** ist die Zeit zwischen dem
  ersten und dem letzten Zeichen einer Sitzung.
- Sitzungen gibt es ab der Version, die sie eingeführt hat. Für ältere Tage
  zeigt die Seite nur Besucher und Seitenaufrufe und nennt den Tag, ab dem
  Sitzungen gezählt werden.
- Besuche aus Rechenzentrumsnetzen werden getrennt gezählt: die Netze von
  Hosting- und Cloud-Anbietern, aus denen automatische Besuche kommen und in
  denen auch die meisten VPN-Dienste enden. Die Seite nennt, wie viele
  Sitzungen sie weglässt; **Anzeigen** nimmt sie dazu.

Der Bericht enthält außerdem Länder und Sprachen, Geräte, Browser und Systeme,
Kampagnen, den ganzen Verlauf, Filter danach und den Vergleich mit dem Zeitraum
davor.

Der **Umsatz** zählt alle bezahlten Bestellungen des Zeitraums für die
gewählten Shops, auch Credit-Käufe von Resellern, je Währung. Der Tab
**Statistik** im Editor zeigt denselben Bericht für einen einzelnen Shop,
danach seinen Weg vom Besucher zur bezahlten Bestellung und seine Verkäufe
für denselben Zeitraum sowie seine Hero-Tests seit ihrem Beginn.

---

## 10. Kunden

**Kunden & Verkauf › Kunden** zeigt die Kundenkonten des Kundenbereichs:
Name, Lines, **Bezahlt**, **Kunde seit**, **Letzte Anmeldung**. **Suchen…**
sucht in E-Mail, Name und Notizen aller Kunden, und ein Klick auf eine
Spaltenüberschrift sortiert sie alle. Kunden legen ihr
Konto meist selbst im Shop oder Kundenbereich an. Mit **Neuer Kunde** legst du
eines selbst an: E-Mail, Name, Sprache und entweder **Einladung senden** (Link
zum Festlegen des Passworts, 72 Stunden gültig) oder **Passwort festlegen**.

Ein Klick auf einen Kunden öffnet seine Übersicht:

| Bereich | Inhalt |
|---|---|
| **Konto aktiv** | Aus: Der Kunde kann sich nicht anmelden; seine Lines funktionieren weiter. |
| **E-Mail bestätigt** | Ohne bestätigte E-Mail gibt es keinen kostenlosen Test und keinen Newsletter. Kaufen kann der Kunde auch so. |
| **Lines** | Seine Lines. **Line hinzufügen** hängt eine Line per Benutzername an, **Aus dem Konto entfernen** löst sie. |
| **Prämien** | Guthaben und Verlauf, **Guthaben anpassen**. |
| **Bestellungen & Rechnungen** | Seine Bestellungen mit Status. |
| **Notizen** | „Nur im Panel sichtbar.“ Gespeichert, sobald du das Feld verlässt oder das Fenster schließt. |

Dazu **Neues Passwort für den Kunden** und **Als Kunde ansehen**: Das öffnet den
Kundenbereich so, wie der Kunde ihn sieht, eine Stunde lang und nur zum
Ansehen. **Löschen** entfernt nur das Konto; die Lines bleiben und
funktionieren weiter.

---

## 11. Newsletter

**Shop › Newsletter**: „Neuigkeiten und Angebote per E-Mail an deine Kunden, die
zugestimmt haben.“ Zuerst muss die E-Mail unter **Einstellungen › E-Mail**
eingerichtet sein.

Wer ihn bekommt: nur deine eigenen Kunden, die bei der Registrierung oder in
ihrem Konto zugestimmt und ihre E-Mail bestätigt haben. Fremde Adresslisten
kannst du nicht nutzen. Jede E-Mail hat einen Abmeldelink, der sofort gilt.
Die Zustimmung kann nur der Kunde selbst geben.

### Beispiel: neue Kanäle ankündigen

1. **Neuer Newsletter**, Vorlage **Neue Kanäle** (oder **Leer**).
2. **Betreff**, **Vorschauzeile** und Text, im **Editor** oder als **Reiner
   Text**. Platzhalter wie „Name des Kunden“ oder „Shop-Link“ setzt das Panel
   pro Empfänger ein. **Vorschau (Beispielwerte)** zeigt das Ergebnis.
3. Rechts die **Zielgruppe**:
   - **Alle, die zugestimmt haben**
   - **Kunden mit aktiver Line**
   - **Line abgelaufen (zurückgewinnen)**
   - **Getestet, nie gekauft**
   - **Registriert, noch keine Line**

   Dazu optional eine Sprache. Das Panel zeigt die Zahl der Empfänger und wie
   viele es überspringt. Konnte die Zahl nicht gelesen werden, fragt **Erneut
   versuchen** noch einmal nach; bis dahin lässt sich der Newsletter nicht senden.
4. **Test an mich** schickt ihn an deine eigene Adresse.
5. **Senden** oder Datum wählen und **Planen** (bis 6 Monate im Voraus).
   **Entwurf speichern** hebt ihn auf.

Übersprungen werden Adressen, die früher unzustellbar waren oder sich
beschwert haben, und Kunden, die lange keinen Newsletter geöffnet und sich
lange nicht angemeldet haben. Die aktivsten Kunden bekommen ihn zuerst.

### Versand

Das Panel verschickt über deinen eigenen Mailserver, ohne Monatslimit, etwa 30
E-Mails pro Minute.

Ein Newsletter hält nach fünf E-Mail-Fehlern in Folge von selbst an, ebenso wenn
keine einzige der ersten E-Mails hinausgeht. Während des Versands kannst du ihn
**Anhalten** und **Fortsetzen**. Ein Empfänger, dessen E-Mail fehlschlug, wird
nach allen anderen einmal erneut versucht: zehn Minuten später oder mit
**Fortsetzen** sofort. Versuche, während der Mailserver ausgefallen war, zählen
nicht. Zwei Arten werden nicht erneut versucht:

- **Adresse abgelehnt**: Der Mailserver sagt, dass die Adresse keine E-Mails
  annimmt. Das hält den Newsletter nicht an. Nur wenn gleich die ersten fünf
  abgelehnt werden und ihn noch niemand bekommen hat, hält er an, weil es dann
  an der Einrichtung des Mailservers liegen kann; **Fortsetzen** versucht sie
  erneut.
- **Unklar**: Die E-Mail ging hinaus, aber die Antwort des Mailservers ging
  verloren, oder das Panel wurde beim Senden unterbrochen. Sie kann angekommen sein.

Der Bericht zeigt **Gesendet**, **Nicht gesendet**, **Geöffnet**, **Geklickt**
und **Abgemeldet**. **Nicht gesendet an** listet die neuesten 200 Empfänger, die
ihn nicht (oder nicht sicher) bekommen haben, mit dem Grund.
**Als neuen verwenden** kopiert ihn in einen neuen Entwurf.

---

## 12. Wer darf was?

| Bereich | Berechtigung (für Mitarbeiter) | Betrachter |
|---|---|---|
| **Shops** | **Shops** oder **Zahlungen** | sehen, nicht ändern |
| Schalter **Reseller dürfen über einen anderen Shop verkaufen** (in **Shops der Reseller**) | **Shops** oder **Zahlungen** auf **Bearbeiten** | nicht angezeigt |
| Tabs **Zahlungen** bis **Prämien**, **Shop-Statistik**; **Bestellungen** | **Zahlungen** | sehen, nicht ändern |
| **E-Mail-Schutz** | **Zahlungen** und **Einstellungen** | kein Zugriff |
| **Credit-Journal** | – | nur der Inhaber |
| **Kunden**, **Newsletter** | **Lines & Pakete** | Kunden sehen; Newsletter kein Zugriff |

Ändern dürfen Inhaber, Admins und Mitarbeiter mit Schreibrecht. **Zurück zu
Credits** bei einem Unlimited-Plan darf nur der Inhaber. Shops deiner Reseller
kann das Team nicht bearbeiten, nur schließen, wiederherstellen, zurücksetzen
und löschen.

---

## 13. Häufige Fragen

**Mein Shop ist veröffentlicht, aber Besucher können nicht bestellen.**
Prüfe unter **Zahlungen › Was bezahlt werden kann**, ob **Shop für Neukunden** an
ist, und ob das Paket **Im Shop und für Verlängerungen anbieten** und einen
Preis in der Währung des Shops hat.

**Ein Paket erscheint nicht im Shop.**
Es braucht **Aktiviert**, **Im Shop und für Verlängerungen anbieten** und einen
Preis. Steht im Tab **Angebot** nicht **Alles verkaufen, was im Shop ist**, muss
es dort angehakt sein. Testpakete werden nie verkauft.

**Warum kann ich meinen zweiten Shop nicht veröffentlichen?**
Meist ist er dem ersten zu ähnlich, z. B. nach **Duplizieren**. Schreibe die
markierten Texte um und ändere Theme, Hauptfarbe oder Hero-Stil.

**Ein Kunde hat überwiesen, aber nichts bekommen.**
Manuelle Bestellungen warten, bis du unter **Kunden & Verkauf › Bestellungen**
**Zahlung erhalten** wählst.

**Kann ich eine bezahlte Bestellung erstatten?**
Nicht im Panel. Erstatte das Geld von Hand und deaktiviere die
Line selbst.

**Können meine Kunden stattdessen über WHMCS bestellen?**
Ja. Schalte im Tab **Rechtliches & Support** **Externer Shop (z. B. WHMCS)** ein
(Abschnitt 4) und binde WHMCS mit einem API-Key an (Kapitel
[API & WHMCS](./api-und-whmcs.md)).

**Was passiert mit den Kunden, wenn ich einen Shop lösche?**
Kunden, Lines und Bestellungen bleiben. Nur die Website mit Seiten, Bildern,
Beiträgen und Bewertungen ist weg.
