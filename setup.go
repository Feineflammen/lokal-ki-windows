package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
)

type setupState struct {
	page      *walk.Composite
	gpu       *walk.Label
	gpuCheck  *walk.PushButton
	summary   *walk.Label
	start     *walk.PushButton
	cancelBtn *walk.PushButton
	progress  *walk.ProgressBar
	status    *walk.Label
	log       *walk.TextEdit

	cancel context.CancelFunc
}

func contextBackground() context.Context { return context.Background() }

func (a *App) setupPage() Widget {
	s := &a.setup
	muted := walk.RGB(110, 110, 110)
	var rows []Widget
	for _, c := range a.components {
		c := c
		rows = append(rows,
			CheckBox{AssignTo: &c.check, Text: c.Name, MinSize: Size{Width: 190}, OnCheckedChanged: a.setupRecalc},
			Label{AssignTo: &c.sizeLbl, MinSize: Size{Width: 110}},
			Label{AssignTo: &c.stateLbl, MinSize: Size{Width: 120}},
			Label{Text: c.Purpose, TextColor: muted},
		)
	}
	return Composite{
		AssignTo: &s.page,
		Visible:  false,
		Layout:   VBox{MarginsZero: true},
		Children: []Widget{
			Label{Text: "Einrichtung", Font: Font{Family: "Segoe UI Semibold", PointSize: 15}},
			Label{Text: "Hier lädst du einmalig alles, was Lokal KI ohne Internet braucht. Alles landet in diesem Ordner. Abgebrochene Downloads laufen beim nächsten Mal weiter.",
				TextColor: muted},
			GroupBox{
				Title:  "Grafikkarte",
				Layout: HBox{},
				Children: []Widget{
					Label{AssignTo: &s.gpu},
					HSpacer{},
					PushButton{AssignTo: &s.gpuCheck, Text: "Sprachmodelle auf der Grafikkarte prüfen", OnClicked: a.setupGPUCheck},
				},
			},
			GroupBox{
				Title:    "Komponenten",
				Layout:   Grid{Columns: 4, Spacing: 6},
				Children: rows,
			},
			Composite{
				Layout: HBox{MarginsZero: true},
				Children: []Widget{
					Label{AssignTo: &s.summary},
					HSpacer{},
					PushButton{Text: "Ersteinrichtung …", ToolTipText: "Assistent mit Modellauswahl, Lizenzen und Verknüpfungen", OnClicked: func() { a.showPage("willkommen") }},
					PushButton{Text: "Alles Fehlende auswählen", OnClicked: a.setupSelectMissing},
					PushButton{AssignTo: &s.start, Text: "Ausgewählte herunterladen", MinSize: Size{Height: 36}, OnClicked: a.setupStart},
					PushButton{AssignTo: &s.cancelBtn, Text: "Abbrechen", Enabled: false, OnClicked: func() {
						if s.cancel != nil {
							s.cancel()
						}
					}},
				},
			},
			ProgressBar{AssignTo: &s.progress, MinValue: 0, MaxValue: 1000},
			Label{AssignTo: &s.status, Text: " "},
			TextEdit{AssignTo: &s.log, ReadOnly: true, VScroll: true, Font: Font{Family: "Consolas", PointSize: 9}},
		},
	}
}

func (a *App) setupInit() {
	a.setup.log.SetMaxLength(0x7FFFFFFE)
	a.setup.gpu.SetText(a.gpu.Describe())
	a.setupRefresh()
}

func (a *App) setupLog(text string) {
	line := time.Now().Format("15:04:05") + "  " + text + "\r\n"
	a.mw.Synchronize(func() { appendText(a.setup.log, line) })
}

