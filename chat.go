package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
)

type ChatEntry struct {
	Role    string    `json:"rolle"`
	Content string    `json:"text"`
	Time    time.Time `json:"zeit"`
	Model   string    `json:"modell,omitempty"`
	Images  []string  `json:"bilder,omitempty"`  // Dateinamen in Ausgabe\Bilder
	Ref     string    `json:"vorlage,omitempty"` // bearbeitetes Ausgangsbild
}

type Chat struct {
	ID             string      `json:"id"`
	Title          string      `json:"titel"`
	Model          string      `json:"modell"`
	Created        time.Time   `json:"erstellt"`
	Updated        time.Time   `json:"geaendert"`
	Messages       []ChatEntry `json:"nachrichten"`
	Summary        string      `json:"zusammenfassung,omitempty"`
	SummarizedUpTo int         `json:"zusammengefasst_bis,omitempty"`
}

type chatState struct {
	page     *walk.Composite
	list     *walk.ListBox
	title    *walk.LineEdit
	model    *walk.ComboBox
	input    *walk.TextEdit
	send     *walk.PushButton
	stop     *walk.PushButton
	imageBtn *walk.PushButton
	status   *walk.Label
	bar      *walk.ProgressBar

	transcript   *walk.ScrollView
	bubbles      []*walk.TextEdit
	pendingEdits []**walk.TextEdit
	liveText     *walk.TextEdit
	liveShown    time.Time
	live         *liveImage
	thumbs       map[string]thumb
	window       int
	stick        bool
	restore      int32

	editBar    *walk.Composite
	editThumb  *walk.ImageView
	editLabel  *walk.Label
	editRef    string
	editBitmap *walk.Bitmap

	items    []*Chat
	current  *Chat
	cancel   context.CancelFunc
	suppress bool
}

func llmLabels() []string {
	labels := make([]string, len(llmModels))
	for i, m := range llmModels {
		labels[i] = m.Label
	}
	return labels
}

// chatSidebar liefert die Chatliste für die linke Leiste (unter „Einrichtung“).
func (a *App) chatSidebar() []Widget {
	return []Widget{
		VSpacer{Size: 10},
		Label{Text: "Chats", Font: Font{Family: "Segoe UI Semibold", PointSize: 10}},
		PushButton{Text: "+  Neuer Chat", MinSize: Size{Height: 32}, OnClicked: a.chatNew},
		ListBox{AssignTo: &a.chat.list, OnCurrentIndexChanged: a.chatSelected},
		PushButton{Text: "In den Papierkorb", OnClicked: a.chatDelete},
	}
}

func (a *App) chatPage() Widget {
	return Composite{
		AssignTo: &a.chat.page,
		Layout:   VBox{MarginsZero: true},
		Children: []Widget{
			Composite{
				Layout: HBox{MarginsZero: true},
				Children: []Widget{
					LineEdit{AssignTo: &a.chat.title, CueBanner: "Titel des Chats (wird automatisch gesetzt)", OnEditingFinished: a.chatRename},
					ComboBox{AssignTo: &a.chat.model, Model: llmLabels(), CurrentIndex: llmIndex(a.settings.ChatModel),
						MinSize: Size{Width: 170}, MaxSize: Size{Width: 170}, OnCurrentIndexChanged: a.chatModelChanged},
					PushButton{Text: "⚙", Font: Font{Family: "Segoe UI Symbol", PointSize: 12}, ToolTipText: "Einstellungen und Systemprompt für dieses Modell",
						MinSize: Size{Width: 40}, MaxSize: Size{Width: 40},
						OnClicked: func() { a.openSettings("llm", a.chatModelID(), "chat") }},
				},
			},
			a.transcriptWidget(),
			a.editBarWidget(),
			Composite{
				Layout:  HBox{MarginsZero: true},
				MinSize: Size{Height: 96},
				MaxSize: Size{Height: 120},
				Children: []Widget{
					TextEdit{AssignTo: &a.chat.input, VScroll: true, Font: Font{Family: "Segoe UI", PointSize: 11}, OnKeyDown: a.chatKey},
					Composite{
						Layout:  VBox{MarginsZero: true},
						MaxSize: Size{Width: 110},
						Children: []Widget{
							PushButton{AssignTo: &a.chat.send, Text: "Senden", MinSize: Size{Height: 34}, OnClicked: a.chatSend},
							PushButton{AssignTo: &a.chat.imageBtn, Text: "Bild", MinSize: Size{Height: 30},
								ToolTipText: "Beschreibe im Eingabefeld, was du sehen willst – Gemma schreibt den Bild-Prompt, das Bild erscheint im Chat. Welche Modelle rechnen, stellst du unter „Bilder“ ein.",
								OnClicked:   a.chatImage},
							PushButton{AssignTo: &a.chat.stop, Text: "Stopp", Enabled: false, OnClicked: a.chatStopClicked},
						},
					},
				},
			},
			Composite{
				Layout: HBox{MarginsZero: true},
				Children: []Widget{
					Label{AssignTo: &a.chat.status, Text: "Strg+Enter sendet"},
					HSpacer{},
					ProgressBar{AssignTo: &a.chat.bar, Visible: false, MinValue: 0, MaxValue: 1000, MinSize: Size{Width: 260}, MaxSize: Size{Width: 260}},
				},
			},
		},
	}
}

