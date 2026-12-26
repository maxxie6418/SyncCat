//go:build !windows

package cloud

func protectAccounts([]byte, bool) ([]byte, error) {
	return nil, errAccountStore
}
