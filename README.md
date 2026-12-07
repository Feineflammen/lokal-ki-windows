# Lokal KI

Lokale KI für Windows: Chat, Bilder und Programmier-Aufträge – läuft komplett offline,
eine exe, alles in einem Ordner.

Gedacht als Notfall-KI, wenn das Netz ausfällt, und für alle, die ihre Daten nicht in die Cloud geben wollen.
Nach der einmaligen Einrichtung braucht Lokal KI kein Internet mehr.

## Was es kann

- **Chat** mit Gemma 4 12B oder Qwen 3.5 9B, mit gespeichertem Verlauf und einstellbarem Systemprompt je Modell
- **Bilder** mit Z-Image Turbo, FLUX.2 klein 4B und SDXL – einzeln oder alle zum Vergleich.
  Aus einer kurzen Idee im Chat schreibt Gemma den Bild-Prompt, das Bild erscheint direkt im Chat.
- **Bilder bearbeiten** mit FLUX.2 klein: „setz ihm eine Brille auf“ – jede Änderung baut auf der letzten auf.
  Eigene Fotos einfach ins Fenster ziehen.
- **Aufträge**: kleine Programmier-Aufgaben (z. B. eine Webseite mit 3D-Animation) mit Planung, Umsetzung,
  Sichtprüfung im Browser und Prüfung – mit OpenCode und den lokalen Modellen.

## Installation

1. `Lokal-KI.exe` unter [Releases](../../releases) herunterladen.
2. In einen eigenen, leeren Ordner legen und starten. Liegt sie zwischen anderen Dateien (z. B. in „Downloads“),
   bietet sie selbst an, einen Ordner „Lokal KI“ anzulegen.
3. Der Einrichtungs-Assistent fragt nach privater oder geschäftlicher Nutzung, zeigt die Modelle mit Größe und
   Lizenz und lädt alles herunter (insgesamt rund 40 GB).

Windows warnt beim ersten Start („Der Computer wurde durch Windows geschützt“), weil die exe nicht signiert ist:
„Weitere Informationen“ → „Trotzdem ausführen“.

Zum Entfernen genügt es, den Ordner zu löschen. Lokal KI schreibt nichts in die Registry oder in den Benutzerordner;
nur die Verknüpfungen auf dem Desktop und im Startmenü legt der Assistent auf Wunsch an.

## Voraussetzungen

- Windows 10 oder 11 (64 Bit)
- Grafikkarte mit Vulkan-Unterstützung (AMD, NVIDIA oder Intel), empfohlen 8 GB Grafikspeicher.
  Mit 6 GB läuft es im Sparmodus langsamer (Teile liegen dann im Arbeitsspeicher).
- 16 GB Arbeitsspeicher, besser 32 GB
- etwa 40 GB freier Speicherplatz
- Für die Sichtprüfung bei Aufträgen: Microsoft Edge oder Google Chrome (ist bei Windows dabei)

Getestet mit einer AMD Radeon RX 7600 (8 GB).

## Ordner

```
Lokal KI\
  Lokal KI.exe
  Modelle\     Sprach- und Bildmodelle
  Ausgabe\     Chats, Bilder, Aufträge (jeder Auftrag mit eigenem Ordner „Ergebnis“)
  Programme\   Ollama, stable-diffusion.cpp, OpenCode, Node.js, Einstellungen, Protokolle, Lizenzen.txt
```

Der Ordner lässt sich samt Modellen auf einen anderen Rechner kopieren (z. B. per USB-Stick).

## Lizenzen

Lokal KI selbst steht unter der [MIT-Lizenz](LICENSE).

Die Modelle und Programme lädt Lokal KI direkt von ihren Herausgebern; es gelten deren Lizenzen.
Die vollständige Übersicht schreibt das Programm nach `Programme\Lizenzen.txt`.

| Teil | Lizenz |
|---|---|
| Gemma 4, Qwen 3.5, Qwen3 4B (Text-Encoder) | Apache 2.0 |
| Z-Image Turbo, FLUX.2 klein 4B, FLUX-Autoencoder | Apache 2.0 |
| SDXL 1.0 | CreativeML Open RAIL++-M (mit Nutzungsregeln, Anhang A) |
| SDXL-VAE-FP16-Fix | MIT |
| Ollama, stable-diffusion.cpp, OpenCode, Node.js, three.js | MIT |
| lxn/walk, lxn/win, golang.org/x/sys | BSD-3-Clause |

## Selbst bauen

1. Go installieren: https://go.dev/dl/ (Version 1.22 oder neuer)
2. Im Ordner mit dem Quelltext:

       go mod tidy
       go build -trimpath -ldflags "-H windowsgui -s -w" -o "Lokal KI.exe" .

`rsrc_windows_amd64.syso` enthält Programmsymbol und Windows-Manifest und wird automatisch eingebunden.
Neu erzeugen mit `go install github.com/akavel/rsrc@latest` und
`rsrc -manifest lokalki.manifest -ico lokalki.ico -arch amd64 -o rsrc_windows_amd64.syso`.

| Datei | Inhalt |
|---|---|
| main.go | Fenster, Seitenleiste, Umzüge aus älteren Versionen, Beenden |
| welcome.go | Ersteinrichtung (Nutzung, Modellauswahl, Lizenzen, Verknüpfungen), eigener Ordner |
| licenses.go | Lizenzangaben und `Programme\Lizenzen.txt` |
| chat.go, chatview.go | Chat mit Verlauf, Bildern und Bearbeiten im Chat |
| images.go | Bilderzeugung und Bearbeiten mit stable-diffusion.cpp, Vergleichsbild |
| jobs.go | Aufträge (startet den eingebetteten Orchestrator mit Node.js) |
| setup.go | Einrichtung: Auswahl, Größen, Fortschritt, Grafikkarten-Prüfung |
| components.go | Alle Downloads mit Adressen, Größen und SHA-256 |
| download.go | Download mit Fortsetzen, Prüfsumme, Entpacken |
| ollama.go | Ollama-Server (Port 11435), Chat-Stream, Modell-Download |
| settings.go, settingsui.go | Einstellungen je Modell (Zahnrad) |
| gpu.go | Grafikkarte und Grafikspeicher erkennen |
| dragdrop.go | Bilder aus dem Fenster ziehen, „Im Ordner zeigen“ |
| assets/auftrag/*.cjs | Orchestrator für Aufträge (Planung, Umsetzung, Sichtprüfung, Prüfung) |

## Hinweis

KI-Modelle machen Fehler. Antworten, Bilder und erzeugter Code sollten vor der Verwendung geprüft werden.
Die Lizenzübersicht ist eine Hilfe, keine Rechtsberatung.
