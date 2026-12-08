package dns

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"strings"
	"time"
)

// Record is one parsed DNS address record (A or AAAA).
type Record struct {
	Type string
	Data string
}

// Resolver is a minimal DNS client for A/AAAA lookups against one specific
// resolver. It parses only the address RDATA, which is a fixed 4 or 16 bytes,
// and never follows compression pointers, so a malicious response cannot
// trigger pointer recursion.
type Resolver struct {
	Server  string
	Port    int
	Timeout int
	UDP     bool
}

// Record type names a caller may query.
const (
	TypeA    = "A"
	TypeAAAA = "AAAA"
)

// Query asks the resolver for the address records of one host.
func (r *Resolver) Query(ctx context.Context, host, recordType string) ([]Record, error) {
	queryType := typeID(recordType)
	id := uint16(rand.IntN(0x10000))
	request := buildQuery(host, queryType, id)

	var raw []byte
	var err error
	if r.usesTCP() {
		raw, err = r.exchangeTCP(ctx, request)
	} else {
		raw, err = r.exchangeUDP(ctx, request)
	}
	if err != nil {
		return nil, err
	}

	if len(raw) < 12 {
		return nil, errors.New("return buffer too small")
	}
	if binary.BigEndian.Uint16(raw) != id {
		return nil, errors.New("DNS response transaction id mismatch")
	}
	if !r.usesTCP() && binary.BigEndian.Uint16(raw[2:])&0x0200 != 0 {
		return nil, errors.New("response too big for UDP, retry with TCP")
	}

	return ParseAnswers(raw, recordType), nil
}

// ParseAnswers reads the answer section and returns only the address records
// of the wanted type. It is a pure function of the response bytes.
func ParseAnswers(raw []byte, recordType string) []Record {
	if len(raw) < 12 {
		return nil
	}

	questions := int(binary.BigEndian.Uint16(raw[4:]))
	answers := int(binary.BigEndian.Uint16(raw[6:]))
	offset := 12

	for range questions {
		offset = skipName(raw, offset) + 4
		if offset > len(raw) {
			return nil
		}
	}

	wanted := typeID(recordType)
	records := make([]Record, 0, answers)

	for range answers {
		offset = skipName(raw, offset)
		if offset+10 > len(raw) {
			break
		}

		recordTypeID := binary.BigEndian.Uint16(raw[offset:])
		length := int(binary.BigEndian.Uint16(raw[offset+8:]))
		offset += 10

		if offset+length > len(raw) {
			break
		}
		rdata := raw[offset : offset+length]
		offset += length

		if recordTypeID != wanted {
			continue
		}
		if (wanted == 1 && length == 4) || (wanted == 28 && length == 16) {
			ip := net.IP(append([]byte(nil), rdata...))
			records = append(records, Record{Type: recordType, Data: ip.String()})
		}
	}

	return records
}

func (r *Resolver) usesTCP() bool {
	return !r.UDP
}

func (r *Resolver) address() string {
	port := r.Port
	if port == 0 {
		port = 53
	}

	return net.JoinHostPort(r.Server, fmt.Sprint(port))
}

func (r *Resolver) timeout() time.Duration {
	seconds := r.Timeout
	if seconds == 0 {
		seconds = 5
	}

	return time.Duration(seconds) * time.Second
}

func (r *Resolver) exchangeUDP(ctx context.Context, request []byte) ([]byte, error) {
	dialer := net.Dialer{Timeout: r.timeout()}
	connection, err := dialer.DialContext(ctx, "udp", r.address())
	if err != nil {
		return nil, fmt.Errorf("failed to open socket: %w", err)
	}
	defer connection.Close()

	_ = connection.SetDeadline(time.Now().Add(r.timeout()))
	if _, err := connection.Write(request); err != nil {
		return nil, fmt.Errorf("failed to write question to socket: %w", err)
	}

	buffer := make([]byte, 4096)
	read, err := connection.Read(buffer)
	if err != nil {
		return nil, fmt.Errorf("failed to read data buffer: %w", err)
	}

	return buffer[:read], nil
}

func (r *Resolver) exchangeTCP(ctx context.Context, request []byte) ([]byte, error) {
	dialer := net.Dialer{Timeout: r.timeout()}
	connection, err := dialer.DialContext(ctx, "tcp", r.address())
	if err != nil {
		return nil, fmt.Errorf("failed to open socket: %w", err)
	}
	defer connection.Close()

	_ = connection.SetDeadline(time.Now().Add(r.timeout()))

	message := make([]byte, 2+len(request))
	binary.BigEndian.PutUint16(message, uint16(len(request)))
	copy(message[2:], request)
	if _, err := connection.Write(message); err != nil {
		return nil, fmt.Errorf("failed to write question to TCP socket: %w", err)
	}

	size, err := readTCP(connection, 2)
	if err != nil {
		return nil, fmt.Errorf("failed to read size from TCP socket: %w", err)
	}
	length := int(binary.BigEndian.Uint16(size))
	if length == 0 {
		return nil, nil
	}

	raw, err := readTCP(connection, length)
	if err != nil {
		return nil, fmt.Errorf("failed to read data buffer: %w", err)
	}

	return raw, nil
}

func readTCP(connection net.Conn, size int) ([]byte, error) {
	buffer := make([]byte, 0, size)
	for len(buffer) < size {
		chunk := make([]byte, size-len(buffer))
		read, err := connection.Read(chunk)
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}

			return nil, err
		}
		if read == 0 {
			break
		}
		buffer = append(buffer, chunk[:read]...)
	}
	if len(buffer) != size {
		return nil, errors.New("short read")
	}

	return buffer, nil
}

// skipName returns the offset just past one on-wire domain name. Compression
// pointers are two-byte fields that are never followed, and the label walk is
// capped, so the function always terminates in bounded time.
func skipName(raw []byte, offset int) int {
	for range 129 {
		if offset >= len(raw) {
			return len(raw)
		}

		marker := raw[offset]

		if marker == 0 {
			return offset + 1
		}
		if marker&0xC0 == 0xC0 {
			return offset + 2
		}
		if marker&0xC0 != 0 {
			return len(raw)
		}

		offset += 1 + int(marker)
	}

	return len(raw)
}

func buildQuery(host string, queryType, id uint16) []byte {
	query := make([]byte, 12, 12+len(host)+6)
	binary.BigEndian.PutUint16(query, id)
	binary.BigEndian.PutUint16(query[2:], 0x0100)
	binary.BigEndian.PutUint16(query[4:], 1)

	for _, label := range strings.Split(strings.Trim(host, "."), ".") {
		if label == "" {
			continue
		}
		if len(label) > 63 {
			label = label[:63]
		}
		query = append(query, byte(len(label)))
		query = append(query, label...)
	}
	query = append(query, 0)
	query = binary.BigEndian.AppendUint16(query, queryType)
	query = binary.BigEndian.AppendUint16(query, 1)

	return query
}

func typeID(recordType string) uint16 {
	if recordType == TypeAAAA {
		return 28
	}

	return 1
}
