package syncthing

import "golang.org/x/sys/windows"

func volumeSpace(dir string) (uint64, uint64, bool) {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, 0, false
	}
	var free, total uint64
	err = windows.GetDiskFreeSpaceEx(p, &free, &total, nil)
	return free, total, err == nil && total > 0
}
