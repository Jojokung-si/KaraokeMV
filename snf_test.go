package main

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// เทียบแถวที่สร้างจาก .snf จริง กับแถวที่โปรแกรมเดิมสร้างไว้
func TestSNFvsOld(t *testing.T) {
	dir := os.Getenv("KMV_SNF")
	if dir == "" {
		t.Skip()
	}
	rows, _ := readDBF(os.Getenv("KMV_DBF"))
	old := map[string]*Song{}
	for _, r := range rows {
		old[strings.ToUpper(r.Code)] = r
	}
	n, same := 0, 0
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || !strings.EqualFold(filepath.Ext(p), ".snf") {
			return nil
		}
		o := old[strings.ToUpper(stem(p))]
		if o == nil {
			t.Log(stem(p), "not in old db")
			return nil
		}
		n++
		s := songFromFile(strings.TrimSuffix(p, ".snf")+".xxx", p)
		r := s.record()
		var diff []string
		for k := range dbfFields {
			if !bytes.Equal(getField(r, k), getField(o.raw, k)) {
				diff = append(diff, k+": new="+decode874(getField(r, k))+" old="+decode874(getField(o.raw, k)))
			}
		}
		sort.Strings(diff)
		if len(diff) == 0 {
			same++
		} else {
			t.Log(stem(p), diff)
		}
		return nil
	})
	t.Log("compared", n, "identical", same)
}
