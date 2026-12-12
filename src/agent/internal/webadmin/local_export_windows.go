package webadmin

import (
	"os"

	"golang.org/x/sys/windows"
)

// Keep deletion pending while writing. Even a forced exit during a stuck write
// releases the file handle and removes the unpublished temporary file.
func newExportFile(name string) (*os.File, error) {
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(path, windows.GENERIC_WRITE|windows.DELETE, 0, nil, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	remove := byte(1)
	if err := windows.SetFileInformationByHandle(handle, windows.FileDispositionInfo, &remove, 1); err != nil {
		windows.CloseHandle(handle)
		os.Remove(name)
		return nil, err
	}
	return os.NewFile(uintptr(handle), name), nil
}

func finishExportFile(file *os.File) error {
	keep := byte(0)
	if err := windows.SetFileInformationByHandle(windows.Handle(file.Fd()), windows.FileDispositionInfo, &keep, 1); err != nil {
		return err
	}
	return file.Close()
}

func publishExport(name, target string) error {
	src, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	// MoveFile refuses an existing target and also works on volumes without hard links.
	return windows.MoveFile(src, dst)
}
