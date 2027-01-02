package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"

	"regexp"
	"strings"
)

var errNoCard = errors.New("no internal SD card")

type disk struct {
	DeviceIdentifier, BusProtocol, MountPoint string
	Internal, Removable, RemovableMedia       bool
	Whole                                     bool `json:"WholeDisk"`
	Partitions                                []disk
}

var wholeID = regexp.MustCompile(`^disk[0-9]+$`)

func (d disk) sd() bool {
	return wholeID.MatchString(d.DeviceIdentifier) && d.Whole && d.Internal && (d.Removable || d.RemovableMedia) && d.BusProtocol == "Secure Digital"
}

func plist(out any, args ...string) error {
	b, err := exec.Command("/usr/sbin/diskutil", args...).Output()
	if err != nil {
		return fmt.Errorf("diskutil: %w", err)
	}
	p := exec.Command("/usr/bin/plutil", "-convert", "json", "-o", "-", "-")
	p.Stdin = bytes.NewReader(b)
	data, err := p.Output()
	if err != nil {
		return fmt.Errorf("plutil: %w", err)
	}
	return json.Unmarshal(data, out)
}

func detect() (volume, error) {
	var list struct{ AllDisksAndPartitions []disk }
	if err := plist(&list, "list", "-plist", "internal", "physical"); err != nil {
		return volume{}, err
	}
	var v volume
	for _, entry := range list.AllDisksAndPartitions {
		var d disk
		if err := plist(&d, "info", "-plist", entry.DeviceIdentifier); err != nil {
			return v, err
		}
		if !d.sd() || d.DeviceIdentifier != entry.DeviceIdentifier {
			continue
		}
		candidates := entry.Partitions
		if len(candidates) == 0 {
			candidates = []disk{d}
		}
		for _, part := range candidates {
			if part.MountPoint == "" {
				continue
			}
			if v.id != "" || !strings.HasPrefix(part.MountPoint, "/Volumes/") {
				return v, errors.New("ambiguous SD mount")
			}
			if err := cleanPath(part.MountPoint); err != nil {
				return v, err
			}
			if err := checkDevice(part.MountPoint, part.DeviceIdentifier); err != nil {
				return v, err
			}
			v = volume{part.MountPoint, d.DeviceIdentifier}
		}
	}
	if v.id == "" {
		return v, errNoCard
	}
	return v, nil
}

var volumeID = regexp.MustCompile(`^[0-9A-F]{8}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{12}$`)

func mountedUUID(path string) string {
	var info struct{ MountPoint, VolumeUUID string }
	if plist(&info, "info", "-plist", path) != nil || info.MountPoint != path {
		return ""
	}
	return strings.ToUpper(info.VolumeUUID)
}

func dependencies() error {
	for _, name := range []string{"exiftool", "/usr/sbin/diskutil", "/usr/bin/plutil", "/usr/bin/osascript"} {
		if _, err := exec.LookPath(name); err != nil {
			return err
		}
	}
	return nil
}

func script(code, arg string) error {
	return exec.Command("/usr/bin/osascript", "-e", "on run argv\n"+code+"\nend run", arg).Run()
}

func system(c config, dir string) app {
	return app{stageDir: supportDir(dir), cfg: c, dir: dir, card: detect, uuid: mountedUUID,
		inspect: func(f *os.File) error { return checkSMB(f, c) },
		connect: func() error { return script("mount volume (item 1 of argv)", c.NAS.URL) },
		notify: func(msg string) {
			if err := script(`display notification (item 1 of argv) with title "shutter"`, msg); err != nil {
				fmt.Fprintln(os.Stderr, "notification:", err)
			}
		},
		eject: func(id string) error { return exec.Command("/usr/sbin/diskutil", "eject", id).Run() },
	}
}
