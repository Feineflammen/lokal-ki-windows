package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// Paths fasst alle Ordner zusammen. Alles liegt neben der exe, damit der Ordner kopierbar bleibt.
type Paths struct {
	Base         string
	Modelle      string
	OllamaModels string
	BildModelle  string
	Ausgabe      string
	Chats        string
	Papierkorb   string
	Bilder       string
	Auftraege    string
	Projekt      string
	Programme    string
	OllamaDir    string
	OpenCodeDir  string
	SDDir        string
	NodeDir      string
	AuftragDir   string
	Bibliotheken string
	Settings     string
	Logs         string
}

// opencodeEnv lenkt die Daten von OpenCode (Sitzungen, Protokolle, Zwischenspeicher, Einstellungen)
// in den Lokal-KI-Ordner statt in den Benutzerordner (.local, .cache, .config).
func (p Paths) opencodeEnv() []string {
	data := filepath.Join(p.OpenCodeDir, "Daten")
	return []string{
		"XDG_DATA_HOME=" + filepath.Join(data, "share"),
		"XDG_CACHE_HOME=" + filepath.Join(data, "cache"),
		"XDG_CONFIG_HOME=" + filepath.Join(data, "config"),
		"XDG_STATE_HOME=" + filepath.Join(data, "state"),
		"BUN_INSTALL_CACHE_DIR=" + filepath.Join(data, "bun"),
	}
}

func newPaths(base string) Paths {
	p := Paths{Base: base}
	p.Modelle = filepath.Join(base, "Modelle")
	p.OllamaModels = filepath.Join(p.Modelle, "Sprache")
	p.BildModelle = filepath.Join(p.Modelle, "Bild")
	p.Ausgabe = filepath.Join(base, "Ausgabe")
	p.Chats = filepath.Join(p.Ausgabe, "Chats")
	p.Papierkorb = filepath.Join(p.Chats, "Papierkorb")
	p.Bilder = filepath.Join(p.Ausgabe, "Bilder")
	p.Auftraege = filepath.Join(p.Ausgabe, "Auftraege")
	p.Projekt = filepath.Join(p.Ausgabe, "Projekt")
	p.Programme = filepath.Join(base, "Programme")
	p.OllamaDir = filepath.Join(p.Programme, "Ollama")
	p.OpenCodeDir = filepath.Join(p.Programme, "OpenCode")
	p.SDDir = filepath.Join(p.Programme, "StableDiffusion")
	p.NodeDir = filepath.Join(p.Programme, "Node")
	p.AuftragDir = filepath.Join(p.Programme, "Auftrag")
	p.Bibliotheken = filepath.Join(p.Programme, "bibliotheken")
	p.Settings = filepath.Join(p.Programme, "einstellungen.json")
	p.Logs = filepath.Join(p.Programme, "Protokolle")
	return p
}

func (p Paths) ensure() error {
	for _, dir := range []string{p.OllamaModels, p.BildModelle, p.Chats, p.Bilder, p.Auftraege, p.Programme, p.AuftragDir, p.Logs} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func fileHasSize(path string, size int64) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Size() == size
}

// findFile sucht eine Datei (z. B. ollama.exe) irgendwo unterhalb von dir.
func findFile(dir, name string) string {
	found := ""
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || found != "" {
			return nil
		}
		if !info.IsDir() && strings.EqualFold(info.Name(), name) {
			found = path
			return io.EOF
		}
		return nil
	})
	return found
}

// hiddenCommand startet Programme ohne Konsolenfenster.
func hiddenCommand(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	return cmd
}

func killTree(pid int) {
	if pid <= 0 {
		return
	}
	_ = hiddenCommand("taskkill.exe", "/PID", fmt.Sprint(pid), "/T", "/F").Run()
}

func openFolder(path string) {
	_ = os.MkdirAll(path, 0o755)
	_ = exec.Command("explorer.exe", path).Start()
}

func formatGB(bytes int64) string {
	if bytes < 100_000_000 {
		return strings.Replace(fmt.Sprintf("%.0f MB", float64(bytes)/1e6), ".", ",", 1)
	}
	return strings.Replace(fmt.Sprintf("%.1f GB", float64(bytes)/1e9), ".", ",", 1)
}

func formatDuration(d time.Duration) string {
	d = d.Round(time.Second)
	return fmt.Sprintf("%d:%02d", int(d.Minutes()), int(d.Seconds())%60)
}

func formatInt(n int) string {
	s := fmt.Sprint(n)
	if n < 0 {
		return s
	}
	var out []byte
	for i, c := range []byte(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, '.')
		}
		out = append(out, c)
	}
	return string(out)
}

// crlf wandelt Zeilenumbrüche für Windows-Textfelder um.
func crlf(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.ReplaceAll(text, "\n", "\r\n")
}

func diskFree(path string) int64 {
	kernel := syscall.NewLazyDLL("kernel32.dll")
	proc := kernel.NewProc("GetDiskFreeSpaceExW")
	ptr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return -1
	}
	var free, total, totalFree uint64
	r, _, _ := proc.Call(uintptr(unsafe.Pointer(ptr)), uintptr(unsafe.Pointer(&free)), uintptr(unsafe.Pointer(&total)), uintptr(unsafe.Pointer(&totalFree)))
	if r == 0 {
		return -1
	}
	return int64(free)
}

func writeFileIfChanged(path string, data []byte) error {
	if old, err := os.ReadFile(path); err == nil && string(old) == string(data) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func firstLine(text string, limit int) string {
	text = strings.TrimSpace(text)
	if i := strings.IndexAny(text, "\r\n"); i >= 0 {
		text = text[:i]
	}
	r := []rune(text)
	if len(r) > limit {
		return string(r[:limit]) + "…"
	}
	return text
}
