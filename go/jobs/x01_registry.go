package jobs

// x01Register adds the cloud server bootstrap job to the registry without
// editing the shared list of another task.
func x01Register() {
	All = append(All, ValidateNewCloudServer{})
}

func init() {
	x01Register()
}
