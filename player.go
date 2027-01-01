package main

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

//go:embed keys.lua
var keysLua []byte

type QItem struct {
	QID  int   `json:"qid"`
	Song *Song `json:"song"`
}

type State struct {
	Version      string   `json:"version"`
	Author       string   `json:"author"`
	License      string   `json:"license"`
	URL          string   `json:"url"`
	Loading      bool     `json:"loading"`
	LibError     string   `json:"libError"`
	Total        int      `json:"total"`
	Updating     bool     `json:"updating"`
	Progress     string   `json:"progress"`
	Dups         int      `json:"dups"`
	Auto         bool     `json:"auto"`
	Gen          int      `json:"gen"`
	MpvFound     bool     `json:"mpvFound"`
	Now          *QItem   `json:"now"`
	Queue        []QItem  `json:"queue"`
	Pos          float64  `json:"pos"`
	Dur          float64  `json:"dur"`
	Paused       bool     `json:"paused"`
	Volume       int      `json:"volume"`
	Key          int      `json:"key"`
	Tempo        int      `json:"tempo"`
	Audio        string   `json:"audio"` // music = ตัดเสียงร้อง, vocal = มีเสียงร้อง, stereo = เสียงเดิม
	Swapped      bool     `json:"swapped"`
	Full         bool     `json:"full"`
	Screen       int      `json:"screen"`
	Mons         []Mon    `json:"mons"`
	Dual         bool     `json:"dual"`
	CtlScreen    int      `json:"ctlScreen"`
	TextSize     int      `json:"textSize"`
	Folders      []string `json:"folders"`
	ShowFolders  []string `json:"showFolders"`
	HasBg        bool     `json:"hasBg"`
	DataDir      string   `json:"dataDir"`
	OpenSettings int      `json:"openSettings"`
	Toast        string   `json:"toast"`
	ToastN       int      `json:"toastN"`
}

type Mon struct {
	X, Y, W, H int
	Primary    bool
}

type Settings struct {
	V          int             `json:"v"`
	Volume     int             `json:"volume"`
	Audio      string          `json:"audio"`
	Screen     int             `json:"-"` // การตั้งค่าจอเก็บแยกในเครื่อง (screen.json) ไม่ไปกับโฟลเดอร์
	Full       bool            `json:"full"`
	Dual       bool            `json:"-"`
	CtlScreen  int             `json:"-"`
	TextSize   int             `json:"textSize"`
	Folders    []string        `json:"folders"`
	Background string          `json:"background"`
	NoAuto     bool            `json:"noAuto"`
	Swap       map[string]bool `json:"swap"` // เพลงที่ช่องเสียงร้องสลับจากที่ระบุไว้
}

type App struct {
	mu       sync.Mutex
	st       State
	set      Settings
	cfgDir   string
	lib      *Library
	saveSeq  int
	busy     bool // กำลังอ่านหรืออัปเดตฐานข้อมูล
	qid      int
	subs     map[chan []byte]bool
	conn     io.ReadWriteCloser
	req      int
	afReq    int
	noRB     bool
	noticed  bool
	lastTick time.Time
	quitting bool
	ov       Overlay
	url      string
	gone     chan struct{} // ปิดหน้าต่างวิดีโอแล้ว
	stop     chan struct{} // ขอให้โปรแกรมปิดทั้งหมด
	proc     *exec.Cmd     // ตัวเล่นวิดีโอ mpv
	exited   chan struct{} // ปิดเมื่อ mpv จบการทำงาน
}

// screenPref การตั้งค่าจอของเครื่องนี้ เก็บไว้นอกโฟลเดอร์โปรแกรม
type screenPref struct {
	Screen    int  `json:"screen"`
	CtlScreen int  `json:"ctlScreen"`
	Dual      bool `json:"dual"`
}

func (a *App) push() { // ต้องถือ mu อยู่
	a.st.ShowFolders = nil // ใต้โฟลเดอร์โปรแกรมแสดงแบบสั้น เช่น Songs\VIDEO
	for _, f := range a.st.Folders {
		a.st.ShowFolders = append(a.st.ShowFolders, relPath(f))
	}
	b, _ := json.Marshal(a.st)
	for c := range a.subs {
		select {
		case c <- b:
		default:
			select {
			case <-c:
			default:
			}
			select {
			case c <- b:
			default:
			}
		}
	}
}

