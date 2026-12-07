package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"io"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
)

// lastRun merkt sich die letzte Bildanfrage, damit fehlende Modelle ergänzt statt alles neu gerechnet wird.
type lastRun struct {
	request string
	final   string
	seed    int
	width   int
	height  int
	results map[string]string
}

type imageState struct {
	page      *walk.Composite
	gpuLabel  *walk.Label
	model     *walk.ComboBox
	gear      *walk.PushButton
	size      *walk.ComboBox
	prompt    *walk.TextEdit
	translate *walk.CheckBox
	seed      *walk.NumberEdit
	random    *walk.CheckBox
	start     *walk.PushButton
	stop      *walk.PushButton
	progress  *walk.ProgressBar
	status    *walk.Label
	view      *walk.ImageView
	log       *walk.TextEdit
	show      map[string]*walk.PushButton
	folder    *walk.PushButton
	edit      *walk.PushButton

	cancel  context.CancelFunc
	bitmap  *walk.Bitmap
	shown   string
	results map[string]string
	last    lastRun
	drag    dragSource
}

var resultOrder = []struct{ ID, Label string }{
	{"vergleich", "Vergleich"},
	{"zimage", "Z-Image"},
	{"klein", "FLUX.2 klein"},
	{"sdxl", "SDXL"},
}

func imageChoiceLabels() []string {
	labels := []string{"Alle Modelle (Vergleich)"}
	for _, m := range imageModels {
		labels = append(labels, m.Label)
	}
	return labels
}

func imageChoiceIndex(id string) int {
	if id == "" || id == "alle" {
		return 0
	}
	return imageIndex(id) + 1
}

func sizeLabels() []string {
	labels := make([]string, len(imageSizes))
	for i, s := range imageSizes {
		labels[i] = s.Label
	}
	return labels
}

func (a *App) imagePage() Widget {
	s := &a.img
	s.show = map[string]*walk.PushButton{}
	var showButtons []Widget
	for _, r := range resultOrder {
		r := r
		var button *walk.PushButton
		showButtons = append(showButtons, PushButton{AssignTo: &button, Text: r.Label, Enabled: false,
			OnClicked: func() { a.imageShowResult(r.ID) }})
		a.pendingShow = append(a.pendingShow, showRef{r.ID, &button})
	}
	showButtons = append(showButtons,
		PushButton{AssignTo: &s.folder, Text: "Im Ordner zeigen", Enabled: false, OnClicked: func() { showInFolder(a.img.shown) }},
		PushButton{AssignTo: &s.edit, Text: "Bearbeiten", Enabled: false, ToolTipText: "Dieses Bild im Chat mit FLUX.2 klein verändern", OnClicked: a.imageEditShown},
		HSpacer{},
		Label{Text: "Bild lässt sich mit der Maus herausziehen", TextColor: walk.RGB(110, 110, 110)},
	)
	s.drag = dragSource{path: func() string { return a.img.shown }}
	return Composite{
		AssignTo: &s.page,
		Visible:  false,
		Layout:   VBox{MarginsZero: true},
		Children: []Widget{
			Label{AssignTo: &s.gpuLabel, TextColor: walk.RGB(110, 110, 110)},
			Composite{
				Layout: HBox{MarginsZero: true},
				Children: []Widget{
					Label{Text: "Modell"},
					ComboBox{AssignTo: &s.model, Model: imageChoiceLabels(), CurrentIndex: imageChoiceIndex(a.settings.ImageModel),
						MinSize: Size{Width: 330}, OnCurrentIndexChanged: a.imageModelChanged},
					PushButton{AssignTo: &s.gear, Text: "⚙", Font: Font{Family: "Segoe UI Symbol", PointSize: 12},
						ToolTipText: "Einstellungen für dieses Bildmodell (bei „Alle Modelle“ zuerst ein einzelnes Modell wählen)",
						MinSize:     Size{Width: 40}, MaxSize: Size{Width: 40},
						OnClicked: func() {
							if models := a.imageSelectedModels(); len(models) == 1 {
								a.openSettings("image", models[0].ID, "bilder")
							}
						}},
					HSpacer{Size: 16},
					Label{Text: "Format"},
					ComboBox{AssignTo: &s.size, Model: sizeLabels(), CurrentIndex: a.settings.ImageSize, MinSize: Size{Width: 230},
						OnCurrentIndexChanged: func() { a.settings.ImageSize = s.size.CurrentIndex(); a.settings.Save() }},
					HSpacer{},
				},
			},
			Label{Text: "Beschreibung"},
			TextEdit{AssignTo: &s.prompt, VScroll: true, MinSize: Size{Height: 70}, MaxSize: Size{Height: 100}, Font: Font{Family: "Segoe UI", PointSize: 11}},
			Composite{
				Layout: HBox{MarginsZero: true},
				Children: []Widget{
					CheckBox{AssignTo: &s.translate, Text: "Auf Englisch übersetzen (mit Gemma, dann darfst du Deutsch schreiben)", Checked: a.settings.Translate,
						OnCheckedChanged: func() { a.settings.Translate = s.translate.Checked(); a.settings.Save() }},
					HSpacer{},
					Label{Text: "Seed"},
					NumberEdit{AssignTo: &s.seed, Decimals: 0, MinValue: 0, MaxValue: 2147483647, Enabled: false, MinSize: Size{Width: 130}, MaxSize: Size{Width: 130}},
					CheckBox{AssignTo: &s.random, Text: "Zufällig", Checked: true, OnCheckedChanged: func() { s.seed.SetEnabled(!s.random.Checked()) }},
				},
			},
			Composite{
				Layout: HBox{MarginsZero: true},
				Children: []Widget{
					PushButton{AssignTo: &s.start, Text: "Bild erzeugen", MinSize: Size{Width: 190, Height: 38}, OnClicked: a.imageStart},
					PushButton{AssignTo: &s.stop, Text: "Stopp", Enabled: false, OnClicked: a.imageCancel},
					PushButton{Text: "Bilderordner", OnClicked: func() { openFolder(a.paths.Bilder) }},
					ProgressBar{AssignTo: &s.progress, MinValue: 0, MaxValue: 1000, MinSize: Size{Width: 180}, MaxSize: Size{Width: 260}},
					Label{AssignTo: &s.status, Text: "Bereit"},
					HSpacer{},
				},
			},
			ImageView{AssignTo: &s.view, Mode: ImageViewModeZoom, OnMouseDown: s.drag.down, OnMouseMove: s.drag.move},
			Composite{Layout: HBox{MarginsZero: true}, Children: showButtons},
			TextEdit{AssignTo: &s.log, ReadOnly: true, VScroll: true, MinSize: Size{Height: 60}, MaxSize: Size{Height: 60},
				Font: Font{Family: "Consolas", PointSize: 9}},
		},
	}
}

