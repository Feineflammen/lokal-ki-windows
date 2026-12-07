package main

import (
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
	"github.com/lxn/win"
)

// Der Chatverlauf besteht aus einzelnen Bausteinen in einer ScrollView:
// Nachrichten als schreibgeschützte Textfelder, Bilder als Karten mit Knöpfen,
// ein laufender Bildauftrag mit eigenem Fortschrittsbalken.

var (
	colorPage  = walk.RGB(255, 255, 255)
	colorUser  = walk.RGB(232, 240, 254)
	colorCode  = walk.RGB(242, 242, 242)
	colorCard  = walk.RGB(244, 244, 246)
	colorMuted = walk.RGB(110, 110, 110)
)

const chatWindowSize = 30

// liveImage beschreibt einen laufenden Bildauftrag aus dem Chat.
type liveImage struct {
	chat    *Chat
	title   string
	ref     string
	value   int
	text    string
	results []string
	slots   int // erwartete Anzahl Bildkarten, damit die Größe von Anfang an passt
	bar     *walk.ProgressBar
	status  *walk.Label
}

// sharedBrush teilt sich einen Pinsel je Farbe. walk gibt Hintergründe beim Schließen
// eines Bausteins nicht frei; ohne Teilen gingen bei jedem Neuaufbau GDI-Objekte verloren.
type sharedBrush struct{ color walk.Color }

var brushCache = map[walk.Color]*walk.SolidColorBrush{}

func (s sharedBrush) Create() (walk.Brush, error) {
	if b, ok := brushCache[s.color]; ok {
		return b, nil
	}
	b, err := walk.NewSolidColorBrush(s.color)
	if err != nil {
		return nil, err
	}
	brushCache[s.color] = b
	return b, nil
}

type thumb struct {
	bitmap *walk.Bitmap
	w, h   int
}

func (a *App) transcriptWidget() Widget {
	return ScrollView{
		AssignTo:   &a.chat.transcript,
		Background: sharedBrush{colorPage},
		Layout:     VBox{Margins: Margins{Left: 14, Top: 12, Right: 14, Bottom: 12}, Spacing: 16},
	}
}

func (a *App) editBarWidget() Widget {
	return Composite{
		AssignTo:   &a.chat.editBar,
		Visible:    false,
		Background: sharedBrush{colorUser},
		Layout:     HBox{Margins: Margins{Left: 8, Top: 6, Right: 8, Bottom: 6}, Spacing: 10},
		Children: []Widget{
			ImageView{AssignTo: &a.chat.editThumb, Mode: ImageViewModeIdeal, MinSize: Size{Width: 56, Height: 56}, MaxSize: Size{Width: 56, Height: 56}},
			Composite{
				Layout: VBox{MarginsZero: true, Spacing: 2},
				Children: []Widget{
					Label{AssignTo: &a.chat.editLabel, Font: Font{Family: "Segoe UI Semibold", PointSize: 10}},
					Label{Text: "Schreib unten, was sich ändern soll – z. B. „setz ihm eine Brille auf“. Jede Änderung baut auf dem letzten Ergebnis auf."},
				},
			},
			HSpacer{},
			PushButton{Text: "Fertig", ToolTipText: "Bearbeiten beenden und normal weiterchatten", OnClicked: a.chatEndEdit},
		},
	}
}

func (a *App) chatViewInit() {
	a.chat.window = chatWindowSize
	a.chat.thumbs = map[string]thumb{}
	sv := a.chat.transcript
	subclassWheel(sv.Handle(), sv.Handle())
	a.chat.restore = -1
	sv.AsContainerBase().SizeChanged().Attach(func() {
		switch {
		case a.chat.stick:
			scrollToBottom(sv)
		case a.chat.restore >= 0:
			scrollTo(sv.Handle(), 0, a.chat.restore)
			a.chat.restore = -1
		}
	})
}

// cardWidth wählt die Bildbreite nach Anzahl der Karten nebeneinander.
func cardWidth(n int) int {
	switch {
	case n <= 1:
		return 420
	case n == 2:
		return 320
	default:
		return 250
	}
}

