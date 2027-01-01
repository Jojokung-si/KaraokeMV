package main

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ทุกอย่างที่วาดทับบนวิดีโอ พิกัดแนวตั้งคือ 0-1080 เสมอ
type Overlay struct {
	mode   string // "" ปิด, search, queue, menu, help
	query  string
	used   string
	res    []*Song
	total  int
	sel    int
	until  time.Time
	flash  string
	fend   time.Time
	w, h   float64 // ความกว้างในหน่วย 1080, ความสูงจริงเป็นพิกเซล
	last   string
	bar    bool
	barEnd time.Time
	hits   []hitBox
	drag   string // seek, vol
	frac   float64
}

type hitBox struct {
	x, y, w, h float64
	act        string
}

const (
	cGold = "27B6FF"
	cInk  = "F7EDF3"
	cDim  = "C8B0BC"
	cBg   = "1C0F14"
	cSel  = "6A3C52"
	cLine = "7A5C6A"
	barH  = 176.0
)

var textScale = []float64{1.0, 1.2, 1.45}
var textName = []string{"ปกติ", "ใหญ่", "ใหญ่มาก"}

type geom struct {
	z, top, row float64
	rows        int
}

func (a *App) geo() geom {
	z := textScale[clamp(a.st.TextSize, 0, 2)]
	g := geom{z: z, top: 142 * z, row: 58 * z, rows: 6}
	if a.st.TextSize == 2 {
		g.rows = 5
	}
	if a.ov.mode == "menu" {
		g.rows = 12
		if n := float64(len(a.menu())); g.top+n*g.row+62*z > 1070 {
			g.row = (1070 - g.top - 62*z) / n
		}
	}
	return g
}

func esc(s string) string {
	return strings.NewReplacer("\\", "\\\u2060", "{", "\\{", "}", "\\}", "\n", " ", "\r", "").Replace(s)
}

func box(x, y, w, h float64, col, alpha string) string {
	return shape(x, y, fmt.Sprintf("m 0 0 l %.0f 0 %.0f %.0f 0 %.0f", w, w, h, h), col, alpha)
}

func shape(x, y float64, path, col, alpha string) string {
	return fmt.Sprintf(`{\an7\pos(%.0f,%.0f)\bord0\shad0\1c&H%s&\1a&H%s&\p1}%s{\p0}`+"\n", x, y, col, alpha, path)
}

// text วาดข้อความบรรทัดเดียว กึ่งกลางแนวตั้งที่ y ตัดส่วนที่เกิน x2
func text(x, y, x2, size float64, col, s string) string {
	return fmt.Sprintf(`{\an4\pos(%.0f,%.0f)\clip(%.0f,0,%.0f,1080)\q2\fn%s\fs%.0f\bord2\shad0\3c&H%s&\1c&H%s&}%s`+"\n", x, y, x-4, x2, osdFont, size, cBg, col, esc(s))
}

func textC(x, y, size float64, col, s string) string {
	return fmt.Sprintf(`{\an5\pos(%.0f,%.0f)\q2\fn%s\fs%.0f\bord0\shad0\1c&H%s&}%s`+"\n", x, y, osdFont, size, col, esc(s))
}

func (a *App) showFor(d time.Duration) { a.ov.until = time.Now().Add(d) }

// quitApp ขอให้ลูปหลักปิดโปรแกรมทั้งหมด (ต้องถือ mu อยู่ จึงส่งแบบไม่รอ)
func (a *App) quitApp() {
	select {
	case a.stop <- struct{}{}:
	default:
	}
}

func (a *App) closeOverlay() { a.ov.mode, a.ov.query, a.ov.res, a.ov.sel = "", "", nil, 0 }

func (a *App) runSearch() {
	o := &a.ov
	o.sel = 0
	if o.query == "" {
		a.closeOverlay()
		return
	}
	o.mode = "search"
	o.res, o.total, o.used = a.lib.search(o.query, "", 0, 500)
	a.showFor(20 * time.Second)
}

