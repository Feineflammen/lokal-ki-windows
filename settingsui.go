package main

import (
	"strings"

	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
)

type settingsState struct {
	page    *walk.Composite
	title   *walk.Label
	note    *walk.Label
	llmBox  *walk.Composite
	imgBox  *walk.Composite
	use     *walk.CheckBox
	license *walk.Label

	system    *walk.TextEdit
	temp      *walk.NumberEdit
	topP      *walk.NumberEdit
	topK      *walk.NumberEdit
	repeat    *walk.NumberEdit
	ctx       *walk.NumberEdit
	predict   *walk.NumberEdit
	seed      *walk.NumberEdit
	keepAlive *walk.NumberEdit
	think     *walk.CheckBox
	steps     *walk.NumberEdit
	cfgScale  *walk.NumberEdit
	sampler   *walk.ComboBox
	extra     *walk.LineEdit
	negative  *walk.LineEdit
	memory    *walk.ComboBox
	encoder   *walk.ComboBox

	kind     string
	id       string
	returnTo string
}

func hint(text string) Widget {
	return Label{Text: text, TextColor: walk.RGB(110, 110, 110)}
}

func (a *App) settingsPage() Widget {
	s := &a.cfg
	number := func(assign **walk.NumberEdit, decimals int, min, max, step float64) Widget {
		return NumberEdit{AssignTo: assign, Decimals: decimals, MinValue: min, MaxValue: max, Increment: step,
			SpinButtonsVisible: true, MinSize: Size{Width: 140}, MaxSize: Size{Width: 140}}
	}
	return Composite{
		AssignTo: &s.page,
		Visible:  false,
		Layout:   VBox{MarginsZero: true},
		Children: []Widget{
			Label{AssignTo: &s.title, Font: Font{Family: "Segoe UI Semibold", PointSize: 15}},
			Label{AssignTo: &s.note, TextColor: walk.RGB(110, 110, 110)},
			Composite{
				AssignTo: &s.llmBox,
				Layout:   Grid{Columns: 3, MarginsZero: true, Spacing: 8},
				Children: []Widget{
					Label{Text: "Systemprompt", ColumnSpan: 3},
					TextEdit{AssignTo: &s.system, VScroll: true, ColumnSpan: 3, MinSize: Size{Height: 130}, MaxSize: Size{Height: 200}},
					Label{Text: "Temperatur"}, number(&s.temp, 2, 0, 2, 0.05), hint("niedrig = sachlich und gleichbleibend, hoch = kreativer"),
					Label{Text: "Top-P"}, number(&s.topP, 2, 0, 1, 0.05), hint("Auswahl der wahrscheinlichsten Wörter (0,9 ist üblich)"),
					Label{Text: "Top-K"}, number(&s.topK, 0, 0, 200, 1), hint("Anzahl der Wortkandidaten (40 ist üblich)"),
					Label{Text: "Wiederholungsstrafe"}, number(&s.repeat, 2, 0.5, 2, 0.05), hint("über 1 = weniger Wiederholungen"),
					Label{Text: "Kontextlänge (Token)"}, number(&s.ctx, 0, 2048, 131072, 1024), hint("wie viel vom Chat das Modell sieht – mehr braucht mehr Speicher"),
					Label{Text: "Max. Antwortlänge"}, number(&s.predict, 0, 0, 32768, 256), hint("in Token, 0 = unbegrenzt"),
					Label{Text: "Seed"}, number(&s.seed, 0, 0, 2147483647, 1), hint("0 = zufällig, feste Zahl = wiederholbare Antworten"),
					Label{Text: "Im Speicher halten"}, number(&s.keepAlive, 0, 0, 240, 5), hint("Minuten nach der letzten Antwort, dann wird der Grafikspeicher frei"),
					Label{Text: "Denken"}, CheckBox{AssignTo: &s.think, Text: "Denkmodus"}, hint("gründlicher, aber deutlich langsamer"),
				},
			},
			Composite{
				AssignTo: &s.imgBox,
				Visible:  false,
				Layout:   Grid{Columns: 3, MarginsZero: true, Spacing: 8},
				Children: []Widget{
					Label{Text: "Schritte"}, number(&s.steps, 0, 1, 100, 1), hint("mehr = genauer, aber langsamer"),
					Label{Text: "CFG"}, number(&s.cfgScale, 1, 0, 20, 0.5), hint("wie streng die Beschreibung befolgt wird (Z-Image und FLUX: 1)"),
					Label{Text: "Sampler"}, ComboBox{AssignTo: &s.sampler, Model: samplers, MinSize: Size{Width: 140}, MaxSize: Size{Width: 140}}, hint("Rechenverfahren – euler ist ein guter Standard"),
					Label{Text: "Zusatz zur Beschreibung"}, LineEdit{AssignTo: &s.extra, MinSize: Size{Width: 320}}, hint("wird an jede Beschreibung angehängt, z. B. „detailed, soft light“"),
					Label{Text: "Negativ-Beschreibung"}, LineEdit{AssignTo: &s.negative, MinSize: Size{Width: 320}}, hint("was nicht ins Bild soll – wirkt vor allem bei SDXL"),
					Label{Text: "Text-Encoder"}, ComboBox{AssignTo: &s.encoder, Model: encoderLabels, MinSize: Size{Width: 240}},
					hint("übersetzt die Beschreibung für das Bildmodell – Instruct braucht „Qwen3 4B Instruct“ aus der Einrichtung"),
					Label{Text: "Grafikspeicher"}, ComboBox{AssignTo: &s.memory, Model: memoryLabels, MinSize: Size{Width: 240}}, hint("Sparsam = Teile im Arbeitsspeicher (für 6-GB-Karten)"),
					Label{Text: "Verwenden"}, CheckBox{AssignTo: &s.use, Text: "Modell benutzen"}, Label{AssignTo: &s.license, TextColor: walk.RGB(110, 110, 110)},
				},
			},
			Composite{
				Layout: HBox{MarginsZero: true},
				Children: []Widget{
					PushButton{Text: "Speichern", MinSize: Size{Width: 120, Height: 36}, OnClicked: a.settingsSave},
					PushButton{Text: "Standardwerte", OnClicked: a.settingsDefaults},
					PushButton{Text: "Zurück", OnClicked: func() { a.showPage(a.cfg.returnTo) }},
					HSpacer{},
				},
			},
			VSpacer{},
		},
	}
}