// chatRebuild baut den Verlauf des aktuellen Chats neu auf. Ohne toBottom bleibt die
// Scrollposition erhalten (oder a.chat.restore wird angesteuert, falls gesetzt).
func (a *App) chatRebuild(toBottom bool) {
	sv := a.chat.transcript
	if !toBottom && a.chat.restore < 0 {
		a.chat.restore = scrollInfo(sv.Handle()).NPos
	}
	sv.SetSuspended(true)
	defer sv.SetSuspended(false)

	a.chat.liveText = nil
	a.chat.bubbles = nil
	if l := a.chat.live; l != nil {
		l.bar, l.status = nil, nil
	}
	children := sv.Children()
	for children.Len() > 0 {
		children.At(children.Len() - 1).Dispose()
	}

	used := map[string]bool{}
	var widgets []Widget
	c := a.chat.current
	if c == nil || len(c.Messages) == 0 {
		widgets = append(widgets, chatEmptyHint())
	} else {
		start := 0
		if n := len(c.Messages); n > a.chat.window {
			start = n - a.chat.window
			widgets = append(widgets, Composite{
				Layout: HBox{MarginsZero: true},
				Children: []Widget{
					HSpacer{},
					PushButton{Text: fmt.Sprintf("Ältere Nachrichten anzeigen (%d)", start), OnClicked: func() {
						a.chat.window += chatWindowSize
						a.chat.restore = 0
						a.chatRebuild(false)
					}},
					HSpacer{},
				},
			})
		}
		for _, m := range c.Messages[start:] {
			widgets = append(widgets, a.chatMessageWidget(c, m, used))
		}
	}
	if l := a.chat.live; l != nil && c != nil && l.chat == c {
		widgets = append(widgets, a.chatLiveWidget(l, used))
	}
	a.chatCreate(widgets...)
	if l := a.chat.live; l != nil && l.bar != nil {
		l.bar.SetValue(l.value)
	}
	for key, t := range a.chat.thumbs {
		if !used[key] {
			t.bitmap.Dispose()
			delete(a.chat.thumbs, key)
		}
	}
	a.chat.stick = toBottom
	if toBottom {
		a.chat.restore = -1
	} else {
		scrollTo(sv.Handle(), 0, a.chat.restore)
	}
}

// chatCreate legt Bausteine am Ende des Verlaufs an und richtet ihre Textfelder ein.
// Die Textfelder melden sich beim Zusammenbauen der Bausteine in pendingEdits an.
func (a *App) chatCreate(widgets ...Widget) {
	for _, w := range widgets {
		if err := w.Create(NewBuilder(a.chat.transcript)); err != nil {
			a.chat.status.SetText("Anzeigefehler: " + err.Error())
		}
	}
	for _, ref := range a.chat.pendingEdits {
		if te := *ref; te != nil {
			prepareBubble(te, a.chat.transcript.Handle())
			a.chat.bubbles = append(a.chat.bubbles, te)
		}
	}
	a.chat.pendingEdits = nil
}

func chatEmptyHint() Widget {
	return Composite{
		Layout: VBox{Margins: Margins{Top: 30}, Spacing: 6},
		Children: []Widget{
			Label{Text: "Neuer Chat", Font: Font{Family: "Segoe UI Semibold", PointSize: 14}},
			Label{Text: "Schreib unten eine Nachricht – Strg+Enter sendet. Der Verlauf landet in Ausgabe\\Chats.", TextColor: colorMuted},
			Label{Text: "„Bild“ macht aus deiner Idee ein Bild, es erscheint hier im Chat.", TextColor: colorMuted},
			Label{Text: "Jedes Bild hat einen Knopf „Bearbeiten“. Eigene Fotos kannst du einfach ins Fenster ziehen.", TextColor: colorMuted},
		},
	}
}

// textBlock ist ein markierbares, schreibgeschütztes Textfeld, das so hoch wird wie sein Text.
func (a *App) textBlock(text string, code bool, bg walk.Color) Widget {
	ref := new(*walk.TextEdit)
	a.chat.pendingEdits = append(a.chat.pendingEdits, ref)
	font := Font{Family: "Segoe UI", PointSize: 11}
	if code {
		font = Font{Family: "Consolas", PointSize: 10}
	}
	// Eigener Hintergrund nötig: walk erbt ihn bei Textfeldern nicht vom umgebenden Baustein.
	return TextEdit{AssignTo: ref, Text: crlf(text), ReadOnly: true, Font: font, MaxLength: 0x7FFFFFFE, Background: sharedBrush{bg}}
}

