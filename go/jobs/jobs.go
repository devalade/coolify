package jobs

var All = []any{
	VerifyStripeSubscriptionStatus{},
	UpdateStripeCustomerEmail{},
	SubscriptionCheckoutReminder{},
	SubscriptionInvoiceFailed{},
	ServerCloudProviderStatusCheck{},
}
