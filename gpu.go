package main

import (
	"encoding/binary"
	"fmt"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sys/windows/registry"
)

type GPUInfo struct {
	Name  string
	Bytes uint64
}

func (g GPUInfo) GB() float64 { return float64(g.Bytes) / (1 << 30) }

// Small gilt auch, wenn nichts erkannt wurde: lieber langsamer als abstürzen.
func (g GPUInfo) Small() bool { return g.GB() < 7.5 }

func (g GPUInfo) Describe() string {
	name := g.Name
	if name == "" {
		name = "Grafikkarte nicht erkannt"
	}
	if g.Bytes > 0 {
		name += strings.Replace(fmt.Sprintf(" · %.1f GB", g.GB()), ".", ",", 1)
	}
	if g.Small() {
		return name + " · sparsame Einstellungen (Teile laufen im Arbeitsspeicher)"
	}
	return name + " · normale Einstellungen"
}

var fourDigits = regexp.MustCompile(`^\d{4}$`)

// detectGPU liest Name und Grafikspeicher aus der Registry. Das funktioniert für AMD, NVIDIA und Intel.
// presentGPUNames fragt Windows nach den tatsächlich eingebauten Grafikkarten.
// Die Registry enthält auch Einträge von früher eingebauten Karten.
func presentGPUNames() []string {
	cmd := hiddenCommand("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		"Get-CimInstance Win32_VideoController | ForEach-Object { $_.Name }")
	done := make(chan []byte, 1)
	go func() {
		out, _ := cmd.Output()
		done <- out
	}()
	select {
	case out := <-done:
		var names []string
		for _, line := range strings.Split(string(out), "\n") {
			if name := strings.TrimSpace(line); name != "" {
				names = append(names, name)
			}
		}
		return names
	case <-time.After(8 * time.Second):
		if cmd.Process != nil {
			cmd.Process.Kill()
		}
		return nil
	}
}

func detectGPU(present []string) GPUInfo {
	if gpu := detectGPUFiltered(present); gpu.Name != "" || len(present) == 0 {
		return gpu
	}
	// Namen passen nicht zusammen: lieber den größten Registry-Eintrag als gar nichts.
	return detectGPUFiltered(nil)
}

func detectGPUFiltered(present []string) GPUInfo {
	isPresent := func(name string) bool {
		if len(present) == 0 {
			return true
		}
		for _, p := range present {
			if strings.EqualFold(strings.TrimSpace(p), strings.TrimSpace(name)) {
				return true
			}
		}
		return false
	}
	best := GPUInfo{}
	const classKey = `SYSTEM\CurrentControlSet\Control\Class\{4d36e968-e325-11ce-bfc1-08002be10318}`
	root, err := registry.OpenKey(registry.LOCAL_MACHINE, classKey, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return best
	}
	defer root.Close()
	names, err := root.ReadSubKeyNames(-1)
	if err != nil {
		return best
	}
	for _, sub := range names {
		if !fourDigits.MatchString(sub) {
			continue
		}
		key, err := registry.OpenKey(root, sub, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		name, _, _ := key.GetStringValue("DriverDesc")
		var bytes uint64
		if v, _, err := key.GetIntegerValue("HardwareInformation.qwMemorySize"); err == nil {
			bytes = v
		} else if b, _, err := key.GetBinaryValue("HardwareInformation.qwMemorySize"); err == nil && len(b) >= 8 {
			bytes = binary.LittleEndian.Uint64(b)
		} else if v, _, err := key.GetIntegerValue("HardwareInformation.MemorySize"); err == nil {
			bytes = uint64(uint32(v))
		} else if b, _, err := key.GetBinaryValue("HardwareInformation.MemorySize"); err == nil && len(b) >= 4 {
			bytes = uint64(binary.LittleEndian.Uint32(b))
		}
		key.Close()
		if name != "" && isPresent(name) && (best.Name == "" || bytes > best.Bytes) {
			best = GPUInfo{Name: name, Bytes: bytes}
		}
	}
	return best
}
