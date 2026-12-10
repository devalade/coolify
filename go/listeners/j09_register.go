package listeners

// J-09 registers the queue monitoring listeners without touching the shared
// All list in listeners.go.

import laravel "go.laravel.com"

func init() {
	All = append(All,
		laravel.Listen(J09LogJobProcessed),
		laravel.Listen(J09LogJobFailed),
	)
}
