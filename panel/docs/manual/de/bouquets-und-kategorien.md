---
description: "Kanäle in IPTV OS in Kategorien ordnen, zu Bouquets zusammenstellen und den Lines deiner Kunden zuweisen."
---

# Bouquets & Kategorien

Dieses Kapitel erklärt, wie du in IPTV OS deine Kanäle ordnest (**Kategorien**),
zu Paketen zusammenstellst (**Bouquets**) und deinen Kunden (**Lines**) zuweist –
mit einem durchgehenden Beispiel „Deutschland“.

Im Menü findest du alles unter **Streams › Kategorien**, **Streams › Bouquets**
und **Streams › Reihenfolge**, die Lines unter **Kunden & Verkauf › Lines**.

---

## 1. Die Begriffe in einem Satz

| Begriff | Was es ist | Wer sieht es? |
|---|---|---|
| **Kanal / Stream** | Ein einzelner Live-Sender, z. B. „Muster TV 1 HD“. | – |
| **Kategorie** | Eine Gruppe von Kanälen, z. B. „DE \| Sport“. So erscheinen die Kanäle im Player (Ordner / Gruppe). | Der Zuschauer, als Ordner im Player. |
| **Bouquet** | Eine Zusammenstellung aus ganzen Kategorien und/oder einzelnen Kanälen, z. B. „Deutschland“. Bestimmt, **was** eine Line sehen darf. | Nur du im Panel. Der Zuschauer sieht keine Bouquets, nur die Kategorien darin. |
| **Line** | Ein Kundenzugang (Benutzername/Passwort, M3U, Xtream-API, MAG). | – |
| **Paket** | Ein Verkaufsangebot (Laufzeit, Verbindungen, Bouquets), aus dem neue Lines erstellt werden. | – |

Die Kurzform:

> **Kategorien ordnen. Bouquets berechtigen. Lines bekommen Bouquets.**

Wichtig zu wissen:

- Kategorien und Bouquets sind **unabhängig** voneinander. Eine Kategorie kann in
  beliebig vielen Bouquets stecken, oder in keinem.
- Ein Kanal kann in **mehreren Kategorien** gleichzeitig sein (z. B. „DE | Sport“
  und „DE | HD“). Er erscheint dann im Player in jeder dieser Kategorien.
- Es gibt drei Arten von Kategorien: **Live**, **Film (VOD)** und **Serien**.
  Die Art wird beim Anlegen festgelegt und kann später nicht geändert werden.

---

## 2. Das Beispiel: Bouquet „Deutschland“ mit 5 Kategorien

Wir bauen dieses Angebot:

```
Bouquet „Deutschland“
├── DE | Allgemein      (Muster TV 1, Muster TV 2, Muster TV 3 …)
├── DE | Nachrichten    (Muster News 24, Muster Info …)
├── DE | Sport          (Muster Sport 1, Muster Sport 2 …)
├── DE | Kinder         (Muster Kids, Muster Toons …)
└── DE | Dokumentation  (Muster Doku, Muster Wissen …)
```

### Schritt 1 – Kategorien anlegen

1. Öffne **Streams › Kategorien**, Tab **Live**.
2. Lege die fünf Kategorien an: `DE | Allgemein`, `DE | Nachrichten`,
   `DE | Sport`, `DE | Kinder`, `DE | Dokumentation`.
3. Ziehe die Zeilen in die Reihenfolge, in der sie im Player erscheinen sollen.

> **Tipp:** Der Teil vor dem `|` (hier `DE`) gruppiert die Kategorien in der
> Bouquet-Auswahl. Bei vielen Ländern findest du so schnell alle `DE |`-Kategorien.

> **Inhaltssprache (Filme und Serien):** Eine Film- oder Serienkategorie hat eine
> **Inhaltssprache**: Poster, Titel und Beschreibungen ihrer Titel kommen in
> dieser Sprache von TMDB (`DE | Movies` → Deutsch, `TR Filmler` → Türkçe). Eine
> neue Kategorie nimmt sie aus dem Sprachkürzel am Anfang ihres Namens, sonst aus
> **Einstellungen › Standard-Inhaltssprache**; **Sprache der Bibliothek** nimmt die
> der Bibliothek. Ändern mit **Umbenennen**; die Titel werden dann neu geholt.

### Schritt 2 – Kanäle in die Kategorien legen

Ordne jeden Kanal unter **Streams › Live-Streams** einer oder mehreren Kategorien zu,
einzeln im Kanal-Dialog oder für viele Kanäle auf einmal: Kanäle markieren, dann
in der Leiste **Kategorien** wählen, Modus **Hinzufügen**.

