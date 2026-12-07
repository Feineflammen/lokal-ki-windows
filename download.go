package main

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Progress meldet Fortschritt an die Oberfläche. phase: "lade", "pruefe", "entpacke".
type Progress func(phase string, done, total int64)

type countingWriter struct {
	w       io.Writer
	done    int64
	total   int64
	phase   string
	report  Progress
	lastOut time.Time
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.done += int64(n)
	if time.Since(c.lastOut) > 200*time.Millisecond {
		c.lastOut = time.Now()
		c.report(c.phase, c.done, c.total)
	}
	return n, err
}

// downloadFile lädt url nach dest. Abgebrochene Downloads werden fortgesetzt.
// Ist sha leer, wird nicht geprüft; size 0 heißt unbekannt.
func downloadFile(ctx context.Context, url, dest string, size int64, sha string, report Progress) error {
	if size > 0 && fileHasSize(dest, size) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	part := dest + ".part"
	var have int64
	if info, err := os.Stat(part); err == nil {
		have = info.Size()
	}
	if size == 0 || have < size {
		req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", "LokalKI/1.0")
		if have > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return fmt.Errorf("Download fehlgeschlagen: %w", err)
		}
		defer resp.Body.Close()
		flags := os.O_CREATE | os.O_WRONLY
		switch resp.StatusCode {
		case http.StatusPartialContent:
			flags |= os.O_APPEND
		case http.StatusOK:
			flags |= os.O_TRUNC
			have = 0
		case http.StatusRequestedRangeNotSatisfiable:
			// Datei ist schon vollständig.
		default:
			return fmt.Errorf("Download fehlgeschlagen: Server antwortete mit %s", resp.Status)
		}
		if resp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
			total := size
			if total == 0 && resp.ContentLength > 0 {
				total = have + resp.ContentLength
			}
			file, err := os.OpenFile(part, flags, 0o644)
			if err != nil {
				return err
			}
			writer := &countingWriter{w: file, done: have, total: total, phase: "lade", report: report}
			_, err = io.CopyBuffer(writer, resp.Body, make([]byte, 1<<20))
			closeErr := file.Close()
			if err != nil {
				return fmt.Errorf("Download unterbrochen (wird beim nächsten Versuch fortgesetzt): %w", err)
			}
			if closeErr != nil {
				return closeErr
			}
		}
	}
	if sha != "" {
		got, err := hashFile(ctx, part, report)
		if err != nil {
			return err
		}
		if !strings.EqualFold(got, sha) {
			os.Remove(part)
			return fmt.Errorf("Prüfsumme von %s stimmt nicht – Datei gelöscht, bitte erneut versuchen", filepath.Base(dest))
		}
	}
	return os.Rename(part, dest)
}

func hashFile(ctx context.Context, path string, report Progress) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, _ := file.Stat()
	hasher := sha256.New()
	writer := &countingWriter{w: hasher, total: info.Size(), phase: "pruefe", report: report}
	buf := make([]byte, 4<<20)
	for {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		n, err := file.Read(buf)
		if n > 0 {
			writer.Write(buf[:n])
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	report("pruefe", info.Size(), info.Size())
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// unzip entpackt archive nach dest und verhindert Pfade außerhalb von dest.
func unzip(ctx context.Context, archive, dest string, report Progress) error {
	reader, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer reader.Close()
	var total, done int64
	for _, f := range reader.File {
		total += int64(f.UncompressedSize64)
	}
	cleanDest := filepath.Clean(dest) + string(os.PathSeparator)
	for _, f := range reader.File {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		target := filepath.Join(dest, filepath.FromSlash(f.Name))
		if !strings.HasPrefix(filepath.Clean(target)+string(os.PathSeparator), cleanDest) && filepath.Clean(target) != filepath.Clean(dest) {
			return fmt.Errorf("ungültiger Pfad im Archiv: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			os.MkdirAll(target, 0o755)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		src, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.Create(target)
		if err != nil {
			src.Close()
			return err
		}
		_, err = io.Copy(out, src)
		src.Close()
		out.Close()
		if err != nil {
			return err
		}
		done += int64(f.UncompressedSize64)
		report("entpacke", done, total)
	}
	return nil
}

// remoteSize fragt die Größe einer Datei per HEAD ab (für Downloads ohne feste Größe).
func remoteSize(ctx context.Context, url string) int64 {
	req, err := http.NewRequestWithContext(ctx, "HEAD", url, nil)
	if err != nil {
		return 0
	}
	req.Header.Set("User-Agent", "LokalKI/1.0")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.ContentLength <= 0 {
		return 0
	}
	return resp.ContentLength
}

// nodeRelease liest die offizielle Prüfsummenliste von nodejs.org und liefert Datei und SHA-256.
func nodeRelease(ctx context.Context) (url, sha string, err error) {
	const base = "https://nodejs.org/dist/latest-v24.x/"
	req, _ := http.NewRequestWithContext(ctx, "GET", base+"SHASUMS256.txt", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 2 && strings.HasSuffix(fields[1], "-win-x64.zip") {
			return base + fields[1], fields[0], nil
		}
	}
	return "", "", errors.New("Node.js-Version nicht gefunden")
}
