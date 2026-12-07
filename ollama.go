package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const ollamaHost = "127.0.0.1:11435"
const ollamaAPI = "http://" + ollamaHost + "/api"

type Ollama struct {
	mu    sync.Mutex
	paths Paths
	cmd   *exec.Cmd
	log   *os.File
}

type chatMessage struct {
	Role    string   `json:"role"`
	Content string   `json:"content"`
	Images  []string `json:"images,omitempty"`
}

func (o *Ollama) exe() string { return findFile(o.paths.OllamaDir, "ollama.exe") }

func (o *Ollama) Installed() bool { return o.exe() != "" }

// ModelInstalled prüft das Manifest auf der Platte, ohne dass der Server laufen muss.
func (o *Ollama) ModelInstalled(id string) bool {
	name, tag, _ := strings.Cut(id, ":")
	if tag == "" {
		tag = "latest"
	}
	return exists(filepath.Join(o.paths.OllamaModels, "manifests", "registry.ollama.ai", "library", name, tag))
}

func (o *Ollama) Running() bool {
	client := http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := client.Get(ollamaAPI + "/tags")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

// Ensure startet den Server, falls er noch nicht läuft.
func (o *Ollama) Ensure(ctx context.Context) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.Running() {
		if o.cmd != nil {
			return nil
		}
		// Ein fremder Server auf unserem Port (z. B. aus der alten Skript-Version) kennt den
		// Modellordner nicht. Er wird beendet und durch einen eigenen ersetzt.
		if pid := listenerPID(ollamaHost); pid > 0 {
			killTree(pid)
			for i := 0; i < 20 && o.Running(); i++ {
				time.Sleep(250 * time.Millisecond)
			}
		}
		if o.Running() {
			return errors.New("auf Port 11435 läuft ein fremder Ollama-Server, der sich nicht beenden ließ – bitte im Task-Manager „ollama.exe“ beenden")
		}
	}
	exe := o.exe()
	if exe == "" {
		return errors.New("Ollama ist nicht eingerichtet (siehe Einrichtung)")
	}
	logFile, err := os.Create(filepath.Join(o.paths.Logs, "ollama.log"))
	if err != nil {
		return err
	}
	cmd := hiddenCommand(exe, "serve")
	cmd.Env = append(os.Environ(),
		"OLLAMA_HOST="+ollamaHost,
		"OLLAMA_MODELS="+o.paths.OllamaModels,
		"OLLAMA_CONTEXT_LENGTH=16384",
		"OLLAMA_NO_CLOUD=1",
	)
	// Ollama legt sonst im Benutzerordner (.ollama) ein Schlüsselpaar an – so bleibt alles im Lokal-KI-Ordner.
	home := filepath.Join(o.paths.OllamaDir, "Daten")
	os.MkdirAll(home, 0o755)
	cmd.Env = append(cmd.Env, "USERPROFILE="+home, "HOME="+home)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return fmt.Errorf("Ollama konnte nicht starten: %w", err)
	}
	o.cmd, o.log = cmd, logFile
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-exited:
			return errors.New("Ollama wurde sofort beendet – Protokoll: Programme\\Protokolle\\ollama.log")
		case <-time.After(400 * time.Millisecond):
		}
		if o.Running() {
			return nil
		}
	}
	return errors.New("Ollama antwortet nicht – Protokoll: Programme\\Protokolle\\ollama.log")
}

// listenerPID findet über netstat den Prozess, der auf addr lauscht (sprachunabhängig).
func listenerPID(addr string) int {
	out, err := hiddenCommand("netstat.exe", "-ano", "-p", "tcp").Output()
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 5 && fields[1] == addr && strings.HasSuffix(fields[2], ":0") {
			if pid, err := strconv.Atoi(fields[4]); err == nil {
				return pid
			}
		}
	}
	return 0
}

func (o *Ollama) Stop() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.cmd != nil && o.cmd.Process != nil {
		killTree(o.cmd.Process.Pid)
	}
	if o.log != nil {
		o.log.Close()
	}
	o.cmd, o.log = nil, nil
}

func llmOptions(s LLMSettings) map[string]any {
	opts := map[string]any{
		"temperature":    s.Temperature,
		"top_p":          s.TopP,
		"top_k":          s.TopK,
		"repeat_penalty": s.RepeatPenalty,
		"num_ctx":        s.NumCtx,
	}
	if s.NumPredict > 0 {
		opts["num_predict"] = s.NumPredict
	}
	if s.Seed > 0 {
		opts["seed"] = s.Seed
	}
	return opts
}

type chatStats struct {
	PromptTokens int
	EvalTokens   int
}

func postJSON(ctx context.Context, path string, body any) (*http.Response, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", ollamaAPI+path, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return http.DefaultClient.Do(req)
}

