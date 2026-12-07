package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

// Handler runs one job. The envelope ID is its idempotency key: the Receiver
// runs a handler once per id while its Store remembers the id, and a handler
// that must stay idempotent across a restart records the id itself.
type Handler func(ctx context.Context, envelope Envelope) error

// Receiver is the http.Handler for the jobs that PHP sends to Go. Mount it on
// the private network, for example at POST /internal/jobs.
//
// It answers 200 with "done" or "duplicate", 202 with "running" when another
// delivery holds the same id, 400 for a body that is not an envelope, 401 for a
// missing, stale or wrong signature, 404 for a job it does not have, 500 for a
// job that failed, and 503 when the store or the receiver itself is not ready.
type Receiver struct {
	Key  *Key
	Jobs map[string]Handler
	// Store defaults to a MemoryStore with DefaultStoreTTL.
	Store Store
	// MaxSkew defaults to DefaultMaxSkew.
	MaxSkew time.Duration
	// MaxBody defaults to 1 MiB.
	MaxBody int64
	// Now defaults to time.Now.
	Now func() time.Time
}

// NewReceiver builds a receiver that runs jobs.
func NewReceiver(key *Key, jobs map[string]Handler) *Receiver {
	return &Receiver{Key: key, Jobs: jobs, Store: NewMemoryStore(0)}
}

func (r *Receiver) ServeHTTP(w http.ResponseWriter, request *http.Request) {
	if r.Key == nil || r.Store == nil {
		r.reply(w, http.StatusServiceUnavailable, envelopeReply{Status: StatusFailed, Error: "the bridge receiver has no key or store"})

		return
	}

	if request.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		r.reply(w, http.StatusMethodNotAllowed, envelopeReply{Status: StatusFailed, Error: "the bridge accepts POST"})

		return
	}

	body, err := io.ReadAll(io.LimitReader(request.Body, r.maxBody()+1))
	if err != nil {
		r.reply(w, http.StatusBadRequest, envelopeReply{Status: StatusFailed, Error: "read body: " + err.Error()})

		return
	}
	if int64(len(body)) > r.maxBody() {
		r.reply(w, http.StatusRequestEntityTooLarge, envelopeReply{Status: StatusFailed, Error: "the body is too large"})

		return
	}

	timestamp, err := strconv.ParseInt(request.Header.Get(TimestampHeader), 10, 64)
	if err != nil || timestamp <= 0 {
		r.reply(w, http.StatusUnauthorized, envelopeReply{Status: StatusFailed, Error: "missing or invalid " + TimestampHeader})

		return
	}
	if err := r.Key.Verify(timestamp, body, request.Header.Get(SignatureHeader), r.now(), r.MaxSkew); err != nil {
		r.reply(w, http.StatusUnauthorized, envelopeReply{Status: StatusFailed, Error: err.Error()})

		return
	}

	envelope, err := DecodeEnvelope(body)
	if err != nil {
		r.reply(w, http.StatusBadRequest, envelopeReply{Status: StatusFailed, Error: err.Error()})

		return
	}

	job, ok := r.Jobs[envelope.Job]
	if !ok {
		r.reply(w, http.StatusNotFound, envelopeReply{ID: envelope.ID, Status: StatusFailed, Error: "unknown job " + envelope.Job})

		return
	}

	switch state, err := r.Store.Reserve(request.Context(), envelope.ID); {
	case err != nil:
		r.reply(w, http.StatusServiceUnavailable, envelopeReply{ID: envelope.ID, Status: StatusFailed, Error: "reserve the envelope: " + err.Error()})
	case state == StateDone:
		r.reply(w, http.StatusOK, envelopeReply{ID: envelope.ID, Status: StatusDuplicate})
	case state == StateRunning:
		w.Header().Set("Retry-After", "5")
		r.reply(w, http.StatusAccepted, envelopeReply{ID: envelope.ID, Status: StatusRunning})
	default:
		r.run(w, request, job, envelope)
	}
}

func (r *Receiver) run(w http.ResponseWriter, request *http.Request, job Handler, envelope Envelope) {
	err := job(request.Context(), envelope)
	if err != nil {
		// The job did not finish, so the id goes back to new and the sender's
		// retry runs it again.
		if releaseErr := r.Store.Release(request.Context(), envelope.ID); releaseErr != nil {
			r.reply(w, http.StatusServiceUnavailable, envelopeReply{ID: envelope.ID, Status: StatusFailed, Error: fmt.Sprintf("job: %v; release: %v", err, releaseErr)})

			return
		}

		r.reply(w, http.StatusInternalServerError, envelopeReply{ID: envelope.ID, Status: StatusFailed, Error: err.Error()})

		return
	}

	if err := r.Store.Complete(request.Context(), envelope.ID); err != nil {
		// The job ran but the run is not recorded, so a retry may run it again.
		// A handler that writes outside this process keys on the envelope ID.
		r.reply(w, http.StatusServiceUnavailable, envelopeReply{ID: envelope.ID, Status: StatusFailed, Error: "complete the envelope: " + err.Error()})

		return
	}

	r.reply(w, http.StatusOK, envelopeReply{ID: envelope.ID, Status: StatusDone})
}

type envelopeReply struct {
	ID     string `json:"id,omitempty"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

func (r *Receiver) reply(w http.ResponseWriter, status int, reply envelopeReply) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	encoded, err := json.Marshal(reply)
	if err != nil {
		// The reply has only strings, so this cannot fail in practice.
		return
	}
	_, _ = w.Write(encoded)
}

func (r *Receiver) maxBody() int64 {
	if r.MaxBody <= 0 {
		return 1 << 20
	}

	return r.MaxBody
}

func (r *Receiver) now() time.Time {
	if r.Now == nil {
		return time.Now()
	}

	return r.Now()
}
