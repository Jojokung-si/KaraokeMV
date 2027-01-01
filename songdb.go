package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type songRec struct {
	Code   string `json:"c"`
	Title  string `json:"t"`
	Artist string `json:"a,omitempty"`
	Type   string `json:"s,omitempty"`
	Vocal  string `json:"v,omitempty"`
	Start  int    `json:"b,omitempty"`
	Stop   int    `json:"e,omitempty"`
	Path   string `json:"p"`
	Added  int64  `json:"n,omitempty"`
	Edited bool   `json:"x,omitempty"`
	Snf    int64  `json:"m,omitempty"`
}

// โฟลเดอร์ Data ของโปรแกรมนี้:
//
//	SONG.DBF, SONG.CDX  รูปแบบเดียวกับโปรแกรมเดิม เป็นฐานข้อมูลหลัก
//	KaraokeMV.json      ข้อมูลเสริมที่ DBF เก็บไม่ได้ เช่น ตำแหน่งไฟล์
const sideName = "KaraokeMV.json"

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func writable(dir string) bool {
	if os.MkdirAll(dir, 0o755) != nil {
		return false
	}
	t := filepath.Join(dir, ".kmv-test")
	if os.WriteFile(t, nil, 0o644) != nil {
		return false
	}
	os.Remove(t)
	return true
}

// pickDataDir ใช้โฟลเดอร์ Data ข้างโปรแกรมที่กำลังเปิดเสมอ ไม่กลับไปหาที่อื่น
// ยกเว้นวางไว้ในโฟลเดอร์ของโปรแกรมเดิม จะใช้ชื่ออื่นเพื่อไม่ให้ทับฐานข้อมูลเดิม
func pickDataDir(cfgDir string) string {
	for _, n := range []string{"Data", "Data-KaraokeMV"} {
		d := filepath.Join(exeDir(), n)
		if exists(filepath.Join(d, "SONG.DBF")) && !exists(filepath.Join(d, sideName)) {
			continue
		}
		if writable(d) {
			return d
		}
	}
	d := filepath.Join(cfgDir, "Data") // โฟลเดอร์โปรแกรมเขียนไม่ได้ เช่น Program Files
	os.MkdirAll(d, 0o755)
	return d
}

// relPath เก็บตำแหน่งที่อยู่ใต้โฟลเดอร์โปรแกรมแบบสัมพัทธ์ ย้ายเครื่องหรือเปลี่ยนไดรฟ์แล้วยังใช้ได้
func relPath(p string) string {
	if p != "" && under(p, exeDir()) {
		if r, err := filepath.Rel(exeDir(), p); err == nil {
			return r
		}
	}
	return p
}

func absPath(p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(exeDir(), p)
}

type sideFile struct {
	V     int       `json:"v"`
	Size  int64     `json:"size"`
	Time  int64     `json:"time"`
	Songs []songRec `json:"songs"` // เรียงตามแถวใน DBF
}

func (r songRec) song() *Song {
	return &Song{Code: r.Code, Title: r.Title, Artist: r.Artist, SubType: r.Type, Vocal: r.Vocal,
		start: r.Start, stop: r.Stop, path: absPath(r.Path), Added: r.Added, edited: r.Edited, snfTime: r.Snf, row: -1}
}

func (s *Song) key() string { return strings.ToUpper(s.Code + "|" + s.SubType) }

