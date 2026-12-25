//go:build !linux

package main

import "errors"

func freeSpaceBytes(path string) (int64, error) {
	return 0, errors.New("filesystem free-space query is only available on Linux")
}
