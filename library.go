package main

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Song คือหนึ่งเพลง ข้อมูลมาจาก Data\SONG.DBF หรือไฟล์ .snf
type Song struct {
	ID      int    `json:"id"`
	Code    string `json:"code"`
	Title   string `json:"title"`
	Artist  string `json:"artist"`
	SubType string `json:"type"`
	Vocal   string `json:"vocal"` // LEFT / RIGHT = ช่องที่มีเสียงร้อง, NONE = ไม่แยกช่อง
	Added   int64  `json:"-"`
	edited  bool   // ผู้ใช้แก้เองในโปรแกรมนี้ ไม่ให้ .snf มาทับ
	snfTime int64  // เวลาแก้ไขของไฟล์ .snf ที่อ่านมา
	raw     []byte // แถวเต็มใน SONG.DBF รวมช่องที่หน้าจอไม่ได้แสดง
	row     int    // ลำดับใน SONG.DBF
	start   int
	stop    int
	path    string
	lt, la  string // ตัวพิมพ์เล็กสำหรับค้นหา
	lc      string
}

type Library struct {
	songs   []*Song
	missing int
}

// decode874 แปลง Windows-874 (ภาษาไทย) เป็น UTF-8
func decode874(b []byte) string {
	var sb strings.Builder
	for _, c := range b {
		switch {
		case c == 0:
		case c < 0x80:
			sb.WriteByte(c)
		case c >= 0xA1 && c <= 0xDA, c >= 0xDF && c <= 0xFB:
			sb.WriteRune(rune(c-0xA1) + 0x0E01)
		case c == 0x80:
			sb.WriteRune('€')
		case c == 0x85:
			sb.WriteRune('…')
		case c == 0x91:
			sb.WriteRune('‘')
		case c == 0x92:
			sb.WriteRune('’')
		case c == 0x93:
			sb.WriteRune('“')
		case c == 0x94:
			sb.WriteRune('”')
		case c == 0x96, c == 0x97:
			sb.WriteRune('–')
		default:
			sb.WriteByte(' ')
		}
	}
	return strings.TrimSpace(sb.String())
}

func readDBF(path string) ([]*Song, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(b) < 65 {
		return nil, errors.New("SONG.DBF เสียหาย")
	}
	n := int(binary.LittleEndian.Uint32(b[4:8]))
	hdr := int(binary.LittleEndian.Uint16(b[8:10]))
	rl := int(binary.LittleEndian.Uint16(b[10:12]))
	if rl == 0 || hdr > len(b) {
		return nil, errors.New("SONG.DBF เสียหาย")
	}
	type fld struct{ off, n int }
	fields := map[string]fld{}
	off := 1
	for p := 32; p+32 <= hdr && b[p] != 13; p += 32 {
		name := strings.TrimRight(string(b[p:p+11]), "\x00")
		if i := strings.IndexByte(name, 0); i >= 0 {
			name = name[:i]
		}
		fields[name] = fld{off, int(b[p+16])}
		off += int(b[p+16])
	}
	if off > rl {
		return nil, errors.New("SONG.DBF เสียหาย")
	}
	for _, k := range []string{"CODE", "TITLE", "ARTIST"} {
		if _, ok := fields[k]; !ok {
			return nil, errors.New("SONG.DBF ไม่มีช่อง " + k)
		}
	}
	var out []*Song
	for i := 0; i < n && hdr+(i+1)*rl <= len(b); i++ {
		rec := b[hdr+i*rl : hdr+(i+1)*rl]
		if rec[0] == '*' { // ถูกลบแล้ว
			continue
		}
		get := func(k string) string {
			f, ok := fields[k]
			if !ok {
				return ""
			}
			return decode874(rec[f.off : f.off+f.n])
		}
		num := func(k string) int { v, _ := strconv.Atoi(get(k)); return v }
		s := &Song{Code: get("CODE"), Title: get("TITLE"), Artist: get("ARTIST"),
			SubType: strings.ToUpper(get("SUB_TYPE")), Vocal: strings.ToUpper(get("VOCAL_CHN")),
			start: num("START_TIME"), stop: num("STOP_TIME")}
		if s.Code == "" {
			continue
		}
		s.row = i
		if rl == recLen && hdr == hdrLen {
			s.raw = append([]byte{}, rec...)
		}
		out = append(out, s)
	}
	return out, nil
}

