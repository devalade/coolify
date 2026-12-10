package services

import "context"

// U24ServiceIsStarting reports whether a start or restart of the service is
// still queued or in progress, for the image update of the Security page.
func U24ServiceIsStarting(ctx context.Context, uuid string) bool {
	starting, err := a12ServiceIsStarting(ctx, uuid)
	if err != nil {
		// A failed check must not let a second restart run beside the first.
		return true
	}

	return starting
}
