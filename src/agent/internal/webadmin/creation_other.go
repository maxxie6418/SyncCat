//go:build !windows && !linux

package webadmin

import "os"

func creationTime(*os.File, os.FileInfo) int64 { return 0 }
