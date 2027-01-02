---
description: "Pakete in IPTV OS: Vorlagen für neue Lines mit Laufzeit, Verbindungen, Bouquets und Preis, für Reseller, Shop und Testzugänge."
---

# Pakete

Ein **Paket** ist die Vorlage, aus der neue Lines entstehen: Laufzeit,
Verbindungen, Bouquets und Preis. Reseller erstellen Lines nur aus Paketen,
und im Shop kaufen Kunden Pakete. Dieses Kapitel zeigt, wie du Pakete anlegst
und was beim Ändern und Löschen passiert – mit einem durchgehenden Beispiel
„Deutschland · 1 Monat“.

Im Menü findest du alles unter **Kunden & Verkauf › Pakete**.

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist |
|---|---|
| **Offizielles Paket** | Eine normale Line: Reseller zahlen Credits, Kunden können es im Shop kaufen. |
| **Testpaket** | Ein kurzer Test: Lines daraus werden als Test markiert, kein Verkauf im Shop. |
| **Credits** | Die Währung zwischen dir und deinen Resellern. Ein Reseller zahlt die Credits eines Pakets, wenn er damit eine Line erstellt oder verlängert. |
| **Preis** | Was deine eigenen Kunden im Shop und beim Verlängern zahlen, in Geld. |
| **Restream-Paket** | Ein eigenes Angebot für Kunden, die Kanäle auf ihre eigenen Server weiterleiten (Abschnitt 6). |

Die Kurzform:

> **Credits zahlen Reseller. Den Preis zahlen Kunden im Shop.**

---

## 2. Die Liste

**Kunden & Verkauf › Pakete** hat drei Tabs: **Line-Pakete**, **Zusatzpakete**
(Abschnitt 7) und **Restream-Pakete**. Die Liste der Line-Pakete zeigt pro Paket:

| Spalte | Inhalt |
|---|---|
| **Name** | Mit Kennzeichen **Testpaket**, **Deaktiviert** oder **Shop** (wird im Shop verkauft). |
| **Laufzeit** | In Tagen, bei Testpaketen auch in Stunden. |
| **Verbindungen** | ∞ = unbegrenzt. |
| **Credits** | Preis für Reseller, **Kostenlos** bei 0. |
| **Preis** | Preis im Shop, „–“ wenn nicht käuflich. |
| **Bouquets** | **Alle Kanäle** oder die Anzahl der Bouquets. |
| **Lines** | Wie viele Lines das Paket nutzen. |

Testpakete stehen immer oben. Ein Klick auf eine Zeile öffnet das Paket,
**Neues Paket** legt eines an.

---

## 3. Das Beispiel: „Deutschland · 1 Monat“

### Schritt 1 – Grundlagen

1. **Neues Paket**.
2. **Aktiviert**: an. Deaktivierte Pakete können von Resellern nicht verkauft
   werden.
3. **Paketart**: **Offizielles Paket**.
4. **Name**: `Deutschland · 1 Monat`. Reseller sehen den Namen beim Erstellen
   einer Line.
5. **Laufzeit**: **1 Monat** (= 30 Tage). Es gibt Schnellwahlen von 1 Tag bis
   12 Monate, erlaubt sind 1–3660 Tage.
6. **Max. Verbindungen**: `2`. 0 = unbegrenzt.

### Schritt 2 – Preis für Reseller

**Preis (Credits)**: `1`. Das zahlt ein Reseller pro Line, beim Erstellen und
bei jedem Verlängern, sofern ihm das Konto darüber keinen anderen Preis gesetzt
hat (**Berechtigungen & Preise**, Kapitel [Reseller & Credits](./reseller-und-credits.md)).
0 = kostenlos, es werden keine Credits abgebucht.

### Schritt 3 – Verkauf an Kunden (optional)

Willst du das Paket im eigenen Shop verkaufen:

1. **Im Shop und für Verlängerungen anbieten**: an. Neukunden können es im Shop
   kaufen, Kunden deiner eigenen Lines können damit verlängern.
2. **Preis (EUR)**: z. B. `9.99`. Ohne Preis lässt sich das Paket nicht im Shop
   anbieten.
