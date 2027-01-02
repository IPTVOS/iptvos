---
description: "Ein XUI.one-Panel aus seiner Datenbanksicherung zu IPTV OS umziehen: Analyse, Testlauf, Import, ein zweiter Lauf am Tag des Umzugs und der Bericht."
---

# Umzug von XUI.one (Beta)

Dieses Kapitel zeigt, wie du ein XUI.one-Panel zu IPTV OS umziehst: seinen
Katalog, seine Pakete, seine Reseller und seine Lines. Du lädst die
Datenbanksicherung des XUI-Panels hoch, siehst, was umzieht und was nicht,
probierst es mit einem Testlauf und importierst dann. Am Tag des Umzugs
importierst du eine neuere Sicherung noch einmal und stellst den DNS um.

Der Importer ist eine **Beta**. Er liest Sicherungen von XUI.one; Sicherungen der
älteren Panels Xtream UI / XC liest er noch nicht.

Du findest ihn unter **Einstellungen › Wartung › Umzug**. Nur Admins und
Inhaber des Panels können ihn öffnen.

---

## 1. Was umzieht, in einer Tabelle

| In XUI | In IPTV OS | Hinweis |
|---|---|---|
| Kategorien | Kategorien | Eine Unterkategorie wird eine eigene Kategorie. Kategorien mit gleichem Namen und Typ werden eine. |
| Provider | Anbieter | Ohne Verbindungslimit (die Sicherung enthält es nicht): nach dem Import setzen. |
| EPG-Quellen | EPG-Quellen | Eine Datei auf dem XUI-Server ist keine URL und zieht nicht um. |
| Live-Kanäle und Radio | Live-Kanäle | Quellen, Logo, EPG-ID, Catch-up (höchstens 30 Tage), User-Agent und Referer. |
| Filme | Bibliothek „XUI Movies“ | Ihre Titel behalten die Links aus XUI. |
| Serien | Bibliothek „XUI Series“ | Mit ihren Episoden. |
| Bouquets | Bouquets | Einzelne Filme und Serien in einem Bouquet kommen über ihre Kategorie hinein. |
| Pakete | Pakete | Testpakete als Testpakete. |
| Reseller | Reseller | Der ganze Baum, in jeder Tiefe. |
| Reseller-Gruppen | Reseller-Gruppen | Mit ihren Berechtigungen und Paketen. |
| Lines und MAG-Geräte | Lines | Benutzername, Passwort, Ablaufdatum, Verbindungen, Bouquets, Paket. |

Was **nicht** umzieht: die Admin-Konten von XUI (lege Team-Konten in IPTV OS an), die
Server (du wählst für jeden XUI-Server einen IPTV-OS-Server), erstellte Kanäle,
eigene FFmpeg-Befehle, Untertiteldateien, Filmdateien auf der Platte des
XUI-Servers, die Einstellungen von XUI und seine eigenen Listen. Die Analyse
führt alles mit Anzahl auf.

Die Kurzform:

> **Hochladen, Analyse lesen, Testlauf, importieren. Am Tag des Umzugs: neuere
> Sicherung, noch einmal importieren, dann den DNS umstellen.**

---

## 2. Die Sicherung holen

XUI legt seine Sicherungen auf dem Hauptserver unter `/home/xui/backups` ab; ein
`mysqldump` der Datenbank `xui` geht auch. Die Datei darf `.sql` oder `.sql.gz`
sein und bis zu 4 GB groß.

Die Sicherung enthält die Passwörter deiner Lines im Klartext. Das Panel behält
die hochgeladene Datei höchstens 24 Stunden, lesbar nur für Admins. **Sicherung
entfernen** löscht sie sofort. Die Datei wird gelesen, nie in einer Datenbank
ausgeführt.

---

## 3. Hochladen und die Analyse lesen

1. **Einstellungen › Wartung › Umzug**.
2. **Datenbanksicherung**: Datei wählen. Der Upload zeigt seinen Fortschritt.
3. Das Panel liest die Sicherung. Noch wird nichts geschrieben.