func (a *App) openSettings(kind, id, returnTo string) {
	s := &a.cfg
	s.kind, s.id, s.returnTo = kind, id, returnTo
	s.llmBox.SetVisible(kind == "llm")
	s.imgBox.SetVisible(kind == "image")
	if kind == "llm" {
		s.title.SetText("Einstellungen · " + llmLabel(id))
		s.note.SetText("Gilt für den Chat. Aufträge nutzen ihre eigenen Anweisungen.")
		a.settingsFillLLM(a.settings.LLMFor(id))
	} else {
		s.title.SetText("Einstellungen · " + imageModels[imageIndex(id)].Label)
		s.note.SetText("Gilt für alle Bilder mit diesem Modell.")
		a.settingsFillImage(a.settings.ImageFor(id))
	}
	a.showPage("einstellungen")
}

func (a *App) settingsFillLLM(v LLMSettings) {
	s := &a.cfg
	s.system.SetText(crlf(v.SystemPrompt))
	s.temp.SetValue(v.Temperature)
	s.topP.SetValue(v.TopP)
	s.topK.SetValue(float64(v.TopK))
	s.repeat.SetValue(v.RepeatPenalty)
	s.ctx.SetValue(float64(v.NumCtx))
	s.predict.SetValue(float64(v.NumPredict))
	s.seed.SetValue(float64(v.Seed))
	s.keepAlive.SetValue(float64(v.KeepAlive))
	s.think.SetChecked(v.Think)
}