type showRef struct {
	id     string
	button **walk.PushButton
}

func (a *App) imageSelectedModels() []ImageModel {
	i := a.img.model.CurrentIndex()
	if i <= 0 || i > len(imageModels) {
		// „Alle Modelle“: nur die im Zahnrad eingeschalteten (und von der Lizenz erlaubten).
		var models []ImageModel
		for _, m := range imageModels {
			if a.imageEnabled(m.ID) {
				models = append(models, m)
			}
		}
		return models
	}
	return []ImageModel{imageModels[i-1]}
}

func (a *App) imageInit() {
	for _, ref := range a.pendingShow {
		a.img.show[ref.id] = *ref.button
	}
	a.img.drag.owner = a.mw
	a.img.results = map[string]string{}
	a.img.gpuLabel.SetText("Grafikkarte: " + a.gpu.Describe())
	entries, _ := os.ReadDir(a.paths.Bilder)
	var pngs []string
	for _, e := range entries {
		if strings.HasSuffix(strings.ToLower(e.Name()), ".png") {
			pngs = append(pngs, e.Name())
		}
	}
	sort.Strings(pngs)
	if len(pngs) > 0 {
		a.imageDisplay(filepath.Join(a.paths.Bilder, pngs[len(pngs)-1]))
	}
	a.imageRefresh()
}

func (a *App) imageModelChanged() {
	i := a.img.model.CurrentIndex()
	if i <= 0 {
		a.settings.ImageModel = "alle"
	} else {
		a.settings.ImageModel = imageModels[i-1].ID
	}
	a.settings.Save()
	a.imageRefresh()
}

func (a *App) imageNeededFor(id string) []string {
	model := imageModels[imageIndex(id)]
	needed := []string{"sd", "img-" + model.ID}
	if a.settings.ImageFor(model.ID).Encoder == "instruct" && model.ID != "sdxl" {
		needed = append(needed, "enc-instruct")
	}
	var missing []string
	for _, cid := range needed {
		if c := a.component(cid); c != nil && !a.installed(c) {
			missing = append(missing, cid)
		}
	}
	return missing
}

// imageReadyModels teilt die gewählten Modelle in einsatzbereite und fehlende.
func (a *App) imageReadyModels() (ready []ImageModel, missing []ImageModel) {
	for _, m := range a.imageSelectedModels() {
		if a.imageModelReady(m.ID) {
			ready = append(ready, m)
		} else {
			missing = append(missing, m)
		}
	}
	return
}