func (a *App) toast(s string) { a.st.Toast = s; a.st.ToastN++ }

func (a *App) save() {
	a.set.Volume, a.set.Audio, a.set.Screen, a.set.Full = a.st.Volume, a.st.Audio, a.st.Screen, a.st.Full
	a.set.Dual, a.set.CtlScreen, a.set.TextSize, a.set.Folders = a.st.Dual, a.st.CtlScreen, a.st.TextSize, a.st.Folders
	a.set.NoAuto = !a.st.Auto
	out := a.set // เก็บตำแหน่งแบบสัมพัทธ์กับโฟลเดอร์โปรแกรม
	out.Folders = nil
	for _, f := range a.st.Folders {
		out.Folders = append(out.Folders, relPath(f))
	}
	out.Background = relPath(a.set.Background)
	out.Swap = map[string]bool{}
	for k, v := range a.set.Swap {
		out.Swap[relPath(k)] = v
	}
	b, _ := json.MarshalIndent(out, "", "  ")
	p := filepath.Join(a.st.DataDir, "settings.json")
	if os.WriteFile(p+".tmp", b, 0o644) == nil {
		os.Rename(p+".tmp", p)
	}
	sp, _ := json.MarshalIndent(screenPref{a.st.Screen, a.st.CtlScreen, a.st.Dual}, "", "  ")
	os.WriteFile(filepath.Join(a.cfgDir, "screen.json"), sp, 0o644)
}

const inputConf = "CLOSE_WIN script-message kmv quit-ask\n" // กดปิดหน้าต่างวิดีโอ ให้ถามยืนยันก่อน

func (a *App) startMpv() bool { // ต้องถือ mu อยู่
	if a.conn != nil {
		return true
	}
	exe := findMpv()
	a.st.MpvFound = exe != ""
	if exe == "" {
		return false
	}
	ic := filepath.Join(a.cfgDir, "input.conf")
	os.WriteFile(ic, []byte(inputConf), 0o644)
	lua := filepath.Join(a.cfgDir, "keys.lua")
	os.WriteFile(lua, keysLua, 0o644)
	ipc := ipcName()
	fs := "no"
	if a.st.Full {
		fs = "yes"
	}
	args := []string{"--no-config", "--idle=yes", "--force-window=yes", "--no-osc", "--no-input-default-bindings",
		"--input-conf=" + ic, "--script=" + lua, "--image-display-duration=inf", "--auto-window-resize=no", "--window-dragging=no", "--input-ipc-server=" + ipc, "--keep-open=no", "--hwdec=auto-safe",
		"--title=Karaoke MV", "--osd-font=" + osdFont, "--osd-font-size=38", "--osd-bar=no", "--sub-auto=no",
		"--audio-file-auto=no", "--ytdl=no", "--volume-max=130", "--geometry=1280x720", "--cursor-autohide=1000",
		"--log-file=" + filepath.Join(a.cfgDir, "mpv.log"),
		fmt.Sprintf("--volume=%d", a.st.Volume), "--fullscreen=" + fs}
	if a.st.Screen >= 0 {
		args = append(args, fmt.Sprintf("--screen=%d", a.st.Screen), fmt.Sprintf("--fs-screen=%d", a.st.Screen))
	}
	args = append(args, extraMpvArgs()...)
	cmd := exec.Command(exe, args...)
	if err := cmd.Start(); err != nil {
		log.Print("mpv: ", err)
		a.toast("เปิดตัวเล่นวิดีโอไม่ได้: " + err.Error())
		return false
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()
	a.proc, a.exited = cmd, exited
	var c io.ReadWriteCloser
	for i := 0; i < 100; i++ {
		var err error
		if c, err = dialIPC(ipc); err == nil {
			break
		}
		c = nil
		select {
		case <-exited:
			i = 100
		case <-time.After(100 * time.Millisecond):
		}
	}
	if c == nil {
		cmd.Process.Kill()
		a.toast("ตัวเล่นวิดีโอไม่ตอบสนอง")
		return false
	}
	a.conn = c
	go a.readLoop(c)
	for i, p := range []string{"time-pos", "duration", "pause", "fullscreen", "osd-dimensions", "mouse-pos"} {
		a.cmd("observe_property", i+1, p)
	}
	a.ov.last = ""
	if a.st.Now == nil {
		a.background()
	}
	a.draw()
	return true
}

func (a *App) cmd(args ...any) int { return a.cmdNamed(args) }

func (a *App) cmdNamed(args any) int { // ต้องถือ mu อยู่
	if a.conn == nil {
		return 0
	}
	a.req++
	b, _ := json.Marshal(map[string]any{"command": args, "request_id": a.req})
	if _, err := a.conn.Write(append(b, '\n')); err != nil {
		log.Print("ipc write: ", err)
	}
	return a.req
}

func (a *App) readLoop(c io.ReadWriteCloser) {
	r := bufio.NewReader(c)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			break
		}
		var e struct {
			Event  string          `json:"event"`
			Name   string          `json:"name"`
			Data   json.RawMessage `json:"data"`
			Reason string          `json:"reason"`
			Args   []string        `json:"args"`
			Error  string          `json:"error"`
			Req    int             `json:"request_id"`
		}
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		a.mu.Lock()
		a.onEvent(e.Event, e.Name, e.Data, e.Reason, e.Args, e.Error, e.Req)
		a.mu.Unlock()
	}
	c.Close()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.conn == c {
		a.conn = nil
		a.st.Now, a.st.Pos, a.st.Dur = nil, 0, 0
		if !a.quitting {
			a.push()
			close(a.gone)
		}
	}
}

