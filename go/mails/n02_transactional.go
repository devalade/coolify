// Package mails holds the application's mailables.
package mails

import (
	"go.laravel.com/mail"
)

// EmailChangeVerification tells a user the code that confirms their new email
// address, as App\Notifications\TransactionalEmails\EmailChangeVerification
// does.
type EmailChangeVerification struct {
	NewEmail         string
	VerificationCode string
	ExpiryMinutes    int
}

func (m EmailChangeVerification) Build() mail.Message {
	return mail.Message{
		Subject: "Coolify: Verify Your New Email Address",
		View:    "emails.email-change-verification",
		Data:    m,
	}
}

// InvitationLink invites an address to a team.
type InvitationLink struct {
	Team  string
	Email string
	Link  string
}

func (m InvitationLink) Build() mail.Message {
	return mail.Message{
		Subject: "Coolify: Invitation for " + m.Team,
		View:    "emails.invitation-link",
		Data:    m,
	}
}

// ResetPassword carries the link that lets a user choose a new password.
type ResetPassword struct {
	URL   string
	Count int
}

func (m ResetPassword) Build() mail.Message {
	return mail.Message{
		Subject: "Coolify: Reset Password",
		View:    "emails.reset-password",
		Data:    m,
	}
}

// TestEmail proves that the saved email settings send and receive.
type TestEmail struct{}

func (m TestEmail) Build() mail.Message {
	return mail.Message{
		Subject: "Coolify: Test Email",
		View:    "emails.test",
		Data:    m,
	}
}

// EmailVerification asks a user to confirm their address.
type EmailVerification struct {
	URL string
}

func (m EmailVerification) Build() mail.Message {
	return mail.Message{
		Subject: "Coolify: Verify your email.",
		View:    "emails.email-verification",
		Data:    m,
	}
}
