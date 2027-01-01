//go:build !darwin

package main

import (
	"errors"
	"os"
)

var unsupported = errors.New("requires macOS")

func checkSMB(*os.File, config) error { return unsupported }

func checkDevice(string, string) error { return unsupported }