Beim M3U-Import schlägt IPTV OS Kategorien und Bouquets anhand der Gruppen
der Quelle bereits vor.

### Schritt 3 – Bouquet anlegen

1. Öffne **Streams › Bouquets** und klicke **Neues Bouquet**.
2. **Name:** `Deutschland`.
3. Unter **Kategorien** die fünf `DE |`-Kategorien anhaken.
4. Optional unter **Einzelne Kanäle** zusätzliche Kanäle aus anderen Kategorien
   hinzufügen (z. B. einen einzelnen österreichischen Sender).
5. Optional unter **Bibliotheken** Film- oder Serien-Bibliotheken hinzufügen.
6. Optional eine **Inhaltssprache** wählen: „Lines mit diesem Bouquet bekommen
   Filme und Serien zuerst in dieser Sprache, wenn es einen Titel in mehreren
   gibt. Die eigene Inhaltssprache einer Line geht vor.“ **Keine** ist der
   Standard (Kapitel [Bibliothek](./bibliothek.md), Abschnitt 5.5).
7. Speichern.

Weil du **ganze Kategorien** ins Bouquet gelegt hast, gehören automatisch alle
Kanäle dieser Kategorien dazu – **auch Kanäle, die du später hinzufügst**. Du
musst das Bouquet also nicht anfassen, wenn ein neuer Sport-Sender dazukommt:
Lege ihn in `DE | Sport`, fertig.

### Schritt 4 – Bouquet einer Line geben

1. **Kunden & Verkauf › Lines**, Line öffnen (**Line bearbeiten**) oder **Neue Line**.
2. Im Bereich **Bouquets** das Bouquet `Deutschland` anhaken.
3. Speichern.

Der Kunde sieht jetzt in seinem Player genau die fünf Kategorien mit ihren Kanälen.

---

### Alles auf einmal: Vorlagen

**Vorlagen** oben auf beiden Seiten legt viele Kategorien und Bouquets auf einmal
an.

1. Wähle unter **Vorlage** eine fertige (**Live-Sender** oder **Filme und
   Serien**) oder eine eigene. Bei den fertigen wählst du die **Sprache der
   Namen**.
2. **Vor jedem Namen** ist für ein Kürzel, z. B. `DE | `.
3. Die Liste zeigt, was die Vorlage anlegt. Nimm den Haken weg, wo du etwas nicht
   willst. Einträge mit **Vorhanden** gibt es schon, sie bleiben, wie sie sind.
4. Klicke auf **anlegen**. Neue Bouquets enthalten ihre Kategorien sofort, auch
   solche, die es vorher schon gab. Danach ordnest du die Sender den Kategorien
   zu (Schritt 2).

**Deine Kategorien und Bouquets als Vorlage speichern** merkt sich die Namen, die
Reihenfolge und welche Kategorien ein Bouquet enthält, ohne Sender, Filme und
automatische Kategorien einer Bibliothek. Eine eigene Vorlage entfernst du mit
**Löschen**; daraus angelegte Kategorien und Bouquets bleiben.

## 3. Was sieht eine Line genau?

| Die Line hat … | Sie sieht … |
|---|---|
| **kein Bouquet** | **alle** aktiven Kanäle, Filme und Serien (Ausnahme: Erwachsenen-Bibliotheken, die gibt es nur über ein Bouquet). |
| **ein oder mehrere Bouquets** | nur die Kanäle, Filme und Serien **aus diesen Bouquets**, zusammengezählt. |

Das Panel zeigt das direkt im Line-Formular an:
„Kein Bouquet ausgewählt: Die Line sieht alle Kanäle, Filme und Serien.“ bzw.
„Die Line sieht nur die Kanäle, Filme und Serien der {n} ausgewählten Bouquets.“

Weitere Regeln:

- **Leere Kategorien werden ausgeblendet.** Hat eine Line in einer Kategorie
  keinen sichtbaren Kanal, erscheint die Kategorie bei ihr nicht.
- **Deaktivierte Kanäle** sieht niemand.
- **Kanäle in mehreren Kategorien** erscheinen bei der Line in *jeder* ihrer
  Kategorien, sobald der Kanal für sie freigegeben ist, auch in einer Kategorie,
  die selbst nicht im Bouquet ist. Lege einen Kanal also nur dann in mehrere
  Kategorien, wenn er dort wirklich überall erscheinen soll.
- **Kanäle ohne Kategorie** landen unter „Uncategorized“ am Ende der Liste.
- **Erwachsenen-Kategorien (18+)**: je nach Einstellung der Line werden sie
  normal gezeigt, hinter einer PIN gesperrt oder gar nicht ausgeliefert.

