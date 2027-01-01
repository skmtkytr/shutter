package main

import (
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	lunaModel = "Insta360 Luna Ultra"
	lunaDir   = "DCIM/Camera01"
)

var lunaVideoName = regexp.MustCompile(`(?i)^VID_([0-9]{8}_[0-9]{6})(?:_[a-z0-9]+)*\.mp4$`)

func (a app) lunaCapture(path string, video bool) (time.Time, error) {
	if !slices.Contains(a.cfg.Camera.Models, lunaModel) {
		return time.Time{}, errors.New("camera not enabled: Insta360 Luna Ultra")
	}
	t, err := a.readTags(path)
	if err != nil {
		return time.Time{}, err
	}
	makeName := strings.TrimSpace(t.Make)
	model := strings.Join(strings.Fields(t.Model), " ")
	// The embedded trailer may supply the full model without a separate Make.
	insta := strings.EqualFold(makeName, "Insta360")
	knownModel := strings.EqualFold(model, lunaModel) || insta && strings.EqualFold(model, "Luna Ultra")
	if !knownModel || (t.Make != "" && !insta) {
		return time.Time{}, errors.New("unknown Luna Ultra camera")
	}
	if !video {
		return captureDate(false, t.DateTimeOriginal, t.CreateDate)
	}
	for _, date := range []string{t.DateTimeOriginal, t.CreationDate, t.CreateDate, t.MediaCreateDate} {
		if dt, e := captureDate(true, date); e == nil {
			return dt, nil
		}
	}
	if m := lunaVideoName.FindStringSubmatch(filepath.Base(path)); m != nil {
		if dt, e := time.Parse("20060102_150405", m[1]); e == nil && dt.Year() > 0 {
			return dt, nil
		}
	}
	return time.Time{}, errors.New("unknown Luna video date")
}

func inLunaFolder(rel string) bool {
	return len(rel) > len(lunaDir) && rel[len(lunaDir)] == '/' && strings.EqualFold(rel[:len(lunaDir)], lunaDir)
}

var previewName = regexp.MustCompile(`^LRV_([0-9]{8}_[0-9]{6})_01_([0-9]+)$`)

func pairedPreview(stem string, clips map[string]bool) bool {
	if clips[stem] {
		return true
	}
	if suffix, ok := strings.CutPrefix(stem, "LRV_"); ok && clips["VID_"+suffix] {
		return true
	}
	m := previewName.FindStringSubmatch(stem)
	return m != nil && clips["VID_"+m[1]+"_00_"+m[2]]
}