// contentWidgets zerlegt eine Antwort in Text und Codeblöcke (```).
func (a *App) contentWidgets(content string, bg walk.Color) []Widget {
	var widgets []Widget
	parts := strings.Split(content, "```")
	for i, part := range parts {
		if i%2 == 1 {
			// Erste Zeile eines Codeblocks ist die Sprache.
			if nl := strings.Index(part, "\n"); nl >= 0 && !strings.Contains(part[:nl], " ") {
				part = part[nl+1:]
			}
			part = strings.TrimRight(part, "\n ")
			if part == "" {
				continue
			}
			widgets = append(widgets, Composite{
				Background: sharedBrush{colorCode},
				Layout:     VBox{Margins: Margins{Left: 8, Top: 6, Right: 8, Bottom: 6}},
				Children:   []Widget{a.textBlock(part, true, colorCode)},
			})
			continue
		}
		part = strings.TrimSpace(readableMarkdown(part))
		if part != "" {
			widgets = append(widgets, a.textBlock(part, false, bg))
		}
	}
	return widgets
}

func header(text string) Widget {
	return Label{Text: text, TextColor: colorMuted, Font: Font{Family: "Segoe UI Semibold", PointSize: 9}}
}

func (a *App) chatMessageWidget(c *Chat, m ChatEntry, used map[string]bool) Widget {
	images, text := a.entryImages(m)
	when := m.Time.Format("15:04")
	if m.Time.IsZero() {
		when = ""
	}
	if m.Role == "user" {
		children := []Widget{header(strings.TrimSuffix("Du · "+when, " · "))}
		children = append(children, a.contentWidgets(text, colorUser)...)
		return Composite{
			Layout: HBox{MarginsZero: true},
			Children: []Widget{
				HSpacer{Size: 120},
				Composite{
					Background: sharedBrush{colorUser},
					Layout:     VBox{Margins: Margins{Left: 12, Top: 8, Right: 12, Bottom: 10}, Spacing: 4},
					Children:   children,
				},
			},
		}
	}
	model := m.Model
	if model == "" {
		model = c.Model
	}
	name := llmLabel(model)
	if len(images) > 0 || m.Ref != "" {
		name = "Bild"
	}
	children := []Widget{header(strings.TrimSuffix(name+" · "+when, " · "))}
	children = append(children, a.contentWidgets(text, colorPage)...)
	if len(images) > 0 {
		var cards []Widget
		ref := a.imagePath(m.Ref)
		count := len(images)
		if ref != "" {
			count++
		}
		width := cardWidth(count)
		if ref != "" {
			cards = append(cards, a.imageCard(ref, "Vorher", width, used))
		}
		for _, p := range images {
			label := imageLabelFor(p)
			if ref != "" {
				label = "Nachher · " + label
			}
			cards = append(cards, a.imageCard(p, label, width, used))
		}
		cards = append(cards, HSpacer{})
		children = append(children, Composite{Layout: HBox{MarginsZero: true, Spacing: 12}, Children: cards})
	}
	return Composite{Layout: VBox{Margins: Margins{Left: 2, Right: 2}, Spacing: 6}, Children: children}
}

// entryImages liefert die Bilder einer Nachricht. Ältere Chats nannten die Dateien nur im Text.
func (a *App) entryImages(m ChatEntry) (paths []string, text string) {
	text = m.Content
	names := m.Images
	const marker = "Gespeichert in Ausgabe\\Bilder: "
	if i := strings.Index(text, marker); i >= 0 {
		if len(names) == 0 {
			for _, n := range strings.Split(strings.TrimSpace(text[i+len(marker):]), ", ") {
				if n = strings.TrimSpace(n); n != "" && !strings.HasPrefix(n, "vergleich_") {
					names = append(names, n)
				}
			}
		}
		text = strings.TrimSpace(text[:i])
	}
	for _, n := range names {
		paths = append(paths, a.imagePath(n))
	}
	return paths, text
}

func (a *App) imagePath(name string) string {
	if name == "" || filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(a.paths.Bilder, name)
}

