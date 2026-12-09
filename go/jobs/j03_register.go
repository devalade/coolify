package jobs

// J-03 registers the cleanup jobs with the worker. All is built before this
// file's init runs, so appending here is what a new job needs.

func init() {
	All = append(All,
		CleanupHelperContainers{},
		CleanupInstanceStuffs{},
		CleanupStaleMultiplexedConnections{},
		CleanupUnusedSshKeys{},
		RevalidateUnusableS3Storages{},
	)
}
