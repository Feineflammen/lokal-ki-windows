package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

// Ersteinrichtung: ersetzt einen Installer. Beim ersten Start wählt man Nutzung und Modelle,
// bestätigt die Lizenzen und legt auf Wunsch Verknüpfungen an. Danach lädt die Einrichtung alles.

type welcomeState struct {
	page     *walk.Composite
	folder   *walk.Label
	gpu      *walk.Label
	private  *walk.RadioButton
	business *walk.RadioButton
	usage    *walk.Label
	accept   *walk.CheckBox
	desktop  *walk.CheckBox
	startMnu *walk.CheckBox
	summary  *walk.Label
	start    *walk.PushButton
	writable bool
}

func (a *App) welcomePage() Widget {
	s := &a.welcome
	muted := walk.RGB(110, 110, 110)
	var rows []Widget
	for _, f := range features {
		f := f
		rows = append(rows,
			CheckBox{AssignTo: &f.check, Text: f.Name, Checked: true, MinSize: Size{Width: 170}, OnCheckedChanged: a.welcomeRecalc},
			Label{AssignTo: &f.size, MinSize: Size{Width: 80}},
			Label{Text: f.License, MinSize: Size{Width: 200}},
			PushButton{Text: "Lizenz", ToolTipText: f.URL, OnClicked: func() { openURL(f.URL) }},
			Label{AssignTo: &f.note, Text: f.Purpose, TextColor: muted},
		)
	}
	return Composite{
		AssignTo: &s.page,
		Visible:  false,
		Layout:   VBox{MarginsZero: true, Spacing: 8},
		Children: []Widget{
			Label{Text: "Willkommen bei Lokal KI", Font: Font{Family: "Segoe UI Semibold", PointSize: 16}},
			Label{Text: "Lokal KI läuft komplett auf diesem Rechner – auch ohne Internet. Einmalig werden jetzt Programme und KI-Modelle heruntergeladen.", TextColor: muted},
			Label{Text: "Alles landet in diesem Ordner. Zum Entfernen genügt es, den Ordner zu löschen.", TextColor: muted},
			GroupBox{
				Title:  "Dieser Rechner",
				Layout: Grid{Columns: 2, Spacing: 6},
				Children: []Widget{
					Label{Text: "Ordner"}, Label{AssignTo: &s.folder},
					Label{Text: "Grafikkarte"}, Label{AssignTo: &s.gpu},
				},
			},
			GroupBox{
				Title:  "Nutzung",
				Layout: VBox{Spacing: 4},
				Children: []Widget{
					Composite{
						Layout: HBox{MarginsZero: true},
						Children: []Widget{
							RadioButton{AssignTo: &s.private, Text: "Privat", OnClicked: a.welcomeRecalc},
							RadioButton{AssignTo: &s.business, Text: "Geschäftlich / beruflich", OnClicked: a.welcomeRecalc},
							HSpacer{},
						},
					},
					Label{AssignTo: &s.usage, TextColor: muted},
				},
			},
			GroupBox{
				Title:    "Was soll eingerichtet werden?",
				Layout:   Grid{Columns: 5, Spacing: 6},
				Children: rows,
			},
			Composite{
				Layout: HBox{MarginsZero: true},
				Children: []Widget{
					CheckBox{AssignTo: &s.accept, Text: "Ich habe die Lizenzen der ausgewählten Teile zur Kenntnis genommen und halte mich daran.", OnCheckedChanged: a.welcomeRecalc},
					PushButton{Text: "Übersicht aller Lizenzen", OnClicked: func() { openFile(filepath.Join(a.paths.Programme, "Lizenzen.txt")) }},
					HSpacer{},
				},
			},
			Composite{
				Layout: HBox{MarginsZero: true},
				Children: []Widget{
					CheckBox{AssignTo: &s.desktop, Text: "Verknüpfung auf dem Desktop", Checked: true},
					CheckBox{AssignTo: &s.startMnu, Text: "Verknüpfung im Startmenü", Checked: true},
					HSpacer{},
				},
			},
			Composite{
				Layout: HBox{MarginsZero: true},
				Children: []Widget{
					PushButton{AssignTo: &s.start, Text: "Einrichten", MinSize: Size{Width: 200, Height: 38}, OnClicked: a.welcomeStart},
					PushButton{Text: "Später", ToolTipText: "Ohne Download weiter – alles lässt sich unter „Einrichtung“ nachholen", OnClicked: a.welcomeSkip},
					Label{AssignTo: &s.summary},
					HSpacer{},
				},
			},
			VSpacer{},
		},
	}
}

