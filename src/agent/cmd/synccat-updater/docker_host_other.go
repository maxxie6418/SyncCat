//go:build !linux

package main

import "errors"

func serveDockerHost([]string) error {
	return errors.New("Docker 宿主机更新器仅支持 Linux")
}