// openData อ่าน Data\SONG.DBF เป็นหลัก ถ้ามีคนเปลี่ยนไฟล์นี้จากข้างนอก จะยึดตามไฟล์ที่เปลี่ยน
func openData(dir string, folders []string) (l *Library, changed bool, err error) {
	var side sideFile
	b, err := os.ReadFile(filepath.Join(dir, sideName))
	if err != nil {
		return nil, false, err
	}
	if err := json.Unmarshal(b, &side); err != nil {
		return nil, false, err
	}
	dbf := filepath.Join(dir, "SONG.DBF")
	st, err := os.Stat(dbf)
	if err != nil {
		return nil, false, err
	}
	rows, err := readDBF(dbf)
	if err != nil {
		return nil, false, err
	}
	changed = st.Size() != side.Size || st.ModTime().UnixMilli() != side.Time
	l = &Library{}
	if !changed && len(rows) == len(side.Songs) {
		for i, r := range rows {
			s := side.Songs[i].song()
			s.raw, s.row = r.raw, i
			l.songs = append(l.songs, s)
		}
		l.index()
		return l, false, nil
	}
	changed = true
	old := map[string][]*Song{}
	for _, r := range side.Songs {
		s := r.song()
		old[s.key()] = append(old[s.key()], s)
	}
	for _, r := range rows {
		if q := old[r.key()]; len(q) > 0 {
			o := q[0]
			old[r.key()] = q[1:]
			r.path, r.Added, r.snfTime = o.path, o.Added, o.snfTime
			r.edited = o.edited
			if sameField(r.raw, "TITLE", o.Title) {
				r.Title = o.Title
			}
			if sameField(r.raw, "ARTIST", o.Artist) {
				r.Artist = o.Artist
			}
			if o.Vocal == "NONE" {
				r.Vocal = "NONE"
			}
		} else if r.path = findVideo(folders, r); r.path == "" {
			l.missing++
			continue
		}
		if r.Title == "" {
			r.Title = r.Code
		}
		l.songs = append(l.songs, r)
	}
	l.index()
	return l, true, nil
}