---

## 4. Neue Bouquets und bestehende Lines

Das ist der wichtigste Punkt in der Praxis:

> **Ein neues Bouquet erreicht Lines über ihre Pakete.**
> Setze unter **Neues Bouquet** den Haken **Zu allen Paketen hinzufügen**: Dann
> enthält jedes Paket das Bouquet, und jede Line dieser Pakete bekommt es
> ebenfalls. Ohne den Haken steckt es in keinem Paket und auf keiner Line, bis
> du es zuweist; das Panel erinnert daran: „Bouquet erstellt; Lines oder
> Paketen zuweisen.“

Was das für deine bestehenden Lines heißt:

| Line | Nach dem Anlegen des neuen Bouquets ohne den Haken |
|---|---|
| hat bereits Bouquets (z. B. nur „Deutschland“) | sieht das neue Bouquet **nicht**, bis du es ihr zuweist. |
| hat gar kein Bouquet | sieht ohnehin schon alles, also auch die Inhalte des neuen Bouquets. |

### Beispiel: Bouquet „Österreich“ für alle Deutschland-Kunden freischalten

Du hast 300 Lines mit `Deutschland` und legst jetzt `Österreich` an
(`AT | Allgemein`, `AT | Sport`). So gibst du es allen auf einmal:

1. **Kunden & Verkauf › Lines** (oder **Kunden & Verkauf › Massenbearbeitung**,
   Tab **Lines**).
2. Lines auswählen, z. B. über Suche/Filter alle betroffenen Lines, dann alle
   markieren.
3. In der Leiste auf **Bouquets** klicken.
4. Modus wählen:
   - **Hinzufügen**: `Österreich` kommt dazu, die bisherigen Bouquets bleiben.
     **Das ist hier richtig.**
   - **Entfernen**: das gewählte Bouquet wird bei den Lines entfernt.
   - **Ersetzen**: die Lines bekommen *genau* die gewählten Bouquets, alle anderen
     werden entfernt („Ersetzen: Die Auswahl erhält genau diese Einträge, alle
     anderen werden entfernt.“).
5. `Österreich` anhaken und **Auf {n} anwenden** klicken.

Sehr große Auswahlen werden im Hintergrund als Auftrag abgearbeitet.

### Neue Kanäle in ein bestehendes Bouquet

- Kanal in eine Kategorie legen, die im Bouquet ist: alle Lines mit dem Bouquet
  sehen ihn automatisch.
- Kanal einzeln ins Bouquet legen (**Einzelne Kanäle**): ebenso.

Im Panel ist die Änderung sofort gespeichert. Bei den Lines kommt sie nach
spätestens etwa einer Minute an, dann liefert der Server die neue Senderliste
aus. Die Apps der Kunden zeigen sie **beim nächsten Aktualisieren der Senderliste**. Je nach
App passiert das beim Neustart oder über „Playlist aktualisieren“.

---

## 5. Pakete und Bouquets

In einem **Paket** (**Kunden & Verkauf › Pakete**) legst du fest, welche Bouquets
eine neue Line bekommt. Ohne Bouquet im Paket gilt: „Kein Bouquet ausgewählt:
Lines erhalten alle Kanäle.“

So verhält es sich:

| Vorgang | Wirkung auf die Bouquets der Line |
|---|---|
| **Neue Line mit Paket** (im Panel, im Shop, Testzugang) | Die Bouquets des Pakets werden in die Line **kopiert**. Als Admin kannst du sie im Formular noch anpassen. |
| **Line verlängern, Option „Paket“** | Die Bouquets der Line werden durch die des Pakets **ersetzt** (wenn das Paket Bouquets hat). Das gilt auch, wenn ein Reseller die Line verlängert. |
| **Line verlängern, Option „Eigene Tage“** | Bouquets bleiben unverändert. |
| **Bouquets eines Pakets nachträglich ändern** | Die Lines des Pakets **folgen**: Ein hinzugefügtes Bouquet bekommen sie dazu, ein entferntes wird ihnen genommen. Bouquets, die eine einzelne Line zusätzlich hat, bleiben; eine Line ohne Bouquets sieht weiterhin alle Sender. |

> **Praxis:** Lines ohne Paket oder Lines, die du anders als ihr Paket
> behandeln willst, änderst du weiterhin per Massenbearbeitung
> (**Bouquets › Hinzufügen**, siehe Abschnitt 4).

**Reseller** wählen beim Anlegen einer Line nur das Paket. Die Bouquets kommen
aus dem Paket. Einzelne davon können sie für eine Line abwählen und wieder
anwählen, aber nie eines hinzufügen, das das Paket nicht hat (Kapitel
[Lines](./lines.md), Abschnitt 9).

