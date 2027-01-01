package main

import "testing"

func TestName(t *testing.T) {
	for in, w := range map[string][3]string{
		"ขึ้นใจ (3am call) - Mirrr": {"", "ขึ้นใจ (3am call)", "Mirrr"}, "จดหมายถึงเล็ก(ระพิน ภูไท)": {"", "จดหมายถึงเล็ก", "ระพิน ภูไท"},
		"J0003 รัก - ก": {"J0003", "รัก", "ก"}, "805354": {"805354", "805354", ""}, "เพลงเดียว": {"", "เพลงเดียว", ""}} {
		c, ti, a := parseName(in)
		if [3]string{c, ti, a} != w {
			t.Error(in, c, ti, a)
		}
	}
}

func TestScreens(t *testing.T) {
	a := &App{}
	a.st.Mons = []Mon{{Primary: true}, {}}
	a.st.Dual, a.st.Screen = true, -1
	check := func(v, c int) {
		t.Helper()
		if a.st.Screen != v || a.st.CtlScreen != c {
			t.Error(a.st.Screen, a.st.CtlScreen)
		}
	}
	a.fixScreens(-1, 0)
	check(1, 0)
	a.st.Screen = 0
	a.fixScreens(1, 0)
	check(0, 1)
	a.st.CtlScreen = 0
	a.fixScreens(0, 1)
	check(1, 0)
}
