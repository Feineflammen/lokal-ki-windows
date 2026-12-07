package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
)

type jobState struct {
	page       *walk.Composite
	planner    *walk.ComboBox
	worker     *walk.ComboBox
	reviewer   *walk.ComboBox
	minutes    *walk.NumberEdit
	visual     *walk.CheckBox
	workDir    *walk.LineEdit
	lastResult string
	testFile   *walk.LineEdit
	task       *walk.TextEdit
	start      *walk.PushButton
	stop       *walk.PushButton
	status     *walk.Label
	log        *walk.TextEdit

	cmd      *exec.Cmd
	dir      string
	lastDir  string
	lastLog  string
	deadline time.Time
	stopAt   time.Time
	done     chan struct{}
}

func (a *App) jobPage() Widget {
	s := &a.job
	combo := func(assign **walk.ComboBox, id string) Widget {
		return ComboBox{AssignTo: assign, Model: llmLabels(), CurrentIndex: llmIndex(id), MinSize: Size{Width: 150}}
	}
	return Composite{
		AssignTo: &s.page,
		Visible:  false,
		Layout:   VBox{MarginsZero: true},
		Children: []Widget{
			Composite{
				Layout: HBox{MarginsZero: true},
				Children: []Widget{
					Label{Text: "Planung"}, combo(&s.planner, a.settings.Planner),
					Label{Text: "Umsetzung"}, combo(&s.worker, a.settings.Worker),
					Label{Text: "Prüfung"}, combo(&s.reviewer, a.settings.Reviewer),
					Label{Text: "Zeitlimit"},
					NumberEdit{AssignTo: &s.minutes, Decimals: 0, MinValue: 1, MaxValue: 120, Value: float64(a.settings.Minutes), SpinButtonsVisible: true,
						MinSize: Size{Width: 70}, MaxSize: Size{Width: 70}},
					Label{Text: "Min."},
					CheckBox{AssignTo: &s.visual, Text: "Sichtprüfung", Checked: a.settings.Visual,
						ToolTipText: "Öffnet neue oder geänderte HTML-Dateien unsichtbar in Edge, macht Bildschirmfotos und lässt Gemma beschreiben, was zu sehen ist."},
					HSpacer{},
				},
			},
			Composite{
				Layout: HBox{MarginsZero: true},
				Children: []Widget{
					Label{Text: "Arbeitsordner", MinSize: Size{Width: 120}},
					LineEdit{AssignTo: &s.workDir, Text: a.jobWorkDirSetting(),
						CueBanner: "leer = jeder Auftrag bekommt einen eigenen Ordner „Ergebnis“ in Ausgabe\\Auftraege"},
					PushButton{Text: "Wählen …", ToolTipText: "Einen vorhandenen Ordner wählen, um daran weiterzuarbeiten", OnClicked: a.jobChooseDir},
					PushButton{Text: "Leeren", ToolTipText: "Wieder für jeden Auftrag einen neuen Ordner anlegen", OnClicked: func() { a.job.workDir.SetText("") }},
					PushButton{Text: "Ergebnis öffnen", OnClicked: func() { openFolder(a.jobResultDir()) }},
				},
			},
			Composite{
				Layout: HBox{MarginsZero: true},
				Children: []Widget{
					Label{Text: "Testdatei (optional)", MinSize: Size{Width: 120}},
					LineEdit{AssignTo: &s.testFile, ReadOnly: true, CueBanner: "JavaScript- oder Python-Datei im Arbeitsordner, die bei Erfolg mit 0 endet"},
					PushButton{Text: "Wählen …", OnClicked: a.jobChooseTest},
					PushButton{Text: "Leeren", OnClicked: func() { a.job.testFile.SetText("") }},
				},
			},
			Label{Text: "Auftrag"},
			TextEdit{AssignTo: &s.task, VScroll: true, MinSize: Size{Height: 90}, MaxSize: Size{Height: 140}, Font: Font{Family: "Segoe UI", PointSize: 11}},
			Composite{
				Layout: HBox{MarginsZero: true},
				Children: []Widget{
					PushButton{AssignTo: &s.start, Text: "Auftrag starten", MinSize: Size{Width: 170, Height: 38}, OnClicked: a.jobStart},
					PushButton{AssignTo: &s.stop, Text: "Stopp", Enabled: false, OnClicked: a.jobRequestStop},
					PushButton{Text: "Auftragsordner", ToolTipText: "Protokoll und Bildschirmfotos des letzten Auftrags",
						OnClicked: func() {
							if a.job.lastDir != "" {
								openFolder(a.job.lastDir)
							} else {
								openFolder(a.paths.Auftraege)
							}
						}},
					PushButton{Text: "OpenCode im Terminal", ToolTipText: "Selbst mit OpenCode im Arbeitsordner arbeiten", OnClicked: a.jobOpenTerminal},
					Label{AssignTo: &s.status, Text: "Bereit"},
					HSpacer{},
				},
			},
			Label{Text: "Protokoll"},
			TextEdit{AssignTo: &s.log, ReadOnly: true, VScroll: true, Font: Font{Family: "Consolas", PointSize: 10}},
		},
	}
}

