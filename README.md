# HSP-ESPHome

ESPHome-Plugin für HomeSphere. Es spricht die native API von ESPHome-Geräten (TCP 6053, Protobuf, optional Noise-Verschlüsselung), findet
Geräte per mDNS im Heimnetz und bildet ihre Entitäten als Funktionen in HomeSphere ab. Zustände werden vom Gerät **gepusht** (kein
Polling). Plugin-ID: `esphome`.

## Was es kann

Je Gerät legt das Plugin ein HomeSphere-Gerät an (ID aus der MAC-Adresse), je ESPHome-Entität eine Funktion:

| ESPHome | HomeSphere | Hinweis |
|---|---|---|
| `binary_sensor` | Binärsensor | Anzeigeart nach `device_class` (Tür, Fenster, Bewegung, Wasser, Rauch, CO, Konnektivität) |
| `sensor` | Sensor | Einheit, Genauigkeit (`accuracy_decimals`), Anzeigeart (Temperatur, Feuchte, Batterie, Luftqualität) |
| `text_sensor` | Sensor | `device_class: timestamp` wird als Zeitpunkt angezeigt |
| `switch` | Schalter | `device_class: outlet` als Steckdose |
| `light` | Licht | Helligkeit, Farbtemperatur (Kelvin), RGB-Farbe; Effekte als zusätzliche Auswahl |
| `fan` | Ventilator | Stufen in Prozent; Oszillation (Schalter), Richtung und Voreinstellung (Auswahl) |
| `cover` | Rollo/Tor | Position 0–100 (100 = offen), Öffnen/Schließen/Stopp; Neigung als Zahl |
| `climate` | Klima | Modi, Zieltemperatur, Ist-Temperatur, Aktion (`hvac_action`); Bereichsziele, Luftfeuchte, Lüfterstufe, Schwenken und Voreinstellung als zusätzliche Funktionen |
| `number` | Zahl | Minimum/Maximum/Schritt/Einheit |
| `select` | Auswahl | |
| `button` | Taste | |
| `lock` | Schloss | Sperren/Entsperren, Öffnen (wenn das Gerät es kann) |
| `event` | Ereignis | Ereignisnamen unverändert, mit Zähler |
| `camera` | Kamera | Einzelbild (Schnappschuss) |
| `siren`, `valve`, `media_player`, `alarm_control_panel`, `date`, `time`, `datetime`, `text` | Sensor, **Diagnose** | nur Anzeige, standardmäßig deaktiviert (ein Administrator kann sie einschalten) |

Entitäten der ESPHome-Kategorie „Diagnose“ und solche, die ESPHome „standardmäßig deaktiviert“ meldet, sind ebenfalls Diagnose-Funktionen.
Zusätzlich je Gerät drei Diagnose-Sensoren: `online` (Binärsensor, an solange die API-Verbindung steht; bei Verbindungsverlust
bleibt er verfügbar und meldet „aus“, alle übrigen Funktionen werden nicht verfügbar), `firmware` (ESPHome-Version) und
`project_version` (nur, wenn das Gerät eine Projektversion meldet). Meldet eine `cover`-Entität eine `device_class` (z. B. `garage`,
`curtain`, `blind`), wird sie als Darstellungsart (`display_hint`) übernommen.
Die Namen der Zusatzfunktionen und die Anzeigetexte von Modi/Voreinstellungen folgen der Systemsprache (de/en).

Textfelder im Passwort-Modus (`text` mit `mode: password`) werden nie übernommen.

## Installation

In HomeSphere unter **Verwaltung → Erweiterungen → Plugins → Von GitHub installieren** die Repo-URL
`https://github.com/Code-Sphere-Development/HSP-ESPHome` eintragen. HomeSphere lädt das Paket des neuesten Releases für die eigene
Plattform (linux/amd64, linux/arm64 oder darwin/arm64), installiert es deaktiviert und sucht danach alle 6 Stunden nach neuen Releases.
Die Pakete sind nicht signiert: nur aus diesem Repo installieren.

## Geräte hinzufügen

Unter **Verwaltung → Geräte & Dienste → Integrationen → Gerät hinzufügen → „ESPHome-Gerät hinzufügen“**:

1. Das Plugin sucht per mDNS (`_esphomelib._tcp`) nach Geräten und listet die noch nicht hinzugefügten, nach Name sortiert.
2. **Hinzufügen** verbindet, prüft das Gerät und legt es an. **Nur bei verschlüsselter Schnittstelle** (die Liste zeigt „verschlüsselt“)
   erscheint ein Feld für den Schlüssel (`api: encryption: key:` aus der YAML, Base64, 32 Byte). Fragt ein Gerät unerwartet nach dem
   Schlüssel, erscheint das Feld nachträglich.
3. Unter „Weitere Angaben (optional)“ lässt sich ein Gerät auch von Hand per Adresse/Hostname und Port eintragen (Fallback, wenn mDNS im
   Netz nicht ankommt), bei älteren Geräten (vor ESPHome 2026.1) mit API-Passwort.

Die **Übersichtsseite** (Verwaltung → Erweiterungen → Plugins → ESPHome) listet alle Geräte nach Name mit Adresse, Modell, Version,
Verschlüsselung und Verbindungsstatus. Dort lässt sich der **Schlüssel ändern** (z. B. nach Neuerzeugung in der YAML; ein neuer Schlüssel
wird erst gespeichert, wenn er funktioniert) und das Gerät **entfernen**.

Gespeichert wird in `devices.json` im Datenverzeichnis des Plugins (atomar geschrieben, Rechte `0600`): Adresse, Name, MAC und – falls
verwendet – Schlüssel bzw. Passwort. Schlüssel und Passwörter erscheinen nie in Logs, Fehlermeldungen, Aktionsergebnissen, Attributen
oder auf der Seite.

## Verbindung

* **Push:** Nach dem Verbinden (Hello, Geräteinfo, Entitätenliste, Zustandsabo) meldet das Gerät jede Änderung selbst; Befehle gehen als
  API-Nachricht hinaus, der neue Zustand kommt zurück.
* **Keep-Alive:** alle 20 s ein Ping; schweigt das Gerät 60 s, gilt die Verbindung als tot.
* **Wiederverbinden:** mit Backoff (1 s, verdoppelt bis zum Höchstwert, ±20 % Streuung; Standard 60 s, einstellbar 5–600 s). Solange
  das Gerät nicht erreichbar ist, sind alle seine Funktionen „nicht verfügbar“ (Grund „keine Antwort“); pro Zustandsänderung gibt es genau
  eine Warnung im Log.
* **Adresse geändert (DHCP):** Nach mehreren Fehlversuchen sucht das Plugin das Gerät per mDNS unter seinem Namen. Ein Kandidat
  wird nur beachtet, wenn mDNS **und** der Eintrag eine MAC-Adresse haben und diese übereinstimmt; die neue Adresse wird erst
  gespeichert, nachdem eine Sitzung dorthin sich authentifiziert hat (Noise mit dem gespeicherten Schlüssel; bei unverschlüsselten
  Geräten stimmt die gemeldete MAC). Das Passwort geht nie an einen ungeprüften Host.
* **Identität:** Jede Verbindung prüft die MAC-Adresse aus der Geräteinfo gegen den Eintrag (meldet ein Gerät keine, scheitert die
  Prüfung) – bei Passwort-Geräten **vor** dem Senden des Passworts.

## Sicherheit

* Die Plugin-Seiten und -Aktionen sind nur für Administratoren.
* Das Plugin verbindet nur zu privaten Adressen (RFC 1918, ULA, Link-lokal, Loopback); die Prüfung gilt für die aufgelöste Adresse, ein
  Hostname kann also nicht ins Internet führen.
* Es gibt **keinen stillen Moduswechsel:** Gibt jemand einen Schlüssel an, das Gerät spricht aber unverschlüsselt (oder umgekehrt), wird
  der Fehler gezeigt und nichts gespeichert; den Schlüssel entfernt ein Administrator bewusst über „Schlüssel ändern“.
* Alle Nachrichten und Frames sind in der Größe begrenzt, ebenso die Zahl der Entitäten (2000) und Geräte (200).
* Das API-Passwort älterer Geräte (vor 2026.1) wird unverschlüsselt übertragen, wenn das Gerät keine Noise-Verschlüsselung nutzt – das
  ist eine Eigenschaft des alten Protokolls. Wo möglich Verschlüsselung einschalten.

