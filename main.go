package main

import (
	"bytes"
	"crypto/sha1"
	"embed"
	"encoding/hex"
	"fmt"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
	"golang.org/x/sys/windows"
)

//go:embed assets/icon.png
var iconPNG []byte

//go:embed assets/auftrag/*.cjs
var orchestratorFiles embed.FS

type App struct {
	paths        Paths
	settings     *Settings
	gpu          GPUInfo
	ollama       *Ollama
	components   []*Component
	startupNotes []string

	mw          *walk.MainWindow
	nav         map[string]*walk.PushButton
	navPending  []navRef
	pendingShow []showRef
	navNormal   *walk.Font
	navBold     *walk.Font
	pages       map[string]*walk.Composite
	current     string
	sideStatus  *walk.Label

	chat    chatState
	img     imageState
	job     jobState
	setup   setupState
	welcome welcomeState
	cfg     settingsState

	gpuMu   sync.Mutex
	gpuUser string
}

var navOrder = []struct{ ID, Label string }{
	{"chat", "Chat"},
	{"bilder", "Bilder"},
	{"auftraege", "Aufträge"},
	{"einrichtung", "Einrichtung"},
}

func main() {
	exe, err := os.Executable()
	if err != nil {
		walk.MsgBox(nil, "Lokal KI", err.Error(), walk.MsgBoxIconError)
		return
	}
	base := filepath.Dir(exe)
	if offerOwnFolder(base, exe) {
		return
	}

	// Nur eine Instanz pro Ordner, sonst teilen sich zwei Fenster dieselben Dateien und Prozesse.
	sum := sha1.Sum([]byte(strings.ToLower(base)))
	name, _ := windows.UTF16PtrFromString("Local\\LokalKI-" + hex.EncodeToString(sum[:8]))
	mutex, err := windows.CreateMutex(nil, false, name)
	if err == windows.ERROR_ALREADY_EXISTS {
		walk.MsgBox(nil, "Lokal KI", "Lokal KI ist bereits geöffnet.", walk.MsgBoxIconInformation)
		return
	}
	if mutex != 0 {
		defer windows.CloseHandle(mutex)
	}

	a := &App{paths: newPaths(base)}
	a.migrate()
	if err := a.paths.ensure(); err != nil {
		walk.MsgBox(nil, "Lokal KI", "Die Ordner konnten nicht angelegt werden: "+err.Error(), walk.MsgBoxIconError)
		return
	}
	a.extractAssets()
	a.gpu = detectGPU(presentGPUNames())
	a.settings = loadSettings(a.paths.Settings, a.gpu.Small())
	a.ollama = &Ollama{paths: a.paths}
	a.buildCatalog()

	if err := a.buildUI(); err != nil {
		walk.MsgBox(nil, "Lokal KI", "Das Fenster konnte nicht aufgebaut werden: "+err.Error(), walk.MsgBoxIconError)
		return
	}
	a.afterStart()
	a.mw.Run()
	a.shutdown()
}

// migrate übernimmt Modelle und Programme aus der alten Skript-Version (Ordner .lokal-ki).
func (a *App) migrate() {
	a.migrateProjekt()
	old := filepath.Join(a.paths.Base, ".lokal-ki")
	moves := [][2]string{
		{filepath.Join(old, "models"), a.paths.OllamaModels},
		{filepath.Join(old, "bildmodelle"), a.paths.BildModelle},
		{filepath.Join(old, "Ollama"), a.paths.OllamaDir},
		{filepath.Join(old, "OpenCode"), a.paths.OpenCodeDir},
		{filepath.Join(old, "StableDiffusion"), a.paths.SDDir},
		{filepath.Join(a.paths.Base, "Bilder"), a.paths.Bilder},
		{filepath.Join(a.paths.Base, "bibliotheken"), a.paths.Bibliotheken},
	}
	for _, m := range moves {
		if !exists(m[0]) {
			continue
		}
		// Ein leerer Zielordner (z. B. von einem früheren Start) steht dem Umzug nicht im Weg.
		if entries, err := os.ReadDir(m[1]); err == nil && len(entries) == 0 {
			os.Remove(m[1])
		}
		if exists(m[1]) {
			continue
		}
		os.MkdirAll(filepath.Dir(m[1]), 0o755)
		rel, _ := filepath.Rel(a.paths.Base, m[0])
		target, _ := filepath.Rel(a.paths.Base, m[1])
		if err := os.Rename(m[0], m[1]); err != nil {
			a.startupNotes = append(a.startupNotes, fmt.Sprintf("Konnte %s nicht nach %s übernehmen: %v. Läuft noch das alte Lokal-KI-Fenster? Dann schließen und neu starten.", rel, target, err))
		} else {
			a.startupNotes = append(a.startupNotes, fmt.Sprintf("Übernommen: %s nach %s", rel, target))
		}
	}
}