func (a *App) imageRefresh() {
	if a.img.cancel != nil {
		return
	}
	a.img.gear.SetEnabled(len(a.imageSelectedModels()) == 1)
	ready, missing := a.imageReadyModels()
	if len(ready) > 0 {
		a.img.start.SetText("Bild erzeugen")
		if len(missing) > 0 {
			var names []string
			for _, m := range missing {
				names = append(names, shortLabel(m))
			}
			a.img.status.SetText("Nicht eingerichtet: " + strings.Join(names, ", ") + " – es rechnen nur die anderen.")
		}
		return
	}
	var comps []*Component
	seen := map[string]bool{}
	for _, m := range missing {
		for _, id := range a.imageNeededFor(m.ID) {
			if !seen[id] {
				seen[id] = true
				comps = append(comps, a.component(id))
			}
		}
	}
	size, _ := a.downloadSize(comps)
	a.img.start.SetText("Einrichten (" + formatGB(size) + ")")
}

// imageDisplay zeigt ein Bild auf der Bilderseite und in der Chat-Vorschau.
func (a *App) imageDisplay(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return
	}
	bitmap, err := walk.NewBitmapFromImageForDPI(img, 96)
	if err != nil {
		return
	}
	a.img.view.SetImage(bitmap)
	if a.img.bitmap != nil {
		a.img.bitmap.Dispose()
	}
	a.img.bitmap = bitmap
	a.img.shown = path
	a.img.folder.SetEnabled(true)
	a.img.edit.SetEnabled(!strings.HasPrefix(filepath.Base(path), "vergleich_"))
}

// imageEditShown öffnet das gerade gezeigte Bild im Chat zum Bearbeiten.
func (a *App) imageEditShown() {
	if a.img.cancel != nil || strings.HasPrefix(filepath.Base(a.img.shown), "vergleich_") {
		return
	}
	a.chatSetEdit(a.img.shown)
}

func (a *App) imageShowResult(id string) {
	if path := a.img.results[id]; path != "" {
		a.imageDisplay(path)
	}
}

// imageUpdateResults schaltet die Umschalter für die vorhandenen Ergebnisse frei.
func (a *App) imageUpdateResults() {
	for _, r := range resultOrder {
		_, ok := a.img.results[r.ID]
		if b := a.img.show[r.ID]; b != nil {
			b.SetEnabled(ok)
		}
	}
}

func (a *App) imageSetBusy(busy bool) {
	s := &a.img
	for _, w := range []walk.Widget{s.model, s.size, s.prompt, s.translate, s.random, s.start} {
		w.SetEnabled(!busy)
	}
	s.seed.SetEnabled(!busy && !s.random.Checked())
	s.stop.SetEnabled(busy)
	a.chat.imageBtn.SetEnabled(!busy && a.chat.cancel == nil)
	a.chat.send.SetEnabled(!busy && a.chat.cancel == nil)
	if busy {
		a.chat.stop.SetEnabled(true)
	} else if a.chat.cancel == nil {
		a.chat.stop.SetEnabled(false)
	}
}

func (a *App) imageCancel() {
	if a.img.cancel != nil {
		a.img.cancel()
	}
}

var englishWords = regexp.MustCompile(`(?i)\b(the|a|an|with|and|of|in|on|is|style|light|lighting|highly|detailed)\b`)

// looksEnglish erkennt englische Beschreibungen, damit sie nicht unnötig übersetzt werden.
func looksEnglish(text string) bool {
	if strings.ContainsAny(text, "äöüÄÖÜß") {
		return false
	}
	return len(englishWords.FindAllString(text, -1)) >= 3
}

// imageRequest beschreibt eine Bildanfrage. mode: "none", "translate" (Übersetzen) oder "write" (Prompt schreiben lassen).
// Bei "edit" ist ref das Ausgangsbild und request die gewünschte Änderung.
type imageRequest struct {
	request string
	mode    string
	ref     string
	raw     bool // ohne Gemma: Text geht unverändert an das Bildmodell
	chat    *Chat
}

func (a *App) imageStart() {
	ready, missing := a.imageReadyModels()
	if len(ready) == 0 {
		var ids []string
		for _, m := range missing {
			ids = append(ids, a.imageNeededFor(m.ID)...)
		}
		a.gotoSetup(ids...)
		return
	}
	text := strings.TrimSpace(strings.Join(strings.Fields(a.img.prompt.Text()), " "))
	if text == "" {
		a.img.status.SetText("Bitte zuerst beschreiben, was auf dem Bild sein soll.")
		a.img.prompt.SetFocus()
		return
	}
	mode := "none"
	if a.img.translate.Checked() && !looksEnglish(text) {
		mode = "translate"
	}
	a.imageBegin(imageRequest{request: text, mode: mode})
}

