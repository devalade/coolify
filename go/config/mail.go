package config

import (
	laravelconfig "go.laravel.com/config"
)

// Mail holds the mailers and the global sender of config/mail.php.
type Mail struct {
	Default  string   `json:"default"`
	Mailers  Mailers  `json:"mailers"`
	From     From     `json:"from"`
	Markdown Markdown `json:"markdown"`
}

// Mailers lists every mailer the application may select.
type Mailers struct {
	SMTP     SMTPMailer     `json:"smtp"`
	Resend   Transport      `json:"resend"`
	SES      Transport      `json:"ses"`
	Mailgun  Transport      `json:"mailgun"`
	Postmark Transport      `json:"postmark"`
	Sendmail SendmailMailer `json:"sendmail"`
	Log      LogMailer      `json:"log"`
	Array    Transport      `json:"array"`
	Failover FailoverMailer `json:"failover"`
}

// Transport is a mailer that needs only its driver name.
type Transport struct {
	Transport string `json:"transport"`
}

// SMTPMailer is the smtp connection.
type SMTPMailer struct {
	Transport   string `json:"transport"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Encryption  string `json:"encryption"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	LocalDomain string `json:"local_domain"`
}

// SendmailMailer is the sendmail connection.
type SendmailMailer struct {
	Transport string `json:"transport"`
	Path      string `json:"path"`
}

// LogMailer writes mail to a log channel.
type LogMailer struct {
	Transport string `json:"transport"`
	Channel   string `json:"channel"`
}

// FailoverMailer tries each mailer in order.
type FailoverMailer struct {
	Transport string   `json:"transport"`
	Mailers   []string `json:"mailers"`
}

// From is the sender that every mail uses unless it overrides it.
type From struct {
	Address string `json:"address"`
	Name    string `json:"name"`
}

// Markdown holds the mail theme.
type Markdown struct {
	Theme string `json:"theme"`
}

func mailFromEnv(env *laravelconfig.Env) Mail {
	return Mail{
		Default: env.String("MAIL_MAILER", "array"),
		Mailers: Mailers{
			SMTP: SMTPMailer{
				Transport:   "smtp",
				Host:        env.String("MAIL_HOST", "smtp.mailgun.org"),
				Port:        env.Int("MAIL_PORT", 587),
				Encryption:  env.String("MAIL_ENCRYPTION", "tls"),
				Username:    env.String("MAIL_USERNAME", ""),
				Password:    env.String("MAIL_PASSWORD", ""),
				LocalDomain: env.String("MAIL_EHLO_DOMAIN", ""),
			},
			Resend:   Transport{Transport: "resend"},
			SES:      Transport{Transport: "ses"},
			Mailgun:  Transport{Transport: "mailgun"},
			Postmark: Transport{Transport: "postmark"},
			Sendmail: SendmailMailer{
				Transport: "sendmail",
				Path:      env.String("MAIL_SENDMAIL_PATH", "/usr/sbin/sendmail -bs -i"),
			},
			Log: LogMailer{
				Transport: "log",
				Channel:   env.String("MAIL_LOG_CHANNEL", ""),
			},
			Array: Transport{Transport: "array"},
			Failover: FailoverMailer{
				Transport: "failover",
				Mailers:   []string{"smtp", "log"},
			},
		},
		From: From{
			Address: env.String("MAIL_FROM_ADDRESS", "hello@example.com"),
			Name:    env.String("MAIL_FROM_NAME", "Example"),
		},
		Markdown: Markdown{Theme: "default"},
	}
}
