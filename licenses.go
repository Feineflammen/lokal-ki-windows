package main

import (
	"os/exec"
	"strings"

	"github.com/lxn/walk"
)

// feature ist ein Baustein, den man bei der Ersteinrichtung an- oder abwählen kann.
type feature struct {
	ID         string
	Name       string
	Purpose    string
	License    string
	URL        string
	Commercial bool   // darf geschäftlich genutzt werden
	Image      string // zugehöriges Bildmodell, falls es eines ist
	Components []string

	check *walk.CheckBox
	size  *walk.Label
	note  *walk.Label
}

var features = []*feature{
	{ID: "gemma", Name: "Gemma 4 12B", Purpose: "Chat, Bild-Prompts, Aufträge, Sichtprüfung",
		License: "Apache 2.0", URL: "https://ollama.com/library/gemma4", Commercial: true, Components: []string{"ollama", "gemma"}},
	{ID: "qwen", Name: "Qwen 3.5 9B", Purpose: "zweites Sprachmodell (Planung, Prüfung)",
		License: "Apache 2.0", URL: "https://huggingface.co/Qwen/Qwen3.5-9B", Commercial: true, Components: []string{"ollama", "qwen"}},
	{ID: "zimage", Name: "Z-Image Turbo", Purpose: "Bilder: beste Qualität, kann Schrift",
		License: "Apache 2.0", URL: "https://huggingface.co/Tongyi-MAI/Z-Image-Turbo", Commercial: true, Image: "zimage", Components: []string{"sd", "img-zimage"}},
	{ID: "klein", Name: "FLUX.2 klein 4B", Purpose: "Bilder: am schnellsten, Bilder bearbeiten",
		License: "Apache 2.0", URL: "https://huggingface.co/black-forest-labs/FLUX.2-klein-4B", Commercial: true, Image: "klein", Components: []string{"sd", "img-klein"}},
	{ID: "sdxl", Name: "SDXL", Purpose: "Bilder: klassisch, viele Stile",
		License: "Open RAIL++-M (Nutzungsregeln)", URL: "https://huggingface.co/stabilityai/stable-diffusion-xl-base-1.0/blob/main/LICENSE.md", Commercial: true, Image: "sdxl", Components: []string{"sd", "img-sdxl"}},
	{ID: "auftraege", Name: "Aufträge", Purpose: "OpenCode, Node.js und three.js für Programmier-Aufträge",
		License: "MIT", URL: "https://github.com/anomalyco/opencode", Commercial: true, Components: []string{"opencode", "node", "three"}},
}

func featureForImage(id string) *feature {
	for _, f := range features {
		if f.Image == id {
			return f
		}
	}
	return nil
}

// licenseAllows meldet, ob die gewählte Nutzung (privat/geschäftlich) zur Lizenz passt.
func (a *App) licenseAllows(f *feature) bool {
	return f == nil || f.Commercial || a.settings.Usage != "geschaeftlich"
}

// imageEnabled: Bildmodell ist eingeschaltet (Zahnrad) und die Lizenz passt zur Nutzung.
func (a *App) imageEnabled(id string) bool {
	return !a.settings.ImageFor(id).Disabled && a.licenseAllows(featureForImage(id))
}

func openURL(url string) {
	_ = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", url).Start()
}

// licensesText ist die Übersicht, die als Programme\Lizenzen.txt im Ordner liegt.
func licensesText() string {
	lines := []string{
		"Lizenzen der Programme und Modelle, die Lokal KI herunterlädt",
		"==============================================================",
		"",
		"Lokal KI selbst: MIT-Lizenz, Copyright (c) 2026 feineflammen.de",
		"      https://github.com/Feineflammen/lokal-ki-windows",
		"",
		"Lokal KI lädt alles direkt von den Original-Quellen. Für jedes Teil gilt die Lizenz seines Herausgebers.",
		"Die verbindlichen Texte stehen unter den angegebenen Adressen.",
		"",
		"Sprachmodelle",
		"  Gemma 4 12B (Google) ........................ Apache 2.0",
		"      https://ollama.com/library/gemma4",
		"  Qwen 3.5 9B (Alibaba, Qwen) ................. Apache 2.0",
		"      https://huggingface.co/Qwen/Qwen3.5-9B",
		"",
		"Bildmodelle",
		"  Z-Image Turbo (Alibaba, Tongyi-MAI) ......... Apache 2.0",
		"      https://huggingface.co/Tongyi-MAI/Z-Image-Turbo",
		"  FLUX.2 klein 4B (Black Forest Labs) ......... Apache 2.0",
		"      https://huggingface.co/black-forest-labs/FLUX.2-klein-4B",
		"      (Achtung: die größere Variante klein 9B ist nur für nicht-kommerzielle Nutzung – sie wird nicht verwendet.)",
		"  FLUX.2 Autoencoder (Black Forest Labs) ...... Apache 2.0",
		"      https://github.com/black-forest-labs/flux2",
		"  FLUX.1 Autoencoder (für Z-Image) ............ Apache 2.0",
		"      https://huggingface.co/black-forest-labs/FLUX.1-schnell",
		"  Qwen3 4B (Text-Encoder) ..................... Apache 2.0",
		"      https://huggingface.co/Qwen/Qwen3-4B",
		"  SDXL 1.0 (Stability AI) ..................... CreativeML Open RAIL++-M",
		"      https://huggingface.co/stabilityai/stable-diffusion-xl-base-1.0/blob/main/LICENSE.md",
		"      Erlaubt Nutzung und Weitergabe, auch geschäftlich, verbietet aber bestimmte Verwendungen",
		"      (Anhang A der Lizenz, z. B. Rechtsverstöße, Schaden für andere, Täuschung).",
		"      Wer das Modell weitergibt, muss diese Nutzungsregeln mitgeben.",
		"  SDXL-VAE-FP16-Fix (madebyollin) ............. MIT",
		"      https://huggingface.co/madebyollin/sdxl-vae-fp16-fix",
		"",
		"Programme",
		"  Ollama ...................................... MIT",
		"      https://github.com/ollama/ollama",
		"  stable-diffusion.cpp ........................ MIT",
		"      https://github.com/leejet/stable-diffusion.cpp",
		"  OpenCode .................................... MIT",
		"      https://github.com/anomalyco/opencode",
		"  Node.js ..................................... MIT",
		"      https://nodejs.org",
		"  three.js .................................... MIT",
		"      https://github.com/mrdoob/three.js",
		"",
		"In Lokal KI selbst eingebaut",
		"  lxn/walk, lxn/win ........................... BSD-3-Clause",
		"  golang.org/x/sys ............................ BSD-3-Clause",
		"  govaluate ................................... MIT",
		"",
		"Ollama bringt Bibliotheken für NVIDIA-Grafikkarten (CUDA) mit; dafür gelten die Bedingungen von NVIDIA.",
		"Für die Sichtprüfung bei Aufträgen wird das vorhandene Microsoft Edge (oder Chrome) benutzt, nichts davon wird mitgeliefert.",
		"",
		"Diese Übersicht ist eine Hilfe, keine Rechtsberatung. Stand: Dezember 2026.",
	}
	return strings.Join(lines, "\r\n") + "\r\n"
}