// imageBegin startet eine Bildanfrage von der Bilderseite oder aus dem Chat.
func (a *App) imageBegin(req imageRequest) bool {
	s := &a.img
	if s.cancel != nil {
		return false
	}
	busy := func(msg string) bool {
		s.status.SetText(msg)
		a.chat.status.SetText(msg)
		return false
	}
	var models []ImageModel
	var width, height, seed int
	reuse := false
	if req.mode == "edit" {
		if !a.imageModelReady("klein") {
			a.gotoSetup(a.imageNeededFor("klein")...)
			return false
		}
		models = []ImageModel{imageModels[imageIndex("klein")]}
		w, h, err := editSize(req.ref)
		if err != nil {
			return busy("Dieses Bild kann ich nicht lesen: " + err.Error())
		}
		width, height = w, h
		seed = rand.Intn(2147483646) + 1
	} else {
		models, _ = a.imageReadyModels()
		if len(models) == 0 {
			a.imageStart()
			return false
		}
		size := imageSizes[max(s.size.CurrentIndex(), 0)]
		width, height = size.W, size.H
		seed = int(s.seed.Value())
		if s.random.Checked() {
			seed = rand.Intn(2147483646) + 1
			// Gleiche Anfrage, aber neue Modelle dazu: Seed und Prompt übernehmen, fertige Bilder wiederverwenden.
			if s.last.request == req.request && s.last.width == width && s.last.height == height {
				for _, m := range models {
					if _, ok := s.last.results[m.ID]; !ok {
						reuse = true
					}
				}
			}
			if reuse {
				seed = s.last.seed
			}
		} else if s.last.request == req.request && s.last.seed == seed && s.last.width == width && s.last.height == height {
			reuse = true
		}
	}
	if user := a.claimGPU("bild"); user != "" {
		return busy("Gerade läuft ein Auftrag. Danach kannst du Bilder erzeugen.")
	}
	if req.mode != "edit" && !reuse {
		s.last = lastRun{request: req.request, seed: seed, width: width, height: height, results: map[string]string{}}
	}
	s.log.SetText("")
	if req.mode != "none" && !(a.ollama.Installed() && a.ollama.ModelInstalled(translateModel)) {
		req.raw = true
		s.log.SetText("Hinweis: Gemma ist nicht eingerichtet, die Beschreibung geht unverändert an das Bildmodell.")
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	a.imageSetBusy(true)
	a.imageSetProgress(0, "Starte …")
	go a.imageRun(ctx, req, models, width, height, seed)
	return true
}

// editSize bestimmt das Format für eine Bearbeitung: Seitenverhältnis der Vorlage,
// höchstens etwa ein Megapixel, Kanten durch 16 teilbar.
func editSize(path string) (int, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return 0, 0, fmt.Errorf("nur PNG und JPG gehen")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return 0, 0, fmt.Errorf("leeres Bild")
	}
	scale := math.Sqrt(1024 * 1024 / float64(cfg.Width*cfg.Height))
	if scale > 1 {
		scale = 1
	}
	w := max(int(float64(cfg.Width)*scale)/16*16, 256)
	h := max(int(float64(cfg.Height)*scale)/16*16, 256)
	return w, h, nil
}

// imageInfoPrompt liest den Prompt aus der Textdatei neben einem Bild.
func imageInfoPrompt(path string) string {
	data, err := os.ReadFile(strings.TrimSuffix(path, filepath.Ext(path)) + ".txt")
	if err != nil {
		return ""
	}
	values := map[string]string{}
	for _, line := range strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n") {
		if key, value, ok := strings.Cut(strings.TrimSpace(line), ": "); ok {
			values[key] = value
		}
	}
	for _, key := range []string{"Prompt", "Anweisung", "Beschreibung"} {
		if v := values[key]; v != "" {
			return v
		}
	}
	return ""
}

func (a *App) imageSetProgress(value int, text string) {
	a.img.progress.SetValue(value)
	a.img.status.SetText(text)
	a.chatLiveProgress(value, text)
}

var stepPattern = regexp.MustCompile(`(\d+)/(\d+) - `)