func (a *App) jobWorkDirSetting() string {
	if a.settings.WorkDir == a.paths.Projekt {
		return ""
	}
	return a.settings.WorkDir
}

// jobResultDir ist der gewählte Arbeitsordner oder das Ergebnis des letzten Auftrags.
func (a *App) jobResultDir() string {
	if dir := strings.TrimSpace(a.job.workDir.Text()); dir != "" {
		return dir
	}
	if a.job.lastResult != "" {
		return a.job.lastResult
	}
	return a.paths.Auftraege
}

func (a *App) jobInit() {
	a.job.log.SetMaxLength(0x7FFFFFFE)
	a.job.task.SetMaxLength(6000)
	// Letzten Auftrag mit Ergebnisordner merken, damit „Ergebnis öffnen“ gleich dorthin führt.
	entries, _ := os.ReadDir(a.paths.Auftraege)
	for i := len(entries) - 1; i >= 0; i-- {
		dir := filepath.Join(a.paths.Auftraege, entries[i].Name())
		if entries[i].IsDir() && exists(filepath.Join(dir, "Ergebnis")) {
			a.job.lastDir, a.job.lastResult = dir, filepath.Join(dir, "Ergebnis")
			break
		}
	}
}

func (a *App) jobRefresh() {
	if a.job.cmd != nil {
		return
	}
	if missing := a.jobMissing(); len(missing) > 0 {
		var names []string
		for _, id := range missing {
			names = append(names, a.component(id).Name)
		}
		a.job.status.SetText("Es fehlt noch: " + strings.Join(names, ", ") + " – „Auftrag starten“ führt zur Einrichtung.")
	} else {
		a.job.status.SetText("Bereit")
	}
}

func (a *App) jobModels() (planner, worker, reviewer string) {
	pick := func(c *walk.ComboBox) string {
		i := c.CurrentIndex()
		if i < 0 || i >= len(llmModels) {
			i = 0
		}
		return llmModels[i].ID
	}
	return pick(a.job.planner), pick(a.job.worker), pick(a.job.reviewer)
}

func (a *App) jobMissing() []string {
	planner, worker, reviewer := a.jobModels()
	needed := []string{"ollama", "opencode", "node", componentForModel(planner), componentForModel(worker), componentForModel(reviewer)}
	if a.job.visual.Checked() {
		needed = append(needed, "gemma")
	}
	seen := map[string]bool{}
	var missing []string
	for _, id := range needed {
		if seen[id] {
			continue
		}
		seen[id] = true
		if c := a.component(id); c != nil && !a.installed(c) {
			missing = append(missing, id)
		}
	}
	return missing
}

func (a *App) jobChooseDir() {
	dlg := walk.FileDialog{Title: "Arbeitsordner wählen", FilePath: a.jobResultDir()}
	if ok, _ := dlg.ShowBrowseFolder(a.mw); ok {
		a.job.workDir.SetText(dlg.FilePath)
	}
}