func (a *App) settingsFillImage(v ImageSettings) {
	s := &a.cfg
	s.steps.SetValue(float64(v.Steps))
	s.cfgScale.SetValue(v.Cfg)
	sampler := 0
	for i, name := range samplers {
		if name == v.Sampler {
			sampler = i
		}
	}
	s.sampler.SetCurrentIndex(sampler)
	s.extra.SetText(v.Extra)
	s.negative.SetText(v.Negative)
	memory := 0
	for i, mode := range memoryModes {
		if mode == v.Memory {
			memory = i
		}
	}
	s.memory.SetCurrentIndex(memory)
	encoder := 0
	for i, mode := range encoderModes {
		if mode == v.Encoder {
			encoder = i
		}
	}
	s.encoder.SetCurrentIndex(encoder)
	// SDXL bringt seinen eigenen Text-Encoder mit.
	s.encoder.SetEnabled(s.id != "sdxl")
	f := featureForImage(s.id)
	allowed := a.licenseAllows(f)
	s.use.SetChecked(!v.Disabled && allowed)
	s.use.SetEnabled(allowed)
	text := "bei „Alle Modelle“ mitrechnen und in der Einrichtung anbieten"
	if f != nil {
		text += " · Lizenz: " + f.License
		if !allowed {
			text = "Lizenz " + f.License + " erlaubt nur private Nutzung – unter „Einrichtung“ ist geschäftlich eingestellt"
		}
	}
	s.license.SetText(text)
}

func (a *App) settingsDefaults() {
	if a.cfg.kind == "llm" {
		a.settingsFillLLM(defaultLLMSettings())
	} else {
		a.settingsFillImage(defaultImageSettings(a.cfg.id))
	}
	a.cfg.note.SetText("Standardwerte eingesetzt – mit „Speichern“ übernehmen.")
}

func (a *App) settingsSave() {
	s := &a.cfg
	a.settings.mu.Lock()
	if s.kind == "llm" {
		a.settings.LLM[s.id] = &LLMSettings{
			SystemPrompt:  strings.ReplaceAll(s.system.Text(), "\r\n", "\n"),
			Temperature:   s.temp.Value(),
			TopP:          s.topP.Value(),
			TopK:          int(s.topK.Value()),
			RepeatPenalty: s.repeat.Value(),
			NumCtx:        int(s.ctx.Value()),
			NumPredict:    int(s.predict.Value()),
			Seed:          int(s.seed.Value()),
			KeepAlive:     int(s.keepAlive.Value()),
			Think:         s.think.Checked(),
		}
	} else {
		sampler := samplers[0]
		if i := s.sampler.CurrentIndex(); i >= 0 {
			sampler = samplers[i]
		}
		encoder := encoderModes[0]
		if i := s.encoder.CurrentIndex(); i >= 0 && s.id != "sdxl" {
			encoder = encoderModes[i]
		}
		memory := memoryModes[0]
		if i := s.memory.CurrentIndex(); i >= 0 {
			memory = memoryModes[i]
		}
		old := a.settings.Images[s.id]
		a.settings.Images[s.id] = &ImageSettings{
			Steps:    int(s.steps.Value()),
			Cfg:      s.cfgScale.Value(),
			Sampler:  sampler,
			Extra:    s.extra.Text(),
			Negative: s.negative.Text(),
			Memory:   memory,
			Encoder:  encoder,
			Disabled: !s.use.Checked(),
		}
		if !s.use.Enabled() && old != nil {
			// Von der Lizenz gesperrt: die eigene Wahl bleibt für später erhalten.
			a.settings.Images[s.id].Disabled = old.Disabled
		}
	}
	a.settings.mu.Unlock()
	if err := a.settings.Save(); err != nil {
		s.note.SetText("Speichern fehlgeschlagen: " + err.Error())
		return
	}
	a.showPage(s.returnTo)
}
