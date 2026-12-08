package remotefs

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
)

// WriteFileAtomic writes a file the way the config and route caches need it:
// a temporary file in the same directory, then a rename over the target.
// Readers see the old file or the new complete file, never a partial one. On a
// failure the old file stays.
func WriteFileAtomic(target string, contents []byte) (int, error) {
	directory := filepath.Dir(target)
	base := filepath.Base(target)

	// os.CreateTemp would create the file with 0600. Opening with 0666 applies
	// the umask, which gives the mode of a plain create.
	temporary := filepath.Join(directory, "."+base+"."+p02RandomSuffix()+".tmp")
	file, err := os.OpenFile(temporary, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return 0, fmt.Errorf("Could not create a temporary file to write [%s].", target)
	}

	written, writeErr := file.Write(contents)
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil || written != len(contents) {
		_ = os.Remove(temporary)

		return 0, fmt.Errorf("Could not write [%s].", target)
	}

	if err := os.Rename(temporary, target); err != nil {
		_ = os.Remove(temporary)

		return 0, fmt.Errorf("Could not replace [%s].", target)
	}

	return written, nil
}

func p02RandomSuffix() string {
	var buffer [8]byte
	if _, err := rand.Read(buffer[:]); err != nil {
		return "tmp"
	}

	return hex.EncodeToString(buffer[:])
}