func (a *App) jobChooseTest() {
	dlg := walk.FileDialog{Title: "Testdatei wählen", InitialDirPath: a.jobResultDir(),
		Filter: "JavaScript oder Python (*.js;*.cjs;*.mjs;*.py)|*.js;*.cjs;*.mjs;*.py"}
	if ok, _ := dlg.ShowOpen(a.mw); ok {
		a.job.testFile.SetText(dlg.FilePath)
	}
}

// opencodeConfig erzeugt die Konfiguration für den Arbeitsordner: nur Ollama, enge Rechte.
func opencodeConfig(worker string) []byte {
	type rule struct {
		Action   string `json:"action"`
		Resource string `json:"resource"`
		Effect   string `json:"effect"`
	}
	readRules := []rule{
		{"*", "*", "deny"},
		{"read", "*", "allow"}, {"glob", "*", "allow"}, {"grep", "*", "allow"},
		{"read", "*.env*", "deny"},
	}
	writeRules := append(append([]rule{}, readRules...),
		rule{"edit", "*", "allow"},
		rule{"edit", "*.env*", "deny"},
		rule{"edit", "*.opencode/*", "deny"},
		rule{"edit", "*opencode.json*", "deny"},
		rule{"edit", "*.git/*", "deny"},
		rule{"edit", "*AGENTS.md", "deny"},
		rule{"edit", "*CLAUDE.md", "deny"},
		rule{"edit", "*bibliotheken/three.min.js", "deny"},
	)
	models := map[string]any{}
	for _, m := range llmModels {
		models[m.ID] = map[string]any{"name": m.Label, "limit": map[string]int{"context": 16384, "output": 4096}}
	}
	config := map[string]any{
		"$schema": "https://opencode.ai/config.json",
		"providers": map[string]any{
			"ollama": map[string]any{
				"settings": map[string]string{"baseURL": "http://" + ollamaHost + "/v1"},
				"models":   models,
			},
		},
		"policies": []rule{{"provider.use", "*", "deny"}, {"provider.use", "ollama", "allow"}},
		"model":    "ollama/" + worker,
		"agents": map[string]any{
			"lokal-lesen": map[string]any{
				"description": "Plant oder prüft einen lokalen Auftrag ohne Dateiänderungen.",
				"mode":        "primary", "steps": 5, "permissions": readRules,
			},
			"lokal-schreiben": map[string]any{
				"description": "Bearbeitet einen lokalen Auftrag im Arbeitsordner.",
				"mode":        "primary", "steps": 8, "permissions": writeRules,
			},
		},
	}
	data, _ := json.MarshalIndent(config, "", "  ")
	return data
}

// jobPrepareWorkDir legt Konfiguration und three.js in den Arbeitsordner.
func (a *App) jobPrepareWorkDir(dir, worker string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	configPath := filepath.Join(dir, "opencode.json")
	if data, err := os.ReadFile(configPath); err == nil && !strings.Contains(string(data), "lokal-schreiben") {
		return errors.New("der Arbeitsordner hat eine eigene opencode.json – bitte einen anderen Ordner wählen")
	}
	if err := writeFileIfChanged(configPath, opencodeConfig(worker)); err != nil {
		return err
	}
	three := filepath.Join(a.paths.Bibliotheken, "three.min.js")
	if data, err := os.ReadFile(three); err == nil {
		writeFileIfChanged(filepath.Join(dir, "bibliotheken", "three.min.js"), data)
	}
	return nil
}

func (a *App) jobSetBusy(busy bool) {
	s := &a.job
	for _, w := range []walk.Widget{s.planner, s.worker, s.reviewer, s.minutes, s.visual, s.workDir, s.task, s.start} {
		w.SetEnabled(!busy)
	}
	s.stop.SetEnabled(busy)
}

