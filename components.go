package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/lxn/walk"
)

type FileSpec struct {
	Name string
	Size int64
	Sha  string
	URL  string
}

// Bildmodell-Dateien mit fester Größe und SHA-256. Die Größen passen auch auf Karten mit 6 GB.
var imageFiles = map[string]FileSpec{
	"ZImage": {"z_image_turbo-Q4_K.gguf", 3864250304, "14b375ab4f226bc5378f68f37e899ef3c2242b8541e61e2bc1aff40976086fbd",
		"https://huggingface.co/leejet/Z-Image-Turbo-GGUF/resolve/main/z_image_turbo-Q4_K.gguf"},
	"Qwen": {"Qwen3-4B-Instruct-2507-Q4_K_M.gguf", 2497281120, "3605803b982cb64aead44f6c1b2ae36e3acdb41d8e46c8a94c6533bc4c67e597",
		"https://huggingface.co/unsloth/Qwen3-4B-Instruct-2507-GGUF/resolve/main/Qwen3-4B-Instruct-2507-Q4_K_M.gguf"},
	"FluxVae": {"ae.safetensors", 335304388, "afc8e28272cd15db3919bacdb6918ce9c1ed22e96cb12c4d5ed0fba823529e38",
		"https://huggingface.co/Comfy-Org/z_image_turbo/resolve/main/split_files/vae/ae.safetensors"},
	"QwenBase": {"Qwen3-4B-Q4_K_M.gguf", 2497281312, "f6f851777709861056efcdad3af01da38b31223a3ba26e61a4f8bf3a2195813a",
		"https://huggingface.co/unsloth/Qwen3-4B-GGUF/resolve/main/Qwen3-4B-Q4_K_M.gguf"},
	"Klein": {"flux-2-klein-4b-Q4_0.gguf", 2460378560, "d1023499ef3f2f82ff7c50e6778495195c1b6cc34835741778868428111f9ff4",
		"https://huggingface.co/leejet/FLUX.2-klein-4B-GGUF/resolve/main/flux-2-klein-4b-Q4_0.gguf"},
	"Flux2Vae": {"flux2-vae.safetensors", 336213556, "d64f3a68e1cc4f9f4e29b6e0da38a0204fe9a49f2d4053f0ec1fa1ca02f9c4b5",
		"https://huggingface.co/Comfy-Org/flux2-dev/resolve/main/split_files/vae/flux2-vae.safetensors"},
	"Sdxl": {"sd_xl_base_1.0.safetensors", 6938078334, "31e35c80fc4829d14f90153f4c74cd59c90b779f6afe05a74cd6120b893f7e5b",
		"https://huggingface.co/stabilityai/stable-diffusion-xl-base-1.0/resolve/main/sd_xl_base_1.0.safetensors"},
	"SdxlVae": {"sdxl_vae-fp16-fix.safetensors", 334641162, "235745af8d86bf4a4c1b5b4f529868b37019a10f7c0b2e79ad0abca3a22bc6e1",
		"https://huggingface.co/madebyollin/sdxl-vae-fp16-fix/resolve/main/sdxl_vae.safetensors"},
}

type ImageModel struct {
	ID    string
	Label string
	Files []string
}

var imageModels = []ImageModel{
	{"zimage", "Z-Image Turbo · beste Qualität, kann Schrift", []string{"ZImage", "QwenBase", "FluxVae"}},
	{"klein", "FLUX.2 klein 4B · am schnellsten", []string{"Klein", "QwenBase", "Flux2Vae"}},
	{"sdxl", "SDXL · klassisch, viele Stile", []string{"Sdxl", "SdxlVae"}},
}

func imageIndex(id string) int {
	for i, m := range imageModels {
		if m.ID == id {
			return i
		}
	}
	return 0
}

var imageSizes = []struct {
	Label string
	W, H  int
}{
	{"Quadrat 1024 × 1024", 1024, 1024},
	{"Quadrat 768 × 768", 768, 768},
	{"Hochformat 768 × 1024", 768, 1024},
	{"Querformat 1024 × 768", 1024, 768},
	{"Schnellvorschau 512 × 512", 512, 512},
}

type Component struct {
	ID      string
	Name    string
	Purpose string
	Kind    string // zip, node, model, images, file
	URL     string
	Sha     string
	Size    int64
	Dir     string
	Exe     string
	Model   string
	ImageID string
	Dest    string

	sizeOnce sync.Once
	check    *walk.CheckBox
	sizeLbl  *walk.Label
	stateLbl *walk.Label
}

