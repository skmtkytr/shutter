package main

import (
	"errors"
	"os"
	"syscall"
)

func field(data []int8) string {
	b := make([]byte, 0, len(data))
	for _, ch := range data {
		if ch == 0 {
			break
		}
		b = append(b, byte(ch))
	}
	return string(b)
}

func checkSMB(f *os.File, c config) error {
	var s syscall.Statfs_t
	if err := syscall.Fstatfs(int(f.Fd()), &s); err != nil {
		return err
	}
	return validateMount(c, field(s.Fstypename[:]), field(s.Mntonname[:]), field(s.Mntfromname[:]))
}

func checkDevice(path, id string) error {
	var s syscall.Statfs_t
	if err := syscall.Statfs(path, &s); err != nil {
		return err
	}
	if field(s.Mntonname[:]) != path || field(s.Mntfromname[:]) != "/dev/"+id {
		return errors.New("SD device mismatch")
	}
	return nil
}

func changeTime(st os.FileInfo) int64 {
	return st.Sys().(*syscall.Stat_t).Ctimespec.Nano()
}

func fatCard(path string) bool {
	var fs syscall.Statfs_t
	if syscall.Statfs(path, &fs) != nil {
		return false
	}
	switch field(fs.Fstypename[:]) {
	case "msdos", "exfat":
		return true
	}
	return false
}

func birthNS(st os.FileInfo) int64 { return st.Sys().(*syscall.Stat_t).Birthtimespec.Nano() }

func restoreBirth(s *syscall.Stat_t, ns int64) { s.Birthtimespec = syscall.NsecToTimespec(ns) }