3. Optional:
   - **Mindestpreis für Reseller**: der niedrigste Preis, den ein Reseller in
     seinem eigenen Shop für dieses Paket verlangen darf.
   - **Weitere Währungen**: ein fester Preis pro Währung. Leer = der Basispreis
     umgerechnet.
   - **Zusätzliche Verbindung** und **Max. zusätzliche Verbindungen** (0–20):
     Kunden können an der Kasse Verbindungen dazukaufen.

Die Währung ist die deiner Zahlungseinrichtung. Wie du den Shop einrichtest,
steht im Kapitel [Shop, Zahlungen & Newsletter](./shop-und-zahlungen.md).

### Schritt 4 – Darstellung im Shop

Ist das Paket im Shop, gibt es den Bereich **Darstellung im Shop**:

| Feld | Wirkung |
|---|---|
| **Shop-Kategorie** | Wo das Paket im Shop erscheint. Ohne Kategorie steht es unter „Tarife“. |
| **Am beliebtesten** | Hebt das Paket in seiner Kategorie hervor. Am besten eins pro Kategorie. |
| **Leistungspunkte** | Einer pro Zeile, z. B. `2 Geräte gleichzeitig`. Erscheint auf der Tarifkarte. |
| **Badge** | Ein Etikett auf der Karte, z. B. „Bestes Angebot“. |
| **Vergleichspreis** | Durchgestrichen neben dem Preis, mit der Ersparnis. |
| **Tagline** | Eine Zeile unter dem Namen, z. B. „Für die ganze Familie“. |
| **Übersetzungen** | Name, Tagline, Badge und Leistungspunkte pro weiterer Sprache. |

Unter **Wer kaufen darf** schränkst du ein, wann das Paket angeboten wird
(nur einer der beiden Schalter geht):

- **Nur erste Bestellung**: ein Willkommensangebot. Kunden mit bezahlter
  Bestellung können es nicht wählen, und es wird nicht zum Verlängern angeboten.
- **Nur Verlängerungen**: nicht im Shop für neue Lines, nur beim Verlängern
  einer Line.

### Schritt 5 – Bouquets

Hake die Bouquets an, die Lines aus diesem Paket bekommen, z. B. `Deutschland`.
Ohne Bouquet gilt: „Kein Bouquet ausgewählt: Lines erhalten alle Kanäle.“
Mehr dazu im Kapitel [Bouquets & Kategorien](./bouquets-und-kategorien.md).

### Schritt 6 – Vorgaben für Lines

Die Karte **Vorgaben für Lines** enthält, womit eine Line dieses Pakets beginnt.
Alles darin ist optional.

| Feld | Wirkung |
|---|---|
| **Line-Arten** | **Alle**, **Lines** oder **MAG-Lines**: für welche Art von Line das Paket gedacht ist. Mit **Lines** lässt sich damit keine MAG-Line anlegen, mit **MAG-Lines** keine Line mit Benutzername und Passwort. Eine Line der anderen Art kann auch nicht in das Paket wechseln; eine Line, die es schon hat, lässt sich immer damit verlängern. Der Shop bietet ein solches Paket ohne die Gerätewahl an. |
| **Erlaubte Länder** | Die Länder, aus denen eine neue Line genutzt werden darf. Leer = **Alle Länder**. Die eigenen Länder einer Line gehen der Länderregel des Panels (**Einstellungen › Länder**) vor. |
| **Erlaubte Apps (User-Agent)** | Einer pro Zeile, ein Teil des User-Agents. MAG-Lines übernehmen sie nicht: Eine Box ist keine App. |
| **ISP-Sperre** | Eine Line funktioniert nur über den Internetanbieter, über den sie zuerst genutzt wird. |
| **VPN erlauben** | Von der VPN-/Proxy-Sperre in den Einstellungen ausgenommen. |
| **Bevorzugter Stream-Server** | Der Stream-Server, zu dem die Zuschauer einer Line gehen, wenn er sie bedienen kann; am Anfang **Keiner: die normale Auswahl**. |
| **Ausgabeformate** | **MPEG-TS**, **HLS**, **Webplayer**: was die Player einer Line anfragen dürfen. Am Anfang alle angehakt. |
| **Wenn alle Verbindungen belegt sind** | Am Anfang **Die neue abweisen**; die anderen Regeln lassen einen anderen Zuschauer hinein oder halten eine Line an einem Zuhause. |