func (a *App) buildCatalog() {
	p := a.paths
	a.components = []*Component{
		{ID: "ollama", Name: "Ollama", Purpose: "Server für die Sprachmodelle", Kind: "zip",
			URL: "https://github.com/ollama/ollama/releases/download/v0.40.21/ollama-windows-amd64.zip",
			Sha: "fa72024c5efea1161a595d09838e045f2a100feb8ab0c01f4d5b3c9d92c64130", Size: 1742541101, Dir: p.OllamaDir, Exe: "ollama.exe"},
		{ID: "gemma", Name: "Gemma 4 12B", Purpose: "Chat, Aufträge, Übersetzen, Sichtprüfung", Kind: "model", Model: "gemma4:12b", Size: 8_000_000_000},
		{ID: "qwen", Name: "Qwen 3.5 9B", Purpose: "Chat, Planung und Prüfung bei Aufträgen", Kind: "model", Model: "qwen3.5:9b", Size: 6_600_000_000},
		{ID: "sd", Name: "stable-diffusion.cpp", Purpose: "Programm für die Bild-KI (Vulkan)", Kind: "zip",
			URL: "https://github.com/leejet/stable-diffusion.cpp/releases/download/master-872-cc515a0/sd-master-cc515a0-bin-win-vulkan-x64.zip",
			Sha: "b8c6538f8948dfaa1adc25c463fb1617098d1ff307032e38f29648d5891ead8d", Size: 31858417, Dir: p.SDDir, Exe: "sd-cli.exe"},
		{ID: "img-zimage", Name: "Z-Image Turbo", Purpose: "Bildmodell: beste Qualität, kann Schrift", Kind: "images", ImageID: "zimage"},
		{ID: "img-klein", Name: "FLUX.2 klein 4B", Purpose: "Bildmodell: am schnellsten", Kind: "images", ImageID: "klein"},
		{ID: "img-sdxl", Name: "SDXL", Purpose: "Bildmodell: klassisch, viele Stile", Kind: "images", ImageID: "sdxl"},
		{ID: "enc-instruct", Name: "Qwen3 4B Instruct", Purpose: "optionaler zweiter Text-Encoder (im Zahnrad umschaltbar)", Kind: "file",
			URL: imageFiles["Qwen"].URL, Sha: imageFiles["Qwen"].Sha, Size: imageFiles["Qwen"].Size,
			Dest: filepath.Join(p.BildModelle, imageFiles["Qwen"].Name)},
		{ID: "opencode", Name: "OpenCode", Purpose: "Werkzeug für Aufträge", Kind: "zip",
			URL: "https://opencode.ai/update/api/latest/cli/opencode/opencode-windows-x64.zip", Dir: p.OpenCodeDir, Exe: "opencode.exe"},
		{ID: "node", Name: "Node.js", Purpose: "Steuert die Aufträge", Kind: "node", Dir: p.NodeDir, Exe: "node.exe"},
		{ID: "three", Name: "three.js", Purpose: "3D für Webseiten ohne Internet", Kind: "file",
			URL: "https://cdn.jsdelivr.net/npm/three@0.159.0/build/three.min.js",
			Sha: "7b1c5d75b28d9de15042e2b374f83566d8c7146697af8fdeb4558b0fb528a585", Size: 668024,
			Dest: filepath.Join(p.Bibliotheken, "three.min.js")},
	}
}

func (a *App) component(id string) *Component {
	for _, c := range a.components {
		if c.ID == id {
			return c
		}
	}
	return nil
}

// imageFileKeys liefert die Dateien eines Bildmodells passend zum gewählten Text-Encoder.
func (a *App) imageFileKeys(id string) []string {
	keys := append([]string{}, imageModels[imageIndex(id)].Files...)
	if a.settings.ImageFor(id).Encoder == "instruct" {
		for i, key := range keys {
			if key == "QwenBase" {
				keys[i] = "Qwen"
			}
		}
	}
	return keys
}

func (a *App) imageModelReady(id string) bool {
	if findFile(a.paths.SDDir, "sd-cli.exe") == "" {
		return false
	}
	for _, key := range a.imageFileKeys(id) {
		f := imageFiles[key]
		if !fileHasSize(filepath.Join(a.paths.BildModelle, f.Name), f.Size) {
			return false
		}
	}
	return true
}

func (a *App) installed(c *Component) bool {
	switch c.Kind {
	case "zip", "node":
		return exists(filepath.Join(c.Dir, ".installed")) && findFile(c.Dir, c.Exe) != ""
	case "model":
		return a.ollama.ModelInstalled(c.Model)
	case "images":
		for _, key := range imageModels[imageIndex(c.ImageID)].Files {
			f := imageFiles[key]
			if !fileHasSize(filepath.Join(a.paths.BildModelle, f.Name), f.Size) {
				return false
			}
		}
		return true
	case "file":
		return fileHasSize(c.Dest, c.Size)
	}
	return false
}

// missingFiles liefert die noch fehlenden Bilddateien eines Bildmodells.
func (a *App) missingImageFiles(c *Component) []string {
	var keys []string
	for _, key := range imageModels[imageIndex(c.ImageID)].Files {
		f := imageFiles[key]
		if !fileHasSize(filepath.Join(a.paths.BildModelle, f.Name), f.Size) {
			keys = append(keys, key)
		}
	}
	return keys
}

