package jobs

// E-20d registers its job here instead of editing the shared jobs.All list, so
// parallel port tasks do not conflict on that file.
func init() {
	All = append(All, MigrateServerToInstance{})
}