---

## 6. Reihenfolge im Player

Die Reihenfolge der Kategorien und Kanäle im Player steuerst du unter
**Streams › Reihenfolge**:

1. **Bouquets**: Die Kategorien eines weiter oben stehenden Bouquets erscheinen
   zuerst. Stehen `Deutschland` vor `Österreich`, kommen alle `DE |`-Kategorien
   vor den `AT |`-Kategorien.
2. **Kategorien**: Reihenfolge innerhalb eines Bouquets (gleiche Reihenfolge wie
   unter **Streams › Kategorien**).
3. **Kanäle einer Kategorie**: Reihenfolge der Sender in einer Kategorie.
   Mit **Erste Kanalnummer** kann eine Kategorie bei einer festen Nummer
   beginnen (z. B. Sport ab 100). Die Nummer springt dabei nur nach vorne: Ist
   die laufende Nummer schon höher (z. B. 120), zählt sie einfach weiter.
   Leer lassen: Die Nummern zählen von der Kategorie davor weiter.

Eine Ausnahme sind die Kategorien der Filme und Serien aus der Bibliothek: Der
Player zeigt sie in der Reihenfolge von **Streams › Kategorien**, egal in
welchem Bouquet sie sind.

Zusätzlich kann jede Line eine **eigene Bouquet-Reihenfolge** haben (in der Line
unter **Bouquet-Reihenfolge dieser Line**, oder der Kunde selbst im Kundenbereich).
**Zurück zur Standard-Reihenfolge** hebt das wieder auf. Beim Speichern der
globalen Bouquet-Reihenfolge kannst du mit
**Auch die eigenen Reihenfolgen der Lines ersetzen** alle eigenen Reihenfolgen
zurücksetzen.

---

## 7. Löschen – was passiert?

**Bouquet löschen**

- Lines und Pakete, die noch andere Bouquets haben, verlieren nur dieses eine.
- Ist es das **einzige** Bouquet einer Line oder eines Pakets, **verweigert** das
  Panel das Löschen. Sonst würden diese Lines plötzlich *alle* Kanäle sehen.
  Weise ihnen zuerst ein anderes Bouquet zu.

**Kategorie löschen**

- Die Kanäle bleiben erhalten, sind dann aber ohne Kategorie.
- **Achtung:** Die Kategorie verschwindet auch aus allen Bouquets. Lines sehen
  deren Kanäle dann nicht mehr, es sei denn, ein Kanal ist noch über eine andere
  Kategorie oder als einzelner Kanal im Bouquet. Verschiebe die Kanäle vor dem
  Löschen in eine andere Kategorie.
- Automatisch erzeugte Bibliotheks-Kategorien können nicht gelöscht werden.

**Letztes Bouquet einer Line abwählen**

- Das ist erlaubt (im Formular oder per Massenbearbeitung **Entfernen** /
  **Ersetzen** mit leerer Auswahl). Die Line sieht danach **alle** Kanäle.
  Prüfe das, bevor du Bouquets massenhaft entfernst.

---

## 8. Häufige Fragen

**Ich habe ein neues Bouquet angelegt, aber meine Kunden sehen es nicht.**
Es ist noch keiner Line zugewiesen. Siehe Abschnitt 4: Lines markieren,
**Bouquets › Hinzufügen**.

**Ein Kunde sieht plötzlich alle Kanäle.**
Die Line hat kein Bouquet mehr. Weise ihr wieder eines zu.

**Ich habe das Paket geändert, aber die bestehenden Kunden sehen nichts Neues.**
Die Bouquets eines Pakets erreichen seine bestehenden Lines von selbst (nicht
eine Line ohne Bouquets: Sie sieht ohnehin alles). Verbindungen und Laufzeit
gelten für neue Lines und Verlängerungen mit dem Paket; bestehende Lines per
Massenbearbeitung anpassen.

**Eine Kategorie fehlt beim Kunden.**
Entweder ist sie in keinem seiner Bouquets, oder sie hat für ihn keinen
sichtbaren (aktiven) Kanal. Leere Kategorien werden ausgeblendet.

**Ein Kanal taucht in einer Kategorie auf, die gar nicht im Bouquet ist.**
Der Kanal liegt in mehreren Kategorien. Er erscheint in allen davon, sobald er
über eine Kategorie freigegeben ist. Entferne ihn aus der unerwünschten Kategorie.

**Die Reihenfolge stimmt beim Kunden nicht.**
Prüfe, ob die Line eine eigene Bouquet-Reihenfolge hat, und lass den Kunden
die Senderliste in seiner App aktualisieren.