func readSNF(path string) (*Song, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok {
			m[strings.ToUpper(strings.TrimSpace(k))] = decode874([]byte(v))
		}
	}
	num := func(k string) int { v, _ := strconv.Atoi(m[k]); return v }
	// ใช้ชื่อไฟล์เป็นรหัส เพราะ CODE ใน .snf บางไฟล์ตัดเลข 0 นำหน้าทิ้ง
	return &Song{raw: rawFromSNF(b, strings.TrimSuffix(path, filepath.Ext(path))+".avi"), row: -1, Code: stem(path), Title: m["TITLE"], Artist: m["ARTIST"],
		SubType: strings.ToUpper(m["SUB_TYPE"]), Vocal: strings.ToUpper(m["VOCAL_CHANNEL"]),
		start: num("START_TIME"), stop: num("STOP_TIME")}, nil
}

func stem(p string) string {
	b := filepath.Base(p)
	return strings.TrimSuffix(b, filepath.Ext(b))
}

var videoExt = map[string]bool{".avi": true, ".dat": true, ".wmv": true, ".mpg": true, ".mpeg": true,
	".mp4": true, ".mkv": true, ".vob": true, ".flv": true, ".mov": true, ".asf": true, ".m4v": true, ".ts": true, ".webm": true}

// แป้นเกษมณี: ช่วยกรณีลืมเปลี่ยนภาษา
var kedmanee = func() map[rune]rune {
	en := []rune("1234567890-=qwertyuiop[]\\asdfghjkl;'zxcvbnm,./" + "!@#$%^&*()_+QWERTYUIOP{}|ASDFGHJKL:\"ZXCVBNM<>?")
	th := []rune("ๅ/-ภถุึคตจขชๆไำพะัีรนยบลฃฟหกดเ้่าสวงผปแอิืทมใฝ" + "+๑๒๓๔ู฿๕๖๗๘๙๐\"ฎฑธํ๊ณฯญฐ,ฅฤฆฏโฌ็๋ษศซ.()ฉฮฺ์?ฒฬฦ")
	m := map[rune]rune{}
	for i := range en {
		m[en[i]] = th[i]
	}
	return m
}()

func toThaiKeys(q string) string {
	return strings.Map(func(r rune) rune {
		if t, ok := kedmanee[r]; ok {
			return t
		}
		return r
	}, q)
}

func (l *Library) search(q, artist string, off, lim int) ([]*Song, int, string) {
	r := l.find(q, artist)
	used := q
	if len(r) == 0 && q != "" {
		if t := toThaiKeys(q); t != q {
			if r2 := l.find(t, artist); len(r2) > 0 {
				r, used = r2, t
			}
		}
	}
	if len(r) == 0 && q != "" { // พิมพ์รหัสหรือชื่ออังกฤษทั้งที่แป้นเป็นไทย
		if t := toEnglishKeys(q); t != q {
			if r2 := l.find(t, artist); len(r2) > 0 {
				r, used = r2, t
			}
		}
	}
	n := len(r)
	if off > n {
		off = n
	}
	if off+lim > n {
		lim = n - off
	}
	return r[off : off+lim], n, used
}

// newest คืนเพลงที่เพิ่มจากการอัปเดต ใหม่สุดก่อน
func (l *Library) newest(off, lim int) ([]*Song, int) {
	var r []*Song
	for _, s := range l.songs {
		if s.Added > 0 {
			r = append(r, s)
		}
	}
	sort.SliceStable(r, func(i, j int) bool { return r[i].Added > r[j].Added })
	off = min(off, len(r))
	return r[off:min(off+lim, len(r))], len(r)
}

func (l *Library) find(q, artist string) []*Song {
	q = strings.ToLower(strings.TrimSpace(q))
	toks := strings.Fields(q)
	type hit struct {
		s *Song
		r int
	}
	var hits []hit
next:
	for _, s := range l.songs {
		if artist != "" && s.Artist != artist {
			continue
		}
		for _, t := range toks {
			if !strings.Contains(s.lt, t) && !strings.Contains(s.la, t) && !strings.HasPrefix(s.lc, t) {
				continue next
			}
		}
		r := 6
		switch {
		case q == "":
		case s.lc == q:
			r = 0
		case s.lt == q:
			r = 1
		case strings.HasPrefix(s.lt, q):
			r = 2
		case strings.HasPrefix(s.lc, q):
			r = 3
		case strings.HasPrefix(s.la, q):
			r = 4
		case strings.Contains(s.lt, q):
			r = 5
		}
		hits = append(hits, hit{s, r})
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].r < hits[j].r })
	out := make([]*Song, len(hits))
	for i, h := range hits {
		out[i] = h.s
	}
	return out
}

var qwerty = func() map[rune]rune {
	m := map[rune]rune{}
	for e, t := range kedmanee {
		if t >= 0x0E01 {
			m[t] = e
		}
	}
	m['/'], m['-'] = '2', '3'
	return m
}()

func toEnglishKeys(q string) string {
	return strings.Map(func(r rune) rune {
		if t, ok := qwerty[r]; ok {
			return t
		}
		return r
	}, q)
}