// imageLabelFor leitet aus dem Dateinamen das Modell ab (bild_<zeit>_<modell>[_bearbeitet].png).
func imageLabelFor(path string) string {
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	edited := strings.HasSuffix(base, "_bearbeitet")
	base = strings.TrimSuffix(base, "_bearbeitet")
	for _, m := range imageModels {
		if strings.HasSuffix(base, "_"+m.ID) {
			if edited {
				return shortLabel(m) + " · bearbeitet"
			}
			return shortLabel(m)
		}
	}
	return filepath.Base(path)
}

func (a *App) imageCard(path, label string, width int, used map[string]bool) Widget {
	t, ok := a.chatThumb(path, width, used)
	if !ok {
		return Composite{
			Background: sharedBrush{colorCard},
			Layout:     VBox{Margins: Margins{Left: 8, Top: 8, Right: 8, Bottom: 8}},
			MaxSize:    Size{Width: width + 12},
			Children:   []Widget{Label{Text: "Bild nicht gefunden: " + filepath.Base(path), TextColor: colorMuted}},
		}
	}
	drag := &dragSource{owner: a.mw, path: func() string { return path }}
	return Composite{
		Background: sharedBrush{colorCard},
		Layout:     VBox{Margins: Margins{Left: 6, Top: 6, Right: 6, Bottom: 6}, Spacing: 4},
		MinSize:    Size{Width: t.w + 12},
		MaxSize:    Size{Width: t.w + 12},
		Children: []Widget{
			ImageView{Image: t.bitmap, Mode: ImageViewModeIdeal, MinSize: Size{Width: t.w, Height: t.h}, MaxSize: Size{Width: t.w, Height: t.h},
				ToolTipText: "Mit der Maus herausziehen, um das Bild woanders abzulegen",
				OnMouseDown: drag.down, OnMouseMove: drag.move},
			Label{Text: label, TextColor: colorMuted},
			Composite{
				Layout: HBox{MarginsZero: true, Spacing: 4},
				Children: []Widget{
					PushButton{Text: "Bearbeiten", ToolTipText: "Dieses Bild mit FLUX.2 klein verändern", OnClicked: func() { a.chatSetEdit(path) }},
					PushButton{Text: "Öffnen", OnClicked: func() { openFile(path) }},
					PushButton{Text: "Ordner", ToolTipText: "Im Ordner zeigen", OnClicked: func() { showInFolder(path) }},
				},
			},
		},
	}
}

func (a *App) chatLiveWidget(l *liveImage, used map[string]bool) Widget {
	children := []Widget{
		header(l.title),
		Composite{
			Layout: HBox{MarginsZero: true, Spacing: 10},
			Children: []Widget{
				ProgressBar{AssignTo: &l.bar, MinValue: 0, MaxValue: 1000, MinSize: Size{Width: 320}, MaxSize: Size{Width: 320}},
				Label{AssignTo: &l.status, Text: l.text},
				HSpacer{},
			},
		},
	}
	var cards []Widget
	width := cardWidth(l.slots)
	if l.ref != "" {
		cards = append(cards, a.imageCard(l.ref, "Vorher", width, used))
	}
	for _, p := range l.results {
		label := imageLabelFor(p)
		if l.ref != "" {
			label = "Nachher · " + label
		}
		cards = append(cards, a.imageCard(p, label, width, used))
	}
	if len(cards) > 0 {
		cards = append(cards, HSpacer{})
		children = append(children, Composite{Layout: HBox{MarginsZero: true, Spacing: 12}, Children: cards})
	}
	return Composite{Layout: VBox{Margins: Margins{Left: 2, Right: 2}, Spacing: 6}, Children: children}
}

// chatLiveProgress aktualisiert den Balken des laufenden Bildauftrags im Chat.
func (a *App) chatLiveProgress(value int, text string) {
	l := a.chat.live
	if l == nil {
		return
	}
	l.value, l.text = value, text
	if l.bar != nil {
		l.bar.SetValue(value)
		l.status.SetText(text)
	}
	// Auch unten neben dem Eingabefeld, damit der Fortschritt immer zu sehen ist.
	a.chat.bar.SetVisible(true)
	a.chat.bar.SetValue(value)
	a.chat.status.SetText(text)
}

func (a *App) chatLiveResult(path string) {
	l := a.chat.live
	if l == nil {
		return
	}
	l.results = append(l.results, path)
	if a.chat.current == l.chat {
		a.chatRebuild(true)
	}
}

