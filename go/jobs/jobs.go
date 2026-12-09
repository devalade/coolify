package jobs

// All lists every job the application may push. N02Jobs adds the email jobs of
// N-02, which that merge left out of this list; the auth routes queue
// SendVerificationEmail.
var All = append([]any{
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
	ServerConnectionCheck{},
	ServerStorageCheck{},
	ServerPatchCheck{},
	ServerLimitCheck{},
	ServerManager{},
	ServerCheck{},
	VolumeBackup{},
	VolumeBackupRecovery{},
	VolumeClone{},
	HostPathClone{},
	CheckMissingVolumeBackups{},
	H05StripeProcess{},
	ImageRescan{},
	PrepareImageScanner{},
	ScanHostPackages{},
	ScanResourceImages{},
	RefreshCandidates{},
	RefreshImageScanSummaries{},
	ImageScanAlertCheck{},
	ImageScanDigest{},
}, N02Jobs...)