Was die Felder an einer Line bewirken: Kapitel [Lines](./lines.md), Abschnitt 7.

### Schritt 7 – Erstellen

Unten zeigt das Panel eine Zusammenfassung (Laufzeit · Verbindungen · Credits ·
Preis · Bouquets). Klicke **Erstellen**.

---

## 4. Testpakete

Ein Testpaket legst du genauso an, nur mit **Paketart** **Testpaket**:

- **Laufzeit** wahlweise in **Stunden** (1–720, Standard 24) oder **Tagen**.
- **Preis (Credits)** steht bei neuen Testpaketen auf 0; du kannst trotzdem
  Credits verlangen.
- Kein Verkauf im Shop: Die Bereiche zum Shop fallen weg.

So werden Testpakete genutzt:

- Im Panel über **Kunden & Verkauf › Lines › Testline** (siehe Kapitel
  [Lines](./lines.md)).
- Im Shop fragen Besucher einen kostenlosen Test an. Welche Testpakete ein
  Shop anbietet, stellst du im Shop unter **Angebot › Kostenlose Tests** ein.
  Ein Test pro Kundenkonto und pro IP-Adresse innerhalb der Tage des Shops
  (30, wenn dort nichts anderes eingestellt ist).
- Reseller können mit einem Testpaket keine Line verlängern.
- Verlängerst du eine Testline mit einem normalen Paket, wird sie zur zahlenden
  Line.

Wie viele Testlines Reseller anlegen dürfen, stellst du unter
**Einstellungen › Allgemein** ein: **Testlines pro Tag** (Standard 5) und
**Gleichzeitig laufend** (Standard 20). Eine Reseller-Gruppe oder ein einzelnes
Konto auf seiner Seite **Berechtigungen & Preise** kann eigene Grenzen setzen
(**Testlines pro Tag**, **Höchstens laufende Testlines**).

---

## 5. Wie Pakete wirken

| Vorgang | Was das Paket bestimmt |
|---|---|
| **Neue Line durch einen Reseller** | Das Paket ist Pflicht. Laufzeit, Verbindungen und Bouquets kommen aus dem Paket, die Credits werden abgebucht. |
| **Neue Line durch das Team** | Das Paket füllt das Formular vor; alles bleibt änderbar. Oder **Individuell (ohne Paket)**. Credits fallen nicht an. |
| **Kauf im Shop** | Die Line bekommt Verbindungen (plus gekaufte Zusatzverbindungen) und Bouquets des Pakets. |
| **Verlängern mit dem Paket** | Laufzeit kommt dazu; Verbindungen und Bouquets des Pakets werden erneut übernommen (Bouquets nur, wenn das Paket welche hat). Ein größeres Paket kostet zusätzlich die Differenz für die Restzeit. |
| **Paket einer Line wechseln** | Verbindungen und Bouquets des neuen Pakets, der Ablauf bleibt (Kapitel [Lines](./lines.md), Abschnitt 6). |

Jede neue Line beginnt außerdem mit den **Vorgaben für Lines** des Pakets, egal
wie sie entsteht: durch das Team, durch einen Reseller, im Shop, als Testline,
als Aktivierungscode oder über die API. Lines aus einem Import behalten die
Werte, die sie mitbringen.

### Ein Paket ändern

Änderungen gelten für **künftige** Lines und Verlängerungen. Bestehende Lines
behalten ihre Verbindungen. Die Bouquets wirken sofort auf alle Lines des
Pakets: Die Lines des Pakets folgen. Ein Bouquet, das du dem Paket hinzufügst,
bekommen seine Lines dazu, ein entferntes wird ihnen genommen. Bouquets, die
eine einzelne Line zusätzlich hat, bleiben; eine Line ohne Bouquets sieht
weiterhin alle Sender; eine Line, die sonst ohne Bouquet dastünde, übernimmt die
des Pakets. Das Formular sagt es über der Liste.