func (a *App) setupRefresh() {
	if a.setup.cancel != nil {
		return
	}
	var unknown []*Component
	for _, c := range a.components {
		if a.installed(c) {
			c.stateLbl.SetText("eingerichtet")
			c.sizeLbl.SetText("")
			c.check.SetChecked(false)
			continue
		}
		c.stateLbl.SetText("fehlt")
		if c.Kind == "images" {
			size, _ := a.downloadSize([]*Component{c})
			c.sizeLbl.SetText(formatGB(size))
		} else if c.Size > 0 {
			prefix := ""
			if c.Kind == "model" {
				prefix = "ca. "
			}
			c.sizeLbl.SetText(prefix + formatGB(c.Size))
		} else {
			c.sizeLbl.SetText("wird ermittelt …")
			unknown = append(unknown, c)
		}
	}
	a.setupRecalc()
	for _, c := range unknown {
		c := c
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			a.ensureSize(ctx, c)
			a.mw.Synchronize(func() {
				if c.Size > 0 {
					c.sizeLbl.SetText(formatGB(c.Size))
				} else {
					c.sizeLbl.SetText("unbekannt (offline?)")
				}
				a.setupRecalc()
				a.welcomeRecalc()
			})
		}()
	}
}

func (a *App) setupSelected() []*Component {
	var selected []*Component
	for _, c := range a.components {
		if c.check.Checked() && !a.installed(c) {
			selected = append(selected, c)
		}
	}
	return selected
}

func (a *App) setupRecalc() {
	s := &a.setup
	selected := a.setupSelected()
	if len(selected) == 0 {
		s.summary.SetText("Nichts ausgewählt.")
		s.start.SetEnabled(false)
		return
	}
	total, unknown := a.downloadSize(selected)
	text := "Ausgewählt: " + formatGB(total) + " herunterzuladen"
	if unknown {
		text += " (plus Teile mit unbekannter Größe)"
	}
	if free := diskFree(a.paths.Base); free >= 0 {
		text += " · frei auf dem Laufwerk: " + formatGB(free)
	}
	s.summary.SetText(text)
	s.start.SetEnabled(s.cancel == nil)
}

func (a *App) setupSelectMissing() {
	instruct := false
	for _, m := range imageModels {
		if a.imageEnabled(m.ID) && a.settings.ImageFor(m.ID).Encoder == "instruct" {
			instruct = true
		}
	}
	for _, c := range a.components {
		want := !a.installed(c)
		switch {
		case c.Kind == "images" && !a.imageEnabled(c.ImageID):
			want = false // im Zahnrad ausgeschaltet oder Lizenz passt nicht zur Nutzung
		case c.ID == "enc-instruct" && !instruct:
			want = false
		}
		c.check.SetChecked(want)
	}
	a.setupRecalc()
}

// gotoSetup öffnet die Einrichtung mit den fehlenden Teilen bereits angehakt.
func (a *App) gotoSetup(ids ...string) {
	a.showPage("einrichtung")
	if a.setup.cancel != nil {
		return
	}
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
		if id == "gemma" || id == "qwen" {
			want["ollama"] = true
		}
		if strings.HasPrefix(id, "img-") {
			want["sd"] = true
		}
	}
	for _, c := range a.components {
		c.check.SetChecked(want[c.ID] && !a.installed(c))
	}
	a.setupRecalc()
	a.setup.status.SetText("Dafür fehlt noch etwas. Prüfe die Auswahl und klicke auf „Ausgewählte herunterladen“.")
}

func (a *App) setupSetBusy(busy bool) {
	s := &a.setup
	for _, c := range a.components {
		c.check.SetEnabled(!busy)
	}
	s.cancelBtn.SetEnabled(busy)
	s.gpuCheck.SetEnabled(!busy)
	if busy {
		s.start.SetEnabled(false)
	} else {
		a.setupRecalc()
	}
}