Die Analyse zeigt je Bereich eine Karte (Kategorien, Anbieter, Live-Kanäle,
Filme, Serien, Bouquets, Pakete, Reseller, Lines, Geräte, Server) mit drei Zahlen:

| Kennzeichen | Bedeutung |
|---|---|
| **… ziehen um** | zieht um, wie es ist |
| **… teilweise** | zieht um, ein Teil davon nicht (die Hinweise sagen, welcher) |
| **… ziehen nicht um** | zieht nicht um (die Hinweise sagen, warum) |

Darunter führt **Nicht übernommen** die Tabellen auf, die der Importer liegen lässt.

---

## 4. Wählen, was importiert wird

Die Karte **Katalog importieren** enthält die Auswahl.

- **Was importiert wird**: Live-Kanäle, Filme, Serien, Pakete, Reseller, Lines
  und MAG-Geräte. Kategorien und Bouquets kommen immer mit. Du kannst die Teile
  in getrennten Läufen importieren; ein späterer Lauf fügt seinen Teil zu den
  Bouquets eines früheren hinzu.
- **Server**: für jeden XUI-Server der Stream-Server, auf dem seine Kanäle
  laufen, oder **Kein Stream-Server**. Die Kanäle bekommen sie als ihre Liste
  der Stream-Server, in der Reihenfolge von XUI. Die Auswahl erscheint, sobald
  dieses Panel Stream-Server hat (**Server**).
- **Kanäle**: alle, nur die in XUI dauerhaft laufenden oder nur die auf Abruf.
  Das wählt nur aus, was importiert wird.
- **Dauerhaft laufende Kanäle aus XUI werden**: **Live**, wie sie es waren, oder
  **Auf Abruf**, wenn deine Verbindungen hier dafür nicht reichen. In XUI
  bedarfsgesteuerte Kanäle sind hier auf Abruf; einer mit Catch-up ist immer Live
  (Kapitel [Live-Streams](./live-streams.md), Abschnitt 2).
- **Kanal-IDs**: Geräte und Apps speichern Kanäle unter ihrer ID. **XUI-ID
  behalten, wo sie frei ist** behält sie, außer ein Kanal hier hat sie schon;
  **Jede XUI-ID behalten** importiert nichts, wenn auch nur ein Kanal seine ID
  nicht behalten kann; **Neue IDs** gibt allen Kanälen neue IDs (auf Geräten
  gespeicherte Listen müssen neu geladen werden).

Filme und Folgen spielen nach dem Import von Main. Stream-Server wählst du für sie
unter **Bibliothek › Filme** und **Bibliothek › Serien** (Kapitel
[Bibliothek](./bibliothek.md), Abschnitt 5.3).

Filme, Episoden und Kanäle spielen auf Geräten unter ihren XUI-IDs weiter, außer
einem Kanal, dessen XUI-ID hier einem anderen Kanal gehört.

---

## 5. Testlauf, dann Import

1. **Testlauf**: Das Panel führt den ganzen Import aus und behält nichts. Das
   Ergebnis sagt je Bereich, was ein Import anlegen, zusammenführen, umbenennen
   oder überspringen würde.
2. **Bericht herunterladen** (siehe Abschnitt 8), wenn du die Liste hinter den
   Zahlen willst.
3. **Importieren**: bestätigen. Große Panels brauchen eine Weile: Das Panel hasht
   das Passwort jeder Line, die es anlegt. Du kannst die Seite verlassen; der
   Import läuft weiter.

Nach dem Import holt das Panel die neuen EPG-Quellen und sucht die Metadaten
der neuen Filme und Serien.

---

## 6. Lines und Reseller

