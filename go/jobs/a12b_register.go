package jobs

// A-12b registers its job here instead of editing the shared jobs.All list, so
// parallel port tasks do not conflict on that file.
func init() {
	All = append(All, A12bServiceLifecycle{})
}
