//go:build unix

package uploadlimit

import "syscall"

// freeBytes is disk_free_space(): the bytes a process may still write on the
// disk that holds path.
func freeBytes(path string) (int64, bool) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, false
	}

	return int64(stat.Bavail) * int64(stat.Bsize), true
}