**Lines** behalten Benutzername, Passwort, Ablaufdatum, Verbindungen und Bouquets,
und ihr Paket, wenn es mit importiert wird. Es werden keine Credits abgebucht.
Eine Line eines XUI-Resellers gehört diesem Reseller, wenn er mit importiert
wird, sonst dir. Die Admin-Notizen aus XUI kommen in die Team-Notizen der Line.
Eine MAG-Box wird bei ihrer ersten Anmeldung gebunden.

Eine MAG-Line hat hier eine Box. Hat eine Line in XUI mehrere, zieht die erste um;
die anderen nennt die Analyse (**Namen anzeigen**), außerdem stehen sie im Bericht
und in den Admin-Notizen der Line. Lege für jede Box, die noch benutzt wird, eine
eigene MAG-Line an. Ebenso nennt das Panel die Lines, deren erzwungenes Land,
erzwungenen Server, Ausgabe-Beschränkung oder User-Agent-Umgehung es nicht
übernimmt.

Eine Line zieht nicht um, wenn ihr Benutzername oder ihre MAC-Adresse hier schon
vergeben ist, wenn keines ihrer Bouquets hier ist (eine Line ohne Bouquet sähe
jeden Kanal) oder wenn das Panel keine ihrer erlaubten IPs oder User-Agents nimmt.

**Reseller** behalten Benutzername, E-Mail-Adresse, Credits, Domain (DNS) und
Notizen, und ihren Platz im Baum, in jeder Tiefe.

**Reseller-Gruppen**: Die Mitgliedsgruppen der Reseller in XUI (`users_groups`
mit `is_reseller`) ziehen als
Reseller-Gruppen um (**Einstellungen › Reseller-Gruppen**). Eine Gruppe hier mit
demselben Namen wird so verwendet, wie sie ist; ihre Berechtigungen bleiben
deine. Sonst wird die Gruppe so angelegt:

| In XUI | Hier |
|---|---|
| `create_sub_resellers` | **Sub-Reseller anlegen**; als **Gruppen der Sub-Reseller** die Gruppen, in denen die Sub-Reseller ihrer Konten in XUI sind. |
| `total_allowed_gen_trials` | **Testlines pro Tag**. |
| `delete_users` | **Lines löschen**. |
| Die Pakete, die die Gruppe nennen (`users_packages.groups`) | **Pakete**. Ist keines davon hier (Pakete nicht importiert), darf die Gruppe **Alle Pakete** verkaufen; der Bericht nennt sie. |
| – | **Eigene Marke und DNS** an, wenn die Gruppe Sub-Reseller anlegen darf oder einer ihrer Reseller in XUI eine DNS hat; **API-Schlüssel** an, wenn sie Sub-Reseller anlegen darf. |

Jeder Reseller kommt in seine XUI-Gruppe. Ein Reseller, dessen XUI-Gruppe keine
Reseller-Gruppe ist, kommt in die vorgegebene Gruppe seiner Ebene: oberste Ebene
**Master Reseller**, dann **Reseller**, tiefere Ebenen **Subreseller**. Der
Bericht zählt die angelegten und die über den Namen verwendeten Gruppen. Prüfe
nach dem Import die neuen Gruppen und die Preise (**Berechtigungen & Preise**):
Die Preise aus XUI ziehen nicht um, ein Paket kostet seine eigenen Credits, bis
du einen Preis festlegst.

- **Passwort**: Es kann nicht umziehen (XUI speichert nur einen Hash). Ein neuer
  Reseller setzt eines über eine Einladung, die du unter **Reseller** sendest
  (**Einladung senden**), oder mit **Passwort vergessen?** an seiner
  E-Mail-Adresse. Der Import sendet keine E-Mail.
- **E-Mail-Adresse**: Ein Reseller ohne brauchbare Adresse erhält eine
  Platzhalteradresse (`benutzername@xui-import.invalid`). Ändere sie, bevor du die
  Einladung sendest.
- **Credits** werden als Gutschrift mit der Notiz „XUI import“ gebucht.
- Ein Reseller hier mit **gleichem Benutzernamen und gleicher E-Mail-Adresse**
  wird genommen, wie er ist: Seine XUI-Lines gehen an ihn, Credits kommen keine
  dazu. Mit einer anderen E-Mail-Adresse zieht der XUI-Reseller nicht um.