Ein Bouquet für alle Pakete auf einmal: **Streams › Bouquets › Neues Bouquet**
mit **Zu allen Paketen hinzufügen** (siehe Kapitel
[Bouquets & Kategorien](./bouquets-und-kategorien.md), Abschnitt 4).

### Vorgaben und bestehende Lines

Das Panel merkt sich für jede Line, welche der vier Werte (**Erlaubte Länder**,
**Erlaubte Apps (User-Agent)**, **ISP-Sperre**, **VPN erlauben**) sie noch aus
ihrem Paket hat und welche an der Line selbst gesetzt wurden. Dasselbe gilt für
**Bevorzugter Stream-Server**, **Ausgabeformate** und **Wenn alle Verbindungen
belegt sind**.

- **Verlängern mit demselben Paket** ändert keinen davon.
- **Ein anderes Paket** (beim Verlängern oder über **Paket wechseln…**) gibt der
  Line die Vorgaben des neuen Pakets, aber nur für die Werte, die sie noch aus
  dem alten Paket hatte. Ein an der Line selbst gesetzter Wert bleibt.
- **Die Vorgaben eines Pakets ändern** lässt die Lines, die es schon hat, wie
  sie sind. Um sie mitzunehmen, klicke in der Karte **Vorgaben für Lines** auf
  **Auf seine Lines anwenden…** (speichere das Paket vorher). Das Fenster sagt,
  wie viele Lines sich ändern und wie viele einen an der Line selbst gesetzten
  Wert behalten; danach **Auf {n} anwenden**.

Lines aus der Zeit vor dieser Funktion: Ein gesetzter Wert (Länder, Apps,
ISP-Sperre an, VPN erlaubt) gilt als an der Line selbst gesetzt; ein leerer oder
ausgeschalteter folgt dem Paket.

### Ein Paket löschen

Das Panel fragt nach und zeigt, wie viele Lines das Paket nutzen. Diese Lines
behalten ihre aktuellen Einstellungen und laufen weiter. Offene Shop-Bestellungen
für das Paket können danach aber nicht mehr ausgeführt werden.

> **Tipp:** Willst du ein Paket nur nicht mehr verkaufen, schalte **Aktiviert**
> aus, statt es zu löschen.

---

## 6. Restream-Pakete

Im Tab **Restream-Pakete** legst du Angebote für Kunden an, die Kanäle auf
ihre eigenen Server weiterleiten. Sie kaufen im Shop eine Line mit einer festen
Zahl an Verbindungen (eine pro weitergeleitetem Kanal) zu einem Monatspreis,
für die Zeiträume, die der jeweilige Shop verkauft (**Shops › Angebot**).
Restream-Pakete erscheinen nie dort, wo Line-Pakete gewählt
werden.

**Neues Restream-Paket** öffnet einen Dialog:

| Feld | Wirkung |
|---|---|
| **Name** | z. B. `Restream 50`. |
| **Typ** | **Live** (Live-Kanäle) oder **VOD** (Filme und Serien). |
| **Verbindungen** | Eine pro weitergeleitetem Kanal, Standard 50. |
| **Preis pro Monat** | Längere Zeiträume bekommen den **Rabatt pro Zeitraum** weiter unten. |
| **Test (Tage)** | 0 = monatlicher Verkauf. Sonst ein bezahlter Test, einmal pro Kunde, mit Einmalpreis. |
| **Rabatt für VOD-Zusatzoption (%)** | Nur bei Live: Rabatt auf ein VOD-Paket, das zusammen mit diesem Live-Paket gekauft wird. |
| **Rabatt pro Zeitraum (%)** | Rabatt auf den Monatspreis, wenn ein Kunde 2–12 Monate oder 2 Jahre im Voraus zahlt (0–90 %). Ein Zeitraum ohne eigenen Wert erhält den des nächstkleineren, z. B. 4 Monate = Rabatt für 3 Monate. Er bestimmt den automatischen Preis eines Zeitraums; ein Shop kann einen eigenen setzen. |
| **Aktiviert** | Aus: wird nicht mehr verkauft; bestehende Restream-Lines laufen weiter. |

