package bridge_test

import (
	"context"
	"testing"
	"time"

	"app/internal/bridge"
)

func TestMemoryStoreReopensAClaimWhoseProcessDied(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	store := bridge.NewMemoryStore(time.Hour)
	store.RunningTTL = time.Minute
	store.Now = func() time.Time { return now }

	ctx := context.Background()
	id := "0123456789abcdef0123456789abcdef"

	if state, _ := store.Reserve(ctx, id); state != bridge.StateNew {
		t.Fatalf("first reserve = %s, want new", state)
	}
	if state, _ := store.Reserve(ctx, id); state != bridge.StateRunning {
		t.Fatalf("second reserve = %s, want running", state)
	}

	now = now.Add(2 * time.Minute)

	if state, _ := store.Reserve(ctx, id); state != bridge.StateNew {
		t.Fatalf("reserve after the lease = %s, want new", state)
	}
}

func TestMemoryStoreKeepsAFinishedIDADuplicate(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	store := bridge.NewMemoryStore(time.Hour)
	store.Now = func() time.Time { return now }

	ctx := context.Background()
	id := "0123456789abcdef0123456789abcdef"

	if _, err := store.Reserve(ctx, id); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if err := store.Complete(ctx, id); err != nil {
		t.Fatalf("complete: %v", err)
	}

	now = now.Add(30 * time.Minute)
	if state, _ := store.Reserve(ctx, id); state != bridge.StateDone {
		t.Fatalf("reserve within the done TTL = %s, want done", state)
	}

	now = now.Add(2 * time.Hour)
	if state, _ := store.Reserve(ctx, id); state != bridge.StateNew {
		t.Fatalf("reserve after the done TTL = %s, want new", state)
	}
}

func TestMemoryStoreForgetsAFailedClaimOnly(t *testing.T) {
	store := bridge.NewMemoryStore(0)
	ctx := context.Background()
	id := "0123456789abcdef0123456789abcdef"

	if _, err := store.Reserve(ctx, id); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if err := store.Complete(ctx, id); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if err := store.Release(ctx, id); err != nil {
		t.Fatalf("release: %v", err)
	}

	if state, _ := store.Reserve(ctx, id); state != bridge.StateDone {
		t.Fatalf("reserve after a late release = %s, want done", state)
	}
}
