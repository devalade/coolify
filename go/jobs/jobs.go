package jobs

var All = []any{
	VerifyStripeSubscriptionStatus{},
	UpdateStripeCustomerEmail{},
	SubscriptionCheckoutReminder{},
	SubscriptionInvoiceFailed{},
	ServerCloudProviderStatusCheck{},
	PrepareFileDownload{},
	DeleteFileDownload{},
	ServerFilesFromServer{},
}