type menuItem struct{ name, val, act string }

func (a *App) monName(i int) string {
	if i < 0 || i >= len(a.st.Mons) {
		return "อัตโนมัติ"
	}
	m := a.st.Mons[i]
	s := fmt.Sprintf("จอที่ %d  (%dx%d)", i+1, m.W, m.H)
	if m.Primary {
		s += " จอหลัก"
	}
	return s
}

func (a *App) menu() []menuItem {
	mode := "จอเดียว"
	if a.st.Dual {
		mode = "แยก 2 จอ"
	}
	if len(a.st.Mons) < 2 {
		mode += "  (ตอนนี้ต่ออยู่จอเดียว)"
	}
	m := []menuItem{{"โหมดจอ", mode, "dual"}, {"จอเล่นวิดีโอ", a.monName(a.st.Screen), "screen+"}}
	if a.st.Dual {
		m = append(m, menuItem{"จอเลือกเพลง", a.monName(a.st.CtlScreen), "ctl+"}, menuItem{"สลับสองจอ", "", "swapscreens"})
	}
	sw := "ปกติ"
	if a.st.Swapped {
		sw = "สลับแล้ว"
	}
	up := "อ่านไฟล์เพลงใหม่ทั้งหมด"
	if a.st.Updating {
		up = "กำลังค้นหา"
		if a.st.Progress != "" {
			up = a.st.Progress
		}
	}
	return append(m,
		menuItem{"ขนาดตัวหนังสือ", textName[clamp(a.st.TextSize, 0, 2)], "text+"},
		menuItem{"ช่องเสียงร้องของเพลงนี้", sw, "swap"},
		menuItem{"อัปเดตฐานข้อมูลเพลง", up, "update"},
		menuItem{"เปิดหน้าต่างเลือกเพลง", "", "panel"},
		menuItem{"ภาพพื้นหลังและตั้งค่าอื่น", "", "settings"})
}

func (a *App) listLen() int {
	switch a.ov.mode {
	case "queue":
		return len(a.st.Queue)
	case "menu":
		return len(a.menu())
	case "search":
		return len(a.ov.res)
	}
	return 0
}