func splitCRLF(data []byte, atEOF bool) (int, []byte, error) {
	for i, b := range data {
		if b == '\r' || b == '\n' {
			return i + 1, data[:i], nil
		}
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

func shortLabel(m ImageModel) string { return strings.Split(m.Label, " ·")[0] }

func encoderKey(set ImageSettings) string {
	if set.Encoder == "instruct" {
		return "Qwen"
	}
	return "QwenBase"
}

func encoderName(modelID string, set ImageSettings) string {
	switch {
	case modelID == "sdxl":
		return "eingebaut (CLIP)"
	case set.Encoder == "instruct":
		return "Qwen3 4B Instruct"
	default:
		return "Qwen3 4B Basis"
	}
}

var defaultSeconds = map[string]float64{"zimage": 65, "klein": 25, "klein-edit": 45, "sdxl": 50, "prompt": 15}

// estimate schätzt die Dauer eines Schritts aus der letzten Messung (oder aus Erfahrungswerten).
func (a *App) estimate(id string, width, height, steps int) float64 {
	a.settings.mu.Lock()
	d, ok := a.settings.Durations[id]
	a.settings.mu.Unlock()
	if id == "prompt" {
		if ok && d.Seconds > 0 {
			return d.Seconds
		}
		return defaultSeconds[id]
	}
	pixels := float64(width * height)
	if ok && d.Seconds > 0 && d.Pixels > 0 && d.Steps > 0 {
		return d.Seconds * pixels / d.Pixels * float64(steps) / float64(d.Steps)
	}
	def := defaultImageSettings(strings.TrimSuffix(id, "-edit"))
	return defaultSeconds[id] * pixels / (1024 * 1024) * float64(steps) / float64(def.Steps)
}

func (a *App) recordDuration(id string, seconds float64, width, height, steps int) {
	a.settings.mu.Lock()
	if a.settings.Durations == nil {
		a.settings.Durations = map[string]DurationInfo{}
	}
	a.settings.Durations[id] = DurationInfo{Seconds: seconds, Pixels: float64(width * height), Steps: steps}
	a.settings.mu.Unlock()
	a.settings.Save()
}

// tracker fasst alle Schritte zu einem einzigen Fortschrittsbalken zusammen.
type tracker struct {
	mu      sync.Mutex
	total   float64
	done    float64
	current float64
	frac    float64
	report  func(value int, text string)
}

func (t *tracker) begin(weight float64) {
	t.mu.Lock()
	t.done += t.current * t.frac
	t.current, t.frac = weight, 0
	t.mu.Unlock()
}

func (t *tracker) set(frac float64, text string) {
	t.mu.Lock()
	if frac > t.frac {
		t.frac = min(frac, 1)
	}
	progressed := t.done + t.current*t.frac
	remaining := max(t.total-progressed, 0)
	value := int(progressed / max(t.total, 1) * 1000)
	t.mu.Unlock()
	if remaining >= 1 {
		text += " · noch ca. " + formatDuration(time.Duration(remaining)*time.Second) + " min"
	}
	t.report(min(value, 999), text)
}

func (a *App) imageRun(ctx context.Context, req imageRequest, models []ImageModel, width, height, seed int) {
	s := &a.img
	editing := req.mode == "edit"
	started := time.Now()
	stamp := started.Format("2006-01-02_15-04-05")
	var logMu sync.Mutex
	var logLines []string
	addLog := func(line string) {
		logMu.Lock()
		logLines = append(logLines, line)
		if len(logLines) > 8 {
			logLines = logLines[len(logLines)-8:]
		}
		text := strings.Join(logLines, "\r\n")
		logMu.Unlock()
		a.mw.Synchronize(func() { s.log.SetText(text) })
	}

	// Bei gleicher Anfrage wird der schon geschriebene Prompt übernommen.
	reusePrompt := !editing && s.last.final != "" && s.last.request == req.request && len(s.last.results) > 0
	needPrompt := req.mode != "none" && !req.raw && !reusePrompt

	// Gewichte: geschätzte Sekunden je Schritt. Schon vorhandene Bilder kosten nichts.
	t := &tracker{report: func(value int, text string) { a.mw.Synchronize(func() { a.imageSetProgress(value, text) }) }}
	reused := map[string]string{}
	weights := map[string]float64{}
	if needPrompt {
		t.total += a.estimate("prompt", 0, 0, 0)
	}
	for _, m := range models {
		if !editing {
			if path, ok := s.last.results[m.ID]; ok && exists(path) {
				reused[m.ID] = path
				continue
			}
		}
		key := m.ID
		if editing {
			key += "-edit"
		}
		weights[m.ID] = a.estimate(key, width, height, a.settings.ImageFor(m.ID).Steps)
		t.total += weights[m.ID]
	}

	var outputs []string
	var failures []string
	final := ""
	defer func() {
		a.releaseGPU("bild")
		a.mw.Synchronize(func() {
			elapsed := formatDuration(time.Since(started))
			var text, problem string
			switch {
			case ctx.Err() != nil:
				text = "Abgebrochen"
				problem = "Abgebrochen."
			case len(outputs) == 0 && len(failures) > 0:
				text = "Fehlgeschlagen: " + failures[0]
				problem = "Es ist kein Bild entstanden: " + strings.Join(failures, "; ")
			case len(failures) > 0:
				text = fmt.Sprintf("Fertig in %s min, Fehler bei: %s", elapsed, strings.Join(failures, "; "))
				problem = "Fehler bei: " + strings.Join(failures, "; ")
			default:
				text = fmt.Sprintf("Fertig in %s min · Seed %d", elapsed, seed)
			}
			value := s.progress.Value()
			if ctx.Err() == nil && len(outputs) > 0 {
				value = 1000
			}
			a.imageSetProgress(value, text)
			if !editing && s.random.Checked() && len(outputs) > 0 {
				s.seed.SetValue(float64(seed))
			}
			s.cancel = nil
			a.imageSetBusy(false)
			a.imageUpdateResults()
			if req.chat != nil {
				a.chatImageDone(req.chat, req, final, outputs, problem)
			}
		})
		a.updateSideStatus()
	}()

	// 1. Beschreibung vorbereiten: übernehmen, übersetzen, von Gemma als Bild-Prompt
	//    oder (beim Bearbeiten) als englische Änderungsanweisung schreiben lassen.
	final = req.request
	if reusePrompt {
		final = s.last.final
	} else if needPrompt {
		t.begin(a.estimate("prompt", 0, 0, 0))
		label := "Übersetze die Beschreibung …"
		system := "You translate image descriptions into English. Reply with the English translation only: no quotes, no notes, no explanations. If the text is already English, repeat it unchanged."
		user := req.request
		switch req.mode {
		case "write":
			label = "Gemma schreibt den Bild-Prompt …"
			system = "You write prompts for image generation models. From the user's idea (any language) write ONE English prompt of 1 to 3 sentences with concrete visual details: subject, pose and facial expression, setting, lighting, style. Keep every element the user asked for and make defining features explicit (for example a unicorn always has a single spiral horn on its forehead). Reply with the prompt only: no quotes, no lists, no explanations."
		case "edit":
			label = "Gemma formuliert die Änderung …"
			system = "You turn a change request for an existing picture (any language) into ONE short English editing instruction for an image editing model, for example: Put round black glasses on the unicorn's face. Name the subject the change applies to and describe only the change; everything else stays as it is. Reply with the instruction only: no quotes, no explanations."
			user = "Change request: " + req.request
			if p := imageInfoPrompt(req.ref); p != "" {
				user = "The picture shows: " + p + "\n" + user
			}
		}
		stepStart := time.Now()
		stopTick := make(chan struct{})
		go func() {
			ticker := time.NewTicker(300 * time.Millisecond)
			defer ticker.Stop()
			expected := a.estimate("prompt", 0, 0, 0)
			for {
				select {
				case <-stopTick:
					return
				case <-ticker.C:
					t.set(min(time.Since(stepStart).Seconds()/expected, 0.95), label)
				}
			}
		}()
		var err error
		if err = a.ollama.Ensure(ctx); err == nil {
			ts := a.settings.LLMFor(translateModel)
			ts.Think, ts.Temperature, ts.NumPredict, ts.KeepAlive, ts.Seed = false, 0.4, 400, 0, 0
			var out string
			out, err = a.ollama.Ask(ctx, translateModel, []chatMessage{{Role: "system", Content: system}, {Role: "user", Content: user}}, ts)
			if err == nil && strings.TrimSpace(out) != "" {
				final = strings.Trim(strings.TrimSpace(out), "\"„“”")
				addLog("Prompt: " + final)
			}
		}
		close(stopTick)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			addLog("Gemma war nicht erreichbar, nehme die Beschreibung unverändert: " + err.Error())
		} else {
			a.recordDuration("prompt", time.Since(stepStart).Seconds(), 0, 0, 0)
		}
		t.set(1, label)
	}
	if !editing {
		s.last.final = final
	}

	a.ollama.UnloadAll(ctx)
	if len(reused) > 0 {
		a.mw.Synchronize(func() { s.results = copyResults(s.last.results) })
	} else {
		a.mw.Synchronize(func() { s.results = map[string]string{} })
	}
	for _, m := range models {
		if path, ok := reused[m.ID]; ok {
			outputs = append(outputs, path)
			a.mw.Synchronize(func() {
				if req.chat != nil {
					a.chatLiveResult(path)
				}
			})
		}
	}

	// 2. Bilder erzeugen, ein Modell nach dem anderen.
	todo := len(models) - len(reused)
	n := 0
	for _, model := range models {
		if _, ok := reused[model.ID]; ok {
			continue
		}
		if ctx.Err() != nil {
			return
		}
		n++
		set := a.settings.ImageFor(model.ID)
		prompt := final
		if extra := strings.TrimSpace(set.Extra); extra != "" && !editing {
			prompt += ", " + extra
		}
		name := "bild_" + stamp + "_" + model.ID
		if editing {
			name += "_bearbeitet"
		}
		output := filepath.Join(a.paths.Bilder, name+".png")
		prefix := shortLabel(model) + " · "
		if todo > 1 {
			prefix = fmt.Sprintf("Bild %d von %d (%s) · ", n, todo, shortLabel(model))
		}
		t.begin(weights[model.ID])
		modelStarted := time.Now()
		err := a.imageGenerate(ctx, model, set, prompt, req.ref, width, height, seed, output,
			func(frac float64, text string) { t.set(frac, prefix+text) }, addLog)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			failures = append(failures, shortLabel(model)+": "+err.Error())
			addLog(shortLabel(model) + ": " + err.Error())
			continue
		}
		seconds := time.Since(modelStarted).Seconds()
		key := model.ID
		if editing {
			key += "-edit"
		}
		a.recordDuration(key, seconds, width, height, set.Steps)
		var info []string
		if editing {
			info = append(info, "Änderung: "+req.request)
			if final != req.request {
				info = append(info, "Anweisung: "+final)
			}
			info = append(info, "Vorlage: "+filepath.Base(req.ref), "Modell: "+model.Label+" (Bearbeiten)")
		} else {
			info = append(info, "Beschreibung: "+req.request)
			if final != req.request {
				info = append(info, "Prompt: "+final)
			}
			info = append(info, "Modell: "+model.Label)
		}
		info = append(info,
			fmt.Sprintf("Format: %d x %d", width, height),
			fmt.Sprintf("Seed: %d", seed),
			fmt.Sprintf("Schritte: %d · CFG: %s · Sampler: %s", set.Steps, strconv.FormatFloat(set.Cfg, 'f', -1, 64), set.Sampler),
			"Text-Encoder: "+encoderName(model.ID, set),
			"Dauer: "+formatDuration(time.Duration(seconds)*time.Second)+" min",
			"Grafikkarte: "+a.gpu.Describe(),
			"Erzeugt: "+modelStarted.Format("02.01.2006 15:04"),
		)
		os.WriteFile(strings.TrimSuffix(output, ".png")+".txt", []byte("\ufeff"+strings.Join(info, "\r\n")+"\r\n"), 0o644)
		outputs = append(outputs, output)
		id := model.ID
		if !editing {
			s.last.results[id] = output
		}
		a.mw.Synchronize(func() {
			s.results[id] = output
			a.imageDisplay(output)
			a.imageUpdateResults()
			if req.chat != nil {
				a.chatLiveResult(output)
			}
		})
	}

	// 3. Bei mehreren Modellen ein Vergleichsbild in fester Reihenfolge.
	if editing {
		return
	}
	var ordered []string
	for _, m := range imageModels {
		if path, ok := s.last.results[m.ID]; ok && exists(path) {
			ordered = append(ordered, path)
		}
	}
	if len(models) > 1 && len(ordered) > 1 {
		comparison := filepath.Join(a.paths.Bilder, "vergleich_"+stamp+".png")
		if err := combineImages(ordered, comparison); err == nil {
			a.mw.Synchronize(func() {
				s.results["vergleich"] = comparison
				a.imageDisplay(comparison)
			})
		} else {
			addLog("Vergleichsbild fehlgeschlagen: " + err.Error())
		}
	}
}

