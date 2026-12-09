package jobs

// A-11b registers its job here instead of editing the shared jobs.All list.
func init() {
	All = append(All, DatabaseLifecycle{})
}