// findVideo หาไฟล์ตามโครงสร้างเดิม Songs\VIDEO\<ชนิด>\<ตัวแรกของรหัส>\<รหัส>.*
func findVideo(folders []string, s *Song) string {
	if s.Code == "" || strings.ContainsAny(s.Code+s.SubType, `/\`) {
		return ""
	}
	first := string([]rune(s.Code)[:1])
	for _, f := range folders {
		base := filepath.Join(videoRoot(f), s.SubType, first, s.Code)
		for _, e := range []string{".wmv", ".avi", ".dat", ".mpg", ".mp4", ".mpeg", ".mkv", ".vob"} {
			for _, x := range []string{e, strings.ToUpper(e)} {
				if exists(base + x) {
					return base + x
				}
			}
		}
	}
	return ""
}

var (
	dbWrite sync.Mutex
	saving  sync.WaitGroup
)

// saveSongs เตรียมข้อมูลทันที แล้วเขียนไฟล์เบื้องหลัง
func (a *App) saveSongs() { // ต้องถือ mu อยู่
	ss := append([]*Song{}, a.lib.songs...)
	sort.SliceStable(ss, func(i, j int) bool { // เพลงเดิมคงลำดับแถว เพลงใหม่ต่อท้าย
		x, y := ss[i].row, ss[j].row
		return x >= 0 && (y < 0 || x < y)
	})
	recs := make([][]byte, len(ss))
	side := sideFile{V: 2, Songs: make([]songRec, len(ss))}
	for i, s := range ss {
		recs[i] = s.record()
		s.raw, s.row = recs[i], i
		side.Songs[i] = songRec{s.Code, s.Title, s.Artist, s.SubType, s.Vocal, s.start, s.stop, relPath(s.path), s.Added, s.edited, s.snfTime}
	}
	a.saveSeq++
	seq, dir := a.saveSeq, a.st.DataDir
	saving.Add(1)
	go func() {
		defer saving.Done()
		dbWrite.Lock()
		defer dbWrite.Unlock()
		a.mu.Lock()
		stale := seq != a.saveSeq // มีชุดใหม่กว่ารออยู่แล้ว
		a.mu.Unlock()
		if stale {
			return
		}
		if err := writeData(dir, recs, side); err != nil {
			log.Print("save: ", err)
			a.mu.Lock()
			a.toast("บันทึกฐานข้อมูลไม่ได้: " + err.Error())
			a.osd("บันทึกฐานข้อมูลไม่ได้", 5000)
			a.push()
			a.mu.Unlock()
		}
	}()
}

func writeData(dir string, recs [][]byte, side sideFile) error {
	put := func(name string, b []byte) error {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p+".tmp", b, 0o644); err != nil {
			return err
		}
		return nil
	}
	if err := put("SONG.DBF", buildDBF(recs)); err != nil {
		return err
	}
	if err := put("SONG.CDX", buildCDX(recs)); err != nil {
		return err
	}
	dbf := filepath.Join(dir, "SONG.DBF")
	st, err := os.Stat(dbf + ".tmp")
	if err != nil {
		return err
	}
	side.Size, side.Time = st.Size(), st.ModTime().UnixMilli()
	b, err := json.Marshal(side)
	if err != nil {
		return err
	}
	if err := put(sideName, b); err != nil {
		return err
	}
	bak := filepath.Join(dir, "Backup")
	os.MkdirAll(bak, 0o755)
	for _, n := range []string{"SONG.DBF", "SONG.CDX", sideName} {
		p := filepath.Join(dir, n)
		if exists(p) {
			if err := os.Rename(p, filepath.Join(bak, n)); err != nil {
				return err
			}
		}
		if err := os.Rename(p+".tmp", p); err != nil {
			return err
		}
	}
	return nil
}

// index เรียงและออกเลขประจำแถวใหม่
func (l *Library) index() {
	for _, s := range l.songs {
		s.fold()
	}
	sort.Slice(l.songs, func(i, j int) bool {
		a, b := l.songs[i], l.songs[j]
		if a.lt != b.lt {
			return a.lt < b.lt
		}
		if a.la != b.la {
			return a.la < b.la
		}
		return a.path < b.path
	})
	for i, s := range l.songs {
		s.ID = i
	}
}

func (s *Song) fold() {
	s.lt, s.la, s.lc = strings.ToLower(s.Title), strings.ToLower(s.Artist), strings.ToLower(s.Code)
}

type snfFile struct {
	path string
	time int64
}

type scan struct {
	videos  []string
	snf     map[string]snfFile // path ตัวใหญ่ไม่มีนามสกุล -> ไฟล์ .snf
	bad     []string           // โฟลเดอร์ย่อยที่อ่านไม่ได้
	offline []string           // โฟลเดอร์เพลงที่ไม่พบ เช่น ไม่ได้เสียบฮาร์ดดิสก์
}

func noExt(p string) string { return strings.ToUpper(strings.TrimSuffix(p, filepath.Ext(p))) }

// videoRoot รับได้ทั้ง D:\KARAOKE MV และ D:\KARAOKE MV\Songs\VIDEO
func videoRoot(folder string) string {
	folder = filepath.Clean(folder)
	if v := filepath.Join(folder, "Songs", "VIDEO"); exists(v) {
		return v
	}
	return folder
}

func scanFolders(folders []string) *scan {
	sc := &scan{snf: map[string]snfFile{}}
	seen := map[string]bool{}
	for _, f := range folders {
		if st, err := os.Stat(f); err != nil || !st.IsDir() {
			sc.offline = append(sc.offline, f)
			continue
		}
		filepath.WalkDir(videoRoot(f), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				sc.bad = append(sc.bad, p)
				return nil
			}
			if d.IsDir() {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(p))
			if videoExt[ext] {
				if k := strings.ToUpper(p); !seen[k] {
					seen[k] = true
					sc.videos = append(sc.videos, p)
				}
			} else if ext == ".snf" {
				f := snfFile{path: p}
				if in, err := d.Info(); err == nil {
					f.time = in.ModTime().UnixMilli()
				}
				sc.snf[noExt(p)] = f
			}
			return nil
		})
	}
	return sc
}

// readSongs อ่าน .snf หลายไฟล์พร้อมกัน ผลลัพธ์เรียงตาม paths
func (a *App) readSongs(sc *scan, paths []string) []*Song {
	out := make([]*Song, len(paths))
	var next, done atomic.Int64
	var wg sync.WaitGroup
	a.mu.Lock()
	workers := 8
	if a.st.Now != nil { // กำลังเล่นเพลง อ่านเบาๆ ไม่ให้วิดีโอสะดุด
		workers = 2
	}
	a.mu.Unlock()
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1)) - 1
				if i >= len(paths) {
					return
				}
				f := sc.snf[noExt(paths[i])]
				out[i] = songFromFile(paths[i], f.path)
				out[i].snfTime = f.time
				if f.path == "" {
					out[i].snfTime = -1 // ยังไม่มี .snf ถ้ามาทีหลังจะกลับมาอ่าน
				}
				done.Add(1)
			}
		}()
	}
	fin := make(chan struct{})
	go func() { wg.Wait(); close(fin) }()
	t := time.NewTicker(400 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-fin:
			return out
		case <-t.C:
			a.progress(fmt.Sprintf("อ่านข้อมูลเพลง %d จาก %d", done.Load(), len(paths)))
		}
	}
}

func (a *App) progress(s string) {
	a.mu.Lock()
	a.st.Progress = s
	a.push()
	a.draw()
	a.mu.Unlock()
}

func under(p, dir string) bool {
	p, dir = strings.ToUpper(filepath.Clean(p)), strings.ToUpper(filepath.Clean(dir))
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

var (
	reCode     = regexp.MustCompile(`^[A-Za-z]{0,2}\d{4,}$`)
	reCodeHead = regexp.MustCompile(`^([A-Za-z]{0,2}\d{4,})[\s_-]+(\S.*)$`)
	reParen    = regexp.MustCompile(`^(.*\S)\s*\(([^()]+)\)$`)
)

// parseName แยก รหัส ชื่อเพลง ศิลปิน จากชื่อไฟล์
// รองรับ "ชื่อเพลง - ศิลปิน" "ชื่อเพลง(ศิลปิน)" และมีรหัสนำหน้าได้
func parseName(st string) (code, title, artist string) {
	st = strings.TrimSpace(st)
	if reCode.MatchString(st) {
		return st, st, ""
	}
	if m := reCodeHead.FindStringSubmatch(st); m != nil {
		code, st = m[1], strings.TrimSpace(m[2])
	}
	if t, ar, ok := strings.Cut(st, " - "); ok {
		return code, strings.TrimSpace(t), strings.TrimSpace(ar)
	}
	if m := reParen.FindStringSubmatch(st); m != nil {
		return code, m[1], strings.TrimSpace(m[2])
	}
	return code, st, ""
}

func songFromFile(p, snf string) *Song {
	if snf != "" {
		if s, err := readSNF(snf); err == nil && s.Title != "" {
			s.path = p
			if len(bytes.TrimSpace(getField(s.raw, "FILE_NAME"))) == 0 {
				putField(s.raw, "FILE_NAME", encode874(filepath.Base(p)))
			}
			return s
		}
	}
	c, t, ar := parseName(stem(p))
	return &Song{raw: newRaw(p), row: -1, Code: c, Title: t, Artist: ar, Vocal: "RIGHT", path: p,
		SubType: decode874(getField(newRaw(p), "SUB_TYPE"))}
}

func (a *App) setLib(l *Library) {
	a.lib = l
	a.st.Total = len(l.songs)
	a.st.Gen++
	a.st.Dups = len(l.dupCodes())
	if a.ov.mode == "search" {
		a.runSearch()
	}
}

// loadLib เปิดฐานข้อมูลใน Data ของโปรแกรมนี้ ถ้ายังไม่มีจะสร้างจากไฟล์เพลงเอง
// ไม่อ่านฐานข้อมูลของโปรแกรมเดิม
func (a *App) loadLib() { // ต้องถือ mu อยู่
	if a.busy {
		return
	}
	a.busy = true
	a.st.Loading, a.st.LibError = true, ""
	dir, folders := a.st.DataDir, append([]string{}, a.st.Folders...)
	a.push()
	go func() {
		how, save := "Data", false
		l, changed, err := openData(dir, folders)
		if err == nil && changed {
			how, save = "SONG.DBF changed outside", true
		}
		if err != nil && exists(filepath.Join(dir, sideName)) {
			log.Print("data: ", err)
			if l, _, err = openData(filepath.Join(dir, "Backup"), folders); err == nil {
				how, save = "backup", true
			}
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		a.busy, a.st.Loading = false, false
		if err != nil {
			a.rebuildLib()
			return
		}
		a.setLib(l)
		if save {
			a.saveSongs()
		}
		log.Printf("library: %d songs from %s, data in %s", len(l.songs), how, dir)
		if a.st.Auto {
			a.updateLib(true)
		}
		a.push()
		a.draw()
	}()
}

func assignCodes(songs []*Song) {
	used := map[string]bool{}
	for _, s := range songs {
		used[strings.ToUpper(s.Code)] = true
	}
	seq := 0
	for _, s := range songs {
		for s.Code == "" {
			seq++
			if c := fmt.Sprintf("N%05d", seq); !used[c] {
				s.Code = c
			}
		}
	}
}

// rebuildLib กวาดรายชื่อเดิมทิ้งแล้วสร้างใหม่จาก .snf และวิดีโอในโฟลเดอร์เพลง
// เหลือไว้เฉพาะข้อมูลที่ผู้ใช้แก้เองในโปรแกรมนี้
func (a *App) rebuildLib() { // ต้องถือ mu อยู่
	if a.busy {
		return
	}
	first := len(a.lib.songs) == 0
	a.busy, a.st.Updating, a.st.Loading, a.st.LibError = true, true, first, ""
	a.st.Progress = "กำลังค้นหาไฟล์เพลง"
	folders := append([]string{}, a.st.Folders...)
	if !first {
		a.osd("กำลังอัปเดตรายชื่อเพลงใหม่ทั้งหมด เล่นเพลงต่อได้ตามปกติ", 4000)
	}
	a.push()
	a.draw()
	go func() {
		t0 := time.Now()
		sc := scanFolders(folders)
		var songs []*Song
		partial := len(sc.offline)+len(sc.bad) > 0
		if !partial {
			songs = a.readSongs(sc, sc.videos)
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		a.busy, a.st.Updating, a.st.Loading, a.st.Progress = false, false, false, ""
		if partial && !first { // บางโฟลเดอร์อ่านไม่ได้ อัปเดตเท่าที่อ่านได้ ไม่กวาดทิ้ง
			a.updateLib(false)
			return
		}
		msg := ""
		switch {
		case len(sc.offline) > 0:
			msg = "ไม่พบโฟลเดอร์ " + strings.Join(sc.offline, ", ")
		case len(sc.bad) > 0:
			msg = "อ่านโฟลเดอร์ไม่ได้ " + sc.bad[0]
		case len(songs) == 0:
			show := []string{}
			for _, f := range folders {
				show = append(show, relPath(f))
			}
			msg = "ยังไม่มีเพลงใน " + strings.Join(show, ", ") + "  วางไฟล์เพลงแล้วกด F9"
		}
		if msg != "" {
			if first {
				a.st.LibError = msg
			}
			log.Print("rebuild: ", msg)
		} else {
			old, moved := map[string]*Song{}, map[string]*Song{}
			for _, s := range a.lib.songs {
				old[strings.ToUpper(s.path)] = s
			}
			here := map[string]bool{}
			for _, s := range songs {
				here[strings.ToUpper(s.path)] = true
			}
			for k, s := range old {
				if !here[k] {
					moved[strings.ToUpper(filepath.Base(s.path))] = s
				}
			}
			now, kept, same := time.Now().Unix(), 0, 0
			var fresh []*Song
			for i, s := range songs {
				o := old[strings.ToUpper(s.path)]
				if o == nil {
					b := strings.ToUpper(filepath.Base(s.path))
					o = moved[b]
					delete(moved, b)
				}
				if o != nil {
					same++
					s.Added = o.Added
					if o.edited {
						s.Code, s.Title, s.Artist, s.Vocal, s.edited = o.Code, o.Title, o.Artist, o.Vocal, true
						kept++
					}
					if o.path != s.path && a.set.Swap[o.path] {
						delete(a.set.Swap, o.path)
						a.set.Swap[s.path] = true
					}
				} else if !first {
					s.Added = now
					fresh = append(fresh, s)
				}
				s.row = i
			}
			removed := len(a.lib.songs) - same
			assignCodes(songs)
			l := &Library{songs: songs}
			l.index()
			a.setLib(l)
			a.saveSongs()
			a.save()
			msg = fmt.Sprintf("อัปเดตแล้ว ทั้งหมด %d เพลง", len(songs))
			if len(fresh) > 0 {
				msg += fmt.Sprintf(" เพิ่ม %d เพลง", len(fresh))
			}
			if removed > 0 {
				msg += fmt.Sprintf(" เอาออก %d เพลง", removed)
			}
			if c := l.clashText(fresh); c != "" {
				msg += " " + c
			} else if first && a.st.Dups > 0 {
				msg += fmt.Sprintf(" มีรหัสซ้ำ %d รหัส", a.st.Dups)
			}
			log.Printf("rebuild: %d songs, +%d -%d, kept %d edits, %v, data in %s", len(songs), len(fresh), removed, kept, time.Since(t0).Round(time.Millisecond), a.st.DataDir)
		}
		a.toast(msg)
		a.osd(msg, 6000)
		a.push()
	}()
}

type scanResult struct {
	sc      *scan
	found   map[string]bool
	fresh   []*Song          // วิดีโอที่ยังไม่มีในรายชื่อ
	changed map[string]*Song // .snf ถูกแก้หลังจากที่เคยอ่าน
}

// updateLib เทียบโฟลเดอร์เพลงกับรายชื่อ แล้วเพิ่ม แก้ เอาออก เฉพาะที่เปลี่ยน
// auto = ทำเองตอนเปิดโปรแกรม จะเงียบถ้าไม่มีอะไรเปลี่ยน
func (a *App) updateLib(auto bool) { // ต้องถือ mu อยู่
	if a.busy {
		return
	}
	if len(a.lib.songs) == 0 {
		a.rebuildLib()
		return
	}
	a.busy, a.st.Updating = true, true
	folders := append([]string{}, a.st.Folders...)
	type have struct {
		time   int64
		edited bool
		bare   bool // ชื่อเพลงยังมาจากชื่อไฟล์
	}
	hv := map[string]have{}
	for _, s := range a.lib.songs {
		hv[strings.ToUpper(s.path)] = have{s.snfTime, s.edited, bareName(s)}
	}
	if !auto {
		a.osd("กำลังค้นหาเพลงใหม่ เล่นเพลงต่อได้ตามปกติ", 4000)
	}
	a.push()
	go func() {
		r := scanResult{sc: scanFolders(folders), found: map[string]bool{}, changed: map[string]*Song{}}
		var add, again []string
		for _, p := range r.sc.videos {
			k := strings.ToUpper(p)
			r.found[k] = true
			h, ok := hv[k]
			if !ok {
				add = append(add, p)
			} else if f := r.sc.snf[noExt(p)]; !h.edited && f.time != 0 && f.time != h.time && (h.time != 0 || h.bare) {
				again = append(again, p)
			}
		}
		r.fresh = a.readSongs(r.sc, add)
		for i, s := range a.readSongs(r.sc, again) {
			r.changed[strings.ToUpper(again[i])] = s
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		a.busy, a.st.Updating, a.st.Progress = false, false, ""
		a.applyScan(r, auto)
	}()
}

func (a *App) applyScan(r scanResult, auto bool) {
	l := &Library{}
	keep := append(append([]string{}, r.sc.offline...), r.sc.bad...)
	gone := map[string]*Song{} // ชื่อไฟล์ -> ข้อมูลเดิม เผื่อไฟล์แค่ถูกย้ายที่
	var lost []*Song
	fixed, stamped := 0, false
next:
	for _, s := range a.lib.songs {
		k := strings.ToUpper(s.path)
		if !r.found[k] {
			for _, d := range keep {
				if under(s.path, d) {
					l.songs = append(l.songs, s)
					continue next
				}
			}
			gone[strings.ToUpper(filepath.Base(s.path))] = s
			lost = append(lost, s)
			continue
		}
		if n := r.changed[k]; n != nil {
			s.Code, s.Title, s.Artist, s.SubType, s.Vocal = n.Code, n.Title, n.Artist, n.SubType, n.Vocal
			s.start, s.stop, s.raw, s.snfTime = n.start, n.stop, n.raw, n.snfTime
			fixed++
		} else {
			t := int64(-1)
			if f, ok := r.sc.snf[noExt(s.path)]; ok {
				t = f.time
			}
			if t != s.snfTime {
				s.snfTime, stamped = t, true
			}
		}
		l.songs = append(l.songs, s)
	}
	moved, now := 0, time.Now().Unix()
	for _, s := range r.fresh {
		s.Added = now
		k := strings.ToUpper(filepath.Base(s.path))
		if o := gone[k]; o != nil {
			delete(gone, k)
			if a.set.Swap[o.path] {
				delete(a.set.Swap, o.path)
				a.set.Swap[s.path] = true
			}
			o.path, o.snfTime = s.path, s.snfTime
			s = o
			moved++
		}
		l.songs = append(l.songs, s)
	}
	hold, removed := 0, len(lost)-moved
	if n := len(lost) - moved; auto && n > 50 && n > len(a.lib.songs)/20 { // หายเยอะผิดปกติ ไม่ลบเองโดยไม่ถาม
		for _, s := range lost {
			if !r.found[strings.ToUpper(s.path)] { // ไม่รวมเพลงที่เพิ่งย้ายที่
				l.songs = append(l.songs, s)
			}
		}
		hold, removed = n, 0
	}
	added := len(r.fresh) - moved
	assignCodes(l.songs)
	l.index()
	a.setLib(l)
	a.st.LibError = ""
	var parts []string
	if added > 0 {
		parts = append(parts, fmt.Sprintf("เพิ่ม %d เพลง", added))
	}
	if fixed > 0 {
		parts = append(parts, fmt.Sprintf("แก้ตาม .snf %d เพลง", fixed))
	}
	if removed > 0 {
		parts = append(parts, fmt.Sprintf("เอาออก %d เพลงที่ไม่มีไฟล์แล้ว", removed))
	}
	if hold > 0 {
		parts = append(parts, fmt.Sprintf("ไฟล์หายไป %d เพลง ถ้าลบเองให้กด F9 เพื่อเอาออกจากรายชื่อ", hold))
	}
	var came []*Song
	for _, s := range r.fresh {
		if s.Added == now {
			came = append(came, s)
		}
	}
	if c := l.clashText(came); c != "" {
		parts = append(parts, c)
	}
	msg := "อัปเดตแล้ว " + strings.Join(parts, " ")
	if len(parts) == 0 {
		msg = "อัปเดตแล้ว ไม่มีเพลงใหม่"
	}
	if len(r.sc.offline) > 0 {
		msg += " (ไม่พบโฟลเดอร์ " + strings.Join(r.sc.offline, ", ") + ")"
	}
	if stamped || len(parts) > 0 || moved > 0 {
		a.saveSongs()
	}
	log.Printf("update(auto=%v): +%d ~%d -%d moved %d held %d", auto, added, fixed, removed, moved, hold)
	a.save()
	if !auto || len(parts) > 0 || len(r.sc.offline) > 0 {
		a.toast(msg)
		a.osd(msg, 6000)
	}
	a.push()
}

func (a *App) editSong(id int, old, code, title, artist, vocal string) error {
	if a.busy {
		return errors.New("รอให้อัปเดตเพลงเสร็จก่อน")
	}
	if id < 0 || id >= len(a.lib.songs) || a.lib.songs[id].Code != old {
		return errors.New("รายชื่อเพลงเปลี่ยนไปแล้ว ลองใหม่อีกครั้ง")
	}
	code, title, artist = strings.TrimSpace(code), strings.TrimSpace(title), strings.TrimSpace(artist)
	if code == "" || title == "" {
		return errors.New("ต้องมีรหัสและชื่อเพลง")
	}
	s := a.lib.songs[id]
	if !strings.EqualFold(code, s.Code) {
		for _, o := range a.lib.songs {
			if o != s && strings.EqualFold(o.Code, code) {
				return fmt.Errorf("รหัส %s ใช้กับเพลง %s อยู่แล้ว", code, o.Title)
			}
		}
	}
	s.Code, s.Title, s.Artist, s.edited = code, title, artist, true
	if vocal == "LEFT" || vocal == "RIGHT" || vocal == "NONE" {
		s.Vocal = vocal
	}
	s.fold()
	a.st.Dups = len(a.lib.dupCodes())
	delete(a.set.Swap, s.path)
	a.save()
	if n := a.st.Now; n != nil && n.Song == s {
		a.st.Swapped = false
		a.applyAF()
	}
	a.saveSongs()
	return nil
}

// bareName บอกว่าข้อมูลเพลงยังเป็นค่าที่เดาจากชื่อไฟล์ ไม่ได้มาจาก .snf
func bareName(s *Song) bool {
	_, t, ar := parseName(stem(s.path))
	return s.Title == t && s.Artist == ar
}

// dupCodes คืนรหัสที่มีมากกว่าหนึ่งเพลง
func (l *Library) dupCodes() map[string]int {
	m := map[string]int{}
	for _, s := range l.songs {
		m[strings.ToUpper(s.Code)]++
	}
	for k, n := range m {
		if n < 2 {
			delete(m, k)
		}
	}
	return m
}

type dupSong struct {
	*Song
	Path string `json:"path"`
}

// duplicates คืนเพลงที่รหัสซ้ำ เรียงให้รหัสเดียวกันอยู่ติดกัน
func (l *Library) duplicates(off, lim int) ([]dupSong, int) {
	d := l.dupCodes()
	var r []dupSong
	for _, s := range l.songs {
		if d[strings.ToUpper(s.Code)] > 0 {
			r = append(r, dupSong{s, s.path})
		}
	}
	sort.SliceStable(r, func(i, j int) bool { return r[i].lc < r[j].lc })
	off = min(off, len(r))
	return r[off:min(off+lim, len(r))], len(r)
}

// clashText เตือนเฉพาะรหัสซ้ำที่เกิดจากเพลงที่เพิ่งเข้ามา ของเดิมดูได้จากปุ่มรหัสซ้ำ
func (l *Library) clashText(fresh []*Song) string {
	dups := l.dupCodes()
	var c []string
	for _, s := range fresh {
		if k := strings.ToUpper(s.Code); dups[k] > 0 && !slices.Contains(c, k) {
			c = append(c, k)
		}
	}
	if len(c) == 0 {
		return ""
	}
	log.Printf("duplicate codes: %v", c)
	t := "ระวัง รหัสซ้ำกับเพลงอื่น " + strings.Join(c[:min(len(c), 3)], ", ")
	if len(c) > 3 {
		t += fmt.Sprintf(" และอีก %d รหัส", len(c)-3)
	}
	return t
}