func (a *App) setupStart() {
	s := &a.setup
	if s.cancel != nil {
		return
	}
	selected := a.setupSelected()
	if len(selected) == 0 {
		return
	}
	total, _ := a.downloadSize(selected)
	if free := diskFree(a.paths.Base); free >= 0 && free < total+1_000_000_000 {
		s.status.SetText("Zu wenig Speicherplatz: gebraucht " + formatGB(total+1_000_000_000) + ", frei " + formatGB(free) + ".")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	a.setupSetBusy(true)
	go func() {
		var failed []string
		for i, c := range selected {
			if ctx.Err() != nil {
				break
			}
			prefix := fmt.Sprintf("[%d/%d] ", i+1, len(selected))
			a.setupLog(prefix + c.Name + " …")
			err := a.install(ctx, c, func(text string, frac float64) {
				a.mw.Synchronize(func() {
					s.status.SetText(prefix + text)
					s.progress.SetValue(int(frac * 1000))
				})
			})
			if err != nil {
				if ctx.Err() != nil {
					a.setupLog(c.Name + ": abgebrochen (wird beim nächsten Mal fortgesetzt)")
					break
				}
				failed = append(failed, c.Name)
				a.setupLog(c.Name + ": " + err.Error())
				continue
			}
			a.setupLog(c.Name + ": eingerichtet")
		}
		a.mw.Synchronize(func() {
			switch {
			case ctx.Err() != nil:
				s.status.SetText("Abgebrochen. Ein neuer Start setzt die Downloads fort.")
			case len(failed) > 0:
				s.status.SetText("Fertig, aber mit Fehlern bei: " + strings.Join(failed, ", ") + " – Details unten.")
			default:
				s.status.SetText("Fertig. Alles Ausgewählte ist eingerichtet.")
				s.progress.SetValue(1000)
			}
			s.cancel = nil
			a.setupSetBusy(false)
			a.setupRefresh()
			a.imageRefresh()
			a.jobRefresh()
			a.chatRefreshModel()
		})
		a.updateSideStatus()
	}()
}

// setupGPUCheck lädt jedes Sprachmodell kurz und zeigt, wie viel davon auf der Grafikkarte liegt.
func (a *App) setupGPUCheck() {
	s := &a.setup
	if s.cancel != nil {
		return
	}
	if a.claimGPU("pruefung") != "" {
		s.status.SetText("Die Grafikkarte ist gerade belegt (Bild oder Auftrag).")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	a.setupSetBusy(true)
	go func() {
		defer func() {
			a.releaseGPU("pruefung")
			a.mw.Synchronize(func() {
				s.cancel = nil
				a.setupSetBusy(false)
			})
		}()
		if err := a.ollama.Ensure(ctx); err != nil {
			a.setupLog("Grafikkarten-Prüfung: " + err.Error())
			return
		}
		var results []string
		for _, m := range llmModels {
			if !a.ollama.ModelInstalled(m.ID) {
				continue
			}
			a.mw.Synchronize(func() { s.status.SetText("Lade " + m.Label + " zur Prüfung …") })
			settings := a.settings.LLMFor(m.ID)
			settings.NumPredict, settings.Think, settings.KeepAlive = 1, false, 1
			if _, err := a.ollama.Ask(ctx, m.ID, []chatMessage{{Role: "user", Content: "OK"}}, settings); err != nil {
				a.setupLog(m.Label + ": " + err.Error())
				continue
			}
			loaded, _ := a.ollama.Loaded(ctx)
			for _, l := range loaded {
				if (l.Name == m.ID || l.Model == m.ID) && l.Size > 0 {
					share := 100 * l.SizeVRAM / l.Size
					text := fmt.Sprintf("%s: %d %% auf der Grafikkarte", m.Label, share)
					if share < 100 {
						text += ", der Rest im Arbeitsspeicher (langsamer)"
					}
					results = append(results, text)
					a.setupLog(text)
				}
			}
			a.ollama.Unload(ctx, m.ID)
		}
		a.mw.Synchronize(func() {
			if len(results) == 0 {
				s.status.SetText("Keine Sprachmodelle eingerichtet.")
			} else {
				s.status.SetText(strings.Join(results, " · "))
			}
		})
	}()
}