func (a *App) chatInit() {
	a.chat.input.SetMaxLength(0x7FFFFFFE)
	a.chatViewInit()
	a.chatLoadAll()
	a.chatFillList(nil)
	a.chatRender()
	a.chatRefreshModel()
}

func (a *App) chatModelID() string {
	i := a.chat.model.CurrentIndex()
	if i < 0 || i >= len(llmModels) {
		i = 0
	}
	return llmModels[i].ID
}

func (a *App) chatLoadAll() {
	a.chat.items = nil
	entries, _ := os.ReadDir(a.paths.Chats)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(a.paths.Chats, e.Name()))
		if err != nil {
			continue
		}
		var c Chat
		if json.Unmarshal(data, &c) == nil && c.ID != "" {
			a.chat.items = append(a.chat.items, &c)
		}
	}
	a.chatSort()
}

func (a *App) chatSort() {
	sort.SliceStable(a.chat.items, func(i, j int) bool { return a.chat.items[i].Updated.After(a.chat.items[j].Updated) })
}

func (a *App) chatSave(c *Chat) error {
	c.Updated = time.Now()
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(a.paths.Chats, c.ID+".json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func chatLabel(c *Chat) string {
	title := c.Title
	if title == "" {
		title = "Neuer Chat"
	}
	return c.Created.Format("02.01.") + "  " + title
}

func (a *App) chatFillList(selected *Chat) {
	a.chat.suppress = true
	defer func() { a.chat.suppress = false }()
	labels := make([]string, len(a.chat.items))
	index := -1
	for i, c := range a.chat.items {
		labels[i] = chatLabel(c)
		if c == selected {
			index = i
		}
	}
	a.chat.list.SetModel(labels)
	a.chat.list.SetCurrentIndex(index)
}

func (a *App) chatSelected() {
	if a.chat.suppress || a.chat.cancel != nil {
		return
	}
	i := a.chat.list.CurrentIndex()
	if i < 0 || i >= len(a.chat.items) {
		return
	}
	a.chat.current = a.chat.items[i]
	a.chat.window = chatWindowSize
	if a.current != "chat" {
		a.showPage("chat")
	}
	if c := a.chat.current; c.Model != "" {
		a.chat.model.SetCurrentIndex(llmIndex(c.Model))
	}
	a.chatRender()
}

func (a *App) chatRender() {
	if c := a.chat.current; c != nil {
		a.chat.title.SetText(c.Title)
	} else {
		a.chat.title.SetText("")
	}
	a.chatRebuild(true)
}

func (a *App) chatNew() {
	if a.chat.cancel != nil {
		return
	}
	if a.current != "chat" {
		a.showPage("chat")
	}
	a.chat.current = nil
	a.chat.window = chatWindowSize
	a.chatFillList(nil)
	a.chatRender()
	a.chat.input.SetFocus()
}

func (a *App) chatDelete() {
	c := a.chat.current
	if c == nil || a.chat.cancel != nil {
		return
	}
	if l := a.chat.live; l != nil && l.chat == c {
		a.chat.status.SetText("In diesem Chat entsteht gerade ein Bild – erst danach löschen.")
		return
	}
	os.MkdirAll(a.paths.Papierkorb, 0o755)
	os.Rename(filepath.Join(a.paths.Chats, c.ID+".json"), filepath.Join(a.paths.Papierkorb, c.ID+".json"))
	for i, item := range a.chat.items {
		if item == c {
			a.chat.items = append(a.chat.items[:i], a.chat.items[i+1:]...)
			break
		}
	}
	a.chat.current = nil
	a.chatFillList(nil)
	a.chatRender()
	a.chat.status.SetText("Chat liegt jetzt in Ausgabe\\Chats\\Papierkorb.")
}

func (a *App) chatRename() {
	c := a.chat.current
	if c == nil {
		return
	}
	title := strings.TrimSpace(a.chat.title.Text())
	if title == "" || title == c.Title {
		return
	}
	c.Title = title
	a.chatSave(c)
	a.chatSort()
	a.chatFillList(c)
}

func (a *App) chatModelChanged() {
	a.settings.ChatModel = a.chatModelID()
	a.settings.Save()
	a.chatRefreshModel()
}

func (a *App) chatRefreshModel() {
	if a.chat.cancel != nil {
		return
	}
	model := a.chatModelID()
	switch {
	case !a.ollama.Installed():
		a.chat.status.SetText("Ollama ist noch nicht eingerichtet – siehe Einrichtung.")
	case !a.ollama.ModelInstalled(model):
		a.chat.status.SetText(llmLabel(model) + " ist noch nicht heruntergeladen – siehe Einrichtung.")
	default:
		a.chat.status.SetText("Strg+Enter sendet")
	}
}

func (a *App) chatKey(key walk.Key) {
	if key == walk.KeyReturn && walk.ControlDown() {
		// Erst nach dem Zeilenumbruch des Textfelds senden, damit er nicht im Eingabefeld hängen bleibt.
		a.mw.Synchronize(a.chatSend)
	}
}

func (a *App) chatStopClicked() {
	if a.chat.cancel != nil {
		a.chat.cancel()
	}
	a.imageCancel()
}

func (a *App) chatSetBusy(busy bool) {
	a.chat.send.SetEnabled(!busy && a.img.cancel == nil)
	a.chat.imageBtn.SetEnabled(!busy && a.img.cancel == nil)
	a.chat.stop.SetEnabled(busy || a.img.cancel != nil)
	a.chat.model.SetEnabled(!busy)
	a.chat.list.SetEnabled(!busy)
}

func (a *App) chatSend() {
	if a.chat.cancel != nil {
		return
	}
	if a.img.cancel != nil {
		a.chat.status.SetText("Gerade entsteht ein Bild – bitte kurz warten (oder Stopp).")
		return
	}
	text := strings.TrimSpace(a.chat.input.Text())
	if text == "" {
		a.chat.input.SetText("")
		return
	}
	if a.chat.editRef != "" {
		a.chatEdit(text)
		return
	}
	model := a.chatModelID()
	if !a.ollama.Installed() || !a.ollama.ModelInstalled(model) {
		a.chatRefreshModel()
		a.gotoSetup("ollama", componentForModel(model))
		return
	}
	c := a.chatEnsureCurrent(model)
	c.Model = model
	c.Messages = append(c.Messages, ChatEntry{Role: "user", Content: text, Time: time.Now()})
	a.chatCommit(c, text)
	a.chat.input.SetText("")
	a.chatRender()

	ctx, cancel := context.WithCancel(context.Background())
	a.chat.cancel = cancel
	a.chatSetBusy(true)
	go a.chatRun(ctx, c, model, a.settings.LLMFor(model))
}

// chatCommit setzt bei Bedarf den Titel, speichert und sortiert die Chatliste.
func (a *App) chatCommit(c *Chat, titleText string) {
	if c.Title == "" {
		c.Title = firstLine(titleText, 48)
		if a.chat.current == c {
			a.chat.title.SetText(c.Title)
		}
	}
	a.chatSave(c)
	a.chatSort()
	a.chatFillList(c)
}

func componentForModel(model string) string {
	if model == "qwen3.5:9b" {
		return "qwen"
	}
	return "gemma"
}

func estimateTokens(text string) int { return utf8.RuneCountInString(text)/3 + 4 }

func (a *App) chatRun(ctx context.Context, c *Chat, model string, s LLMSettings) {
	setStatus := func(text string) { a.mw.Synchronize(func() { a.chat.status.SetText(text) }) }
	var answer strings.Builder
	headerShown := false
	var firstToken time.Time
	var stats chatStats
	var err error

	defer func() {
		a.mw.Synchronize(func() {
			cancelled := ctx.Err() != nil
			content := answer.String()
			if headerShown {
				if cancelled {
					content += " [abgebrochen]"
				} else if err != nil {
					content += "\n\n[Fehler: " + err.Error() + "]"
				}
				c.Messages = append(c.Messages, ChatEntry{Role: "assistant", Content: content, Time: time.Now(), Model: model})
				a.chatSave(c)
			}
			switch {
			case err != nil && !cancelled && !headerShown:
				a.chatUndoLastUser(c)
				a.chat.status.SetText("Fehler: " + err.Error() + " – deine Nachricht steht wieder im Eingabefeld.")
			case err != nil && !cancelled:
				a.chat.status.SetText("Fehler: " + err.Error())
			case cancelled:
				a.chat.status.SetText("Abgebrochen.")
				if !headerShown {
					a.chatUndoLastUser(c)
				}
			default:
				text := fmt.Sprintf("Kontext belegt: %s von %s Token", formatInt(stats.PromptTokens+stats.EvalTokens), formatInt(s.NumCtx))
				if secs := time.Since(firstToken).Seconds(); stats.EvalTokens > 0 && secs > 0 {
					text += fmt.Sprintf(" · %.0f Token/s", float64(stats.EvalTokens)/secs)
				}
				a.chat.status.SetText(text + " · Strg+Enter sendet")
			}
			if headerShown && a.chat.current == c {
				a.chatRebuild(atBottom(a.chat.transcript))
			}
			a.chat.cancel = nil
			a.chatSetBusy(false)
		})
		a.updateSideStatus()
	}()

	setStatus("Starte Ollama …")
	if err = a.ollama.Ensure(ctx); err != nil {
		return
	}
	a.updateSideStatus()
	if a.chatNeedsSummary(c, s) {
		setStatus("Der Chat ist lang – fasse ältere Nachrichten zusammen …")
		if err = a.chatSummarize(ctx, c, model, s); err != nil {
			return
		}
	}
	setStatus("Lade " + llmLabel(model) + " … (beim ersten Mal kann das etwas dauern)")
	stats, err = a.ollama.ChatStream(ctx, model, a.chatMessages(c, s), s, func(content, thinking string) {
		if thinking != "" && !headerShown {
			setStatus(llmLabel(model) + " denkt nach …")
		}
		if content == "" {
			return
		}
		a.mw.Synchronize(func() {
			if !headerShown {
				headerShown = true
				firstToken = time.Now()
				if a.chat.current == c {
					a.chatStartAnswer(model)
				}
				a.chat.status.SetText(llmLabel(model) + " schreibt …")
			}
			answer.WriteString(content)
			if a.chat.current == c {
				a.chatShowAnswer(answer.String(), false)
			}
		})
	})
}

func (a *App) chatNeedsSummary(c *Chat, s LLMSettings) bool {
	if len(c.Messages)-c.SummarizedUpTo <= 6 {
		return false
	}
	total := estimateTokens(s.SystemPrompt) + estimateTokens(c.Summary)
	for _, m := range c.Messages[c.SummarizedUpTo:] {
		total += estimateTokens(m.Content)
	}
	reserve := 1024
	if s.NumPredict > 0 {
		reserve = s.NumPredict
	}
	return total > int(float64(s.NumCtx)*0.75)-reserve
}

func (a *App) chatSummarize(ctx context.Context, c *Chat, model string, s LLMSettings) error {
	cut := len(c.Messages) - 4
	var b strings.Builder
	if c.Summary != "" {
		b.WriteString("Bisherige Zusammenfassung:\n" + c.Summary + "\n\n")
	}
	for _, m := range c.Messages[c.SummarizedUpTo:cut] {
		role := "Nutzer"
		if m.Role == "assistant" {
			role = "Assistent"
		}
		b.WriteString(role + ": " + m.Content + "\n\n")
	}
	text := []rune(b.String())
	if limit := (s.NumCtx - 1500) * 3; limit > 0 && len(text) > limit {
		text = text[len(text)-limit:]
	}
	quiet := s
	quiet.Think = false
	quiet.Temperature = 0.3
	quiet.NumPredict = 700
	summary, err := a.ollama.Ask(ctx, model, []chatMessage{
		{Role: "system", Content: "Du fasst Gespräche zusammen. Schreibe auf Deutsch höchstens 250 Wörter. Behalte Fakten, Namen, Zahlen, Entscheidungen und offene Fragen. Keine Einleitung."},
		{Role: "user", Content: string(text)},
	}, quiet)
	if err != nil {
		return err
	}
	c.Summary = summary
	c.SummarizedUpTo = cut
	return a.chatSave(c)
}

func (a *App) chatMessages(c *Chat, s LLMSettings) []chatMessage {
	system := strings.TrimSpace(s.SystemPrompt)
	if c.Summary != "" {
		system = strings.TrimSpace(system + "\n\nZusammenfassung des bisherigen Gesprächs:\n" + c.Summary)
	}
	var messages []chatMessage
	if system != "" {
		messages = append(messages, chatMessage{Role: "system", Content: system})
	}
	for _, m := range c.Messages[c.SummarizedUpTo:] {
		messages = append(messages, chatMessage{Role: m.Role, Content: m.Content})
	}
	return messages
}

// chatUndoLastUser nimmt eine unbeantwortete Nachricht aus dem Verlauf und legt sie zurück ins Eingabefeld.
func (a *App) chatUndoLastUser(c *Chat) {
	if len(c.Messages) == 0 || c.Messages[len(c.Messages)-1].Role != "user" {
		return
	}
	last := c.Messages[len(c.Messages)-1]
	c.Messages = c.Messages[:len(c.Messages)-1]
	if len(c.Messages) == 0 {
		os.Remove(filepath.Join(a.paths.Chats, c.ID+".json"))
		for i, item := range a.chat.items {
			if item == c {
				a.chat.items = append(a.chat.items[:i], a.chat.items[i+1:]...)
				break
			}
		}
		a.chat.current = nil
		a.chatFillList(nil)
	} else {
		a.chatSave(c)
	}
	a.chatRender()
	a.chat.input.SetText(crlf(last.Content))
}

var mdHeading = regexp.MustCompile(`^#{1,6}\s+`)
var mdBullet = regexp.MustCompile(`^(\s*)[*-]\s+`)
var mdBold = regexp.MustCompile(`\*\*(.+?)\*\*|__(.+?)__`)

// readableMarkdown entfernt Markdown-Zeichen, die im einfachen Textfeld nur stören.
func readableMarkdown(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		line = mdHeading.ReplaceAllString(line, "")
		if strings.HasPrefix(strings.TrimSpace(line), ">") {
			line = "    " + strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), ">"))
		}
		line = mdBullet.ReplaceAllString(line, "$1• ")
		line = mdBold.ReplaceAllString(line, "$1$2")
		if strings.TrimSpace(line) == "---" {
			line = ""
		}
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}