---

## 7. Ein späterer Lauf: der Tag des Umzugs

Kunden verlängern in XUI, bis der DNS auf IPTV OS zeigt. Darum importierst du
zweimal: zuerst zum Vorbereiten und Testen, dann am Tag des Umzugs.

1. In XUI eine neue Sicherung anlegen.
2. Hochladen und **Importieren** mit derselben Auswahl noch einmal ausführen.
3. Den DNS umstellen.

Ein späterer Lauf:

- **ergänzt**, was in XUI neu ist (Kanäle, Filme, Lines, Reseller …);
- **aktualisiert Lines**: Passwort, Ablaufdatum, Status, Verbindungen, Bouquets
  und Paket, wo XUI sie seit dem vorigen Import geändert hat;
- **aktualisiert Reseller**: bucht die Credits, die XUI seitdem gutgeschrieben
  oder abgezogen hat (hier nie unter null), und übernimmt, ob XUI einen Reseller
  aktiviert oder deaktiviert hat;
- **behält deine Änderungen**: Ein Wert, den du hier geändert hast und XUI nicht,
  bleibt;
- **löscht nichts**: Eine in XUI gelöschte Line bleibt hier und steht im Bericht
  als nicht mehr in XUI.

Sonst bleiben früher importierte Datensätze, wie sie sind (eine Serie bekommt
ihre neuen Episoden): Kanäle, Filme, Pakete und Bouquets, die du hier bearbeitet
hast, werden nicht überschrieben.

---

## 8. Der Bericht

Jedes Ergebnis hat **Bericht herunterladen**: eine CSV-Datei (öffnet in jeder
Tabellenkalkulation).

| Spalte | Inhalt |
|---|---|
| Bereich | der Teil (Lines, Reseller, Live-Kanäle …) |
| Ergebnis | zuerst die Zahlen wie auf dem Bildschirm, dann je Datensatz, was mit ihm geschah |
| Anzahl | die Zahl, in den Zeilen mit den Zahlen |
| XUI-ID | die ID des Datensatzes in XUI |
| Name | sein Name oder Benutzername |
| Detail | z. B. die neue Kanal-ID, der neue Name, die E-Mail-Adresse, die Felder, die ein späterer Lauf geändert hat |

Aufgeführt sind die Datensätze, die einen Blick wert sind: nicht umgezogene Lines
und warum, Reseller, deren Name oder Adresse hier schon vergeben ist, umbenannte Anbieter und Pakete, Kanäle mit neuer ID,
angelegte Reseller (mit der Adresse für die Einladung), Lines und Reseller, die
ein späterer Lauf geändert hat, Lines, die nicht mehr in XUI sind. Passwörter
stehen nie im Bericht.

Importe (keine Testläufe) behalten ihren Bericht. **Frühere Importe** unten auf
der Seite führt sie mit Datum, Datei und Teilen auf; dort lädst du einen Bericht
jederzeit herunter.

---

## 9. Häufige Fragen

**Müssen meine Kunden etwas ändern?**
Benutzernamen, Passwörter und MAG-Boxen funktionieren weiter, sobald die Adresse,
die deine Kunden nutzen, zu IPTV OS führt. Auf Geräten gespeicherte Listen
funktionieren weiter für die Kanäle, die ihre XUI-ID behalten haben (Abschnitt 4).

**Ich habe einen Teil importiert, den ich nicht wollte.**
Der Import löscht nichts, ein späterer Lauf auch nicht. Lösche, was du nicht
willst, wie gewohnt im Panel.

**Ein Reseller kann sich nicht anmelden.**
Er hat noch kein Passwort: Sende die Einladung unter **Reseller**, oder der
Reseller nutzt **Passwort vergessen?**. Endet seine Adresse auf
`@xui-import.invalid`, ändere sie zuerst.
