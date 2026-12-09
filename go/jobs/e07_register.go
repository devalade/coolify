package jobs

// E-07 registers its jobs here instead of editing the shared jobs.All list, so
// parallel port tasks do not conflict on that file.
func init() {
	All = append(All,
		ApplicationPullRequestUpdate{},
		CleanupOrphanedPreviewContainers{},
	)
}
