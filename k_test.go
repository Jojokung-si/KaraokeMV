package main

import "testing"

func TestE(t *testing.T) {
	for q, w := range map[string]string{"คจถ-ถภ": "805354", "จๅๅ--ถ": "011335"} {
		if g := toEnglishKeys(q); g != w {
			t.Error(q, g, w)
		}
	}
}
func TestK(t *testing.T) {
	for q, w := range map[string]string{"-7ho.0": "ขึ้นใจ", "iyd": "รัก", "0fs,kp": "จดหมาย"} {
		if g := toThaiKeys(q); g != w {
			t.Error(q, g, w)
		}
	}
}
