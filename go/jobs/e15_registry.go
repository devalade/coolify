package jobs

// e15Register adds the server validation job to the registry without editing
// the shared list of another task.
func e15Register() {
	All = append(All, ValidateAndInstallServer{})
}

func init() {
	e15Register()
}
