# Änderungen

Was sich in jeder MeshDisk-Version geändert hat. Die App zeigt diese Liste unter
Einstellungen → Updates; die englische Fassung ist CHANGELOG.md.

## 0.6.4 (2027-01-01)

### Behoben
- **Eine Ersatzkopie startet früher:** War ein Gerät aus, startete MeshDisk den Ordner seinetwegen
  alle 10 Minuten neu – das half nichts und sperrte dieselbe Reparatur für das Gerät, das
  übernimmt. Dessen Kopie konnte bis zu 10 Minuten bei 0 % stehen. Jetzt zählen nur verbundene
  Geräte.
- **Beim Verlassen einer Gruppe werden die Kopien der anderen wirklich gelöscht:** Sie blieben
  verschlüsselt auf der Festplatte liegen, ohne dass die App sie zeigte. Reste von früher werden
  entfernt, sobald das Gerät einen Tag lang Mitglied einer Gruppe war.
- **Beschädigte Kopien werden repariert:** Fehlten beim Halter Dateien einer Kopie oder waren sie
  verändert, sah der Besitzer weiter 100 %, und niemand holte sie neu. Jetzt zählt die Kopie nicht
  mehr als vollständig, und der Halter holt genau diese Dateien neu, sobald der Besitzer verbunden
  ist.
- **Warnung, wenn ein Ordner nicht gesichert werden kann,** zum Beispiel weil seine Platte nicht
  angeschlossen ist. Die Kopien blieben auch bisher erhalten, aber nichts wies darauf hin, dass
  die Sicherung stillstand.
- **Nur lesend eingebundene Ordner (`:ro` in Docker) leeren ihre Kopien nicht mehr:** Fehlte die
  Platte beim Start von MeshDisk, hielten die Halter alle Dateien für gelöscht und behielten sie
  nur noch als alte Versionen bis zum Ende der Papierkorb-Frist. Jetzt bleibt der Ordner
  angehalten, bis die Platte wieder da ist.
- **Eine fehlende Platte beim Halter fällt auf:** War die Platte mit den Kopien nicht angeschlossen
  oder defekt, sah der Besitzer weiter 100 %. Jetzt zählen diese Kopien nicht mehr, beide Seiten
  bekommen eine Warnung, und bleibt die Platte so lange weg, wie ein Gerät bis zum Ersatz fehlen
  darf, übernimmt ein anderes Mitglied. Dafür brauchen alle Geräte der Gruppe diese Version.
- **Warnung, wenn Dateien nicht gelesen werden können:** Dateien ohne Leserecht fehlten in der
  Sicherung, obwohl sie als vollständig angezeigt wurde. Auch eine Datei `.stignore`, die Dateien
  ausnimmt, wird jetzt angezeigt.
- **Geräte, deren Uhr vorgeht,** gelten nach einem Ausfall nicht mehr weiter als online.
- **Einladungscodes und Notfallkarten nennen Geräte, die auch da sind:** Geräte, die bis zu einer
  Woche aus waren, konnten alle drei Plätze belegen. Mit so einem Code kam niemand in die Gruppe.
- **Warnung, wenn ein Speicherort voll ist** und Kopien der anderen nicht fertig werden,
  oder wenn die Platte mit den eigenen Daten von MeshDisk voll ist.
- **Der Notfall-Schlüssel wird nie mehr still ersetzt:** War der gespeicherte Schlüssel beschädigt,
  etwa nach einem Stromausfall, erzeugte MeshDisk einen neuen, der nicht mehr zur Notfallkarte
  passte. Jetzt gibt es eine zweite Kopie, und sind beide verloren, fragt MeshDisk nach dem
  Schlüssel.
- **Keine Endlosschleife mehr, wenn jemand austritt:** Geräte, die mit einem Einladungscode oder
  einer Notfallkarte beigetreten waren, auf denen das frühere Mitglied stand, verbanden und
  entfernten es in jedem Durchlauf neu. Das störte den Austausch in der Gruppe.
- **Warnungen mit Ordnernamen bleiben auf deinem Gerät:** Hinweise zu freigegebenen Ordnern standen
  im Status, den die Gruppe lesen kann.

## 0.6.3 (2026-12-31)

### Behoben
- **Eine Kopie konnte gelöscht werden, obwohl ihr Besitzer noch in der Gruppe war:** Ließ sich
  die Statusdatei eines Mitglieds kurz nicht lesen, hielt ein anderes Gerät das für einen
  Austritt, löschte dessen Kopie samt alten Versionen und übertrug sie gleich darauf neu. Jetzt
  beendet nur noch ein signierter Austritt die Mitgliedschaft. Außerdem wartet ein Gerät eine
  Stunde, bevor es eine Kopie löscht.