func apiError(resp *http.Response) error {
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 2000))
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(data, &e) == nil && e.Error != "" {
		return errors.New(e.Error)
	}
	return fmt.Errorf("Ollama antwortete mit %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
}

// ChatStream schickt den Verlauf und meldet jedes Textstück über onPart.
func (o *Ollama) ChatStream(ctx context.Context, model string, messages []chatMessage, s LLMSettings, onPart func(content, thinking string)) (chatStats, error) {
	body := map[string]any{
		"model":      model,
		"messages":   messages,
		"stream":     true,
		"think":      s.Think,
		"options":    llmOptions(s),
		"keep_alive": fmt.Sprintf("%dm", s.KeepAlive),
	}
	resp, err := postJSON(ctx, "/chat", body)
	if err != nil {
		return chatStats{}, err
	}
	if resp.StatusCode == 400 && !s.Think {
		// Modelle ohne Denkmodus lehnen das Feld "think" teilweise ab.
		resp.Body.Close()
		delete(body, "think")
		if resp, err = postJSON(ctx, "/chat", body); err != nil {
			return chatStats{}, err
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return chatStats{}, apiError(resp)
	}
	var stats chatStats
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 1024*1024), 16*1024*1024)
	for scanner.Scan() {
		var part struct {
			Message struct {
				Content  string `json:"content"`
				Thinking string `json:"thinking"`
			} `json:"message"`
			Done            bool   `json:"done"`
			Error           string `json:"error"`
			PromptEvalCount int    `json:"prompt_eval_count"`
			EvalCount       int    `json:"eval_count"`
		}
		if json.Unmarshal(scanner.Bytes(), &part) != nil {
			continue
		}
		if part.Error != "" {
			return stats, errors.New(part.Error)
		}
		if part.Message.Content != "" || part.Message.Thinking != "" {
			onPart(part.Message.Content, part.Message.Thinking)
		}
		if part.Done {
			stats.PromptTokens, stats.EvalTokens = part.PromptEvalCount, part.EvalCount
		}
	}
	if err := scanner.Err(); err != nil {
		return stats, err
	}
	return stats, ctx.Err()
}

// Ask liefert eine komplette Antwort ohne Streaming (Übersetzen, Zusammenfassen).
func (o *Ollama) Ask(ctx context.Context, model string, messages []chatMessage, s LLMSettings) (string, error) {
	var out strings.Builder
	_, err := o.ChatStream(ctx, model, messages, s, func(content, _ string) { out.WriteString(content) })
	return strings.TrimSpace(out.String()), err
}

type loadedModel struct {
	Name     string `json:"name"`
	Model    string `json:"model"`
	Size     int64  `json:"size"`
	SizeVRAM int64  `json:"size_vram"`
}

func (o *Ollama) Loaded(ctx context.Context) ([]loadedModel, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", ollamaAPI+"/ps", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var result struct {
		Models []loadedModel `json:"models"`
	}
	err = json.NewDecoder(resp.Body).Decode(&result)
	return result.Models, err
}

func (o *Ollama) Unload(ctx context.Context, model string) {
	resp, err := postJSON(ctx, "/generate", map[string]any{"model": model, "keep_alive": 0})
	if err == nil {
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
}

// UnloadAll räumt den Grafikspeicher, z. B. vor der Bilderzeugung.
func (o *Ollama) UnloadAll(ctx context.Context) {
	if !o.Running() {
		return
	}
	models, err := o.Loaded(ctx)
	if err != nil {
		return
	}
	for _, m := range models {
		o.Unload(ctx, m.Name)
	}
}

// Pull lädt ein Modell und meldet den Fortschritt in Bytes.
func (o *Ollama) Pull(ctx context.Context, model string, progress func(done, total int64, status string)) error {
	resp, err := postJSON(ctx, "/pull", map[string]any{"model": model, "stream": true})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return apiError(resp)
	}
	layers := map[string][2]int64{}
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		var part struct {
			Status    string `json:"status"`
			Digest    string `json:"digest"`
			Total     int64  `json:"total"`
			Completed int64  `json:"completed"`
			Error     string `json:"error"`
		}
		if json.Unmarshal(scanner.Bytes(), &part) != nil {
			continue
		}
		if part.Error != "" {
			return errors.New(part.Error)
		}
		if part.Digest != "" && part.Total > 0 {
			layers[part.Digest] = [2]int64{part.Completed, part.Total}
		}
		var done, total int64
		for _, l := range layers {
			done += l[0]
			total += l[1]
		}
		progress(done, total, part.Status)
		if part.Status == "success" {
			return nil
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return errors.New("Download wurde unerwartet beendet")
}