// extractPrompt holt den ersten Bild-Prompt aus einer Antwort: zuerst ein Zitatblock (">"),
// sonst ein längerer Text in Anführungszeichen.
func extractPrompt(content string) string {
	var block []string
	for _, line := range strings.Split(content, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, ">") {
			block = append(block, strings.TrimSpace(strings.TrimPrefix(t, ">")))
			continue
		}
		if len(block) > 0 {
			break
		}
	}
	if text := strings.Trim(strings.TrimSpace(strings.Join(block, " ")), "\"„“”*"); len(text) > 20 {
		return text
	}
	if m := quotedPrompt.FindStringSubmatch(content); m != nil {
		return strings.TrimSpace(m[1])
	}
	return ""
}

var quotedPrompt = regexp.MustCompile(`["„“]([^"„“”]{40,})["“”]`)

// selectedText liefert den im Chatverlauf markierten Text (Positionen zählen in UTF-16).
func (a *App) selectedText() string {
	for _, te := range a.chat.bubbles {
		start, end := te.TextSelection()
		if end <= start {
			continue
		}
		units := utf16.Encode([]rune(te.Text()))
		if end > len(units) {
			end = len(units)
		}
		if start < end {
			return strings.TrimSpace(string(utf16.Decode(units[start:end])))
		}
	}
	return ""
}