func (a *App) extractAssets() {
	fs.WalkDir(orchestratorFiles, "assets/auftrag", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		data, _ := orchestratorFiles.ReadFile(path)
		writeFileIfChanged(filepath.Join(a.paths.AuftragDir, filepath.Base(path)), data)
		return nil
	})
	writeFileIfChanged(filepath.Join(a.paths.Programme, "Lizenzen.txt"), []byte("\ufeff"+licensesText()))
}

func (a *App) buildUI() error {
	a.nav = map[string]*walk.PushButton{}
	a.pages = map[string]*walk.Composite{}
	navButtons := []Widget{
		Label{Text: "Lokal KI", Font: Font{Family: "Segoe UI Semibold", PointSize: 16}},
		VSpacer{Size: 8},
	}
	for _, item := range navOrder {
		item := item
		var button *walk.PushButton
		navButtons = append(navButtons, PushButton{
			AssignTo:  &button,
			Text:      item.Label,
			MinSize:   Size{Height: 38},
			OnClicked: func() { a.showPage(item.ID) },
		})
		a.navPending = append(a.navPending, navRef{item.ID, &button})
	}
	navButtons = append(navButtons, a.chatSidebar()...)
	navButtons = append(navButtons, Label{AssignTo: &a.sideStatus, Text: "", TextColor: walk.RGB(110, 110, 110)})

	err := MainWindow{
		AssignTo:    &a.mw,
		Title:       "Lokal KI",
		Size:        Size{Width: 1340, Height: 840},
		MinSize:     Size{Width: 1100, Height: 640},
		Font:        Font{Family: "Segoe UI", PointSize: 10},
		Layout:      HBox{MarginsZero: true, SpacingZero: true},
		OnDropFiles: func(files []string) { a.onDropFiles(files) },
		Children: []Widget{
			Composite{
				Layout:   VBox{Margins: Margins{Left: 12, Top: 14, Right: 12, Bottom: 12}, Spacing: 6},
				MinSize:  Size{Width: 230},
				MaxSize:  Size{Width: 230},
				Children: navButtons,
			},
			Composite{
				Layout: VBox{Margins: Margins{Left: 6, Top: 10, Right: 14, Bottom: 10}},
				Children: []Widget{
					a.welcomePage(),
					a.chatPage(),
					a.imagePage(),
					a.jobPage(),
					a.setupPage(),
					a.settingsPage(),
				},
			},
		},
	}.Create()
	if err != nil {
		return err
	}
	for _, ref := range a.navPending {
		a.nav[ref.id] = *ref.button
	}
	a.pages = map[string]*walk.Composite{
		"chat":          a.chat.page,
		"bilder":        a.img.page,
		"auftraege":     a.job.page,
		"einrichtung":   a.setup.page,
		"willkommen":    a.welcome.page,
		"einstellungen": a.cfg.page,
	}
	if img, err := png.Decode(bytes.NewReader(iconPNG)); err == nil {
		if icon, err := walk.NewIconFromImage(img); err == nil {
			a.mw.SetIcon(icon)
		}
	}
	a.navNormal, _ = walk.NewFont("Segoe UI", 10, 0)
	a.navBold, _ = walk.NewFont("Segoe UI", 10, walk.FontBold)
	a.mw.Closing().Attach(a.onClosing)
	return nil
}

type navRef struct {
	id     string
	button **walk.PushButton
}

func (a *App) afterStart() {
	a.chatInit()
	a.imageInit()
	a.jobInit()
	a.setupInit()
	a.welcomeInit()
	switch {
	case a.settings.Welcomed:
		a.showPage("chat")
	case a.ollama.Installed():
		// Bestehende Einrichtung (ältere Version): Assistent nicht mehr nötig.
		a.settings.mu.Lock()
		a.settings.Welcomed = true
		if a.settings.Usage == "" {
			a.settings.Usage = "privat"
		}
		a.settings.mu.Unlock()
		a.settings.Save()
		a.showPage("chat")
	default:
		a.showPage("willkommen")
	}
	if len(a.startupNotes) > 0 {
		for _, note := range a.startupNotes {
			a.setupLog(note)
		}
	}
	a.updateSideStatus()
}