// uiKey รับปุ่มและเมาส์จากหน้าต่างวิดีโอ
func (a *App) uiKey(k string, args ...string) {
	o := &a.ov
	arg := ""
	if len(args) > 0 {
		arg = args[0]
	}
	n := a.listLen()
	if o.mode == "confirm" && (k == "type" || k == "bs" || k == "space" || k == "help" || k == "menu") {
		return // ระหว่างถามยืนยันปิดโปรแกรม ปุ่มพวกนี้ไม่ทำอะไร
	}
	switch k {
	case "quit-ask":
		if o.mode != "confirm" {
			o.mode = "confirm"
			a.showFor(20 * time.Second)
		}
	case "type":
		if arg == "*" || (o.query == "" && (arg == " " || arg == "๕")) { // Shift+8 บนแป้นไทยคือ ๕
			if arg == " " {
				a.action("toggle", 0)
			} else {
				a.action("vocal", 0)
			}
			break
		}
		if o.mode != "search" {
			o.query = ""
		}
		o.query += arg
		a.runSearch()
	case "space":
		a.uiKey("type", " ")
		return
	case "bs":
		if o.mode == "search" {
			r := []rune(o.query)
			o.query = string(r[:len(r)-1])
			a.runSearch()
		} else if o.mode == "queue" && o.sel < n {
			a.action("remove", float64(a.st.Queue[o.sel].QID))
			o.sel = max(0, min(o.sel, len(a.st.Queue)-1))
			a.showFor(8 * time.Second)
		}
	case "esc":
		if o.mode != "" {
			a.closeOverlay()
		} else {
			a.action("window", 0)
		}
	case "up", "down":
		if o.mode == "" || o.mode == "help" {
			o.mode, o.sel = "queue", 0
		} else if k == "up" {
			o.sel = max(o.sel-1, 0)
		} else {
			o.sel = max(min(o.sel+1, n-1), 0)
		}
		a.showFor(map[string]time.Duration{"queue": 8, "menu": 60}[o.mode] * time.Second)
		if o.mode == "search" {
			a.showFor(20 * time.Second)
		}
	case "left", "right":
		if o.mode == "menu" {
			if k == "right" {
				a.uiKey("enter")
				return
			}
			break
		}
		a.action(map[string]string{"left": "rew", "right": "ff"}[k], 0)
	case "enter", "enter-first", "enter-now":
		if o.mode == "confirm" {
			a.quitApp()
			break
		}
		if o.sel >= n {
			break
		}
		switch o.mode {
		case "search":
			id := o.res[o.sel].ID
			a.closeOverlay()
			a.enqueue(id, map[string]string{"enter-first": "first", "enter-now": "now"}[k])
		case "queue":
			a.action("first", float64(a.st.Queue[o.sel].QID))
			a.closeOverlay()
			a.next()
		case "menu":
			act := a.menu()[o.sel].act
			if act == "panel" || act == "settings" || act == "update" {
				a.closeOverlay()
			} else {
				a.showFor(60 * time.Second)
			}
			a.action(act, 0)
		}
	case "mdown", "mup", "mdbl":
		if len(args) < 2 {
			break
		}
		x, _ := strconv.ParseFloat(args[0], 64)
		y, _ := strconv.ParseFloat(args[1], 64)
		a.mouse(k, x, y)
	case "help":
		was := o.mode
		a.closeOverlay()
		if was != "help" {
			o.mode = "help"
			a.showFor(60 * time.Second)
		}
	case "menu":
		was := o.mode
		a.closeOverlay()
		if was != "menu" {
			a.st.Mons = monitors()
			o.mode = "menu"
			a.showFor(60 * time.Second)
		}
	default:
		a.action(k, 0)
	}
	a.draw()
}

func (a *App) mouse(k string, x, y float64) {
	o := &a.ov
	if k == "mup" {
		if o.drag == "seek" && a.st.Now != nil {
			a.st.Pos = o.frac * a.st.Dur
			a.action("seek", a.st.Pos)
		} else if o.drag == "vol" {
			a.save()
		}
		o.drag = ""
		return
	}
	if o.bar && y >= 1080-barH {
		if k == "mdbl" { // การกดครั้งที่สองส่ง mdown มาแล้ว
			return
		}
		o.barEnd = time.Now().Add(8 * time.Second)
		for _, h := range o.hits {
			if x < h.x || x > h.x+h.w || y < h.y || y > h.y+h.h {
				continue
			}
			if h.act == "seek" || h.act == "vol" {
				if h.act == "vol" || a.st.Now != nil {
					o.drag = h.act
					a.dragTo(x)
				}
			} else if h.act == "menu" || h.act == "queue" {
				if h.act == "queue" {
					if o.mode == "queue" {
						a.closeOverlay()
					} else {
						a.closeOverlay()
						o.mode = "queue"
						a.showFor(8 * time.Second)
					}
				} else {
					a.uiKey("menu")
				}
			} else {
				a.action(h.act, 0)
			}
			return
		}
		return
	}
	if o.mode == "" {
		if k == "mdbl" {
			a.action("full", 0)
		}
		return
	}
	g := a.geo()
	if k == "mdbl" || o.mode == "help" || o.mode == "confirm" || y < g.top {
		return
	}
	if i := int((y - g.top) / g.row); i < g.rows && a.firstRow()+i < a.listLen() {
		o.sel = a.firstRow() + i
		if o.mode == "queue" {
			a.showFor(8 * time.Second)
		} else {
			a.uiKey("enter")
		}
	}
}

func (a *App) dragTo(x float64) {
	o := &a.ov
	for _, h := range o.hits {
		if h.act != o.drag {
			continue
		}
		o.frac = max(0, min(1, (x-h.x)/h.w))
		if o.drag == "vol" {
			v := int(o.frac*130 + 0.5)
			if v != a.st.Volume {
				a.st.Volume = v
				a.cmd("set_property", "volume", v)
				a.push()
			}
		}
	}
}