// chatEnsureCurrent legt bei Bedarf einen neuen Chat an.
func (a *App) chatEnsureCurrent(model string) *Chat {
	if a.chat.current == nil {
		now := time.Now()
		id := now.Format("2006-01-02_15-04-05")
		for exists(filepath.Join(a.paths.Chats, id+".json")) {
			id += "x"
		}
		c := &Chat{ID: id, Created: now, Model: model}
		a.chat.items = append([]*Chat{c}, a.chat.items...)
		a.chat.current = c
	}
	return a.chat.current
}

// chatImage erzeugt ein Bild direkt aus dem Chat. Text im Eingabefeld ist eine Idee, aus der Gemma
// den Bild-Prompt schreibt. Ohne Text wird markierter Text oder der Prompt aus der letzten Antwort genommen.
func (a *App) chatImage() {
	if a.chat.cancel != nil || a.img.cancel != nil {
		return
	}
	ready, missing := a.imageReadyModels()
	if len(ready) == 0 {
		var ids []string
		for _, m := range missing {
			ids = append(ids, a.imageNeededFor(m.ID)...)
		}
		a.gotoSetup(ids...)
		return
	}
	idea := strings.TrimSpace(a.chat.input.Text())
	req := imageRequest{mode: "write"}
	if idea != "" {
		req.request = strings.Join(strings.Fields(idea), " ")
	} else {
		text := a.selectedText()
		if text == "" && a.chat.current != nil {
			msgs := a.chat.current.Messages
			for i := len(msgs) - 1; i >= 0; i-- {
				if msgs[i].Role == "assistant" {
					text = extractPrompt(msgs[i].Content)
					break
				}
			}
		}
		text = strings.TrimSpace(strings.Join(strings.Fields(text), " "))
		if text == "" {
			a.chat.status.SetText("Schreib ins Eingabefeld, was du sehen willst, und klicke dann auf „Bild“.")
			return
		}
		req.request = text
		req.mode = "none"
		if !looksEnglish(text) {
			req.mode = "translate"
		}
	}
	c := a.chatEnsureCurrent(a.chatModelID())
	req.chat = c
	var names []string
	for _, m := range ready {
		names = append(names, shortLabel(m))
	}
	a.chat.live = &liveImage{chat: c, title: "Bild · " + strings.Join(names, ", "), text: "Starte …", slots: len(ready)}
	a.img.prompt.SetText(req.request)
	if !a.imageBegin(req) {
		a.chat.live = nil
		return
	}
	c.Messages = append(c.Messages, ChatEntry{Role: "user", Content: "Bild: " + req.request, Time: time.Now()})
	a.chatCommit(c, "Bild: "+req.request)
	a.chat.input.SetText("")
	a.chatRender()
	a.chat.status.SetText("Das Bild entsteht im Chat.")
}