## Docker

Die mDNS-Suche braucht Multicast im Netz des Plugins: HomeSphere im Container mit `network_mode: host` betreiben. Ohne Host-Netz
funktioniert die Suche nicht (manuelles Hinzufügen per Adresse geht weiter, solange das Gerät erreichbar ist).

## Geprüft und nicht geprüft

Geprüft (automatische Tests, ohne echte Geräte):

* Protobuf-Wire-Format und alle verwendeten Nachrichten gegen die Feldnummern der öffentlichen `api.proto` (Stand ESPHome dev 2026-12).
* **Noise-Handshake** (`Noise_NNpsk0_25519_ChaChaPoly_SHA256`, Prolog `NoiseAPIInit\0\0`) mit Known-Answer-Vektoren aus dem
  Python-Paket `noiseprotocol` (dem von aioesphomeapi benutzten) – Nachricht 1, Nachricht 2 und beide Transportrichtungen.
* Verbindungsaufbau, Zustände, Befehle, Ping, Trennung, Wiederverbinden, Kamerabild gegen einen Fake-Knoten (Klartext und verschlüsselt).
* Abbildung aller Entitätsarten (Funktionen, Zustände, Befehle, Fehlerfälle), Hinzufügen/Entfernen/Schlüsseltausch, Speichern,
  Geheimnisse nie in Ausgaben, Sicherheitsfälle (Identität vor Passwort, keine ungeprüfte neue Adresse).

**Nicht** gegen echte Geräte geprüft (angenommen aus der API-Beschreibung):

* das Verhalten echter Firmware (Reihenfolge der Nachrichten, ob die Geräteinfo vor dem Passwort-Login beantwortet wird – bei sehr alten
  Firmwares ohne Antwort schlägt das Hinzufügen mit Passwort fehl),
* mDNS-Textfelder (`api_encryption`, `mac`, `friendly_name`), die Firmwares unterschiedlich liefern,
* die Farb-/Farbtemperatur-Abbildung einzelner Lichtmodi (RGB, RGBW, kalt/warm-weiß) und Climate-Sonderfälle.

## Grenzen

* **Unterstützt nicht:** Textfelder (`text`) lassen sich nicht schreiben (nur Anzeige als Diagnose), Medienplayer, Sirenen, Ventile,
  Alarmzentralen, Datum/Uhrzeit und Updates nur als Diagnose-Anzeige, Bluetooth-Proxy, Voice Assistant, ESPHome-Dienste und Logs gar
  nicht.
* Schlösser, die einen Code verlangen (`requires_code`), lassen sich nicht bedienen (HomeSphere kann keinen Code mitschicken); der
  Befehl antwortet `code_required`.
* Untergeräte (ESPHome 2025.7+) erscheinen als Funktionen des Hauptgeräts, mit dem Namen des Untergeräts als Präfix.
* Die Funktionen eines Geräts erscheinen erst nach der ersten erfolgreichen Verbindung nach einem Plugin-Start; ist ein Gerät dann
  gerade aus, bleibt es unverändert (nicht verfügbar) bis es wieder antwortet.
* Zwei Zielwerte (Bereichsziel) eines Klimageräts erscheinen als Zahlenfunktionen, nicht im Thermostat-Regler.
* `set_target_temperature` ist bei Klimageräten mit Temperaturbereich nicht möglich (Fehler `unsupported`): dafür die Zahlen „unten/oben“ nutzen.

## Entwicklung

`make build`, `make test`, `make check SMARTHOME=<pfad>/bin/smarthome` (packt das Plugin wie der Marktplatz), `make package`. Abhängigkeiten
außer dem HomeSphere-SDK: `github.com/hashicorp/mdns` (MIT, schon im HSP-Philips-Hue und im Kern genutzt), `golang.org/x/crypto`
(BSD, ChaCha20-Poly1305). Das Protobuf-Format ist selbst implementiert (`wire.go`), der Noise-Handshake auch (`noise.go`).

## Logo

Das Logo (`plugin/ui/logo.svg`) stammt von [Simple Icons](https://simpleicons.org) (CC0). Die Marke gehört ihrem jeweiligen Inhaber; die Nutzung des Logos bedeutet keine Verbindung zum Inhaber.
