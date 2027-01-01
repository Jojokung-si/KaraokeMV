package main

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// รูปแบบ SONG.DBF / SONG.CDX เดียวกับโปรแกรมเดิม (FoxPro)

//go:embed song_header.bin
var dbfHeader []byte // ส่วนหัวที่บอกชื่อและขนาดช่องข้อมูล ไม่มีข้อมูลเพลง

const (
	recLen = 721
	hdrLen = 737
)

type dbfField struct {
	off, n int
	num    bool
}

var dbfFields = func() map[string]dbfField {
	m := map[string]dbfField{}
	off := 1
	for p := 32; dbfHeader[p] != 13; p += 32 {
		name := string(dbfHeader[p : p+bytes.IndexByte(dbfHeader[p:p+11], 0)])
		n := int(dbfHeader[p+16])
		m[name] = dbfField{off, n, dbfHeader[p+11] == 'N'}
		off += n
	}
	return m
}()

func encode874(s string) []byte {
	var b []byte
	for _, r := range s {
		switch {
		case r < 0x80:
			b = append(b, byte(r))
		case r >= 0x0E01 && r <= 0x0E3A, r >= 0x0E3F && r <= 0x0E5B:
			b = append(b, byte(r-0x0E01+0xA1))
		case r == '€':
			b = append(b, 0x80)
		case r == '…':
			b = append(b, 0x85)
		case r == '‘':
			b = append(b, 0x91)
		case r == '’':
			b = append(b, 0x92)
		case r == '“':
			b = append(b, 0x93)
		case r == '”':
			b = append(b, 0x94)
		case r == '–', r == '—':
			b = append(b, 0x96)
		default:
			b = append(b, '?')
		}
	}
	return b
}

func getField(raw []byte, k string) []byte {
	f := dbfFields[k]
	return raw[f.off : f.off+f.n]
}

func putField(raw []byte, k string, v []byte) {
	f := dbfFields[k]
	d := raw[f.off : f.off+f.n]
	v = bytes.TrimSpace(bytes.Trim(v, "\x00"))
	if len(v) > f.n {
		if f.num {
			return
		}
		v = v[:f.n]
	}
	for i := range d {
		d[i] = ' '
	}
	if f.num {
		copy(d[f.n-len(v):], v)
	} else {
		copy(d, v)
	}
}

// sameField บอกว่าข้อความ s เมื่อเก็บลงช่อง k แล้วตรงกับที่มีอยู่หรือไม่
func sameField(raw []byte, k, s string) bool {
	t := make([]byte, recLen)
	putField(t, k, encode874(s))
	return bytes.Equal(getField(t, k), getField(raw, k)) || decode874(getField(raw, k)) == s
}

func newRaw(path string) []byte {
	raw := bytes.Repeat([]byte{' '}, recLen)
	ext := strings.ToUpper(strings.TrimPrefix(filepath.Ext(path), "."))
	if ext == "DAT" {
		ext = "VCD"
	}
	for k, v := range map[string]string{"TYPE": "VIDEO", "SUB_TYPE": ext, "KEY": "C", "TEMPO": "0", "LENGTH": "0.00",
		"ART_TYPE": "M", "RHYTHM": "0", "LANGUAGE": "THAI", "YEAR": "0", "VOCAL_CHN": "RIGHT",
		"START_TIME": "0", "STOP_TIME": "0", "AUDIO_VOL": "0"} {
		putField(raw, k, []byte(v))
	}
	putField(raw, "FILE_NAME", encode874(filepath.Base(path)))
	return raw
}

// rawFromSNF เติมทุกช่องจากไฟล์ .snf ให้เหมือนที่โปรแกรมเดิมเก็บ
func rawFromSNF(b []byte, path string) []byte {
	raw := newRaw(path)
	names := map[string]string{"ARTIST_TYPE": "ART_TYPE", "VOCAL_CHANNEL": "VOCAL_CHN"}
	for _, l := range bytes.Split(b, []byte("\n")) {
		k, v, ok := bytes.Cut(l, []byte("="))
		if !ok {
			continue
		}
		n := strings.ToUpper(string(bytes.TrimSpace(k)))
		if m, ok := names[n]; ok {
			n = m
		}
		f, ok := dbfFields[n]
		v = bytes.TrimSpace(v)
		if !ok || len(v) == 0 {
			continue
		}
		if f.num && len(bytes.Trim(v, "0123456789.-")) > 0 {
			continue
		}
		putField(raw, n, v)
	}
	return raw
}