// chatImageDone schreibt das Ergebnis eines Bildauftrags als Antwort in den Chat.
func (a *App) chatImageDone(c *Chat, req imageRequest, final string, outputs []string, problem string) {
	a.chat.live = nil
	a.chat.bar.SetVisible(false)
	var names []string
	for _, o := range outputs {
		names = append(names, filepath.Base(o))
	}
	var text string
	switch {
	case req.mode == "edit" && final != "":
		text = "Änderung: " + final
	case final != "":
		text = "Bild-Prompt: " + final
	}
	if problem != "" {
		text = strings.TrimSpace(text + "\n\n" + problem)
	}
	entry := ChatEntry{Role: "assistant", Content: text, Time: time.Now(), Model: translateModel, Images: names}
	if req.mode == "edit" {
		entry.Ref = filepath.Base(req.ref)
		if filepath.Dir(req.ref) != filepath.Clean(a.paths.Bilder) {
			entry.Ref = req.ref
		}
	}
	c.Messages = append(c.Messages, entry)
	a.chatSave(c)
	if req.mode == "edit" && len(outputs) > 0 && a.chat.editRef != "" {
		a.chatSetEdit(outputs[len(outputs)-1])
	}
	if a.chat.current == c {
		a.chatRender()
	}
	if problem == "" {
		a.chat.status.SetText("Strg+Enter sendet")
	} else {
		a.chat.status.SetText(firstLine(problem, 160))
	}
}