- **Alte Versionen bleiben erhalten, wenn eine Kopie zu einem anderen Mitglied umzieht** (zum
  Beispiel weil jemand dazugekommen ist): Das bisherige Gerät behält sie bis zum Ende der
  Papierkorb-Frist, und sie bleiben unter *Wiederherstellen* abrufbar. Dafür brauchen dein Gerät
  und das bisherige Gerät diese Version.

## 0.6.2 (2026-12-26)

### Geändert
- **Viel ruhiger im Hintergrund:** Ein Gerät gibt seinen Status nur noch an die Gruppe weiter,
  wenn sich etwas geändert hat, sonst alle 15 Minuten – nicht mehr alle 30 Sekunden. Das spart
  Netzverkehr, Logeinträge und Schreibzugriffe auf SD-Karten und Festplatten. Voll wirkt es,
  sobald alle Geräte der Gruppe aktualisiert sind; alte und neue Versionen arbeiten zusammen.

## 0.6.1 (2026-12-13)

### Neu
- **Versionen in der Gruppenansicht:** Jedes Mitglied zeigt, welche MeshDisk-Version es hat;
  eine andere Version als auf diesem Gerät ist hervorgehoben – so siehst du, wer noch
  aktualisieren muss.

## 0.6.0 (2026-12-13)

**Alle Geräte der Gruppe aktualisieren:** Geräte weisen ihr Konto und Einladungen jetzt mit
Signaturen nach; ältere Versionen verstehen sie nicht (Kontogeräte, Einladungscodes und die
Suche im lokalen Netz scheitern zwischen alten und neuen Versionen).

### Neu
- **Notfallkarte:** dein Notfall-Schlüssel plus einige Geräte der Gruppe, als Text und QR-Code
  zum Ausdrucken (*Einstellungen → Notfall-Schlüssel*). Nach einem Totalverlust findet ein neues
  Gerät damit die Gruppe und wird als dein Gerät aufgenommen – ohne Einladung. MeshDisk warnt,
  wenn die Geräte auf der Karte weg sind.
- **Kontoschlüssel:** Jedes Gerät trägt eine Signatur seines Kontos, die jedes Mitglied prüfen
  kann. Ein weiteres Gerät von dir oder ein Ersatzgerät nimmt jedes Mitglied auf – nicht nur
  deine eigenen Geräte.
- **Einladungscodes funktionieren, auch wenn du offline bist:** Jedes Mitglied, das online ist,
  nimmt das neue Mitglied auf. Der Code nennt die Geräte der Gruppe, die am ehesten erreichbar
  sind (dauerhaft eingeschaltete zuerst).
- **Deine Ordner auf deinen anderen Geräten, ohne etwas einzurichten:** Ein weiteres Gerät deines
  Kontos sieht alle gesicherten Ordner deiner anderen Geräte und übernimmt beliebige davon als
  normale Dateien, in beide Richtungen abgeglichen (*Meine Ordner → Ordner deiner anderen
  Geräte*). Auf dem sichernden Gerät braucht es keinen Haken pro Ordner mehr.
- **Ein weiteres eigenes Gerät tritt im lokalen Netz von selbst bei:** Nach Eingabe des
  Notfall-Schlüssels findet es dort deine anderen Geräte – ohne Einladungscode. Anderswo mit dem
  Notfallcode oder einem Einladungscode.
- **MSIX aktualisiert sich selbst:** Von `https://meshdisk.com/MeshDisk.appinstaller` aus
  installiert, sucht Windows bei jedem Start und im Hintergrund nach einem neuen MeshDisk und
  installiert es selbst.

### Behoben
- **Update-Hinweis:** Beim MSIX-Paket bietet der Download-Button `MeshDisk.msix` an statt des
  Installers, der MeshDisk ein zweites Mal installiert hätte.

## 0.5.2 (2026-12-09)

### Neu
- **Portable Version für Windows:** `MeshDisk-portable.zip` – irgendwo entpacken, zum Beispiel
  auf einen USB-Stick, und `MeshDisk.exe` starten. Die Daten bleiben im Ordner `data` daneben,
  nichts wird installiert. Ein verfügbares Update verweist wieder auf die Zip.

### Geändert
- **Downloads:** Website und README erklären, wofür `MeshDisk.cer` da ist – Windows installiert
  das MSIX-Paket erst, wenn diesem Zertifikat vertraut wird.
- **Pipeline:** Alle GitHub Actions laufen auf Node 24.

