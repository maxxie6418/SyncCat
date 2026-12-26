package cloud

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

const accountFileLimit = 4 << 20

var (
	errAccountStore  = errors.New("无法安全读写网盘账号，请检查本机数据目录和 Windows 用户身份。")
	accountProtector = protectAccounts
)

func loadAccounts(file string) ([]Account, error) {
	f, err := os.Open(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errAccountStore
	}
	defer f.Close()
	sealed, err := io.ReadAll(io.LimitReader(f, accountFileLimit+1))
	if err != nil || len(sealed) == 0 || len(sealed) > accountFileLimit {
		return nil, errAccountStore
	}
	raw, err := accountProtector(sealed, false)
	defer clear(raw)
	var items []Account
	if err != nil || json.Unmarshal(raw, &items) != nil {
		return nil, errAccountStore
	}
	return items, nil
}

func saveAccounts(file string, items []Account) error {
	raw, err := json.Marshal(items)
	if err != nil {
		return errAccountStore
	}
	defer clear(raw)
	sealed, err := accountProtector(raw, true)
	if err != nil || len(sealed) == 0 || len(sealed) > accountFileLimit {
		return errAccountStore
	}
	dir := filepath.Dir(file)
	if os.MkdirAll(dir, 0700) != nil {
		return errAccountStore
	}
	// Only the sealed envelope reaches disk. The existing file survives
	// protection errors, failed flushes and interrupted replacements.
	f, err := os.CreateTemp(dir, ".accounts-*")
	if err != nil {
		return errAccountStore
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(sealed); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil || os.Rename(f.Name(), file) != nil {
		return errAccountStore
	}
	return nil
}
