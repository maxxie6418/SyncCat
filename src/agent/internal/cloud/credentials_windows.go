//go:build windows

package cloud

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// DPAPI binds the envelope to the current Windows user. The additional
// entropy separates it from other secrets protected by the same profile.
func protectAccounts(b []byte, encrypt bool) ([]byte, error) {
	if len(b) == 0 || len(b) > accountFileLimit {
		return nil, errAccountStore
	}
	label := []byte("SyncCat/cloud-accounts/v1")
	entropy := windows.DataBlob{Size: uint32(len(label)), Data: &label[0]}
	src := windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
	var dst windows.DataBlob
	var err error
	if encrypt {
		err = windows.CryptProtectData(&src, nil, &entropy, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &dst)
	} else {
		err = windows.CryptUnprotectData(&src, nil, &entropy, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &dst)
	}
	if err != nil {
		return nil, errAccountStore
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(dst.Data)))
	raw := unsafe.Slice(dst.Data, dst.Size)
	defer clear(raw)
	return append([]byte(nil), raw...), nil
}
