package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

//go:embed index.html
var page []byte

const port = 47831

func main() {
	url := fmt.Sprintf("http://127.0.0.1:%d/", port)
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}
	dir = filepath.Join(dir, "KaraokeMV")
	os.MkdirAll(dir, 0o755)

	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		c := http.Client{Timeout: 2 * time.Second}
		if r, e := c.Get(url + "ping"); e == nil {
			b, _ := io.ReadAll(r.Body)
			r.Body.Close()
			if string(b) == "karaokemv" { // เปิดอยู่แล้ว เรียกหน้าต่างเดิมขึ้นมา
				q, _ := http.NewRequest("POST", url+"do", strings.NewReader(`{"act":"show"}`))
				q.Header.Set("X-KMV", "1")
				q.Header.Set("Origin", strings.TrimSuffix(url, "/"))
				if r, e := c.Do(q); e == nil {
					r.Body.Close()
				}
				return
			}
		}
		fatal("เปิดโปรแกรมไม่ได้ พอร์ต " + strconv.Itoa(port) + " ถูกใช้อยู่")
	}
	if f, err := os.Create(filepath.Join(dir, "karaokemv.log")); err == nil {
		log.SetOutput(f)
	}

	mons := monitors()
	a := &App{cfgDir: dir, lib: &Library{}, subs: map[chan []byte]bool{}, url: url, gone: make(chan struct{})}
	a.st.DataDir = pickDataDir(dir)
	a.loadSettings()
	if a.set.V < 2 { // รุ่นแรกแยกหน้าเลือกเพลงกับวิดีโอคนละหน้าต่าง
		a.set.Screen, a.set.Full = -1, true
	}
	a.set.V = 3
	if a.set.Screen >= len(mons) {
		a.set.Screen = -1
	}
	olds, _ := filepath.Glob(filepath.Join(a.st.DataDir, "background-*")) // ภาพที่เลิกใช้แล้ว เป็นสำเนาของโปรแกรมนี้เอง
	for _, o := range olds {
		if o != a.set.Background {
			os.Remove(o)
		}
	}
	for i, f := range a.set.Folders { // แสดง path ที่ค้นหาจริง เช่น D:\KARAOKE MV\Songs\VIDEO
		a.set.Folders[i] = videoRoot(f)
	}
	a.st = State{Version: appVersion, Author: appAuthor, License: appLicense, URL: appURL, DataDir: a.st.DataDir, Auto: !a.set.NoAuto, Dual: a.set.Dual && len(mons) > 1, CtlScreen: a.set.CtlScreen, TextSize: a.set.TextSize, Folders: a.set.Folders, HasBg: a.bgPath() != "", Volume: a.set.Volume, Audio: a.set.Audio, Screen: a.set.Screen, Full: a.set.Full,
		Mons: mons, Queue: []QItem{}, Tempo: 100, MpvFound: findMpv() != ""}
	lost := make(chan struct{}, 1)
	a.stop = lost
	go http.Serve(ln, a.routes(lost))
	a.mu.Lock()
	a.fixScreens(-1, -1)
	a.loadLib()
	ok := a.startMpv()
	a.mu.Unlock()
	go a.tick()
	a.mu.Lock()
	if !ok || a.st.Dual { // ยังไม่มี mpv: เปิดหน้าแนะนำการติดตั้ง
		a.showPanel("")
	}
	a.mu.Unlock()
	zero := time.Now()
	check := time.NewTicker(5 * time.Second)
loop:
	for {
		select {
		case <-a.gone:
			break loop
		case <-lost:
			break loop
		case <-check.C:
			a.mu.Lock()
			if len(a.subs) > 0 || a.conn != nil {
				zero = time.Now()
			}
			a.mu.Unlock()
			if time.Since(zero) > 60*time.Second {
				break loop
			}
		}
	}
	a.mu.Lock()
	a.quitting = true
	a.save()
	a.cmd("quit")
	exited, proc := a.exited, a.proc
	a.mu.Unlock()
	if exited != nil { // ปิดตัวเล่นวิดีโอให้จบจริง ถ้าไม่ยอมจบภายใน 3 วินาทีให้บังคับปิด
		select {
		case <-exited:
		case <-time.After(3 * time.Second):
			if proc != nil {
				proc.Process.Kill()
			}
		}
	}
	closeUI(a.cfgDir) // ปิดหน้าต่างเลือกเพลงที่เปิดจากโปรแกรมนี้ด้วย
	saving.Wait()     // รอเขียนฐานข้อมูลให้เสร็จก่อนปิด
}

