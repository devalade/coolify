package jobs

// e20fRegister adds the Sentinel check to the registry. Nothing registered it, so a dispatch of it failed with
// "isn't a job the application knows": the validation of an imported server and the Sentinel pages queue it.
func e20fRegister() {
	All = append(All, CheckAndStartSentinel{})
}

func init() {
	e20fRegister()
}