func copyResults(in map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range in {
		out[k] = v
	}
	return out
}

// combineImages legt die Bilder mit einem schmalen weißen Rand nebeneinander.
func combineImages(files []string, output string) error {
	var images []image.Image
	width, height := 0, 0
	const gap = 16
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			return err
		}
		images = append(images, img)
		width += img.Bounds().Dx() + gap
		height = max(height, img.Bounds().Dy())
	}
	canvas := image.NewRGBA(image.Rect(0, 0, width-gap, height))
	draw.Draw(canvas, canvas.Bounds(), image.White, image.Point{}, draw.Src)
	x := 0
	for _, img := range images {
		r := img.Bounds()
		draw.Draw(canvas, image.Rect(x, 0, x+r.Dx(), r.Dy()), img, r.Min, draw.Src)
		x += r.Dx() + gap
	}
	out, err := os.Create(output)
	if err != nil {
		return err
	}
	defer out.Close()
	return png.Encode(out, canvas)
}

// sdProgress übersetzt die Ausgaben von sd-cli in einen Anteil 0..1 für ein Bild.
// sd-cli zeigt für Laden, Rechnen und Umwandeln jeweils eigene Balken – hier werden sie zu einem.
type sdProgress struct {
	phase int // 0 laden, 1 Beschreibung verstanden, 2 rechnen, 3 umwandeln
	steps int
}

