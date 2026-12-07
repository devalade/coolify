package bridge

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"
)

// ErrInvalidEnvelope reports a body that is not a job envelope.
var ErrInvalidEnvelope = errors.New("bridge: invalid envelope")

const maxPayloadSize = 256 << 10

var (
	idPattern  = regexp.MustCompile(`\A[A-Za-z0-9_-]{8,64}\z`)
	jobPattern = regexp.MustCompile(`\A[a-z0-9][a-z0-9._-]{0,127}\z`)
)

// Envelope is one job that crosses the bridge.
//
// ID is the idempotency key: a retry keeps it, and the Receiver runs the job
// once for it. A job that writes outside the Receiver's Store uses ID as its
// own key so a delivery after a restart still runs once.
type Envelope struct {
	ID        string          `json:"id"`
	Job       string          `json:"job"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt int64           `json:"created_at"`
}

// NewEnvelope builds an envelope with a random id. The payload marshals to
// JSON; nil becomes an empty object so a handler always has a document.
func NewEnvelope(job string, payload any, now time.Time) (Envelope, error) {
	raw, err := encodePayload(payload)
	if err != nil {
		return Envelope{}, err
	}

	id, err := newID()
	if err != nil {
		return Envelope{}, err
	}

	envelope := Envelope{
		ID:        id,
		Job:       job,
		Payload:   raw,
		CreatedAt: now.Unix(),
	}
	if err := envelope.validate(); err != nil {
		return Envelope{}, err
	}

	return envelope, nil
}

// DecodeEnvelope reads and validates the JSON body of a request.
func DecodeEnvelope(body []byte) (Envelope, error) {
	var envelope Envelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		return Envelope{}, fmt.Errorf("%w: %v", ErrInvalidEnvelope, err)
	}
	if len(envelope.Payload) == 0 || bytes.Equal(envelope.Payload, []byte("null")) {
		envelope.Payload = json.RawMessage(`{}`)
	}
	if err := envelope.validate(); err != nil {
		return Envelope{}, err
	}

	return envelope, nil
}

// Body is the JSON document that is sent and signed. The fields encode in a
// fixed order, so the same envelope gives the same bytes.
func (e Envelope) Body() ([]byte, error) {
	if err := e.validate(); err != nil {
		return nil, err
	}

	body, err := json.Marshal(e)
	if err != nil {
		return nil, fmt.Errorf("encode envelope %s: %w", e.ID, err)
	}

	return body, nil
}

func (e Envelope) validate() error {
	if e.ID == "" || !idPattern.MatchString(e.ID) {
		return fmt.Errorf("%w: id %q", ErrInvalidEnvelope, e.ID)
	}
	if e.Job == "" || !jobPattern.MatchString(e.Job) {
		return fmt.Errorf("%w: job %q", ErrInvalidEnvelope, e.Job)
	}
	if len(e.Payload) > maxPayloadSize {
		return fmt.Errorf("%w: payload is %d bytes, the limit is %d", ErrInvalidEnvelope, len(e.Payload), maxPayloadSize)
	}
	if !json.Valid(e.Payload) {
		return fmt.Errorf("%w: payload is not JSON", ErrInvalidEnvelope)
	}
	if e.CreatedAt <= 0 {
		return fmt.Errorf("%w: created_at %d", ErrInvalidEnvelope, e.CreatedAt)
	}

	return nil
}

func encodePayload(payload any) (json.RawMessage, error) {
	if payload == nil {
		return json.RawMessage(`{}`), nil
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode payload: %w", err)
	}

	return raw, nil
}

func newID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate envelope id: %w", err)
	}

	return hex.EncodeToString(buf), nil
}
