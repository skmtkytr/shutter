//go:build cgo

package main

/*
#cgo LDFLAGS: -framework AppKit
#include <stdlib.h>
void shutterMenu(const char *dir);
*/
import "C"

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

// AppKit must run on the initial process thread.
func init() {
	if len(os.Args) == 2 && os.Args[1] == "menu" {
		runtime.LockOSThread()
	}
}

func menu(dir string) error {
	path := C.CString(dir)
	defer C.free(unsafe.Pointer(path))
	C.shutterMenu(path)
	return nil
}

//export shutterSnapshot
func shutterSnapshot(path *C.char) *C.char {
	dir := C.GoString(path)
	now := time.Now()
	p := withLiveTransfer(readProgress(dir), dir, now)
	stageDir := supportDir(dir)
	nas := readUpload(dir, stageDir)
	m := menuJobs(p, nas, hasQueuedMedia(stageDir), now)
	m.History = lastHistory(dir)
	data, _ := json.Marshal(m)
	return C.CString(string(data))
}

//export shutterAction
func shutterAction(path *C.char, action C.int) *C.char {
	a, err := loadApp(C.GoString(path))
	if err != nil {
		return C.CString("設定を確認してください　" + err.Error())
	}
	switch action {
	case 0:
		err = a.importCard(false)
	case 4:
		err = a.upload()
	default:
		var folder string
		folder, err = a.menuFolder(action == 2)
		if err == nil {
			err = exec.Command("/usr/bin/open", folder).Run()
		}
	}
	switch {
	case err == nil:
		return C.CString("")
	case errors.Is(err, errNoCard):
		return C.CString("SD カードが見つかりません")
	case errors.Is(err, syscall.EWOULDBLOCK):
		return C.CString("同じ処理がすでに進行中です")
	case errors.Is(err, errOffline):
		return C.CString("Finder で共有に接続してください")
	default:
		return C.CString("保留　" + err.Error())
	}
}
