//go:build !darwin

package main

import (
	"errors"
	"os"
	"syscall"
)

var unsupported = errors.New("requires macOS")

func checkSMB(*os.File, config) error { return unsupported }

func checkDevice(string, string) error { return unsupported }

func changeTime(os.FileInfo) int64 { return 0 }

func fatCard(string) bool       { return false }
func birthNS(os.FileInfo) int64 { return 0 }

func restoreBirth(*syscall.Stat_t, int64) {}