func (a *App) welcomeInit() {
	s := &a.welcome
	s.writable = folderWritable(a.paths.Base)
	folder := a.paths.Base
	if !s.writable {
		folder += "  –  hier darf Lokal KI nicht schreiben! Bitte die exe in einen eigenen Ordner legen, z. B. Desktop\\Lokal KI."
	}
	s.folder.SetText(folder)
	s.gpu.SetText(a.gpu.Describe())
	if a.settings.Usage == "geschaeftlich" {
		s.business.SetChecked(true)
	} else {
		s.private.SetChecked(true)
	}
	for _, f := range features {
		if f.Image != "" {
			f.check.SetChecked(!a.settings.ImageFor(f.Image).Disabled)
		}
	}
	a.welcomeRecalc()
}

// welcomeComponents sammelt die Komponenten der angehakten Bausteine (ohne Doppelte).
func (a *App) welcomeComponents() []*Component {
	seen := map[string]bool{}
	var list []*Component
	for _, f := range features {
		if f.check == nil || !f.check.Checked() || !f.check.Enabled() {
			continue
		}
		for _, id := range f.Components {
			if c := a.component(id); c != nil && !seen[id] {
				seen[id] = true
				list = append(list, c)
			}
		}
	}
	return list
}

func (a *App) welcomeRecalc() {
	s := &a.welcome
	if s.page == nil || s.summary == nil {
		return
	}
	business := s.business.Checked()
	allCommercial := true
	for _, f := range features {
		ok := f.Commercial || !business
		if !f.Commercial {
			allCommercial = false
		}
		f.check.SetEnabled(ok)
		if !ok {
			f.check.SetChecked(false)
			f.note.SetText("nur für private Nutzung erlaubt")
		} else {
			f.note.SetText(f.Purpose)
		}
		size, _ := a.downloadSize(a.componentsOf(f))
		switch {
		case a.featureInstalled(f):
			f.size.SetText("vorhanden")
		case size > 0:
			f.size.SetText(formatGB(size))
		default:
			f.size.SetText("…")
		}
	}
	if allCommercial {
		s.usage.SetText("Alle angebotenen Teile dürfen privat und geschäftlich genutzt werden. SDXL verbietet bestimmte Verwendungen (siehe Lizenz).")
	} else if business {
		s.usage.SetText("Teile, deren Lizenz nur private Nutzung erlaubt, werden nicht geladen. Umstellbar später im Zahnrad des Modells.")
	} else {
		s.usage.SetText("Bei privater Nutzung stehen alle Teile zur Verfügung.")
	}
	selected := a.welcomeComponents()
	total, unknown := a.downloadSize(selected)
	text := "Download: " + formatGB(total)
	if unknown {
		text += " und etwas mehr"
	}
	free := diskFree(a.paths.Base)
	if free >= 0 {
		text += " · frei: " + formatGB(free)
	}
	enough := free < 0 || free >= total+1_000_000_000
	if !enough {
		text += " – zu wenig Platz!"
	}
	if !s.accept.Checked() {
		text += " · bitte die Lizenzen bestätigen"
	}
	s.summary.SetText(text)
	s.start.SetEnabled(s.writable && enough && s.accept.Checked() && a.setup.cancel == nil)
	if total > 0 {
		s.start.SetText("Einrichten (" + formatGB(total) + ")")
	} else {
		s.start.SetText("Fertig")
	}
}

func (a *App) componentsOf(f *feature) []*Component {
	var list []*Component
	for _, id := range f.Components {
		if c := a.component(id); c != nil {
			list = append(list, c)
		}
	}
	return list
}

func (a *App) featureInstalled(f *feature) bool {
	for _, c := range a.componentsOf(f) {
		if !a.installed(c) {
			return false
		}
	}
	return true
}

func (a *App) welcomeSave() {
	s := &a.welcome
	a.settings.mu.Lock()
	a.settings.Usage = "privat"
	if s.business.Checked() {
		a.settings.Usage = "geschaeftlich"
	}
	a.settings.Welcomed = true
	// Abgewählte Bildmodelle bleiben im Zahnrad ausgeschaltet (dort wieder einschaltbar).
	for _, f := range features {
		if f.Image != "" && f.check.Enabled() {
			if set := a.settings.Images[f.Image]; set != nil {
				set.Disabled = !f.check.Checked()
			}
		}
	}
	a.settings.mu.Unlock()
	a.settings.Save()
}

