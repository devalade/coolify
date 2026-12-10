package jobs

// U-14 registers its proxy start job here instead of editing the shared
// jobs.All list, so parallel port tasks do not conflict on that file.
func init() {
	All = append(All, U14ProxyStart{})
}
