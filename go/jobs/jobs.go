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
	ServerConnectionCheck{},
	ServerStorageCheck{},
	ServerPatchCheck{},
	ServerLimitCheck{},
	ServerManager{},
	ServerCheck{},
}
