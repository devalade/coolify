package commands

// J-08 registers the diagnostics, manual run, and development commands without
// touching the shared All list in commands.go.

func init() {
	All = append(All,
		&ScheduledJobDiagnostics{},
		&ViewScheduledLogs{},
		&RunScheduledJobsManually{},
		&Dev{},
		&Seeder{},
		&GenerateServices{},
		&GenerateOpenAPI{},
		&ManageDevelopmentQemuVM{},
		&SeedDevelopmentQemuServer{},
		&SeedDevelopmentTraefikCertificates{},
	)
}