// mouseMove เลื่อนเมาส์ลงขอบล่างแล้วแถบควบคุมขึ้น เลื่อนออกแล้วหายไป
func (a *App) mouseMove(px, py float64, hover bool) {
	o := &a.ov
	if o.h <= 0 {
		return
	}
	x, y := px*1080/o.h, py*1080/o.h
	if o.drag != "" {
		o.barEnd = time.Now().Add(8 * time.Second)
		a.dragTo(x)
		a.draw()
		return
	}
	edge := 1080 - 90.0
	if o.bar {
		edge = 1080 - barH
	}
	show := hover && y >= edge
	if show {
		o.barEnd = time.Now().Add(8 * time.Second)
	}
	if show != o.bar {
		o.bar = show
		a.draw()
	}
}

func (a *App) firstRow() int { return max(0, a.ov.sel-a.geo().rows+1) }

func (a *App) osd(s string, ms int) {
	a.ov.flash, a.ov.fend = s, time.Now().Add(time.Duration(ms)*time.Millisecond)
	a.draw()
}

func (a *App) tick() {
	for range time.Tick(500 * time.Millisecond) {
		a.mu.Lock()
		if a.ov.mode != "" && time.Now().After(a.ov.until) {
			a.closeOverlay()
		}
		if a.ov.bar && a.ov.drag == "" && time.Now().After(a.ov.barEnd) {
			a.ov.bar = false
		}
		a.draw()
		a.mu.Unlock()
	}
}

var helpRows = [][2]string{
	{"พิมพ์ได้เลย", "ค้นหาชื่อเพลง ศิลปิน หรือรหัสเพลง"},
	{"Enter", "จองเพลง"}, {"Shift+Enter", "แทรกเป็นเพลงถัดไป"}, {"Ctrl+Enter", "เล่นทันที"},
	{"ลูกศรขึ้น ลง", "ดูคิวเพลง / เลื่อนเลือก"}, {"ลูกศรซ้าย ขวา", "ถอยหลัง / เดินหน้า 10 วินาที"},
	{"Home / End", "เริ่มเพลงใหม่ / จบเพลง"},
	{"Insert / Delete", "เพิ่ม / ลดคีย์"}, {"PgUp / PgDn", "เพิ่ม / ลดความเร็ว"},
	{"* หรือ F3", "เปิด ปิดเสียงร้อง"}, {"F5 / F6", "เล่น / หยุดชั่วคราว"}, {"ลูกกลิ้งเมาส์", "ระดับเสียง"},
	{"F2 หรือคลิกขวา", "เมนู"}, {"F9", "อัปเดตฐานข้อมูลเพลง"},
	{"เมาส์ลงขอบล่าง", "แถบควบคุมการเล่น"}, {"F11 / Esc", "เต็มจอ / ออกจากเต็มจอ"}, {"Alt+F4", "ปิดโปรแกรม"},
}

