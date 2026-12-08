package remotefs

import (
	"errors"
	"fmt"
)

var (
	// ErrNotFound reports a path that does not exist on the storage.
	ErrNotFound = errors.New("the path does not exist")
	// ErrUnsupported reports an operation that the protocol of the storage
	// cannot do, such as a copy on SFTP or FTPS.
	ErrUnsupported = errors.New("the storage does not support this operation")
)

// StatusError is an SFTP request that the server refused, for example with
// SSH_FX_PERMISSION_DENIED.
type StatusError struct {
	Status  uint32
	Message string
}

func (e *StatusError) Error() string {
	name, ok := sftpStatusNames[e.Status]
	if !ok {
		name = fmt.Sprintf("SSH_FX_%d", e.Status)
	}
	if e.Message == "" {
		return name
	}

	return name + ": " + e.Message
}

// Is reports a missing path as ErrNotFound, so callers do not read the status
// codes of the protocol.
func (e *StatusError) Is(target error) bool {
	return target == ErrNotFound && e.Status == sftpStatusNoSuchFile
}

// ConnectionError is a connection that could not be opened or kept. Its
// message is what ssh printed, when it printed anything.
type ConnectionError struct {
	Message string
	Err     error
}

func (e *ConnectionError) Error() string {
	return e.Message
}

func (e *ConnectionError) Unwrap() error {
	return e.Err
}

// HostKeyChangedError is an SFTP server whose key no longer matches the key of
// the storage.
type HostKeyChangedError struct {
	Host string
	Err  error
}

func (e *HostKeyChangedError) Error() string {
	return "The SSH host key of the SFTP server " + e.Host + " changed. If you expect this change, for example after a reinstall of the server, reset the host key in the storage settings and validate the connection again."
}

func (e *HostKeyChangedError) Unwrap() error {
	return e.Err
}

// FTPReplyError is an FTP command that the server refused.
type FTPReplyError struct {
	Code    int
	Message string
}

func (e *FTPReplyError) Error() string {
	return fmt.Sprintf("FTPS request failed: %d %s", e.Code, e.Message)
}

// Is reports the 550 reply that an existence check reads as a missing path.
func (e *FTPReplyError) Is(target error) bool {
	return target == ErrNotFound && e.Code == 550
}

// HTTPStatusError is a WebDAV server that answered with a status outside 2xx.
type HTTPStatusError struct {
	Status int
	Reason string
}

func (e *HTTPStatusError) Error() string {
	return fmt.Sprintf("The WebDAV server answered with HTTP %d %s.", e.Status, e.Reason)
}

func (e *HTTPStatusError) Is(target error) bool {
	return target == ErrNotFound && e.Status == 404
}