func (p *sdProgress) line(line string) (frac float64, text string, ok bool) {
	lower := strings.ToLower(line)
	if m := stepPattern.FindStringSubmatch(line); m != nil && strings.Contains(line, "|") {
		n, _ := strconv.Atoi(m[1])
		total, _ := strconv.Atoi(m[2])
		if total <= 0 {
			return 0, "", false
		}
		part := float64(n) / float64(total)
		loading := strings.Contains(line, "B/s") // Ladebalken zeigen GB/s oder MB/s, Arbeitsbalken s/it oder it/s
		switch {
		case loading && p.phase < 2:
			return 0.04 * part, "Lade Text-Encoder …", true
		case loading && p.phase == 2:
			return 0.05 + 0.03*part, "Lade Bildmodell …", true
		case !loading && p.phase == 2 && total == p.steps:
			return 0.08 + 0.80*part, fmt.Sprintf("Schritt %d von %d", n, total), true
		case loading && p.phase == 3:
			return 0.88 + 0.01*part, "Wandle in ein Bild um …", true
		case !loading && p.phase == 3:
			return 0.89 + 0.10*part, "Wandle in ein Bild um …", true
		}
		return 0, "", false
	}
	switch {
	case strings.Contains(lower, "get_learned_condition completed"):
		p.phase = 1
		return 0.05, "Beschreibung verstanden …", true
	case strings.Contains(lower, "generating image"):
		p.phase = 2
		return 0.05, "Lade Bildmodell …", true
	case strings.Contains(lower, "sampling completed"):
		return 0.88, "Wandle in ein Bild um …", true
	case strings.Contains(lower, "decoding") && strings.Contains(lower, "latent"):
		p.phase = 3
		return 0.88, "Wandle in ein Bild um …", true
	case strings.Contains(lower, "decode_first_stage completed"), strings.Contains(lower, "save result image"):
		return 0.99, "Speichere …", true
	}
	return 0, "", false
}