func (a *App) draw() {
	if a.conn == nil {
		return
	}
	o := &a.ov
	W := o.w
	if W < 400 {
		W = 1920
	}
	R := W - 60
	g := a.geo()
	z := g.z
	var b strings.Builder
	sel := func(i int) float64 {
		y := g.top + float64(i)*g.row
		b.WriteString(box(0, y, W, g.row, cSel, "10"))
		b.WriteString(box(0, y, 10, g.row, cGold, "00"))
		return y
	}
	c2 := 60 + 180*z
	row := func(i int, on bool, c1, t, ar, ty string) {
		if on {
			sel(i)
		}
		m := g.top + (float64(i)+0.5)*g.row
		mid := c2 + (R-c2)*0.56
		b.WriteString(text(60, m, c2-10, 34*z, cDim, c1))
		b.WriteString(text(c2, m, mid-20, 44*z, cInk, t))
		b.WriteString(text(mid, m, R-85*z, 38*z, cDim, ar))
		b.WriteString(text(R-75*z, m, R+45, 28*z, cDim, ty))
	}
	panel := func(n int) float64 {
		h := g.top + float64(n)*g.row + 62*z
		b.WriteString(box(0, 0, W, h, cBg, "28"))
		return h
	}
	hint := func(n int, s string) {
		b.WriteString(text(60, g.top+float64(n)*g.row+30*z, R, 30*z, cDim, s))
	}
	head := 76 * z
	top := 0.0
	clock := true
	switch o.mode {
	case "search":
		n := max(min(len(o.res), g.rows), 1)
		top = panel(n)
		b.WriteString(text(60, head, R-420*z, 68*z, cGold, o.used+"_"))
		b.WriteString(text(R-400*z, head+4, R-130*z, 34*z, cDim, fmt.Sprintf("%d เพลง", o.total)))
		if len(o.res) == 0 {
			m := "ไม่พบเพลงนี้"
			if a.st.Loading {
				m = a.loadingText()
			}
			b.WriteString(text(60, g.top+g.row/2, R, 40*z, cInk, m))
		}
		f := a.firstRow()
		for i := 0; i < g.rows && f+i < len(o.res); i++ {
			s := o.res[f+i]
			row(i, f+i == o.sel, s.Code, s.Title, s.Artist, s.SubType)
		}
		hint(n, "Enter จอง     Shift+Enter แทรก     Ctrl+Enter เล่นเลย     Esc ปิด")
	case "queue":
		n := max(min(len(a.st.Queue), g.rows), 1)
		top = panel(n)
		b.WriteString(text(60, head, R-420, 56*z, cGold, fmt.Sprintf("คิวเพลง %d", len(a.st.Queue))))
		if len(a.st.Queue) == 0 {
			b.WriteString(text(60, g.top+g.row/2, R, 40*z, cInk, "ยังไม่มีเพลงในคิว พิมพ์ชื่อเพลงเพื่อจองได้เลย"))
		}
		f := a.firstRow()
		for i := 0; i < g.rows && f+i < len(a.st.Queue); i++ {
			s := a.st.Queue[f+i].Song
			row(i, f+i == o.sel, strconv.Itoa(f+i+1), s.Title, s.Artist, s.SubType)
		}
		hint(n, "Enter เล่นเพลงนี้เลย     Backspace เอาออกจากคิว     Esc ปิด")
	case "menu":
		it := a.menu()
		o.sel = min(o.sel, len(it)-1)
		top = panel(len(it))
		b.WriteString(text(60, head, R-420, 56*z, cGold, "เมนู"))
		for i, m := range it {
			if i == o.sel {
				sel(i)
			}
			y := g.top + (float64(i)+0.5)*g.row
			b.WriteString(text(60, y, 60+560*z, 44*z, cInk, m.name))
			b.WriteString(text(60+580*z, y, R, 40*z, cGold, m.val))
		}
		hint(len(it), "ลูกศรขึ้น ลง เลือก     Enter เปลี่ยน     Esc ปิด")
	case "confirm":
		panel(2)
		b.WriteString(text(60, g.top+0.5*g.row, R, 44*z, cGold, "ยืนยันปิดโปรแกรมไหม"))
		b.WriteString(text(60, g.top+1.5*g.row, R, 36*z, cInk, "จะปิดตัวเล่นวิดีโอและหน้าต่างเลือกเพลงด้วย"))
		hint(2, "Enter ปิดโปรแกรม     Esc ยกเลิก")
	case "help":
		b.WriteString(box(0, 0, W, 1080, cBg, "20"))
		b.WriteString(text(60, 70, R-200, 60, cGold, "ปุ่มลัด"))
		b.WriteString(text(R-760, 70, R, 34, cDim, appName+" "+appVersion+"  ·  "+appLicense+" License  ·  "+appAuthor))
		dy := 940.0 / float64(len(helpRows))
		for i, h := range helpRows {
			y := 150 + float64(i)*dy
			b.WriteString(text(60, y, 470, dy*0.82, cInk, h[0]))
			b.WriteString(text(490, y, R, dy*0.82, cDim, h[1]))
		}
	default:
		clock = a.st.Now == nil
		if a.st.Now == nil && !o.bar {
			m := "พิมพ์ชื่อเพลง ศิลปิน หรือรหัสเพลง แล้วกด Enter     F1 ปุ่มลัด     F2 เมนู"
			if a.st.Loading {
				m = a.loadingText()
			} else if a.st.LibError != "" {
				m = a.st.LibError + "     F2 ตั้งค่าโฟลเดอร์"
			}
			b.WriteString(box(0, 984, W, 96, cBg, "40"))
			b.WriteString(text(60, 1032, R, 42*z, cInk, m))
		}
	}
	if clock {
		b.WriteString(text(R-95*z, head, R+45, 44*z, cInk, time.Now().Format("15:04")))
	}
	if o.flash != "" && time.Now().Before(o.fend) && o.mode != "help" {
		l1, l2, two := strings.Cut(o.flash, "\n")
		y := top + 60*z
		b.WriteString(text(60, y, R-110*z, 56*z, cGold, l1))
		if two {
			b.WriteString(text(60, y+60*z, R-110*z, 42*z, cInk, l2))
		}
	}
	o.hits = o.hits[:0]
	if o.bar && o.mode != "help" {
		a.drawBar(&b, W)
	}
	d := strings.TrimSuffix(b.String(), "\n")
	if d == o.last {
		return
	}
	o.last = d
	f := "ass-events"
	if d == "" {
		f = "none"
	}
	a.cmdNamed(map[string]any{"name": "osd-overlay", "id": 1, "format": f, "data": d, "res_x": int(W), "res_y": 1080, "z": 10})
}