func (a *App) onEvent(ev, name string, data json.RawMessage, reason string, args []string, errStr string, req int) {
	switch ev {
	case "":
		if req != 0 && errStr != "success" {
			if req == a.afReq && !a.noRB {
				a.noRB = true
				a.applyAF()
			} else {
				log.Printf("mpv reply %d: %s", req, errStr)
			}
		}
	case "property-change":
		switch name {
		case "time-pos":
			if string(data) == "null" || a.st.Now == nil {
				return
			}
			json.Unmarshal(data, &a.st.Pos)
			if left := a.st.Dur - a.st.Pos; a.st.Dur > 40 && left < 15 && !a.noticed && len(a.st.Queue) > 0 {
				a.noticed = true
				s := a.st.Queue[0].Song
				a.osd("เพลงต่อไป  "+s.Title+"  —  "+s.Artist, 8000)
			}
			if time.Since(a.lastTick) < 400*time.Millisecond {
				return
			}
			a.lastTick = time.Now()
		case "duration":
			a.st.Dur = 0
			json.Unmarshal(data, &a.st.Dur)
		case "pause":
			json.Unmarshal(data, &a.st.Paused)
		case "fullscreen":
			json.Unmarshal(data, &a.st.Full)
		case "osd-dimensions":
			var d struct{ W, H float64 }
			json.Unmarshal(data, &d)
			if d.H > 0 {
				a.ov.w, a.ov.h = 1080*d.W/d.H, d.H
				a.draw()
			}
			return
		case "mouse-pos":
			var m struct {
				X, Y  float64
				Hover bool
			}
			if json.Unmarshal(data, &m) == nil {
				a.mouseMove(m.X, m.Y, m.Hover)
			}
			return
		}
		a.push()
	case "file-loaded":
		a.applyAF()
		if n := a.st.Now; n != nil {
			a.osd(n.Song.Title+"\n"+n.Song.Artist, 5000)
		}
	case "end-file":
		switch reason {
		case "eof":
			a.next()
		case "error":
			if a.st.Now != nil {
				log.Print("cannot play ", a.st.Now.Song.path)
				a.toast("เปิดไฟล์ไม่ได้: " + a.st.Now.Song.Title)
				a.osd("เปิดไฟล์ไม่ได้  "+a.st.Now.Song.Title, 4000)
				a.next()
			}
		}
	case "client-message":
		if len(args) > 1 && args[0] == "kmv" {
			a.uiKey(args[1], args[2:]...)
		}
	}
}