// imageGenerate erzeugt ein einzelnes Bild mit sd-cli. progress meldet den Anteil 0..1 für dieses Bild.
func (a *App) imageGenerate(ctx context.Context, model ImageModel, set ImageSettings, prompt, ref string, width, height, seed int, output string,
	progress func(frac float64, text string), addLog func(string)) error {
	sd := findFile(a.paths.SDDir, "sd-cli.exe")
	promptFile := filepath.Join(a.paths.Programme, "bild-beschreibung.txt")
	if err := os.WriteFile(promptFile, []byte(prompt), 0o644); err != nil {
		return err
	}
	file := func(key string) string { return filepath.Join(a.paths.BildModelle, imageFiles[key].Name) }
	small := set.Memory == "sparsam" || (set.Memory != "normal" && a.gpu.Small())
	var args []string
	switch model.ID {
	case "sdxl":
		args = []string{"-m", file("Sdxl"), "--vae", file("SdxlVae")}
		if small {
			args = append(args, "--type", "q8_0")
		}
	case "klein":
		args = []string{"--diffusion-model", file("Klein"), "--llm", file(encoderKey(set)), "--vae", file("Flux2Vae")}
	default:
		args = []string{"--diffusion-model", file("ZImage"), "--llm", file(encoderKey(set)), "--vae", file("FluxVae")}
	}
	if neg := strings.TrimSpace(set.Negative); neg != "" {
		args = append(args, "-n", neg)
	}
	args = append(args,
		"--prompt-file", promptFile,
		"--cfg-scale", strconv.FormatFloat(set.Cfg, 'f', -1, 64),
		"--steps", strconv.Itoa(set.Steps),
		"--sampling-method", set.Sampler,
		"-W", strconv.Itoa(width), "-H", strconv.Itoa(height),
		"-s", strconv.Itoa(seed),
		"-o", output,
		"--offload-to-cpu", "--diffusion-fa", "--vae-tiling")
	if small {
		args = append(args, "--clip-on-cpu")
	}
	if ref != "" {
		args = append(args, "-r", ref)
	}

	cmd := hiddenCommand(sd, args...)
	cmd.Dir = a.paths.Bilder
	logFile, _ := os.Create(filepath.Join(a.paths.Logs, "bild-"+model.ID+".log"))
	if logFile != nil {
		defer logFile.Close()
	}
	stdout, _ := cmd.StdoutPipe()
	stderr, _ := cmd.StderrPipe()
	progress(0, "Lade Modell …")
	if err := cmd.Start(); err != nil {
		return err
	}
	stopWatch := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			killTree(cmd.Process.Pid)
		case <-stopWatch:
		}
	}()
	var mu sync.Mutex
	parser := &sdProgress{steps: set.Steps}
	lastError := ""
	read := func(r io.Reader, wg *sync.WaitGroup) {
		defer wg.Done()
		scanner := bufio.NewScanner(r)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		scanner.Split(splitCRLF)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			mu.Lock()
			if logFile != nil {
				logFile.WriteString(line + "\r\n")
			}
			frac, text, ok := parser.line(line)
			lower := strings.ToLower(line)
			if strings.Contains(line, "[ERROR") || strings.Contains(lower, "error") || strings.Contains(lower, "failed") {
				lastError = line
			}
			mu.Unlock()
			if ok {
				progress(frac, text)
			}
			if !strings.Contains(line, "|") {
				addLog(line)
			}
		}
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go read(stdout, &wg)
	go read(stderr, &wg)
	wg.Wait()
	waitErr := cmd.Wait()
	close(stopWatch)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if waitErr != nil || !exists(output) {
		switch {
		case lastError != "":
			return fmt.Errorf("%s", firstLine(lastError, 160))
		case waitErr != nil:
			return waitErr
		default:
			return fmt.Errorf("es wurde kein Bild gespeichert")
		}
	}
	progress(1, "Fertig")
	return nil
}
