package sharing

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

func safeRead(r *os.Root, n string) (*os.File, error) { return r.Open(n) }
func singleLink(f *os.File, _ os.FileInfo) bool {
	var st windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &st) == nil && st.NumberOfLinks == 1 && st.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
}
func identity(d *os.Root) (string, error) {
	f, e := d.Open(".")
	if e != nil {
		return "", ErrPath
	}
	defer f.Close()
	return fileIdentity(f)
}
func fileIdentity(f *os.File) (string, error) {
	var st windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &st) != nil || st.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return "", ErrPath
	}
	return fmt.Sprintf("%d:%d:%d:%d", st.VolumeSerialNumber, st.FileIndexHigh, st.FileIndexLow, st.CreationTime.Nanoseconds()), nil
}
