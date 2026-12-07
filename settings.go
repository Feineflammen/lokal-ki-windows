package main

import (
	"encoding/json"
	"os"
	"sync"
)

type LLMModel struct {
	ID     string
	Label  string
	Approx int64 // ungefähre Downloadgröße
}

var llmModels = []LLMModel{
	{ID: "gemma4:12b", Label: "Gemma 4 12B", Approx: 8_000_000_000},
	{ID: "qwen3.5:9b", Label: "Qwen 3.5 9B", Approx: 6_600_000_000},
}

const visionModel = "gemma4:12b"
const translateModel = "gemma4:12b"

func llmLabel(id string) string {
	for _, m := range llmModels {
		if m.ID == id {
			return m.Label
		}
	}
	return id
}

func llmIndex(id string) int {
	for i, m := range llmModels {
		if m.ID == id {
			return i
		}
	}
	return 0
}

type LLMSettings struct {
	SystemPrompt  string  `json:"systemprompt"`
	Temperature   float64 `json:"temperatur"`
	TopP          float64 `json:"top_p"`
	TopK          int     `json:"top_k"`
	RepeatPenalty float64 `json:"wiederholungsstrafe"`
	NumCtx        int     `json:"kontextlaenge"`
	NumPredict    int     `json:"max_antwortlaenge"`
	Seed          int     `json:"seed"`
	Think         bool    `json:"denken"`
	KeepAlive     int     `json:"im_speicher_minuten"`
}

func defaultLLMSettings() LLMSettings {
	return LLMSettings{
		SystemPrompt:  "Du bist ein hilfsbereiter Assistent. Antworte auf Deutsch, klar und auf den Punkt. Wenn du etwas nicht sicher weißt, sag das.",
		Temperature:   0.7,
		TopP:          0.9,
		TopK:          40,
		RepeatPenalty: 1.1,
		NumCtx:        16384,
		NumPredict:    0,
		Seed:          0,
		Think:         false,
		KeepAlive:     10,
	}
}

type ImageSettings struct {
	Steps    int     `json:"schritte"`
	Cfg      float64 `json:"cfg"`
	Sampler  string  `json:"sampler"`
	Extra    string  `json:"zusatz"`
	Negative string  `json:"negativ"`
	Memory   string  `json:"grafikspeicher"` // auto, sparsam, normal
	Encoder  string  `json:"text_encoder"`   // instruct, basis (nur Z-Image und FLUX.2 klein)
	Disabled bool    `json:"aus,omitempty"`  // bei „Alle Modelle“ und in der Einrichtung weglassen
}

var samplers = []string{"euler", "euler_a", "dpm++2m"}
var memoryModes = []string{"auto", "sparsam", "normal"}
var encoderModes = []string{"basis", "instruct"}
var encoderLabels = []string{"Qwen3 4B Basis (Standard, wie beim Training)", "Qwen3 4B Instruct (Alternative)"}
var memoryLabels = []string{"Automatisch (nach Grafikkarte)", "Sparsam (Teile im Arbeitsspeicher)", "Normal"}

func defaultImageSettings(id string) ImageSettings {
	switch id {
	case "klein":
		return ImageSettings{Steps: 4, Cfg: 1.0, Sampler: "euler", Memory: "auto", Encoder: "basis"}
	case "sdxl":
		return ImageSettings{Steps: 25, Cfg: 7.0, Sampler: "euler_a", Negative: "blurry, low quality, deformed, watermark, text", Memory: "auto"}
	default:
		return ImageSettings{Steps: 8, Cfg: 1.0, Sampler: "euler", Memory: "auto", Encoder: "basis"}
	}
}

type DurationInfo struct {
	Seconds float64 `json:"sekunden"`
	Pixels  float64 `json:"pixel"`
	Steps   int     `json:"schritte"`
}

type Settings struct {
	mu         sync.Mutex
	path       string
	LLM        map[string]*LLMSettings   `json:"sprachmodelle"`
	Images     map[string]*ImageSettings `json:"bildmodelle"`
	ChatModel  string                    `json:"chat_modell"`
	ImageModel string                    `json:"bild_modell"`
	ImageSize  int                       `json:"bild_format"`
	Translate  bool                      `json:"bild_uebersetzen"`
	Planner    string                    `json:"auftrag_planung"`
	Worker     string                    `json:"auftrag_umsetzung"`
	Reviewer   string                    `json:"auftrag_pruefung"`
	Minutes    int                       `json:"auftrag_minuten"`
	Visual     bool                      `json:"auftrag_sichtpruefung"`
	WorkDir    string                    `json:"auftrag_arbeitsordner"`
	Version    int                       `json:"version"`
	Usage      string                    `json:"nutzung"`    // privat, geschaeftlich
	Welcomed   bool                      `json:"willkommen"` // Ersteinrichtung gesehen
	Durations  map[string]DurationInfo   `json:"dauer"`
}

func loadSettings(path string, small bool) *Settings {
	s := &Settings{path: path, Translate: true, Visual: true, Minutes: 30, ImageSize: -1}
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, s)
	}
	if s.LLM == nil {
		s.LLM = map[string]*LLMSettings{}
	}
	if s.Images == nil {
		s.Images = map[string]*ImageSettings{}
	}
	for _, m := range llmModels {
		if s.LLM[m.ID] == nil {
			d := defaultLLMSettings()
			s.LLM[m.ID] = &d
		}
	}
	for _, m := range imageModels {
		if s.Images[m.ID] == nil {
			d := defaultImageSettings(m.ID)
			s.Images[m.ID] = &d
		}
	}
	// Version 2: Text-Encoder Basis ist Standard (im Test besser für FLUX.2, gleich für Z-Image).
	if s.Version < 2 {
		for _, id := range []string{"zimage", "klein"} {
			if s.Images[id] != nil {
				s.Images[id].Encoder = "basis"
			}
		}
		s.Version = 2
	}
	// Version 3: „Alle 3“ ist der Standard für Bilder.
	if s.Version < 3 {
		s.ImageModel = "alle"
		s.Version = 3
	}
	// Version 4: Aufträge brauchen mit den lokalen Modellen meist länger als 15 Minuten.
	if s.Version < 4 {
		if s.Minutes == 15 {
			s.Minutes = 30
		}
		s.Version = 4
	}
	if s.ChatModel == "" {
		s.ChatModel = "gemma4:12b"
	}
	if s.ImageModel == "" {
		s.ImageModel = "alle"
	}
	if s.ImageSize < 0 || s.ImageSize >= len(imageSizes) {
		s.ImageSize = 0
		if small {
			s.ImageSize = 1
		}
	}
	if s.Planner == "" {
		s.Planner = "qwen3.5:9b"
	}
	if s.Worker == "" {
		s.Worker = "gemma4:12b"
	}
	if s.Reviewer == "" {
		s.Reviewer = "qwen3.5:9b"
	}
	if s.Minutes <= 0 {
		s.Minutes = 30
	}
	return s
}

func (s *Settings) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *Settings) LLMFor(id string) LLMSettings {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v := s.LLM[id]; v != nil {
		return *v
	}
	return defaultLLMSettings()
}

func (s *Settings) ImageFor(id string) ImageSettings {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v := s.Images[id]; v != nil {
		return *v
	}
	return defaultImageSettings(id)
}