// downloadSize schätzt, was für die gewählten Komponenten noch geladen werden muss.
// Gemeinsame Dateien (der Text-Encoder) zählen nur einmal. unknown meldet fehlende Größenangaben.
func (a *App) downloadSize(selected []*Component) (total int64, unknown bool) {
	seen := map[string]bool{}
	for _, c := range selected {
		if a.installed(c) {
			continue
		}
		switch c.Kind {
		case "images":
			for _, key := range a.missingImageFiles(c) {
				if !seen[key] {
					seen[key] = true
					total += imageFiles[key].Size
				}
			}
		default:
			if c.Size == 0 {
				unknown = true
			}
			total += c.Size
		}
	}
	return
}

// ensureSize ermittelt einmalig die Größe von Downloads ohne feste Größe (OpenCode, Node.js).
func (a *App) ensureSize(ctx context.Context, c *Component) {
	if c.Size > 0 || (c.Kind != "zip" && c.Kind != "node") {
		return
	}
	c.sizeOnce.Do(func() {
		url := c.URL
		if c.Kind == "node" {
			u, sha, err := nodeRelease(ctx)
			if err != nil {
				return
			}
			c.URL, c.Sha, url = u, sha, u
		}
		c.Size = remoteSize(ctx, url)
	})
}

// install richtet eine Komponente ein. step meldet Text und Anteil (0..1).
func (a *App) install(ctx context.Context, c *Component, step func(text string, frac float64)) error {
	report := func(label string) Progress {
		started := time.Now()
		return func(phase string, done, total int64) {
			frac := 0.0
			if total > 0 {
				frac = float64(done) / float64(total)
			}
			switch phase {
			case "lade":
				speed := float64(done) / 1e6 / max(time.Since(started).Seconds(), 0.1)
				if total > 0 {
					step(fmt.Sprintf("Lade %s · %s von %s · %.0f MB/s", label, formatGB(done), formatGB(total), speed), frac)
				} else {
					step(fmt.Sprintf("Lade %s · %s", label, formatGB(done)), 0)
				}
			case "pruefe":
				step(fmt.Sprintf("Prüfe Prüfsumme von %s · %.0f %%", label, frac*100), frac)
			case "entpacke":
				step(fmt.Sprintf("Entpacke %s · %.0f %%", label, frac*100), frac)
			}
		}
	}
	switch c.Kind {
	case "zip", "node":
		if c.Kind == "node" && c.Sha == "" {
			step("Frage die aktuelle Node.js-Version ab …", 0)
			u, sha, err := nodeRelease(ctx)
			if err != nil {
				return fmt.Errorf("Node.js-Version konnte nicht ermittelt werden: %w", err)
			}
			c.URL, c.Sha = u, sha
		}
		archive := filepath.Join(a.paths.Programme, c.ID+".zip")
		if err := downloadFile(ctx, c.URL, archive, c.Size, c.Sha, report(c.Name)); err != nil {
			return err
		}
		if c.Sha == "" {
			sum, err := hashFile(ctx, archive, report(c.Name))
			if err == nil {
				a.setupLog(fmt.Sprintf("%s ist nicht auf eine Version festgelegt. SHA-256 dieses Downloads: %s", c.Name, sum))
			}
		}
		if err := unzip(ctx, archive, c.Dir, report(c.Name)); err != nil {
			return err
		}
		if findFile(c.Dir, c.Exe) == "" {
			return fmt.Errorf("%s fehlt im Archiv von %s", c.Exe, c.Name)
		}
		os.WriteFile(filepath.Join(c.Dir, ".installed"), nil, 0o644)
		os.Remove(archive)
		return nil
	case "model":
		if !a.ollama.Installed() {
			return errors.New("zuerst Ollama einrichten")
		}
		step(fmt.Sprintf("Starte Ollama für %s …", c.Name), 0)
		if err := a.ollama.Ensure(ctx); err != nil {
			return err
		}
		started := time.Now()
		return a.ollama.Pull(ctx, c.Model, func(done, total int64, status string) {
			if total <= 0 {
				step(fmt.Sprintf("%s: %s", c.Name, status), 0)
				return
			}
			speed := float64(done) / 1e6 / max(time.Since(started).Seconds(), 0.1)
			step(fmt.Sprintf("Lade %s · %s von %s · %.0f MB/s", c.Name, formatGB(done), formatGB(total), speed), float64(done)/float64(total))
		})
	case "images":
		keys := a.missingImageFiles(c)
		for i, key := range keys {
			f := imageFiles[key]
			label := fmt.Sprintf("%s (Datei %d von %d)", c.Name, i+1, len(keys))
			if err := downloadFile(ctx, f.URL, filepath.Join(a.paths.BildModelle, f.Name), f.Size, f.Sha, report(label)); err != nil {
				return err
			}
		}
		return nil
	case "file":
		return downloadFile(ctx, c.URL, c.Dest, c.Size, c.Sha, report(c.Name))
	}
	return nil
}