// chatStartAnswer legt den Baustein für eine gerade entstehende Antwort an.
func (a *App) chatStartAnswer(model string) {
	ref := new(*walk.TextEdit)
	header := header(llmLabel(model) + " · " + time.Now().Format("15:04"))
	a.chat.stick = atBottom(a.chat.transcript) || a.chat.stick
	w := Composite{Layout: VBox{Margins: Margins{Left: 2, Right: 2}, Spacing: 6}, Children: []Widget{header,
		TextEdit{AssignTo: ref, ReadOnly: true, Font: Font{Family: "Segoe UI", PointSize: 11}, MaxLength: 0x7FFFFFFE, Background: sharedBrush{colorPage}}}}
	a.chatCreate(w)
	if te := *ref; te != nil {
		prepareBubble(te, a.chat.transcript.Handle())
		a.chat.liveText = te
	}
}

// chatShowAnswer zeigt den bisherigen Antworttext (höchstens etwa zehnmal pro Sekunde).
func (a *App) chatShowAnswer(text string, force bool) {
	te := a.chat.liveText
	if te == nil || (!force && time.Since(a.chat.liveShown) < 100*time.Millisecond) {
		return
	}
	a.chat.liveShown = time.Now()
	a.chat.stick = atBottom(a.chat.transcript)
	te.SetText(crlf(readableMarkdown(text)))
}

// chatThumb lädt ein Bild verkleinert auf die Anzeigebreite und hält es zwischen.
func (a *App) chatThumb(path string, width int, used map[string]bool) (thumb, bool) {
	key := fmt.Sprintf("%s|%d", path, width)
	used[key] = true
	if t, ok := a.chat.thumbs[key]; ok {
		return t, true
	}
	img, err := loadImage(path)
	if err != nil {
		return thumb{}, false
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return thumb{}, false
	}
	w := width
	h := w * b.Dy() / b.Dx()
	if limit := width * 4 / 3; h > limit {
		h = limit
		w = h * b.Dx() / b.Dy()
	}
	dpi := a.mw.DPI()
	small := downscale(img, max(w*dpi/96, 1), max(h*dpi/96, 1))
	bitmap, err := walk.NewBitmapFromImageForDPI(small, dpi)
	if err != nil {
		return thumb{}, false
	}
	t := thumb{bitmap: bitmap, w: w, h: h}
	a.chat.thumbs[key] = t
	return t, true
}

func loadImage(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	return img, err
}

// downscale verkleinert ein Bild mit Flächenmittelung (sieht deutlich besser aus als einfaches Strecken).
func downscale(src image.Image, w, h int) *image.RGBA {
	b := src.Bounds()
	rgba, ok := src.(*image.RGBA)
	if !ok || rgba.Bounds().Min != (image.Point{}) {
		rgba = image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(rgba, rgba.Bounds(), src, b.Min, draw.Src)
	}
	sw, sh := rgba.Bounds().Dx(), rgba.Bounds().Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		y0 := y * sh / h
		y1 := max((y+1)*sh/h, y0+1)
		for x := 0; x < w; x++ {
			x0 := x * sw / w
			x1 := max((x+1)*sw/w, x0+1)
			var r, g, bl, al, n uint32
			for yy := y0; yy < y1 && yy < sh; yy++ {
				row := rgba.Pix[yy*rgba.Stride:]
				for xx := x0; xx < x1 && xx < sw; xx++ {
					p := row[xx*4 : xx*4+4]
					r += uint32(p[0])
					g += uint32(p[1])
					bl += uint32(p[2])
					al += uint32(p[3])
					n++
				}
			}
			if n == 0 {
				continue
			}
			o := dst.Pix[y*dst.Stride+x*4:]
			o[0], o[1], o[2], o[3] = uint8(r/n), uint8(g/n), uint8(bl/n), uint8(al/n)
		}
	}
	return dst
}