Dazu Shop-Kategorie, **Am beliebtesten**, Leistungspunkte, Übersetzungen und
Bouquets wie bei Line-Paketen. Credits gibt es bei Restream-Paketen nicht:
Restream-Lines entstehen nur über den Shop oder durch das Team. Verlängert ein
Kunde mit einem größeren Restream-Paket, zahlt er auch die Differenz für die
Restzeit.

Ist der Restream-Verkauf ausgeschaltet, weist die Seite darauf hin. Du schaltest
ihn unter **Shop › Shops**, Tab **Zahlungen**, Karte **Restream-Pakete** ein
(**Restream-Pakete verkaufen**).

---

## 7. Zusatzpakete

Ein **Zusatzpaket** ist ein kleines Paket zu einem Paket dazu: zusätzliche
Bouquets wie „Sport“ oder „Kinder“ zu einem Preis pro Monat. Eine Line bekommt es
zusätzlich zu dem Paket, das sie schon hat. Ein Zusatzpaket wird nie allein
verkauft, und es erscheint nie dort, wo ein Paket für eine Line gewählt wird.

### Ein Zusatzpaket anlegen

**Kunden & Verkauf › Pakete**, Tab **Zusatzpakete**, **Neues Zusatzpaket**:

| Feld | Wirkung |
|---|---|
| **Name** | z. B. `Sport`. Reseller sehen ihn, wenn sie es einer Line hinzufügen. |
| **Preis pro Monat (Credits)** | Was ein Reseller für 30 Tage zahlt. 0 = kostenlos. Pro Reseller-Konto kannst du einen eigenen Preis festlegen (**Berechtigungen & Preise**, wie bei Paketen). |
| **Preis pro Monat im Shop (EUR)** | Was ein Kunde im Kundenbereich für 30 Tage zahlt (die Beschriftung nennt deine Hauptwährung). Leer: Kunden können es nicht selbst kaufen oder verlängern. **Mindestpreis für Reseller** und **Weitere Währungen** wirken wie bei einem Paket. |
| **Für welche Pakete** | **Alle Pakete** oder nur die Pakete, die du auswählst. Eine Line mit einem anderen Paket kann das Zusatzpaket nicht bekommen. Testpakete stehen nicht in der Liste: Testlines bekommen kein Zusatzpaket. |
| **Aktiviert** | Aus: Reseller können es nicht mehr hinzufügen oder verlängern. Lines, die es haben, behalten es, bis es endet. |
| **Bouquets** | Was das Zusatzpaket hinzufügt. Mindestens eines. |

Die Liste zeigt **Name**, **Credits pro Monat**, **Bouquets**, **Für Pakete** und
**Lines** (wie viele Lines es haben). Ein Zusatzpaket, das Lines haben, lässt sich
nicht löschen: Schalte stattdessen **Aktiviert** aus.

Reseller dürfen ein Zusatzpaket nutzen, wenn ihre Berechtigung **Pakete** es
erlaubt. Mit **Alle Pakete** ist das jedes Zusatzpaket; sonst hakst du die
Zusatzpakete in derselben Liste an wie die Pakete (sie sind mit „Zusatzpaket“
gekennzeichnet).

### Was ein Zusatzpaket kostet

Die Regel ist überall dieselbe, im Panel und über die API:

> **Preis pro Monat × Tage ÷ 30, aufgerundet auf 0,1 Credit**

- **Tage** sind die Tage, die die Line noch läuft. Jeder angefangene Tag zählt,
  in Abschnitten von 24 Stunden ab jetzt: 14 Tage und 1 Stunde Rest sind
  15 Tage, eine Stunde Rest ist 1 Tag.
- Ein Monat sind immer 30 Tage, egal was der Kalender sagt.
- Die Credits werden sofort abgezogen, und das Zusatzpaket **endet am selben Tag
  wie die Line**.

Beispiel: „Sport“ kostet 6 Credits pro Monat, die Line läuft noch 15 Tage:
6 × 15 ÷ 30 = 3 Credits. Bei 10 Resttagen: 6 × 10 ÷ 30 = 2 Credits.