func mmss(s float64) string { return fmt.Sprintf("%d:%02d", int(s)/60, int(s)%60) }

func (a *App) drawBar(b *strings.Builder, W float64) {
	o := &a.ov
	k := W / 1920 // ทุกตำแหน่งแนวนอนคิดจากจอ 16:9
	fs := min(1, k)
	Y := 1080 - barH
	b.WriteString(box(0, Y, W, barH, cBg, "18"))
	hit := func(x, y, w, h float64, act string) { o.hits = append(o.hits, hitBox{x, y, w, h, act}) }

	// แถบเวลา
	f := 0.0
	if a.st.Dur > 0 {
		f = max(0, min(1, a.st.Pos/a.st.Dur))
	}
	if o.drag == "seek" {
		f = o.frac
	}
	x0, x1, ys := 160*k, W-160*k, Y+42
	b.WriteString(textC(85*k, ys, 42*fs, cInk, mmss(f*a.st.Dur)))
	b.WriteString(textC(W-85*k, ys, 42*fs, cDim, mmss(a.st.Dur)))
	b.WriteString(box(x0, ys-5, x1-x0, 10, cLine, "00"))
	b.WriteString(box(x0, ys-5, (x1-x0)*f, 10, cGold, "00"))
	b.WriteString(box(x0+(x1-x0)*f-7, ys-17, 14, 34, cInk, "00"))
	hit(x0, ys-28, x1-x0, 56, "seek")

	yb, hb := Y+88, 68.0
	cy := yb + hb/2
	btn := func(x, w float64, act string, on bool) string {
		c, t := cSel, cInk
		if on {
			c, t = cGold, cBg
		}
		b.WriteString(box(x*k, yb, w*k, hb, c, "00"))
		hit(x*k, yb, w*k, hb, act)
		return t
	}
	icon := func(x float64, act, path string) {
		btn(x, 82, act, false)
		b.WriteString(shape((x+41)*k-18, cy-18, path, cInk, "00"))
	}
	play := "m 6 0 l 34 18 6 36"
	if a.st.Now != nil && !a.st.Paused {
		play = "m 5 0 l 14 0 14 36 5 36 m 22 0 l 31 0 31 36 22 36"
	}
	icon(40, "toggle", play)
	icon(130, "stop", "m 3 3 l 33 3 33 33 3 33")
	icon(220, "rew", "m 18 0 l 0 18 18 36 m 36 0 l 18 18 36 36")
	icon(310, "ff", "m 0 0 l 18 18 0 36 m 18 0 l 36 18 18 36")
	icon(400, "next", "m 2 0 l 26 18 2 36 m 28 0 l 35 0 35 36 28 36")

	label := "เสียงร้อง ปิด"
	if a.st.Audio != "music" {
		label = "เสียงร้อง เปิด"
	}
	c := btn(510, 230, "vocal", a.st.Audio != "music")
	b.WriteString(textC(625*k, cy, 42*fs, c, label))
	step := func(x, w float64, minus, plus, s string) {
		btn(x, 62, minus, false)
		b.WriteString(textC((x+31)*k, cy-3, 50*fs, cInk, "−"))
		b.WriteString(textC((x+w/2)*k, cy, 42*fs, cInk, s))
		btn(x+w-62, 62, plus, false)
		b.WriteString(textC((x+w-31)*k, cy-3, 50*fs, cInk, "+"))
	}
	key := "คีย์ 0"
	if a.st.Key != 0 {
		key = fmt.Sprintf("คีย์ %+d", a.st.Key)
	}
	step(765, 250, "key-", "key+", key)
	step(1040, 300, "tempo-", "tempo+", fmt.Sprintf("เร็ว %d%%", a.st.Tempo))

	b.WriteString(textC(1410*k, cy, 42*fs, cInk, fmt.Sprintf("เสียง %d", a.st.Volume)))
	vx, vw := 1475*k, 150*k
	vf := float64(a.st.Volume) / 130
	b.WriteString(box(vx, cy-5, vw, 10, cLine, "00"))
	b.WriteString(box(vx, cy-5, vw*vf, 10, cGold, "00"))
	b.WriteString(box(vx+vw*vf-7, cy-17, 14, 34, cInk, "00"))
	hit(vx, yb, vw, hb, "vol")

	c = btn(1650, 110, "queue", o.mode == "queue")
	b.WriteString(textC(1705*k, cy, 42*fs, c, fmt.Sprintf("คิว %d", len(a.st.Queue))))
	c = btn(1770, 110, "menu", o.mode == "menu")
	b.WriteString(textC(1825*k, cy, 42*fs, c, "เมนู"))
}