func openFile(path string) {
	if path == "" || !exists(path) {
		return
	}
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe "` + path + `"`}
	_ = cmd.Start()
}

// --- Rahmen, Mausrad und Scrollen ---

// prepareBubble nimmt dem Textfeld den Rahmen, lässt es mit dem Text wachsen
// und reicht das Mausrad an den Verlauf weiter.
func prepareBubble(te *walk.TextEdit, scroller win.HWND) {
	h := te.Handle()
	style := win.GetWindowLong(h, win.GWL_EXSTYLE)
	win.SetWindowLong(h, win.GWL_EXSTYLE, style&^int32(win.WS_EX_CLIENTEDGE))
	win.SetWindowLong(h, win.GWL_STYLE, win.GetWindowLong(h, win.GWL_STYLE)&^int32(win.WS_BORDER))
	win.SetWindowPos(h, 0, 0, 0, 0, 0, win.SWP_FRAMECHANGED|win.SWP_NOMOVE|win.SWP_NOSIZE|win.SWP_NOZORDER|win.SWP_NOACTIVATE)
	te.SetCompactHeight(true)
	subclassWheel(h, scroller)
}

type wheelTarget struct {
	orig     uintptr
	scroller win.HWND
	rest     int
}

var wheelTargets = map[win.HWND]*wheelTarget{}
var wheelProcPtr = syscall.NewCallback(wheelProc)

// subclassWheel leitet Mausrad-Nachrichten eines Fensters an den Verlauf weiter.
// Für den Verlauf selbst wird das Rad in größere, gleichmäßige Schritte übersetzt.
func subclassWheel(hwnd, scroller win.HWND) {
	if _, ok := wheelTargets[hwnd]; ok {
		return
	}
	orig := win.SetWindowLongPtr(hwnd, win.GWLP_WNDPROC, wheelProcPtr)
	wheelTargets[hwnd] = &wheelTarget{orig: orig, scroller: scroller}
}

func wheelProc(hwnd win.HWND, msg uint32, wParam, lParam uintptr) uintptr {
	t := wheelTargets[hwnd]
	if t == nil {
		return win.DefWindowProc(hwnd, msg, wParam, lParam)
	}
	switch msg {
	case win.WM_MOUSEWHEEL:
		if t.scroller != hwnd {
			return win.SendMessage(t.scroller, msg, wParam, lParam)
		}
		delta := int(int16(win.HIWORD(uint32(wParam)))) + t.rest
		dpi := int(win.GetDpiForWindow(hwnd))
		if dpi <= 0 {
			dpi = 96
		}
		step := 60 * dpi / 96 // drei Zeilen je Rastung
		px := -delta * step / 120
		t.rest = delta - (-px*120)/step
		if px != 0 {
			scrollBy(hwnd, t.orig, px)
		}
		return 0
	case win.WM_DESTROY:
		delete(wheelTargets, hwnd)
		win.SetWindowLongPtr(hwnd, win.GWLP_WNDPROC, t.orig)
	}
	return win.CallWindowProc(t.orig, hwnd, msg, wParam, lParam)
}

func scrollInfo(hwnd win.HWND) win.SCROLLINFO {
	var si win.SCROLLINFO
	si.CbSize = uint32(unsafe.Sizeof(si))
	si.FMask = win.SIF_PAGE | win.SIF_POS | win.SIF_RANGE
	win.GetScrollInfo(hwnd, win.SB_VERT, &si)
	return si
}

func scrollTo(hwnd win.HWND, orig uintptr, pos int32) {
	si := scrollInfo(hwnd)
	if limit := si.NMax + 1 - int32(si.NPage); pos > limit {
		pos = limit
	}
	if pos < 0 {
		pos = 0
	}
	si.FMask = win.SIF_POS
	si.NPos = pos
	win.SetScrollInfo(hwnd, win.SB_VERT, &si, true)
	// walk liest die neue Position bei SB_THUMBPOSITION und verschiebt den Inhalt.
	if orig != 0 {
		win.CallWindowProc(orig, hwnd, win.WM_VSCROLL, win.SB_THUMBPOSITION, 0)
	} else {
		win.SendMessage(hwnd, win.WM_VSCROLL, win.SB_THUMBPOSITION, 0)
	}
}

func scrollBy(hwnd win.HWND, orig uintptr, px int) {
	si := scrollInfo(hwnd)
	scrollTo(hwnd, orig, si.NPos+int32(px))
}

func scrollToBottom(sv *walk.ScrollView) {
	si := scrollInfo(sv.Handle())
	scrollTo(sv.Handle(), 0, si.NMax)
}

// atBottom meldet, ob der Verlauf (fast) ganz unten steht.
func atBottom(sv *walk.ScrollView) bool {
	si := scrollInfo(sv.Handle())
	limit := si.NMax + 1 - int32(si.NPage)
	return limit <= 0 || si.NPos >= limit-40
}