func (a *App) welcomeStart() {
	s := &a.welcome
	a.welcomeSave()
	var notes []string
	if s.desktop.Checked() {
		if err := a.createShortcut(windows.FOLDERID_Desktop); err != nil {
			notes = append(notes, "Desktop-Verknüpfung: "+err.Error())
		}
	}
	if s.startMnu.Checked() {
		if err := a.createShortcut(windows.FOLDERID_Programs); err != nil {
			notes = append(notes, "Startmenü-Verknüpfung: "+err.Error())
		}
	}
	for _, n := range notes {
		a.setupLog(n)
	}
	a.imageRefresh()
	var ids []string
	for _, c := range a.welcomeComponents() {
		if !a.installed(c) {
			ids = append(ids, c.ID)
		}
	}
	if len(ids) == 0 {
		a.showPage("chat")
		return
	}
	a.gotoSetup(ids...)
	a.setupStart()
	a.setup.status.SetText("Lädt herunter … Das dauert je nach Leitung eine Weile. Danach links auf „Chat“ klicken.")
}

func (a *App) welcomeSkip() {
	a.settings.mu.Lock()
	a.settings.Welcomed = true
	a.settings.mu.Unlock()
	a.settings.Save()
	a.showPage("chat")
}

// createShortcut legt eine Verknüpfung zur exe im angegebenen Windows-Ordner an.
func (a *App) createShortcut(folder *windows.KNOWNFOLDERID) error {
	dir, err := windows.KnownFolderPath(folder, 0)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	script := `$s=(New-Object -ComObject WScript.Shell).CreateShortcut($env:LK_LINK);` +
		`$s.TargetPath=$env:LK_TARGET;$s.WorkingDirectory=$env:LK_DIR;$s.IconLocation=$env:LK_TARGET+',0';` +
		`$s.Description='Lokal KI – KI ohne Internet';$s.Save()`
	cmd := hiddenCommand("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	cmd.Env = append(os.Environ(),
		"LK_LINK="+filepath.Join(dir, "Lokal KI.lnk"),
		"LK_TARGET="+exe,
		"LK_DIR="+filepath.Dir(exe))
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%v %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func folderWritable(dir string) bool {
	test := filepath.Join(dir, ".schreibtest")
	if err := os.WriteFile(test, []byte("ok"), 0o644); err != nil {
		return false
	}
	os.Remove(test)
	return true
}

// offerOwnFolder: Liegt die exe in einem Ordner mit fremden Dateien (z. B. Downloads oder Desktop),
// bietet sie an, sich in einen eigenen Unterordner „Lokal KI“ zu kopieren und dort zu starten.
// true heißt: die Kopie läuft, dieses Programm soll sich beenden.
func offerOwnFolder(base, exe string) bool {
	for _, own := range []string{"Programme", "Modelle", "Ausgabe"} {
		if exists(filepath.Join(base, own)) {
			return false
		}
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return false
	}
	foreign := 0
	for _, e := range entries {
		name := strings.ToLower(e.Name())
		if name == strings.ToLower(filepath.Base(exe)) || name == "desktop.ini" || strings.HasPrefix(name, "lokal ki") {
			continue
		}
		foreign++
	}
	if foreign == 0 {
		return false
	}
	text := "Lokal KI legt neben sich die Ordner „Modelle“, „Ausgabe“ und „Programme“ an (zusammen später rund 40 GB).\n\n" +
		"In diesem Ordner liegen aber schon andere Dateien:\n" + base + "\n\n" +
		"Soll Lokal KI einen eigenen Ordner „Lokal KI“ anlegen und sich dorthin kopieren?\n" +
		"(Die exe hier kannst du danach löschen.)"
	if walk.MsgBox(nil, "Lokal KI", text, walk.MsgBoxYesNo|walk.MsgBoxIconQuestion) != win.IDYES {
		return false
	}
	target := filepath.Join(base, "Lokal KI")
	dest := filepath.Join(target, "Lokal KI.exe")
	if !exists(dest) {
		data, err := os.ReadFile(exe)
		if err == nil {
			err = os.MkdirAll(target, 0o755)
		}
		if err == nil {
			err = os.WriteFile(dest, data, 0o755)
		}
		if err != nil {
			walk.MsgBox(nil, "Lokal KI", "Der Ordner konnte nicht angelegt werden: "+err.Error(), walk.MsgBoxIconError)
			return false
		}
	}
	cmd := exec.Command(dest)
	cmd.Dir = target
	if err := cmd.Start(); err != nil {
		walk.MsgBox(nil, "Lokal KI", "Lokal KI konnte im neuen Ordner nicht gestartet werden: "+err.Error(), walk.MsgBoxIconError)
		return false
	}
	return true
}
