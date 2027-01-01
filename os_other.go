//go:build !windows

package main

import (
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"strings"
)

// สำหรับทดสอบเท่านั้น
const osdFont = "Loma"

func monitors() []Mon {
	m := []Mon{{0, 0, 1280, 720, true}}
	if os.Getenv("KMV_DUAL") != "" {
		m = append(m, Mon{1280, 0, 1280, 720, false})
	}
	return m
}
func fatal(m string)                               { log.Fatal(m) }
func ipcName() string                              { return "/tmp/kmv.sock" }
func extraMpvArgs() []string                       { return strings.Fields(os.Getenv("KMV_MPV")) }
func dialIPC(n string) (io.ReadWriteCloser, error) { return net.Dial("unix", n) }
func findMpv() string {
	if os.Getenv("KMV_NOMPV") != "" {
		return ""
	}
	p, _ := exec.LookPath("mpv")
	return p
}
func openUI(url, dir string, mons []Mon, screen int, maximize, open bool) {
	log.Print("openUI ", url, " screen ", screen, " max ", maximize, " open ", open)
}

func openFolder(p string) { log.Print("open ", p) }

func closeUI(dir string) {}
