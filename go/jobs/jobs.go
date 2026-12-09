package jobs

var All = []any{
	VerifyStripeSubscriptionStatus{},
	UpdateStripeCustomerEmail{},
	SubscriptionCheckoutReminder{},
	SubscriptionInvoiceFailed{},
	ServerCloudProviderStatusCheck{},
	ProvisionGithubRunner{},
	CleanupGithubRunner{},
	DeregisterGithubRunner{},
	ReconcileGithubRunners{},
	PrepareFileDownload{},
	DeleteFileDownload{},
	ServerFilesFromServer{},
	VolumeBackup{},
	VolumeBackupRecovery{},
	VolumeClone{},
	HostPathClone{},
	CheckMissingVolumeBackups{},
}