Das Team zahlt keine Credits, ein Reseller mit Unlimited-Plan auch nicht.

### Zusatzpakete im Shop

Ein Zusatzpaket mit einem **Preis pro Monat im Shop** wird Kunden im
Kundenbereich verkauft, dort, wo die Line verlängert wird. Es steht nicht auf
den Seiten des Shops und kann nicht zusammen mit einer neuen Line bestellt
werden: Der Kunde kauft zuerst die Line.

- **Kaufen.** Bei der Line zeigt die Karte **Zusatzpakete**, was die Line hat
  („Enthalten bis <Datum>“), und unter **Zu dieser Line hinzufügen** die
  Zusatzpakete, die zu ihrem Paket passen. Der Preis folgt derselben Regel in
  Geld: Preis pro Monat × Tage bis zum Ende der Line ÷ 30, auf den Cent
  aufgerundet. Bezahlt wird wie bei einer Verlängerung; gebucht wird, sobald
  die Zahlung da ist.
- **Verlängern.** Die Karte **Verlängern** führt **Zusatzpakete dieser Line**
  auf, angehakt, jedes mit seinem Preis für den Zeitraum (ein Monat × die Monate
  des Zeitraums). Ein Zusatzpaket, bei dem der Kunde den Haken entfernt, wird
  nicht verlängert; die Zeile nennt den Tag, an dem es endet. Ein Zusatzpaket
  ohne Shop-Preis kann der Kunde nicht verlängern; die Karte sagt das und nennt
  den Tag, an dem es endet. Du oder der Reseller könnt es im Panel verlängern.
  Verlängert der Kunde mit einem anderen Paket, zu dem ein Zusatzpaket nicht
  passt, sagt die Karte, dass es endet, sobald die Verlängerung bezahlt ist. Im
  Storefront eines Resellers wird ein Zusatzpaket, für das seine Credits nicht
  mehr reichen, nicht zum Verlängern angeboten, die Line selbst schon.
- **Die Bestellung behält, was vereinbart wurde.** Ein Preis, den du später
  änderst, oder ein Zusatzpaket, das du abschaltest, ändert eine offene
  Bestellung nicht.
- **In Storefronts.** **Shop › (Storefront) › Angebot**, Karte
  **Zusatzpakete**: der **Panel-Preis** und ein **Eigener Preis pro Monat** für
  dieses Storefront. Im Storefront eines Resellers liegt der Preis nie unter
  deinem **Mindestpreis**; jeder Verkauf kostet den Reseller die Credits des
  Zusatzpakets für die verkaufte Zeit, und ein Reseller verkauft nur die
  Zusatzpakete, die seine Berechtigung **Pakete** erlaubt und die Credits
  kosten. Gutscheine gelten für Pakete und senken ein einzeln gekauftes
  Zusatzpaket nicht.

Eine Zahlung kann eintreffen, wenn das Zusatzpaket nicht mehr so geliefert
werden kann, wie es gekauft wurde. Dann wird die Bestellung als bezahlt
markiert, für diesen Betrag wird nichts gebucht, und **Bestellungen** zeigt den
Grund mit dem Betrag, damit du es mit dem Kunden klären kannst. Was in welchem
Fall geschieht:

| Fall | Was geschieht |
|---|---|
| Bezahlt, nachdem die Laufzeit der Line zu Ende war | Es wird nichts auf die Line gebucht. |
| Doppelt bezahlt (die Line hat das Zusatzpaket schon bis zu diesem Tag) | Es wird nicht noch einmal gebucht. |
| Für einen Teil der Tage doppelt bezahlt (zwei Bestellungen für dasselbe Zusatzpaket, dazwischen eine Verlängerung) | Es wird bis zum späteren Tag gebucht. **Bestellungen** zeigt den Betrag für die Tage, die die Line schon hatte, und ein Reseller zahlt nur für die neuen Tage Credits. |
| Die Line hat das Zusatzpaket nicht mehr, es passt nicht mehr zum Paket oder die Line nimmt keines an | Dafür wird nichts gebucht; die Line selbst wird verlängert. |
| Die Line wurde verlängert, bevor das Zusatzpaket bezahlt war | Das Zusatzpaket läuft bis zu dem Tag, bis zu dem es bezahlt wurde, nicht bis zum neuen Ende. |
| Einige Tage nach der Bestellung bezahlt | Das Zusatzpaket beginnt, sobald die Zahlung da ist, und endet an dem bestellten Tag. |
| Eine Verlängerung wird bezahlt, nachdem die Line abgelaufen ist | Wie bei der Line: Der neue Zeitraum beginnt am Tag der Zahlung, die Zusatzpakete laufen mit. |

