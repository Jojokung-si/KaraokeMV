package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const osdFont = "Leelawadee UI"

var user32 = syscall.NewLazyDLL("user32.dll")

func init() {
	// ให้พิกัดจอเป็นพิกเซลจริงแม้ตั้งขยายหน้าจอไว้
	if p := user32.NewProc("SetProcessDpiAwarenessContext"); p.Find() == nil {
		p.Call(^uintptr(3)) // PER_MONITOR_AWARE_V2
	} else {
		user32.NewProc("SetProcessDPIAware").Call()
	}
}

type rect struct{ L, T, R, B int32 }
type monInfo struct {
	Size      uint32
	Mon, Work rect
	Flags     uint32
}

var (
	cbMu    sync.Mutex
	cbMons  []Mon
	cbWin   uintptr
	monProc = syscall.NewCallback(func(h, dc uintptr, r uintptr, l uintptr) uintptr {
		mi := monInfo{}
		mi.Size = uint32(unsafe.Sizeof(mi))
		user32.NewProc("GetMonitorInfoW").Call(h, uintptr(unsafe.Pointer(&mi)))
		m := mi.Mon
		cbMons = append(cbMons, Mon{int(m.L), int(m.T), int(m.R - m.L), int(m.B - m.T), mi.Flags&1 != 0})
		return 1
	})
	winProc = syscall.NewCallback(func(h, l uintptr) uintptr {
		if v, _, _ := user32.NewProc("IsWindowVisible").Call(h); v == 0 {
			return 1
		}
		var buf [256]uint16
		user32.NewProc("GetWindowTextW").Call(h, uintptr(unsafe.Pointer(&buf[0])), 256)
		if strings.Contains(syscall.UTF16ToString(buf[:]), panelTitle) {
			cbWin = h
			return 0
		}
		return 1
	})
)

const panelTitle = "Karaoke MV เลือกเพลง"

// monitors เรียงลำดับเดียวกับที่ mpv ใช้ (EnumDisplayMonitors)
func monitors() []Mon {
	cbMu.Lock()
	defer cbMu.Unlock()
	cbMons = nil
	user32.NewProc("EnumDisplayMonitors").Call(0, 0, monProc, 0)
	if len(cbMons) == 0 {
		return []Mon{{0, 0, 1920, 1080, true}}
	}
	return append([]Mon{}, cbMons...)
}

func findPanel() uintptr {
	cbMu.Lock()
	defer cbMu.Unlock()
	cbWin = 0
	user32.NewProc("EnumWindows").Call(winProc, 0)
	return cbWin
}

// placePanel ย้ายหน้าต่างเลือกเพลงไปจอที่กำหนดและยกขึ้นมาอยู่หน้าวิดีโอ
func placePanel(m Mon, maximize bool) bool {
	h := findPanel()
	if h == 0 {
		return false
	}
	show, pos := user32.NewProc("ShowWindow"), user32.NewProc("SetWindowPos")
	w, ht := m.W*4/5, m.H*4/5
	show.Call(h, 9) // SW_RESTORE
	pos.Call(h, ^uintptr(0), uintptr(m.X+(m.W-w)/2), uintptr(m.Y+(m.H-ht)/2), uintptr(w), uintptr(ht), 0x40)
	pos.Call(h, ^uintptr(1), 0, 0, 0, 0, 0x43)
	if maximize {
		show.Call(h, 3) // SW_MAXIMIZE
	}
	user32.NewProc("SetForegroundWindow").Call(h)
	return true
}

func fatal(msg string) {
	t, _ := syscall.UTF16PtrFromString(msg)
	c, _ := syscall.UTF16PtrFromString("Karaoke MV")
	user32.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), 0x10)
	os.Exit(1)
}

func ipcName() string        { return `\\.\pipe\karaokemv-mpv` }
func extraMpvArgs() []string { return nil }

func dialIPC(name string) (io.ReadWriteCloser, error) {
	p, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	// OVERLAPPED: อ่านและเขียนพร้อมกันได้
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil,
		syscall.OPEN_EXISTING, syscall.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), name), nil
}

func firstFile(ps ...string) string {
	for _, p := range ps {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

func findMpv() string {
	d := exeDir()
	c := []string{filepath.Join(d, "mpv.exe"), filepath.Join(d, "mpv", "mpv.exe")}
	for _, e := range []string{"ProgramFiles", "ProgramW6432", "ProgramFiles(x86)", "LOCALAPPDATA"} {
		if b := os.Getenv(e); b != "" {
			for _, s := range []string{`mpv\mpv.exe`, `MPV Player\mpv.exe`, `Programs\mpv\mpv.exe`, `Programs\MPV Player\mpv.exe`, `Microsoft\WinGet\Links\mpv.exe`} {
				c = append(c, filepath.Join(b, s))
			}
		}
	}
	if p := firstFile(c...); p != "" {
		return p
	}
	if p, err := exec.LookPath("mpv.exe"); err == nil {
		return p
	}
	return ""
}

func openUI(url, dir string, mons []Mon, screen int, maximize, open bool) {
	m := mons[0]
	for _, x := range mons {
		if x.Primary {
			m = x
		}
	}
	if screen >= 0 && screen < len(mons) {
		m = mons[screen]
	}
	go func() {
		if open && placePanel(m, maximize) {
			return
		}
		var c []string
		for _, e := range []string{"ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"} {
			c = append(c, filepath.Join(os.Getenv(e), `Microsoft\Edge\Application\msedge.exe`), filepath.Join(os.Getenv(e), `Google\Chrome\Application\chrome.exe`))
		}
		b := firstFile(c...)
		if b == "" {
			exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
			return
		}
		cmd := exec.Command(b, "--app="+url, "--user-data-dir="+filepath.Join(dir, "window"),
			"--no-first-run", "--no-default-browser-check",
			fmt.Sprintf("--window-position=%d,%d", m.X+m.W/10, m.Y+m.H/10), "--window-size=1200,820")
		if cmd.Start() != nil {
			return
		}
		go cmd.Wait()
		for i := 0; i < 60; i++ {
			time.Sleep(250 * time.Millisecond)
			if placePanel(m, maximize) {
				return
			}
		}
	}()
}

func openFolder(p string) { exec.Command("explorer.exe", p).Start() }

// closeUI ปิดทุกโปรเซสของหน้าต่างเลือกเพลง (Edge/Chrome โหมดแอป) ที่เปิดด้วยโฟลเดอร์ตั้งค่านี้
func closeUI(dir string) {
	target := "--user-data-dir=" + filepath.Join(dir, "window")
	ps := `$t=$env:KMV_TARGET; Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -and $_.CommandLine.Contains($t) } | ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }`
	c := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", ps)
	c.Env = append(os.Environ(), "KMV_TARGET="+target)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	c.Run()
}