func (a *App) showPage(id string) {
	for name, page := range a.pages {
		page.SetVisible(name == id)
	}
	for _, item := range navOrder {
		if b := a.nav[item.ID]; b != nil && a.navBold != nil {
			if item.ID == id {
				b.SetFont(a.navBold)
			} else {
				b.SetFont(a.navNormal)
			}
		}
	}
	a.current = id
	switch id {
	case "einrichtung":
		a.setupRefresh()
	case "bilder":
		a.imageRefresh()
	case "auftraege":
		a.jobRefresh()
	case "chat":
		a.chatRefreshModel()
	case "willkommen":
		a.welcomeRecalc()
	}
}

// appendText hängt Text an und scrollt ans Ende (walk.AppendText stellt die alte Markierung wieder her).
func appendText(te *walk.TextEdit, text string) {
	end := te.TextLength()
	te.SetTextSelection(end, end)
	te.ReplaceSelectedText(text, false)
	te.ScrollToCaret()
}

func (a *App) updateSideStatus() {
	go func() {
		text := "Ollama: aus"
		if a.ollama.Running() {
			text = "Ollama: läuft"
		}
		a.mw.Synchronize(func() { a.sideStatus.SetText(text) })
	}()
}

// claimGPU sorgt dafür, dass Bilderzeugung und Aufträge nicht gleichzeitig die Grafikkarte belegen.
func (a *App) claimGPU(user string) string {
	a.gpuMu.Lock()
	defer a.gpuMu.Unlock()
	if a.gpuUser != "" && a.gpuUser != user {
		return a.gpuUser
	}
	a.gpuUser = user
	return ""
}

func (a *App) releaseGPU(user string) {
	a.gpuMu.Lock()
	defer a.gpuMu.Unlock()
	if a.gpuUser == user {
		a.gpuUser = ""
	}
}

func (a *App) busyText() string {
	var running []string
	if a.chat.cancel != nil {
		running = append(running, "eine Chat-Antwort")
	}
	if a.img.cancel != nil {
		running = append(running, "eine Bilderzeugung")
	}
	if a.job.cmd != nil {
		running = append(running, "ein Auftrag")
	}
	if a.setup.cancel != nil {
		running = append(running, "ein Download (wird beim nächsten Mal fortgesetzt)")
	}
	return strings.Join(running, ", ")
}

func (a *App) onClosing(canceled *bool, reason walk.CloseReason) {
	if busy := a.busyText(); busy != "" {
		answer := walk.MsgBox(a.mw, "Lokal KI beenden?", "Gerade läuft noch "+busy+".\r\nTrotzdem beenden?", walk.MsgBoxYesNo|walk.MsgBoxIconQuestion)
		if answer != walk.DlgCmdYes {
			*canceled = true
			return
		}
	}
}

func (a *App) shutdown() {
	if a.chat.cancel != nil {
		a.chat.cancel()
	}
	if a.img.cancel != nil {
		a.img.cancel()
	}
	if a.setup.cancel != nil {
		a.setup.cancel()
	}
	a.jobKill()
	a.ollama.Stop()
	a.settings.Save()
}

// migrateProjekt verschiebt den früheren gemeinsamen Ordner Ausgabe\Projekt zum Auftrag,
// zu dem er gehört (dem neuesten Auftrag ohne eigenen Ergebnisordner).
func (a *App) migrateProjekt() {
	if !exists(a.paths.Projekt) {
		return
	}
	if entries, err := os.ReadDir(a.paths.Projekt); err == nil && len(entries) == 0 {
		os.Remove(a.paths.Projekt)
		return
	}
	target := filepath.Join(a.paths.Auftraege, "frueheres-Projekt", "Ergebnis")
	entries, _ := os.ReadDir(a.paths.Auftraege)
	for i := len(entries) - 1; i >= 0; i-- {
		dir := filepath.Join(a.paths.Auftraege, entries[i].Name())
		if entries[i].IsDir() && exists(filepath.Join(dir, "auftrag.json")) {
			if !exists(filepath.Join(dir, "Ergebnis")) {
				target = filepath.Join(dir, "Ergebnis")
			}
			break
		}
	}
	if exists(target) {
		return
	}
	os.MkdirAll(filepath.Dir(target), 0o755)
	rel, _ := filepath.Rel(a.paths.Base, target)
	if err := os.Rename(a.paths.Projekt, target); err != nil {
		a.startupNotes = append(a.startupNotes, fmt.Sprintf("Konnte Ausgabe\\Projekt nicht nach %s verschieben: %v", rel, err))
	} else {
		a.startupNotes = append(a.startupNotes, "Ausgabe\\Projekt liegt jetzt in "+rel)
	}
	if a.settings != nil && a.settings.WorkDir == a.paths.Projekt {
		a.settings.WorkDir = ""
	}
}
