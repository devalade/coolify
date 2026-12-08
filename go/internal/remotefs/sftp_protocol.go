package remotefs

import (
	"encoding/binary"
	"math"
	"time"
)

// SFTP version 3 message types.
const (
	fxpInit     = 1
	fxpVersion  = 2
	fxpOpen     = 3
	fxpClose    = 4
	fxpRead     = 5
	fxpWrite    = 6
	fxpOpenDir  = 11
	fxpReadDir  = 12
	fxpRemove   = 13
	fxpMkdir    = 14
	fxpRmdir    = 15
	fxpStat     = 17
	fxpRename   = 18
	fxpStatus   = 101
	fxpHandle   = 102
	fxpData     = 103
	fxpName     = 104
	fxpAttrs    = 105
	fxpExtended = 200
)

// posixRename is the OpenSSH extension for a rename that replaces the
// destination, as rename(2) does.
const posixRename = "posix-rename@openssh.com"

const (
	fxfRead  = 0x01
	fxfWrite = 0x02
	fxfCreat = 0x08
	fxfTrunc = 0x10
)

const (
	attrSize        = 0x01
	attrUIDGID      = 0x02
	attrPermissions = 0x04
	attrACModTime   = 0x08
	attrExtended    = 0x80000000
)

const (
	sftpStatusOK         = 0
	sftpStatusEOF        = 1
	sftpStatusNoSuchFile = 2
	sftpStatusFailure    = 4
)

const (
	// sftpChunkBytes is a read and write size that every SFTP server must
	// support.
	sftpChunkBytes = 32768
	// sftpReadsInFlight is the number of read requests that a download keeps
	// in flight.
	sftpReadsInFlight = 32
	// sftpMaxPacketBytes refuses a larger packet, so a broken or hostile
	// server cannot fill the memory.
	sftpMaxPacketBytes = 1048576
)

var sftpStatusNames = map[uint32]string{
	0: "SSH_FX_OK",
	1: "SSH_FX_EOF",
	2: "SSH_FX_NO_SUCH_FILE",
	3: "SSH_FX_PERMISSION_DENIED",
	4: "SSH_FX_FAILURE",
	5: "SSH_FX_BAD_MESSAGE",
	6: "SSH_FX_NO_CONNECTION",
	7: "SSH_FX_CONNECTION_LOST",
	8: "SSH_FX_OP_UNSUPPORTED",
}

type sftpKind int

const (
	sftpKindUnknown sftpKind = iota
	sftpKindFile
	sftpKindDirectory
	sftpKindOther
)

type sftpStat struct {
	kind     sftpKind
	size     *int64
	modified *time.Time
}

type sftpEntry struct {
	name string
	stat sftpStat
}

// sftpReader reads the fields of an SFTP packet in order.
type sftpReader struct {
	data   []byte
	offset int
}

func newSFTPReader(data []byte) *sftpReader {
	return &sftpReader{data: data}
}

func (r *sftpReader) take(n int) ([]byte, error) {
	if n < 0 || n > r.remaining() {
		return nil, &ConnectionError{Message: "The SFTP server sent a packet that is too short."}
	}
	value := r.data[r.offset : r.offset+n]
	r.offset += n

	return value, nil
}

func (r *sftpReader) uint32() (uint32, error) {
	value, err := r.take(4)
	if err != nil {
		return 0, err
	}

	return binary.BigEndian.Uint32(value), nil
}

func (r *sftpReader) uint64() (uint64, error) {
	value, err := r.take(8)
	if err != nil {
		return 0, err
	}
	number := binary.BigEndian.Uint64(value)
	if number > math.MaxInt64 {
		return 0, &ConnectionError{Message: "The SFTP server sent a value that is too large."}
	}

	return number, nil
}

func (r *sftpReader) str() (string, error) {
	length, err := r.uint32()
	if err != nil {
		return "", err
	}

	value, err := r.take(int(length))
	if err != nil {
		return "", err
	}

	return string(value), nil
}

func (r *sftpReader) remaining() int {
	return len(r.data) - r.offset
}

// sftpAttributes reads the attributes structure of SFTP version 3. The kind is
// unknown when the server leaves out the permissions, which version 3 allows.
func sftpAttributes(r *sftpReader) (sftpStat, error) {
	stat := sftpStat{kind: sftpKindUnknown}

	flags, err := r.uint32()
	if err != nil {
		return stat, err
	}
	if flags&attrSize != 0 {
		size, err := r.uint64()
		if err != nil {
			return stat, err
		}
		value := int64(size)
		stat.size = &value
	}
	if flags&attrUIDGID != 0 {
		if _, err := r.take(8); err != nil {
			return stat, err
		}
	}
	var permissions *uint32
	if flags&attrPermissions != 0 {
		value, err := r.uint32()
		if err != nil {
			return stat, err
		}
		permissions = &value
	}
	if flags&attrACModTime != 0 {
		if _, err := r.take(4); err != nil {
			return stat, err
		}
		seconds, err := r.uint32()
		if err != nil {
			return stat, err
		}
		modified := time.Unix(int64(seconds), 0)
		stat.modified = &modified
	}
	if flags&attrExtended != 0 {
		count, err := r.uint32()
		if err != nil {
			return stat, err
		}
		for i := uint32(0); i < count; i++ {
			if _, err := r.str(); err != nil {
				return stat, err
			}
			if _, err := r.str(); err != nil {
				return stat, err
			}
		}
	}

	if permissions != nil {
		switch *permissions & 0o170000 {
		case 0o100000:
			stat.kind = sftpKindFile
		case 0o040000:
			stat.kind = sftpKindDirectory
		default:
			stat.kind = sftpKindOther
		}
	}

	return stat, nil
}

func sftpString(value string) []byte {
	data := make([]byte, 4+len(value))
	binary.BigEndian.PutUint32(data, uint32(len(value)))
	copy(data[4:], value)

	return data
}

func sftpUint64(value uint64) []byte {
	var data [8]byte
	binary.BigEndian.PutUint64(data[:], value)

	return data[:]
}

func sftpFailure(payload []byte) error {
	reader := newSFTPReader(payload)
	code, err := reader.uint32()
	if err != nil {
		return err
	}
	message := ""
	if reader.remaining() >= 4 {
		if value, err := reader.str(); err == nil {
			message = value
		}
	}

	return &StatusError{Status: code, Message: message}
}

func sftpStatusOf(payload []byte) uint32 {
	if len(payload) < 4 {
		return 0
	}

	return binary.BigEndian.Uint32(payload[:4])
}