func (a *App) applyAF() {
	f := "lavfi=[aformat=channel_layouts=stereo"
	if n := a.st.Now; n != nil && a.st.Audio != "stereo" && n.Song.Vocal != "NONE" {
		vocalLeft := n.Song.Vocal == "LEFT"
		if a.st.Swapped {
			vocalLeft = !vocalLeft
		}
		ch := "c0"
		if vocalLeft == (a.st.Audio == "music") {
			ch = "c1"
		}
		f += ",pan=stereo|c0=" + ch + "|c1=" + ch
	}
	if a.st.Key != 0 {
		p := math.Pow(2, float64(a.st.Key)/12)
		if a.noRB {
			f += fmt.Sprintf(",aresample=48000,asetrate=%d,aresample=48000,atempo=%.6f]", int(48000*p), 1/p)
		} else {
			f += fmt.Sprintf("],rubberband=pitch-scale=%.6f", p)
		}
	} else {
		f += "]"
	}
	a.afReq = a.cmd("set_property", "af", f)
}

func (a *App) play(it QItem) {
	if !a.startMpv() {
		a.st.Queue = append([]QItem{it}, a.st.Queue...)
		a.st.Now = nil
		a.push()
		return
	}
	a.st.Now, a.st.Pos, a.st.Dur, a.st.Key, a.st.Tempo, a.noticed = &it, 0, 0, 0, 100, false
	a.st.Swapped = a.set.Swap[it.Song.path]
	lim := func(prop string, v int) {
		if v > 0 {
			a.cmd("set_property", prop, fmt.Sprint(v))
		} else {
			a.cmd("set_property", prop, "none")
		}
	}
	lim("start", it.Song.start)
	lim("end", it.Song.stop)
	a.cmd("set_property", "loop-file", "no")
	a.cmd("set_property", "aid", "auto")
	a.cmd("set_property", "speed", 1.0)
	a.cmd("set_property", "pause", false)
	a.applyAF()
	a.cmd("loadfile", it.Song.path, "replace")
	a.push()
}

func (a *App) next() {
	if len(a.st.Queue) == 0 {
		a.st.Now, a.st.Pos, a.st.Dur = nil, 0, 0
		a.background()
		a.push()
		return
	}
	it := a.st.Queue[0]
	a.st.Queue = append([]QItem{}, a.st.Queue[1:]...)
	a.play(it)
}

func clamp(v, lo, hi int) int { return max(lo, min(hi, v)) }

func (a *App) enqueue(id int, mode string) {
	if a.lib == nil || id < 0 || id >= len(a.lib.songs) {
		return
	}
	a.qid++
	it := QItem{a.qid, a.lib.songs[id]}
	if mode == "now" || (a.st.Now == nil && len(a.st.Queue) == 0) {
		a.play(it)
		return
	}
	if mode == "first" {
		a.st.Queue = append([]QItem{it}, a.st.Queue...)
	} else {
		a.st.Queue = append(a.st.Queue, it)
	}
	if a.st.Now == nil {
		a.next()
		return
	}
	a.osd("จองแล้ว  "+it.Song.Title, 2500)
	a.push()
}