// bgPath หาภาพพื้นหลังที่ใช้อยู่ ตามลำดับ: ภาพที่เลือกไว้จากเมนู > picture.jpg/png ใน Data > picture.jpg/png ข้างโปรแกรม
func (a *App) bgPath() string {
	c := []string{a.set.Background}
	for _, d := range []string{a.st.DataDir, exeDir()} {
		c = append(c, filepath.Join(d, "picture.jpg"), filepath.Join(d, "picture.png"))
	}
	for _, p := range c {
		if p != "" && exists(p) {
			return p
		}
	}
	return ""
}

// background แสดงภาพพื้นหลังตอนไม่ได้เล่นเพลง
func (a *App) background() {
	if a.conn == nil {
		return
	}
	if p := a.bgPath(); p != "" {
		a.cmd("set_property", "start", "none")
		a.cmd("set_property", "end", "none")
		a.cmd("set_property", "speed", 1.0)
		a.cmd("set_property", "loop-file", "inf")
		a.cmd("set_property", "aid", "no")
		a.cmd("set_property", "pause", false)
		a.cmd("loadfile", p, "replace")
		return
	}
	a.cmd("stop")
}

func (a *App) loadingText() string {
	if a.st.Progress != "" {
		return a.st.Progress + " รอสักครู่"
	}
	return "กำลังอ่านรายชื่อเพลง รอสักครู่"
}