// chatSetEdit schaltet in den Bearbeiten-Modus: die nächste Eingabe verändert dieses Bild.
func (a *App) chatSetEdit(path string) {
	if path == "" || !exists(path) {
		return
	}
	if a.current != "chat" {
		a.showPage("chat")
	}
	a.chat.editRef = path
	a.chat.editLabel.SetText("Bearbeiten mit FLUX.2 klein: " + filepath.Base(path))
	if img, err := loadImage(path); err == nil {
		dpi := a.mw.DPI()
		side := 56 * dpi / 96
		b := img.Bounds()
		w, h := side, side*b.Dy()/max(b.Dx(), 1)
		if h > side {
			h, w = side, side*b.Dx()/max(b.Dy(), 1)
		}
		if bitmap, err := walk.NewBitmapFromImageForDPI(downscale(img, max(w, 1), max(h, 1)), dpi); err == nil {
			a.chat.editThumb.SetImage(bitmap)
			if a.chat.editBitmap != nil {
				a.chat.editBitmap.Dispose()
			}
			a.chat.editBitmap = bitmap
		}
	}
	a.chat.editBar.SetVisible(true)
	a.chat.send.SetText("Ändern")
	if !a.imageModelReady("klein") {
		a.chat.status.SetText("Zum Bearbeiten fehlt noch FLUX.2 klein – beim Klick auf „Ändern“ geht es zur Einrichtung.")
	}
	a.chat.input.SetFocus()
}