func (a *App) routes(quit chan struct{}) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(page)
	})
	mux.HandleFunc("GET /ping", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "karaokemv") })
	mux.HandleFunc("GET /search", func(w http.ResponseWriter, r *http.Request) {
		off, _ := strconv.Atoi(r.FormValue("off"))
		a.mu.Lock()
		var s any
		var n int
		if r.FormValue("dup") == "1" {
			s, n = a.lib.duplicates(max(off, 0), 100)
		} else if r.FormValue("new") == "1" {
			s, n = a.lib.newest(max(off, 0), 100)
		} else {
			s, n, _ = a.lib.search(r.FormValue("q"), r.FormValue("artist"), max(off, 0), 100)
		}
		b, _ := json.Marshal(map[string]any{"songs": s, "total": n})
		a.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Write(b)
	})
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		c := make(chan []byte, 1)
		a.mu.Lock()
		a.subs[c] = true
		a.push()
		a.mu.Unlock()
		defer func() { a.mu.Lock(); delete(a.subs, c); a.mu.Unlock() }()
		for {
			select {
			case b := <-c:
				if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
					return
				}
			case <-time.After(15 * time.Second):
				io.WriteString(w, ": .\n\n")
			case <-r.Context().Done():
				return
			}
			w.(http.Flusher).Flush()
		}
	})
	mux.HandleFunc("POST /do", func(w http.ResponseWriter, r *http.Request) {
		var m struct {
			Act                        string  `json:"act"`
			V                          float64 `json:"v"`
			Mode                       string  `json:"mode"`
			S                          string  `json:"s"`
			Code, Title, Artist, Vocal string
			Folders                    []string
		}
		if json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&m) != nil {
			http.Error(w, "bad", 400)
			return
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		switch m.Act {
		case "add":
			if i := int(m.V); i >= 0 && i < len(a.lib.songs) && a.lib.songs[i].Code == m.S {
				a.enqueue(i, m.Mode)
			}
		case "edit":
			if err := a.editSong(int(m.V), m.S, m.Code, m.Title, m.Artist, m.Vocal); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			a.st.Gen++
			a.push()
		case "folders":
			var f []string
			for _, p := range m.Folders {
				if p = strings.Trim(strings.TrimSpace(p), `"`); p != "" {
					f = append(f, p)
				}
			}
			if len(f) == 0 {
				http.Error(w, "ต้องมีอย่างน้อยหนึ่งโฟลเดอร์", 400)
				return
			}
			if a.busy {
				http.Error(w, "รอให้อัปเดตเพลงเสร็จก่อน", 400)
				return
			}
			for i := range f {
				f[i] = videoRoot(absPath(f[i]))
			}
			if len(f) == 1 && f[0] == localSongs() {
				os.MkdirAll(f[0], 0o755)
			}
			a.st.Folders = f
			a.save()
			a.rebuildLib()
			a.push()
		case "exit":
			select {
			case quit <- struct{}{}:
			default:
			}
		default:
			a.action(m.Act, m.V)
		}
	})
	mux.HandleFunc("POST /background", func(w http.ResponseWriter, r *http.Request) {
		ext := strings.ToLower(filepath.Ext(r.FormValue("name")))
		if !imageExt[ext] && !videoExt[ext] {
			http.Error(w, "ใช้ได้เฉพาะไฟล์รูปหรือวิดีโอ", 400)
			return
		}
		p := filepath.Join(a.st.DataDir, fmt.Sprintf("background-%d%s", time.Now().UnixMilli(), ext))
		f, err := os.Create(p)
		if err == nil {
			_, err = io.Copy(f, http.MaxBytesReader(w, r.Body, 1<<30))
			if e := f.Close(); err == nil {
				err = e
			}
		}
		if err != nil {
			os.Remove(p)
			http.Error(w, "บันทึกภาพไม่ได้: "+err.Error(), 500)
			return
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		old := a.set.Background
		a.set.Background, a.st.HasBg = p, true
		if a.st.Now == nil {
			a.background()
		}
		a.save()
		a.push()
		if old != "" && under(old, a.st.DataDir) {
			time.AfterFunc(5*time.Second, func() { os.Remove(old) })
		}
	})
	host := fmt.Sprintf("127.0.0.1:%d", port)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// รับเฉพาะคำสั่งจากหน้าต่างของโปรแกรมเอง ไม่รับจากเว็บอื่น
		if r.Host != host || (r.Method == "POST" && (r.Header.Get("X-KMV") != "1" || r.Header.Get("Origin") != "http://"+host)) {
			http.Error(w, "forbidden", 403)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

var imageExt = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".bmp": true, ".gif": true}

func exeDir() string { p, _ := os.Executable(); return filepath.Dir(p) }

// loadSettings อ่านการตั้งค่าใน Data ข้างโปรแกรม
// เปิดจากโฟลเดอร์ใหม่ครั้งแรกจะยกค่าทั่วไป (เสียง จอ ภาพพื้นหลัง) จากที่เคยใช้ในเครื่องนี้มาให้
// แต่ถ้ามีโฟลเดอร์ Songs ข้างโปรแกรม จะใช้เพลงในนั้นอย่างเดียว
func (a *App) loadSettings() {
	a.set = Settings{Volume: 100, Audio: "music", Full: true, Screen: -1, TextSize: 1}
	if b, err := os.ReadFile(filepath.Join(a.st.DataDir, "settings.json")); err == nil && json.Unmarshal(b, &a.set) == nil {
		for i := range a.set.Folders {
			a.set.Folders[i] = absPath(a.set.Folders[i])
		}
		a.set.Background = absPath(a.set.Background)
		sw := map[string]bool{}
		for k, v := range a.set.Swap {
			sw[absPath(k)] = v
		}
		a.set.Swap = sw
	} else {
		if b, err := os.ReadFile(filepath.Join(a.cfgDir, "settings.json")); err == nil {
			json.Unmarshal(b, &a.set)
		}
		if bg := a.set.Background; bg != "" && !under(bg, a.st.DataDir) {
			a.set.Background = ""
			if data, err := os.ReadFile(bg); err == nil {
				p := filepath.Join(a.st.DataDir, filepath.Base(bg))
				if os.WriteFile(p, data, 0o644) == nil {
					a.set.Background = p
				}
			}
		}
		a.set.Folders, a.set.Swap = nil, nil // ไม่จำโฟลเดอร์เพลงข้ามที่ ให้เริ่มจาก Songs ข้างโปรแกรมเสมอ
	}
	if a.set.V < 3 && !exists(filepath.Join(a.st.DataDir, sideName)) {
		a.set.Folders = nil // รุ่นก่อนยก path จากที่อื่นมาใส่ให้เอง
	}
	if len(a.set.Folders) == 0 {
		a.set.Folders = []string{localSongs()}
	}
	if len(a.set.Folders) == 1 && a.set.Folders[0] == localSongs() {
		os.MkdirAll(localSongs(), 0o755)
	}
	if a.set.Swap == nil {
		a.set.Swap = map[string]bool{}
	}
	// การตั้งค่าจอเป็นของเครื่องนี้เท่านั้น ไม่อ่านจาก settings.json ที่อาจถูกคัดลอกมาจากเครื่องอื่น
	a.set.Screen, a.set.CtlScreen, a.set.Dual = -1, 0, false
	if b, err := os.ReadFile(filepath.Join(a.cfgDir, "screen.json")); err == nil {
		var p screenPref
		if json.Unmarshal(b, &p) == nil {
			a.set.Screen, a.set.CtlScreen, a.set.Dual = p.Screen, p.CtlScreen, p.Dual
		}
	}
}

// localSongs คือที่วางเพลงมาตรฐาน อยู่ข้างโปรแกรม
func localSongs() string { return filepath.Join(exeDir(), "Songs", "VIDEO") }
