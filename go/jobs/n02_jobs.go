package jobs

// N02Jobs are the jobs the email channel task adds. Append them to All so the
// queue worker can run them.
var N02Jobs = []any{
	SendVerificationEmail{},
	SendTransactionalEmail{},
}