func (a *App) chatEndEdit() {
	a.chat.editRef = ""
	a.chat.editBar.SetVisible(false)
	a.chat.editThumb.SetImage(nil)
	if a.chat.editBitmap != nil {
		a.chat.editBitmap.Dispose()
		a.chat.editBitmap = nil
	}
	a.chat.send.SetText("Senden")
}

// chatEdit verändert das gewählte Bild nach der Anweisung im Eingabefeld.
func (a *App) chatEdit(text string) {
	if a.chat.cancel != nil || a.img.cancel != nil {
		return
	}
	if !a.imageModelReady("klein") {
		a.gotoSetup(a.imageNeededFor("klein")...)
		return
	}
	ref := a.chat.editRef
	if !exists(ref) {
		a.chat.status.SetText("Das Ausgangsbild gibt es nicht mehr.")
		a.chatEndEdit()
		return
	}
	request := strings.Join(strings.Fields(text), " ")
	c := a.chatEnsureCurrent(a.chatModelID())
	req := imageRequest{mode: "edit", request: request, ref: ref, chat: c}
	a.chat.live = &liveImage{chat: c, title: "Bearbeiten · FLUX.2 klein", ref: ref, text: "Starte …", slots: 2}
	if !a.imageBegin(req) {
		a.chat.live = nil
		return
	}
	c.Messages = append(c.Messages, ChatEntry{Role: "user", Content: "Bearbeiten: " + request, Time: time.Now()})
	a.chatCommit(c, "Bearbeiten: "+request)
	a.chat.input.SetText("")
	a.chatRender()
	a.chat.status.SetText("Das Bild wird bearbeitet.")
}

// onDropFiles nimmt ein ins Fenster gezogenes Bild als Vorlage zum Bearbeiten.
func (a *App) onDropFiles(files []string) {
	for _, f := range files {
		ext := strings.ToLower(filepath.Ext(f))
		if ext != ".png" && ext != ".jpg" && ext != ".jpeg" {
			continue
		}
		path := f
		if filepath.Dir(f) != filepath.Clean(a.paths.Bilder) {
			// Fremde Bilder landen als Kopie in Ausgabe\Bilder, damit der Chat sie später noch findet.
			data, err := os.ReadFile(f)
			if err != nil {
				a.chat.status.SetText("Bild konnte nicht gelesen werden: " + err.Error())
				return
			}
			path = filepath.Join(a.paths.Bilder, "vorlage_"+time.Now().Format("2006-01-02_15-04-05")+ext)
			if err := os.WriteFile(path, data, 0o644); err != nil {
				a.chat.status.SetText("Bild konnte nicht kopiert werden: " + err.Error())
				return
			}
		}
		if _, _, err := editSize(path); err != nil {
			a.chat.status.SetText("Dieses Bild kann ich nicht lesen: " + err.Error())
			return
		}
		a.chatSetEdit(path)
		return
	}
	a.chat.status.SetText("Zum Bearbeiten bitte ein PNG- oder JPG-Bild ins Fenster ziehen.")
}