func (a *App) action(act string, v float64) {
	switch act {
	case "next":
		a.next()
	case "restart":
		if a.st.Now != nil {
			a.cmd("seek", a.st.Now.Song.start, "absolute")
			a.cmd("set_property", "pause", false)
		}
	case "play":
		if a.st.Now == nil {
			a.next()
		}
		a.cmd("set_property", "pause", false)
	case "pause":
		a.cmd("set_property", "pause", true)
	case "toggle":
		if a.st.Now == nil {
			a.next()
		} else {
			a.cmd("set_property", "pause", !a.st.Paused)
		}
	case "stop":
		a.st.Now, a.st.Pos, a.st.Dur = nil, 0, 0
		a.background()
	case "rew", "ff":
		if a.st.Now != nil {
			a.cmd("seek", map[string]int{"rew": -10, "ff": 10}[act], "relative")
		}
	case "seek":
		a.cmd("seek", v, "absolute")
	case "key+", "key-", "key0":
		if a.st.Now == nil {
			return
		}
		d := map[string]int{"key+": 1, "key-": -1, "key0": -a.st.Key}[act]
		a.st.Key = clamp(a.st.Key+d, -6, 6)
		a.applyAF()
		a.osd(fmt.Sprintf("คีย์ %+d", a.st.Key), 1500)
	case "tempo+", "tempo-", "tempo0":
		if a.st.Now == nil {
			return
		}
		d := map[string]int{"tempo+": 5, "tempo-": -5, "tempo0": 100 - a.st.Tempo}[act]
		a.st.Tempo = clamp(a.st.Tempo+d, 50, 150)
		a.cmd("set_property", "speed", float64(a.st.Tempo)/100)
		a.osd(fmt.Sprintf("ความเร็ว %d%%", a.st.Tempo), 1500)
	case "vol+", "vol-", "vol":
		n := int(v)
		if act == "vol+" {
			n = a.st.Volume + 5
		} else if act == "vol-" {
			n = a.st.Volume - 5
		}
		a.st.Volume = clamp(n, 0, 130)
		a.cmd("set_property", "volume", a.st.Volume)
		a.osd(fmt.Sprintf("เสียง %d", a.st.Volume), 1200)
		a.save()
	case "vocal":
		if a.st.Audio == "music" {
			a.setAudio("vocal")
		} else {
			a.setAudio("music")
		}
	case "music", "vocalon", "stereo":
		a.setAudio(map[string]string{"music": "music", "vocalon": "vocal", "stereo": "stereo"}[act])
	case "swap":
		if a.st.Now == nil {
			return
		}
		a.st.Swapped = !a.st.Swapped
		if a.st.Swapped {
			a.set.Swap[a.st.Now.Song.path] = true
		} else {
			delete(a.set.Swap, a.st.Now.Song.path)
		}
		a.applyAF()
		a.save()
	case "full", "window":
		a.st.Full = act == "full" && !a.st.Full
		a.cmd("set_property", "fullscreen", a.st.Full)
		a.save()
	case "dual", "screen", "screen+", "ctl", "ctl+", "swapscreens":
		a.setScreens(act, int(v))
	case "remove", "up", "down", "first":
		for i := range a.st.Queue {
			if a.st.Queue[i].QID != int(v) {
				continue
			}
			it := a.st.Queue[i]
			q := append(append([]QItem{}, a.st.Queue[:i]...), a.st.Queue[i+1:]...)
			to := map[string]int{"remove": -1, "up": max(i-1, 0), "down": min(i+1, len(q)), "first": 0}[act]
			if to >= 0 {
				q = append(q[:to], append([]QItem{it}, q[to:]...)...)
			}
			a.st.Queue = q
			break
		}
	case "clear":
		a.st.Queue = []QItem{}
	case "show":
		a.cmd("set_property", "window-minimized", false)
		a.cmd("set_property", "ontop", true)
		a.cmd("set_property", "ontop", false)
	case "recheck":
		a.st.MpvFound = findMpv() != ""
		if a.st.MpvFound {
			a.startMpv()
		}
	case "update":
		a.rebuildLib()
	case "auto":
		a.st.Auto = !a.st.Auto
		a.save()
	case "text", "text+":
		if act == "text+" {
			v = float64((a.st.TextSize + 1) % len(textScale))
		}
		a.st.TextSize = clamp(int(v), 0, len(textScale)-1)
		a.save()
		a.draw()
	case "panel":
		a.showPanel("")
	case "settings":
		a.showPanel("#settings")
	case "opensongs":
		openFolder(a.st.Folders[0])
	case "opendata":
		openFolder(a.st.DataDir)
	case "bgdefault":
		a.set.Background = ""
		a.st.HasBg = a.bgPath() != ""
		if a.st.Now == nil {
			a.background()
		}
		a.save()
	}
	a.push()
}

