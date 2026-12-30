package main

import (
	"os"

	"golang.org/x/sys/windows"
)

var compareObjectHandles = windows.NewLazySystemDLL("kernelbase.dll").NewProc("CompareObjectHandles")

func sameFile(a, b *os.File) bool {
	handleA, handleB := windows.Handle(a.Fd()), windows.Handle(b.Fd())
	switch {
	case isConsole(handleA) && isConsole(handleB):
		return true
	case isDisk(handleA) && isDisk(handleB):
		infoA, errA := a.Stat()
		infoB, errB := b.Stat()
		return errA == nil && errB == nil && os.SameFile(infoA, infoB)
	case compareObjectHandles.Find() != nil:
		return false
	}
	same, _, _ := compareObjectHandles.Call(uintptr(handleA), uintptr(handleB))
	return same != 0
}

func isConsole(handle windows.Handle) bool {
	var mode uint32
	return windows.GetConsoleMode(handle, &mode) == nil
}

func isDisk(handle windows.Handle) bool {
	kind, err := windows.GetFileType(handle)
	return err == nil && kind == windows.FILE_TYPE_DISK
}
