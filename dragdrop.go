package main

import (
	"os"
	"os/exec"
	"syscall"
	"unsafe"

	"github.com/lxn/walk"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

var (
	shell32                         = windows.NewLazySystemDLL("shell32.dll")
	procSHCreateItemFromParsingName = shell32.NewProc("SHCreateItemFromParsingName")
	procSHDoDragDrop                = shell32.NewProc("SHDoDragDrop")

	iidIShellItem  = windows.GUID{Data1: 0x43826D1E, Data2: 0xE718, Data3: 0x42EE, Data4: [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE}}
	iidIDataObject = windows.GUID{Data1: 0x0000010E, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	bhidDataObject = windows.GUID{Data1: 0xB8C0BD9F, Data2: 0xED24, Data3: 0x455C, Data4: [8]byte{0x83, 0xE6, 0xD5, 0x39, 0x0C, 0x4F, 0xE8, 0xC4}}
	oleInitialized = false
)

const dropEffectCopy = 1

// comCall ruft die Methode mit Index method der COM-Schnittstelle obj auf.
func comCall(obj unsafe.Pointer, method int, args ...uintptr) uintptr {
	vtable := *(**[64]uintptr)(obj)
	r, _, _ := syscall.SyscallN(vtable[method], append([]uintptr{uintptr(obj)}, args...)...)
	return r
}

func comRelease(obj unsafe.Pointer) {
	if obj != nil {
		comCall(obj, 2)
	}
}

// dragFile startet ein Drag & Drop der Datei, wie aus dem Explorer (Desktop, Ordner, Browser, Word …).
func dragFile(owner walk.Window, path string) {
	if path == "" || !exists(path) {
		return
	}
	if !oleInitialized {
		win.OleInitialize()
		oleInitialized = true
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return
	}
	var item unsafe.Pointer
	if hr, _, _ := procSHCreateItemFromParsingName.Call(uintptr(unsafe.Pointer(name)), 0,
		uintptr(unsafe.Pointer(&iidIShellItem)), uintptr(unsafe.Pointer(&item))); hr != 0 || item == nil {
		return
	}
	defer comRelease(item)
	var data unsafe.Pointer
	// IShellItem::BindToHandler ist Methode 3.
	if hr := comCall(item, 3, 0, uintptr(unsafe.Pointer(&bhidDataObject)), uintptr(unsafe.Pointer(&iidIDataObject)), uintptr(unsafe.Pointer(&data))); hr != 0 || data == nil {
		return
	}
	defer comRelease(data)
	var effect uint32
	procSHDoDragDrop.Call(uintptr(owner.Handle()), uintptr(data), 0, dropEffectCopy, uintptr(unsafe.Pointer(&effect)))
}

// showInFolder öffnet den Explorer mit der markierten Datei.
func showInFolder(path string) {
	if path == "" || !exists(path) {
		return
	}
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + path + `"`}
	_ = cmd.Start()
}

// dragSource macht ein Bildfeld ziehbar: Maus drücken und ein Stück bewegen startet das Ziehen.
type dragSource struct {
	owner   walk.Window
	path    func() string
	startX  int
	startY  int
	pressed bool
}

func (d *dragSource) down(x, y int, button walk.MouseButton) {
	if button == walk.LeftButton {
		d.pressed, d.startX, d.startY = true, x, y
	}
}

func (d *dragSource) move(x, y int, button walk.MouseButton) {
	if !d.pressed {
		return
	}
	if button&walk.LeftButton == 0 {
		d.pressed = false
		return
	}
	if abs(x-d.startX)+abs(y-d.startY) < 8 {
		return
	}
	d.pressed = false
	dragFile(d.owner, d.path())
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

var _ = os.Stat