func (a *App) setAudio(m string) {
	a.st.Audio = m
	a.applyAF()
	a.osd(map[string]string{"music": "ปิดเสียงร้อง", "vocal": "เปิดเสียงร้อง", "stereo": "เสียงต้นฉบับ"}[m], 1500)
	a.save()
}

func (a *App) showPanel(hash string) {
	openUI(a.url+hash, a.cfgDir, a.st.Mons, a.panelScreen(), a.st.Dual, len(a.subs) > 0)
	if hash != "" {
		a.st.OpenSettings++
	}
}

func (a *App) panelScreen() int {
	if a.st.Dual {
		return a.st.CtlScreen
	}
	return a.st.Screen
}

// setScreens จัดการโหมดจอเดียว / แยก 2 จอ
func (a *App) setScreens(act string, v int) {
	a.st.Mons = monitors()
	n := len(a.st.Mons)
	oldV, oldC := a.st.Screen, a.st.CtlScreen
	switch act {
	case "dual":
		if !a.st.Dual && n < 2 {
			a.toast("ต้องต่อจอที่สองก่อน แล้วตั้ง Windows เป็นแบบขยายจอ (Win+P)")
			a.osd("ต้องต่อจอที่สองก่อน แล้วตั้ง Windows เป็นแบบขยายจอ (Win+P)", 5000)
			return
		}
		a.st.Dual = !a.st.Dual
	case "screen":
		a.st.Screen = clamp(v, -1, n-1)
	case "screen+":
		a.st.Screen = (a.st.Screen + 1) % n
	case "ctl":
		a.st.CtlScreen = clamp(v, 0, n-1)
	case "ctl+":
		a.st.CtlScreen = (a.st.CtlScreen + 1) % n
	case "swapscreens":
		a.st.Screen, a.st.CtlScreen = a.st.CtlScreen, a.st.Screen
	}
	a.fixScreens(oldV, oldC)
	if a.st.Dual {
		a.st.Full = true
	}
	a.cmd("set_property", "fullscreen", false)
	if a.st.Screen < 0 {
		a.cmd("set_property", "screen", "default")
		a.cmd("set_property", "fs-screen", "current")
	} else {
		a.cmd("set_property", "screen", a.st.Screen)
		a.cmd("set_property", "fs-screen", a.st.Screen)
	}
	a.cmd("set_property", "fullscreen", a.st.Full)
	if a.st.Dual && (act == "dual" || oldC != a.st.CtlScreen) {
		a.showPanel("")
	}
	a.save()
}

// fixScreens กันไม่ให้สองหน้าต่างไปอยู่จอเดียวกันในโหมด 2 จอ
func (a *App) fixScreens(oldV, oldC int) {
	n := len(a.st.Mons)
	if a.st.Screen >= n {
		a.st.Screen = -1
	}
	if a.st.Dual && n < 2 {
		return
	}
	if !a.st.Dual {
		return
	}
	if a.st.Screen < 0 { // ค่าเริ่มต้น: วิดีโอออกจอเสริม เลือกเพลงที่จอหลัก
		for i, m := range a.st.Mons {
			if m.Primary {
				a.st.CtlScreen = i
			} else if a.st.Screen < 0 {
				a.st.Screen = i
			}
		}
	}
	a.st.Screen, a.st.CtlScreen = clamp(a.st.Screen, 0, n-1), clamp(a.st.CtlScreen, 0, n-1)
	if a.st.Screen == a.st.CtlScreen {
		if a.st.Screen != oldV && oldV >= 0 { // ย้ายวิดีโอไปทับ ให้สลับที่กัน
			a.st.CtlScreen = oldV
		} else if a.st.CtlScreen != oldC && oldC >= 0 {
			a.st.Screen = oldC
		} else {
			a.st.CtlScreen = (a.st.Screen + 1) % n
		}
		if a.st.CtlScreen >= n || a.st.CtlScreen == a.st.Screen {
			a.st.CtlScreen = (a.st.Screen + 1) % n
		}
	}
}
