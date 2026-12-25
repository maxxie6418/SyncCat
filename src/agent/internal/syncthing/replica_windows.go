package syncthing

import (
	"golang.org/x/sys/windows"
	"os"
	"unsafe"
)

func protectReplica(data []byte, encrypt bool) ([]byte, error) {
	if len(data) == 0 || len(data) > 8192 {
		return nil, errRecovery
	}
	src := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var dst windows.DataBlob
	var err error
	if encrypt {
		err = windows.CryptProtectData(&src, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &dst)
	} else {
		err = windows.CryptUnprotectData(&src, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &dst)
	}
	if err != nil {
		return nil, errRecovery
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(dst.Data)))
	raw := unsafe.Slice(dst.Data, dst.Size)
	defer clear(raw)
	return append([]byte(nil), raw...), nil
}
func readReplicaSecret(path string) (string, error) {
	b, e := os.ReadFile(path)
	if e != nil {
		return "", e
	}
	raw, e := protectReplica(b, false)
	defer clear(raw)
	return string(raw), e
}
func saveReplicaSecret(path, key string) error {
	if old, e := readReplicaSecret(path); e == nil && old == key {
		return nil
	}
	data, e := protectReplica([]byte(key), true)
	if e != nil {
		return e
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(data)
	if e == nil {
		e = f.Sync()
	}
	if closeErr := f.Close(); e != nil || closeErr != nil {
		_ = os.Remove(path)
		return errRecovery
	}
	old, e := readReplicaSecret(path)
	if e != nil || old != key {
		_ = os.Remove(path)
		return errRecovery
	}
	return nil
}