func (a *App) jobStart() {
	s := &a.job
	if s.cmd != nil {
		return
	}
	task := strings.TrimSpace(s.task.Text())
	if task == "" {
		s.status.SetText("Bitte zuerst einen Auftrag eingeben.")
		s.task.SetFocus()
		return
	}
	if missing := a.jobMissing(); len(missing) > 0 {
		a.gotoSetup(missing...)
		return
	}
	if user := a.claimGPU("auftrag"); user != "" {
		s.status.SetText("Gerade wird ein Bild erzeugt. Danach kannst du den Auftrag starten.")
		return
	}
	planner, worker, reviewer := a.jobModels()
	workDir := strings.TrimSpace(s.workDir.Text())
	a.settings.Planner, a.settings.Worker, a.settings.Reviewer = planner, worker, reviewer
	a.settings.Minutes, a.settings.Visual = int(s.minutes.Value()), s.visual.Checked()
	a.settings.WorkDir = workDir
	a.settings.Save()

	fail := func(err error) {
		a.releaseGPU("auftrag")
		s.status.SetText("Start fehlgeschlagen: " + err.Error())
	}
	now := time.Now()
	s.dir = filepath.Join(a.paths.Auftraege, now.Format("2006-01-02_15-04-05"))
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		fail(err)
		return
	}
	if workDir == "" {
		workDir = filepath.Join(s.dir, "Ergebnis")
	}
	if err := a.jobPrepareWorkDir(workDir, worker); err != nil {
		fail(err)
		return
	}
	s.lastDir = s.dir
	s.lastResult = workDir
	s.deadline = now.Add(time.Duration(s.minutes.Value()) * time.Minute)
	job := map[string]any{
		"task": task, "planner": planner, "worker": worker, "reviewer": reviewer,
		"testFile": s.testFile.Text(), "visual": s.visual.Checked(), "visionModel": visionModel,
		"deadline": s.deadline.UnixMilli(),
	}
	data, _ := json.MarshalIndent(job, "", "  ")
	jobFile := filepath.Join(s.dir, "auftrag.json")
	if err := os.WriteFile(jobFile, data, 0o644); err != nil {
		fail(err)
		return
	}
	s.stopAt = time.Time{}
	s.lastLog = ""
	s.log.SetText("")
	a.jobSetBusy(true)
	s.status.SetText("Starte Ollama …")
	s.cmd = &exec.Cmd{} // Platzhalter, damit kein zweiter Start möglich ist
	go func() {
		if err := a.ollama.Ensure(contextBackground()); err != nil {
			a.mw.Synchronize(func() {
				s.cmd = nil
				a.jobSetBusy(false)
				fail(err)
			})
			return
		}
		a.updateSideStatus()
		cmd := hiddenCommand(findFile(a.paths.NodeDir, "node.exe"),
			filepath.Join(a.paths.AuftragDir, "Lokal-KI-Auftrag.cjs"), jobFile,
			findFile(a.paths.OpenCodeDir, "opencode.exe"), workDir)
		cmd.Dir = workDir
		cmd.Env = append(append(os.Environ(), "OLLAMA_HOST="+ollamaHost), a.paths.opencodeEnv()...)
		stdout, _ := os.Create(filepath.Join(s.dir, "ausgabe.txt"))
		stderr, _ := os.Create(filepath.Join(s.dir, "fehler.txt"))
		cmd.Stdout, cmd.Stderr = stdout, stderr
		if err := cmd.Start(); err != nil {
			stdout.Close()
			stderr.Close()
			a.mw.Synchronize(func() {
				s.cmd = nil
				a.jobSetBusy(false)
				fail(err)
			})
			return
		}
		done := make(chan struct{})
		a.mw.Synchronize(func() {
			s.cmd = cmd
			s.done = done
			s.status.SetText("Auftrag läuft …")
		})
		go a.jobWatch(cmd, done)
		cmd.Wait()
		stdout.Close()
		stderr.Close()
		close(done)
	}()
}

// jobWatch aktualisiert Protokoll und Restzeit und erzwingt Stopp und Zeitlimit.
func (a *App) jobWatch(cmd *exec.Cmd, done chan struct{}) {
	s := &a.job
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	forced := false
	for {
		select {
		case <-done:
			a.mw.Synchronize(func() { a.jobPoll(); a.jobFinished(cmd) })
			return
		case <-ticker.C:
			a.mw.Synchronize(a.jobPoll)
			now := time.Now()
			if !forced && ((!s.stopAt.IsZero() && now.Sub(s.stopAt) > 6*time.Second) || now.After(s.deadline.Add(10*time.Second))) {
				forced = true
				killTree(cmd.Process.Pid)
			}
		}
	}
}