// record คืนแถวที่จะเขียนลง DBF แก้เฉพาะช่องที่ผู้ใช้เปลี่ยน ช่องอื่นคงไบต์เดิม
func (s *Song) record() []byte {
	if len(s.raw) != recLen {
		s.raw = newRaw(s.path)
	}
	r := append([]byte{}, s.raw...)
	r[0] = ' '
	set := func(k, v string) {
		if !sameField(r, k, v) {
			putField(r, k, encode874(v))
		}
	}
	set("CODE", s.Code)
	set("TITLE", s.Title)
	set("ARTIST", s.Artist)
	if s.Vocal == "LEFT" || s.Vocal == "RIGHT" {
		set("VOCAL_CHN", s.Vocal)
	}
	if s.SubType != "" && !strings.EqualFold(decode874(getField(r, "SUB_TYPE")), s.SubType) {
		set("SUB_TYPE", s.SubType)
	}
	return r
}

func buildDBF(recs [][]byte) []byte {
	b := make([]byte, 0, hdrLen+len(recs)*recLen+1)
	b = append(b, dbfHeader...)
	now := time.Now()
	b[1], b[2], b[3] = byte(now.Year()-2000), byte(now.Month()), byte(now.Day())
	binary.LittleEndian.PutUint32(b[4:], uint32(len(recs)))
	for _, r := range recs {
		b = append(b, r...)
	}
	return append(b, 0x1A)
}

// ---- ดัชนี CDX ----

func upper(b []byte) []byte { // ตัวพิมพ์ใหญ่เฉพาะอังกฤษ ไบต์ภาษาไทยไม่เปลี่ยน
	o := append([]byte{}, b...)
	for i, c := range o {
		if c >= 'a' && c <= 'z' {
			o[i] = c - 32
		}
	}
	return o
}

type cdxTag struct {
	name, expr string
	n          int
	key        func(r []byte) []byte
}

func plain(f string) func([]byte) []byte {
	return func(r []byte) []byte { return upper(getField(r, f)) }
}

func pair(a, b string) func([]byte) []byte {
	return func(r []byte) []byte {
		k := append([]byte{}, bytes.TrimRight(getField(r, a), " ")...)
		k = append(k, "     \xff"...)
		k = append(k, getField(r, b)...)
		k = append(k, bytes.Repeat([]byte{' '}, 80)...)
		return upper(k[:80])
	}
}

var cdxTags = []cdxTag{
	{"ARTIST", "UPPER(LEFT(TRIM(ARTIST)+SPACE(5)+CHR(255)+TITLE,80))", 80, pair("ARTIST", "TITLE")},
	{"CODE", "UPPER(CODE)", 20, plain("CODE")},
	{"COMPANY", "UPPER(COMPANY)", 40, plain("COMPANY")},
	{"KEY", "UPPER(KEY)", 10, plain("KEY")},
	{"RHYTHM", "UPPER(RHYTHM)", 20, plain("RHYTHM")},
	{"TITLE", "UPPER(LEFT(TRIM(TITLE)+SPACE(5)+CHR(255)+ARTIST,80))", 80, pair("TITLE", "ARTIST")},
	{"TYPE", "UPPER(TYPE)", 15, plain("TYPE")},
}

type cdxKey struct {
	k   []byte
	rec uint32
}

func bitsFor(n int) (b int) {
	for ; n > 0; n >>= 1 {
		b++
	}
	return
}

