//go:build !windows

package main

import (
	"encoding/json"
	"errors"
)

func apply(string, string, string, string, uint32, *json.Encoder) error {
	return errors.New("此更新包仅支持 Windows")
}