func (a *App) jobPoll() {
	s := &a.job
	if s.dir == "" {
		return
	}
	logText, _ := os.ReadFile(filepath.Join(s.dir, "auftragslog.txt"))
	errText, _ := os.ReadFile(filepath.Join(s.dir, "fehler.txt"))
	text := string(logText) + string(errText)
	if text != s.lastLog {
		if s.lastLog != "" && strings.HasPrefix(text, s.lastLog) {
			appendText(s.log, crlf(text[len(s.lastLog):]))
		} else {
			s.log.SetText(crlf(text))
			s.log.SetTextSelection(s.log.TextLength(), s.log.TextLength())
			s.log.ScrollToCaret()
		}
		s.lastLog = text
	}
	if s.cmd != nil && s.stopAt.IsZero() {
		remaining := time.Until(s.deadline)
		if remaining < 0 {
			remaining = 0
		}
		s.status.SetText("Auftrag läuft · noch " + formatDuration(remaining) + " min")
	}
}

func (a *App) jobRequestStop() {
	s := &a.job
	if s.cmd == nil || s.dir == "" || !s.stopAt.IsZero() {
		return
	}
	s.stopAt = time.Now()
	os.WriteFile(filepath.Join(s.dir, "stop"), []byte("Stopp angefordert"), 0o644)
	s.stop.SetEnabled(false)
	s.status.SetText("Stopp angefordert – Auftrag wird beendet …")
}

func (a *App) jobFinished(cmd *exec.Cmd) {
	s := &a.job
	code := -1
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	switch {
	case !s.stopAt.IsZero():
		s.status.SetText("Auftrag gestoppt")
	case code == 0:
		s.status.SetText("Auftrag abgeschlossen")
	case code == 2:
		s.status.SetText("Manuelle Prüfung nötig – siehe letzter Prüfbericht")
	case code == 124:
		s.status.SetText("Zeitlimit erreicht · Auftrag beendet")
	case code == 130:
		s.status.SetText("Auftrag gestoppt")
	default:
		s.status.SetText(fmt.Sprintf("Auftrag fehlgeschlagen (Code %d) – siehe Protokoll", code))
	}
	s.cmd = nil
	s.done = nil
	a.releaseGPU("auftrag")
	a.jobSetBusy(false)
}

func (a *App) jobKill() {
	if cmd := a.job.cmd; cmd != nil && cmd.Process != nil {
		killTree(cmd.Process.Pid)
	}
}

func (a *App) jobOpenTerminal() {
	s := &a.job
	if missing := a.jobMissing(); len(missing) > 0 {
		a.gotoSetup(missing...)
		return
	}
	_, worker, _ := a.jobModels()
	workDir := strings.TrimSpace(s.workDir.Text())
	if workDir == "" {
		workDir = s.lastResult
	}
	if workDir == "" {
		workDir = filepath.Join(a.paths.Auftraege, time.Now().Format("2006-01-02_15-04-05")+"_terminal", "Ergebnis")
		s.lastResult = workDir
	}
	if err := a.jobPrepareWorkDir(workDir, worker); err != nil {
		s.status.SetText(err.Error())
		return
	}
	s.status.SetText("Starte Ollama …")
	go func() {
		err := a.ollama.Ensure(contextBackground())
		a.mw.Synchronize(func() {
			if err != nil {
				s.status.SetText(err.Error())
				return
			}
			// "start" braucht den Fenstertitel in Anführungszeichen, deshalb die Befehlszeile von Hand.
			cmd := exec.Command("cmd.exe")
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true,
				CmdLine: `cmd.exe /c start "OpenCode" "` + findFile(a.paths.OpenCodeDir, "opencode.exe") + `" --standalone`}
			cmd.Dir = workDir
			cmd.Env = append(append(os.Environ(), "OLLAMA_HOST="+ollamaHost), a.paths.opencodeEnv()...)
			if err := cmd.Start(); err != nil {
				s.status.SetText(err.Error())
				return
			}
			s.status.SetText("OpenCode läuft im Terminal mit " + llmLabel(worker) + ". Lokal KI dabei offen lassen.")
			a.updateSideStatus()
		})
	}()
}
