package main

import (
	"bytes"
	"os"
	"testing"
)

// สร้าง DBF/CDX ใหม่จากแถวเดิมทั้งหมด ไว้เทียบกับของจริง
func TestRebuild(t *testing.T) {
	b, err := os.ReadFile(os.Getenv("KMV_DBF"))
	if err != nil {
		t.Skip()
	}
	n := (len(b) - hdrLen) / recLen
	var recs [][]byte
	for i := 0; i < n; i++ {
		recs = append(recs, b[hdrLen+i*recLen:hdrLen+(i+1)*recLen])
	}
	d := buildDBF(recs)
	copy(d[1:4], b[1:4])
	t.Log("dbf byte-identical:", bytes.Equal(d, b[:len(d)]), len(d), len(b))
	os.WriteFile(os.Getenv("KMV_OUT")+"/SONG.DBF", d, 0o644)
	os.WriteFile(os.Getenv("KMV_OUT")+"/SONG.CDX", buildCDX(recs), 0o644)
	// อ่านแล้วเขียนกลับต้องไม่เปลี่ยนแม้แต่ไบต์เดียว
	rows, _ := readDBF(os.Getenv("KMV_DBF"))
	bad := 0
	for _, r := range rows {
		if !bytes.Equal(r.record()[1:], recs[r.row][1:]) {
			bad++
			if bad < 4 {
				t.Logf("%q\n%q", r.record(), recs[r.row])
			}
		}
	}
	t.Log("rows", len(rows), "changed by roundtrip:", bad)
}
