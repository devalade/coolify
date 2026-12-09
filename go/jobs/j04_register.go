package jobs

// J-04 registers the update and template jobs. The shared jobs.All list lives
// in jobs.go, which parallel port tasks also append to, so the entries join it
// from this file instead of editing that one.

// J04Jobs are the jobs of this task.
var J04Jobs = []any{
	CheckForUpdates{},
	UpdateCoolify{},
	PullChangelog{},
	PullTemplatesFromCDN{},
	CheckHelperImage{},
	RegenerateSslCert{},
	PushServerUpdate{},
}

func init() {
	All = append(All, J04Jobs...)
}
