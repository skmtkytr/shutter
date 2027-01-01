package main

import (
	"encoding/binary"
	"os/exec"
	"path/filepath"
	"testing"
)

// A minimal ISO BMFF container with an Insta360 maker-note record. The
// camera identity appears only in the trailer, not in the filename or keys.
func TestEmbeddedLunaModel(t *testing.T) {
	if _, err := exec.LookPath("exiftool"); err != nil {
		t.Skip("ExifTool not installed")
	}
	path := filepath.Join(t.TempDir(), "DCIM", "Camera01", "VID_20260705_000101_00_002.mp4")
	container := "\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isommp41\x00\x00\x00\x08moov\x00\x00\x00\x08mdat"
	record := []byte("\x0a\x09SYNTHETIC\x12\x13Insta360 Luna Ultra\x1a\x031.0\x2a\x031_0")
	trailer := make([]byte, 78)
	binary.LittleEndian.PutUint16(trailer, 0x101)
	binary.LittleEndian.PutUint32(trailer[2:], uint32(len(record)))
	binary.LittleEndian.PutUint32(trailer[38:], uint32(len(record)+len(trailer)))
	copy(trailer[46:], "8db42d694ccc418790edff439fe026bf")
	put(t, path, container+string(record)+string(trailer))
	a := app{}
	a.cfg.Camera.Models = []string{lunaModel}
	a.cfg.Import.Videos = "video"
	a.cfg.Import.Layout = "20060102"
	items := []item{{src: path, rel: lunaDir}}
	if err := a.scan(items, func(int) {}); err != nil {
		t.Fatal(err)
	}
	if items[0].rel != filepath.Join("video", "20260705", filepath.Base(path)) {
		t.Fatal(items[0].rel)
	}
}