### Welche Lines ein Zusatzpaket bekommen

Ein Zusatzpaket braucht Tage, für die es bezahlt wird, und Bouquets, zu denen es
etwas hinzufügt. Diese Lines bekommen keines, und das Fenster sagt, warum:

| Line | Warum nicht |
|---|---|
| Ohne Paket | Ein Zusatzpaket kommt zu einem Paket dazu. |
| Testline | Verlängere sie zuerst mit einem bezahlten Paket. |
| Ausgeschaltet oder gesperrt | Ihre Tage würden bezahlt und nicht genutzt. |
| Abgelaufen | Verlängere sie zuerst. |
| Läuft nie ab | Es gibt keine Tage, die berechnet werden können. Gib der Line die Bouquets selbst. |
| Aktivierungscode, den noch niemand abgespielt hat | Ihr letzter Tag steht noch nicht fest. |
| Ohne eigene Bouquets (**Alle Kanäle**) | Sie sieht bereits jeden Kanal. |
| Restream-Line | Restream-Lines haben Restream-Pakete. |

Wie du ein Zusatzpaket auf einer Line hinzufügst, verlängerst und entfernst:
Kapitel [Lines](./lines.md), Abschnitt 6.

### Was die Line sieht

Die eigenen Bouquets der Line bleiben, wie sie sind; die Bouquets des
Zusatzpakets werden getrennt gespeichert und kommen dazu. Nichts, was die
Bouquets einer Line setzt (Line bearbeiten, Massenbearbeitung, Paketwechsel,
Import, Umwandeln in eine MAG-Line), verliert deshalb ein Zusatzpaket. Änderst
du die Bouquets eines Zusatzpakets, folgen sofort alle Lines, die es haben.

Ein Zusatzpaket endet mit seiner Line. Setzt du das **Ablaufdatum** einer Line
von Hand (im Formular der Line oder per Massenbearbeitung), bekommen ihre
Zusatzpakete dasselbe Ende, und niemand wird belastet – genau wie beim Paket.
Eine Line, die du auf „läuft nie ab“ stellst, behält sie. Ein Ende, das mit
einem Import kommt, verschiebt sie nicht: Sie enden an dem Tag, bis zu dem sie
bezahlt wurden.

---

## 8. Häufige Fragen

**Ein Reseller sieht mein neues Paket nicht.**
Prüfe, ob es **Aktiviert** ist. Reseller sehen nur aktivierte Pakete, und nur
die, die ihre Berechtigung **Pakete** erlaubt (Gruppe oder **Berechtigungen &
Preise**).

**Ich habe die Verbindungen im Paket erhöht, aber die Kunden haben weiterhin
die alte Zahl.**
Von den Änderungen eines Pakets erreichen nur die Bouquets die bestehenden
Lines von selbst; Verbindungen gelten für neue
Lines und Verlängerungen. Ändere bestehende Lines per Massenbearbeitung
(**Verbindungen**).

**Das Paket erscheint nicht im Shop.**
Es braucht **Im Shop und für Verlängerungen anbieten**, einen Preis über 0 und
**Aktiviert**. Testpakete werden nie verkauft. Steht **Nur Verlängerungen** an,
erscheint es nur beim Verlängern.

**Was kostet ein Paket mit 0 Credits?**
Nichts, sofern das Konto über einem Reseller ihm keinen Preis gesetzt hat. Sonst
erstellen und verlängern Reseller damit kostenlos Lines.

**Kann ich die Reihenfolge der Pakete ändern?**
Nein. Testpakete stehen oben, danach die Pakete in der Reihenfolge, in der du
sie angelegt hast.