### Behoben
- **Einrichtung:** Wer den Schritt Notfall-Schlüssel überspringt, kann die Einrichtung trotzdem
  abschließen („Bitte zuerst bestätigen, dass der Notfall-Schlüssel gesichert ist“ kommt nicht
  mehr). Das Banner erinnert weiter daran, bis er gesichert ist.
- **MSIX-Paket:** nutzt denselben Datenordner `%LOCALAPPDATA%\MeshDisk` wie `MeshDisk-Setup.exe`
  statt eines eigenen Paketordners – es startet nicht mehr als neues Gerät, und beim
  Deinstallieren bleibt erhalten, was MeshDisk für andere aufbewahrt. Braucht Windows 10 1903
  oder neuer.

## 0.5.1 (2026-12-09)

### Behoben
- **Windows-Download:** `MeshDisk-Setup.exe` und das MSIX-Paket gehören wieder zum Release –
  in 0.5.0 fehlten sie, weil der Windows-Build fehlgeschlagen war.
- **Release-Notizen:** Jedes Release zeigt seinen Changelog-Eintrag, auch wenn einer der
  Builds scheitert.

## 0.5.0 (2026-12-09)

### Neu
- **Windows-App:** MeshDisk läuft im Infobereich – das Symbol zeigt den Zustand auf einen
  Blick (grün geschützt, blau beschäftigt, rot Hinweis). Installer `MeshDisk-Setup.exe` oder
  MSIX-Paket, Syncthing ist dabei, Start mit Windows wählbar.
- **Linux-App:** dasselbe als .deb-Paket für PCs (amd64) und Raspberry Pi (arm64 und 32-Bit
  armhf), mit Tray-Symbol und Start bei der Anmeldung.
- **Docker-Image** auch für 32-Bit-Raspberry-Pi-OS (arm/v7).
- **Update-Prüfung:** MeshDisk fragt zweimal am Tag bei GitHub nach, ob es eine neuere Version
  gibt, und zeigt sie mit Download-Link an. Abschaltbar unter Einstellungen → Updates.
- **Neuigkeiten:** diese Liste, in der App unter Einstellungen → Updates.
- **Beitritt zeigt den Fortschritt:** statt des Code-Felds erscheint ein Fortschrittsbalken,
  der sich jederzeit abbrechen lässt.

### Geändert
- Einer Gruppe beitreten geht nur noch mit Einladungscode – das Einladen per Geräte-ID (mit
  Bestätigung auf beiden Seiten) entfällt.
- Eine Gruppe verlassen dauert höchstens 10 Sekunden und wartet nicht mehr auf die
  Umverteilung – die anderen legen die Kopien untereinander neu an, wie nach einem Ausfall.
  „Endgültig entfernen“ entfällt.
- Nach dem Verlassen bekommt das Gerät eine neue Geräte-ID und kann später wieder derselben
  Gruppe beitreten.
- Jeder Schritt der Einrichtung lässt sich überspringen; alles ist nachträglich änderbar.
- Verfügbarkeit heißt jetzt „Immer an“ / „Zeitweise aus“.

### Behoben
- Ein bereits benutzter oder abgelaufener Einladungscode wird gemeldet, statt endlos zu warten.
- Syncthing endet immer zusammen mit MeshDisk, auch nach einem Absturz.
- Erneut beitreten, während ein Beitritt läuft, verlässt nicht mehr die aktuelle Gruppe.
- Eine kopierte Konfiguration zurückzusetzen verschiebt sie ganz oder gar nicht.
- Das Verlassen hängt nicht mehr endlos, wenn die anderen Mitglieder weg sind.
- Mitglieder stehen nur noch auf „online“, solange sie verbunden sind, sonst „nicht verbunden“
  mit dem letzten Kontakt.

## 0.4.0 (2026-12-07)

### Neu
- Neue Weboberfläche: Übersicht mit Status und Kennzahlen, Ordnerkacheln mit Kopien-Ring,
  Grafik „wer sichert bei wem“, Mitglieder nach Konto, Speicher je Besitzer. Englisch und
  Deutsch.
- Wiederherstellen fragt nach dem Ziel: MeshDisk legt immer einen neuen Ordner `restored-…`
  an und überschreibt nie etwas.
- Live-Demo unter livedemo.meshdisk.com.

### Geändert
- Nur noch eine Sicherungsart: jeder Ordner wird laufend übertragen, die anderen behalten
  gelöschte und überschriebene Versionen für die Papierkorb-Dauer. Der Archivmodus (restic)
  entfällt.
- Eine Gruppe verlassen hinterlässt keine Spuren auf dem Gerät.
- Images nur noch auf Docker Hub, veröffentlicht bei Versions-Tags.
