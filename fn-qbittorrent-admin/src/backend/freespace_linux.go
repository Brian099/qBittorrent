//go:build linux

package main

import "syscall"

// freeSpaceBytes reports the space available to the unprivileged package user
// on the filesystem that contains path.
func freeSpaceBytes(path string) (int64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, err
	}
	if stat.Bsize <= 0 || stat.Bavail == 0 {
		return 0, nil
	}
	return int64(stat.Bavail * uint64(stat.Bsize)), nil
}
