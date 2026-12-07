package mail

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Address is an email address with an optional display name.
type Address struct {
	Name  string `json:"name,omitempty"`
	Email string `json:"email"`
}

// String returns the address as a mail header value: "Name <email>".
func (a Address) String() string {
	email := strings.TrimSpace(a.Email)
	name := strings.TrimSpace(a.Name)
	if name == "" {
		return email
	}

	switch {
	case !isPrintableASCII(name):
		name = mime.QEncoding.Encode("utf-8", name)
	case strings.ContainsAny(name, `()<>[]:;@\,."`):
		name = `"` + strings.ReplaceAll(name, `"`, `\"`) + `"`
	}

	return name + " <" + email + ">"
}

// Message is one email. Either Text or HTML may be empty; when both are set the
// message carries them as alternative parts.
type Message struct {
	From    Address
	To      []Address
	Cc      []Address
	Bcc     []Address
	ReplyTo *Address
	Subject string
	Text    string
	HTML    string
	Headers map[string]string
}

// Render writes the message as a MIME document for SMTP.
func (m Message) Render() ([]byte, error) {
	return m.render(time.Now(), newMessageID(m.From.Email))
}

func (m Message) validate() error {
	if strings.TrimSpace(m.From.Email) == "" {
		return errors.New("mail: message has no sender")
	}

	if len(recipients(m)) == 0 {
		return errors.New("mail: message has no recipients")
	}

	return nil
}

func (m Message) render(now time.Time, messageID string) ([]byte, error) {
	if err := m.validate(); err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	writeHeader(&buf, "From", m.From.String())
	if len(m.To) > 0 {
		writeHeader(&buf, "To", joinAddresses(m.To))
	}
	if len(m.Cc) > 0 {
		writeHeader(&buf, "Cc", joinAddresses(m.Cc))
	}
	if m.ReplyTo != nil && m.ReplyTo.Email != "" {
		writeHeader(&buf, "Reply-To", m.ReplyTo.String())
	}
	writeHeader(&buf, "Subject", encodeHeaderValue(m.Subject))
	writeHeader(&buf, "Date", now.Format(time.RFC1123Z))
	writeHeader(&buf, "Message-ID", "<"+messageID+">")
	writeHeader(&buf, "MIME-Version", "1.0")

	keys := make([]string, 0, len(m.Headers))
	for key := range m.Headers {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if reservedHeader(key) {
			continue
		}
		writeHeader(&buf, key, encodeHeaderValue(m.Headers[key]))
	}

	switch {
	case m.Text != "" && m.HTML != "":
		boundary := newBoundary()
		writeHeader(&buf, "Content-Type", `multipart/alternative; boundary="`+boundary+`"`)
		buf.WriteString("\r\n")
		writeBodyPart(&buf, "--"+boundary, "text/plain", m.Text)
		writeBodyPart(&buf, "--"+boundary, "text/html", m.HTML)
		buf.WriteString("--" + boundary + "--\r\n")
	case m.HTML != "":
		writeHeader(&buf, "Content-Type", `text/html; charset=utf-8`)
		writeHeader(&buf, "Content-Transfer-Encoding", "base64")
		buf.WriteString("\r\n")
		writeBase64(&buf, m.HTML)
	default:
		writeHeader(&buf, "Content-Type", `text/plain; charset=utf-8`)
		writeHeader(&buf, "Content-Transfer-Encoding", "base64")
		buf.WriteString("\r\n")
		writeBase64(&buf, m.Text)
	}

	return buf.Bytes(), nil
}

func writeBodyPart(buf *bytes.Buffer, delimiter, contentType, body string) {
	buf.WriteString(delimiter + "\r\n")
	writeHeader(buf, "Content-Type", contentType+"; charset=utf-8")
	writeHeader(buf, "Content-Transfer-Encoding", "base64")
	buf.WriteString("\r\n")
	writeBase64(buf, body)
}

func writeHeader(buf *bytes.Buffer, name, value string) {
	buf.WriteString(name + ": " + value + "\r\n")
}

func writeBase64(buf *bytes.Buffer, body string) {
	encoded := base64.StdEncoding.EncodeToString([]byte(body))
	for len(encoded) > 76 {
		buf.WriteString(encoded[:76] + "\r\n")
		encoded = encoded[76:]
	}
	if encoded != "" {
		buf.WriteString(encoded + "\r\n")
	}
}

func joinAddresses(addresses []Address) string {
	parts := make([]string, 0, len(addresses))
	for _, address := range addresses {
		if address.Email != "" {
			parts = append(parts, address.String())
		}
	}

	return strings.Join(parts, ", ")
}

func encodeHeaderValue(value string) string {
	value = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(value)

	if utf8.ValidString(value) && isPrintableASCII(value) {
		return value
	}

	return mime.QEncoding.Encode("utf-8", value)
}

func isPrintableASCII(value string) bool {
	for _, r := range value {
		if r < 32 || r > 126 {
			return false
		}
	}

	return true
}

func reservedHeader(name string) bool {
	switch strings.ToLower(name) {
	case "from", "to", "cc", "bcc", "reply-to", "subject", "date", "message-id", "mime-version", "content-type", "content-transfer-encoding":
		return true
	}

	return false
}

func newMessageID(from string) string {
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return fmt.Sprintf("%d@localhost", time.Now().UnixNano())
	}

	domain := "localhost"
	if _, after, found := strings.Cut(from, "@"); found && after != "" {
		domain = after
	}

	return hex.EncodeToString(random) + "@" + domain
}

func newBoundary() string {
	random := make([]byte, 12)
	if _, err := rand.Read(random); err != nil {
		return fmt.Sprintf("mail-%d", time.Now().UnixNano())
	}

	return "mail-" + hex.EncodeToString(random)
}
