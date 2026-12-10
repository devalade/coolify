//go:build !unix

package uploadlimit

// freeBytes cannot read the free space here, so no check applies, as PHP does
// when disk_free_space() fails.
func freeBytes(string) (int64, bool) { return 0, false }
