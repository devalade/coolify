package jobs

// A-05 registers its jobs here instead of editing the shared jobs.All list, so
// parallel port tasks do not conflict on that file.
func init() {
	All = append(All,
		A05StopSentinel{},
	)
}
