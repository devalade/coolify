package jobs

import (
	"context"
	"strconv"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/queue"

	"app/internal/containerfiles"
)

// ServerFilesFromServerUniqueSeconds is how long one queued sync blocks another
// one for the same resource. A deployment can call for a sync several times in a
// row, and only one has to wait.
const ServerFilesFromServerUniqueSeconds = 600

// ServerFilesFromServer syncs the file volumes of a resource from its server.
// Only one sync per resource waits in the queue; a dispatch while a sync runs
// queues the next one.
type ServerFilesFromServer struct {
	ResourceType string
	ResourceID   int64
}

// JobOptions puts the sync on the high queue, as the PHP job does.
func (ServerFilesFromServer) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: 300 * time.Second}
}

// ServerFilesFromServerKey is the deduplication key of one resource.
func ServerFilesFromServerKey(kind containerfiles.ResourceKind, id int64) string {
	return "server-files-from-server:" + string(kind) + ":" + strconv.FormatInt(id, 10)
}

// DispatchServerFilesFromServer queues one sync per resource. It reports whether
// this call queued the job.
func DispatchServerFilesFromServer(ctx context.Context, kind containerfiles.ResourceKind, id int64) (bool, error) {
	added, err := cache.Add(ctx, ServerFilesFromServerKey(kind, id), true, ServerFilesFromServerUniqueSeconds*time.Second)
	if err != nil || !added {
		return false, err
	}
	if _, err := queue.Dispatch(ctx, ServerFilesFromServer{ResourceType: string(kind), ResourceID: id}); err != nil {
		_ = cache.Forget(ctx, ServerFilesFromServerKey(kind, id))

		return false, err
	}

	return true, nil
}

// Handle syncs the volumes. The unique window ends when processing starts, so a
// deployment that follows this one can queue another sync.
func (j ServerFilesFromServer) Handle(ctx context.Context) error {
	kind := containerfiles.ResourceKind(j.ResourceType)
	_ = cache.Forget(ctx, ServerFilesFromServerKey(kind, j.ResourceID))

	return containerfiles.SyncResourceFiles(ctx, kind, j.ResourceID, true, e25RemoteFor)
}