// leafNodes อัดคีย์ลงโหนดใบ (ตัดส่วนหน้าที่ซ้ำและช่องว่างท้าย)
func leafNodes(keys []cdxKey, kl, maxRec, room int) (nodes [][]byte, last []cdxKey) {
	kb := bitsFor(kl)
	nb := (bitsFor(maxRec) + 2*kb + 7) / 8
	nb = max(nb, 3)
	rb := nb*8 - 2*kb
	i := 0
	for first := true; first || i < len(keys); first = false {
		n := make([]byte, 512)
		cnt, tail := 0, 512
		var prev []byte
		for i < len(keys) {
			k := keys[i].k
			tr := kl - len(bytes.TrimRight(k, " "))
			du := 0
			if cnt > 0 {
				for du < kl-tr && k[du] == prev[du] {
					du++
				}
			}
			l := kl - tr - du
			if tail-l-(24+(cnt+1)*nb) < 0 || (cnt > 0 && tail-l-(24+(cnt+1)*nb) < room) {
				break
			}
			tail -= l
			copy(n[tail:], k[du:du+l])
			e := uint64(keys[i].rec) | uint64(du)<<rb | uint64(tr)<<(rb+kb)
			for j := 0; j < nb; j++ {
				n[24+cnt*nb+j] = byte(e >> (8 * j))
			}
			prev = k
			cnt++
			i++
		}
		le := binary.LittleEndian
		le.PutUint16(n[0:], 2)
		le.PutUint16(n[2:], uint16(cnt))
		le.PutUint16(n[12:], uint16(tail-24-cnt*nb))
		le.PutUint32(n[14:], uint32(1)<<rb-1)
		n[18], n[19] = byte(1<<kb-1), byte(1<<kb-1)
		n[20], n[21], n[22], n[23] = byte(rb), byte(kb), byte(kb), byte(nb)
		nodes = append(nodes, n)
		if cnt > 0 {
			last = append(last, keys[i-1])
		} else {
			last = append(last, cdxKey{bytes.Repeat([]byte{' '}, kl), 0})
		}
	}
	return
}

func cdxHeader(root, kl int, opt byte, expr string) []byte {
	h := make([]byte, 1024)
	le := binary.LittleEndian
	le.PutUint32(h[0:], uint32(root))
	le.PutUint16(h[12:], uint16(kl))
	h[14], h[15] = opt, 1
	le.PutUint16(h[506:], 1)
	le.PutUint16(h[510:], uint16(len(expr)+1))
	if expr != "" {
		le.PutUint16(h[504:], uint16(len(expr)+1))
	}
	copy(h[512:], expr)
	return h
}

func link(nodes [][]byte, base int) {
	for i, n := range nodes {
		l, r := int32(-1), int32(-1)
		if i > 0 {
			l = int32(base + (i-1)*512)
		}
		if i < len(nodes)-1 {
			r = int32(base + (i+1)*512)
		}
		binary.LittleEndian.PutUint32(n[4:], uint32(l))
		binary.LittleEndian.PutUint32(n[8:], uint32(r))
	}
}

func buildCDX(recs [][]byte) []byte {
	out := make([]byte, 1024+512) // ส่วนหัวรวม + โหนดรายชื่อดัชนี
	var dir []cdxKey
	for _, t := range cdxTags {
		keys := make([]cdxKey, len(recs))
		for i, r := range recs {
			keys[i] = cdxKey{t.key(r), uint32(i + 1)}
		}
		sort.SliceStable(keys, func(i, j int) bool { return bytes.Compare(keys[i].k, keys[j].k) < 0 })
		hoff := len(out)
		out = append(out, make([]byte, 1024)...)
		dir = append(dir, cdxKey{[]byte(fmt.Sprintf("%-10s", t.name)), uint32(hoff)})
		level, last := leafNodes(keys, t.n, len(recs), 90) // เว้นที่ไว้ให้โปรแกรมเดิมแทรกเพลงเพิ่ม
		base := len(out)
		for {
			link(level, base)
			if len(level) == 1 {
				level[0][0] |= 1
			}
			for _, n := range level {
				out = append(out, n...)
			}
			if len(level) == 1 {
				break
			}
			es := t.n + 8
			per := 500 / es
			if per > 4 {
				per = per * 4 / 5
			}
			var up [][]byte
			var ul []cdxKey
			for i := 0; i < len(level); i += per {
				n := make([]byte, 512)
				c := min(per, len(level)-i)
				binary.LittleEndian.PutUint16(n[2:], uint16(c))
				for j := 0; j < c; j++ {
					p := 12 + j*es
					copy(n[p:], last[i+j].k)
					binary.BigEndian.PutUint32(n[p+t.n:], last[i+j].rec)
					binary.BigEndian.PutUint32(n[p+t.n+4:], uint32(base+(i+j)*512))
				}
				up, ul = append(up, n), append(ul, last[i+c-1])
			}
			base = len(out)
			level, last = up, ul
		}
		copy(out[hoff:], cdxHeader(base, t.n, 0x60, t.expr))
	}
	d, _ := leafNodes(dir, 10, 1<<24-1, 0)
	link(d, 1024)
	d[0][0] = 3
	copy(out[1024:], d[0])
	copy(out, cdxHeader(1024, 10, 0xE0, ""))
	return out
}
