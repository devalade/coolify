package notifications

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.laravel.com/mail"
	"go.laravel.com/notification"

	"app/models"
)

// VulnerabilityDigestTitle is the title of the daily security digest.
const VulnerabilityDigestTitle = "Daily security digest"

// VulnerabilityDigestButton is the label of the link to the security page.
const VulnerabilityDigestButton = "Open security status"

// Vulnerability signals, as App\Services\ImageScan\SecurityRules reports them.
const (
	VulnerabilityExploited = "exploited"
	VulnerabilityLikely    = "likely"
)

const (
	vulnerabilityDigestMailIDLimit    = 10
	vulnerabilityDigestDiscordLimit   = 4096
	vulnerabilityDigestTelegramLimit  = 4096
	vulnerabilityDigestSlackLimit     = 3000
	vulnerabilityDigestPushoverLimit  = 1024
	vulnerabilityDigestNameLimit      = 100
	vulnerabilityDigestSentenceLimit  = 500
	vulnerabilityExploitedMailWhyText = " Used by attackers."
	vulnerabilityLikelyMailWhyText    = " Likely to be exploited."
)

// VulnerabilityWhy is one row of a finding's why-list, as
// SecurityStatus::whyFor builds it.
type VulnerabilityWhy struct {
	Title     string   `json:"title"`
	DisplayID string   `json:"display_id"`
	Score     *float64 `json:"score"`
	Severity  string   `json:"severity"`
	Signal    string   `json:"signal"`
}

// ExploitedProblemFound tells a team that a scan found new relevant problems
// with an exploit signal. PHP's ImageScan\ExploitedProblemFound, built from the
// public fields its constructor derives.
type ExploitedProblemFound struct {
	CustomEmailNotification

	ResourceName string
	ResourceUUID string
	URL          *string
	Count        int
	Exploited    bool
	// Action is the sentence that fixes the most problems, or nil.
	Action          *string
	CheckIncomplete bool
	Why             []VulnerabilityWhy
	// AppURL is base_url(), the fallback link of the email.
	AppURL string
}

// Event is the notification event of an exploited problem.
func (ExploitedProblemFound) Event() string { return "image_vulnerabilities" }

// Messages builds the message for every channel the team receives
// image_vulnerabilities notifications on.
func (n ExploitedProblemFound) Messages(recipient *Recipient) (notification.Messages, error) {
	title := n.title()
	mailMessage := n08Mailable{
		Subject: "Coolify: " + title + ": " + n08PlainText(n.ResourceName),
		View:    "emails.image-vulnerabilities",
		Data: n08ImageVulnerabilitiesMail{
			Intro: "A new check found security problems that attackers are using or are likely to use.",
			Resources: []n08VulnerabilityMailResource{{
				Name:    n08MailMarkdown(n.ResourceName),
				URL:     n.URL,
				Summary: n08MailMarkdown(n08UpperFirst(n.sentence(true))),
				Why:     n08MailWhyList(n.Why),
			}},
			Ignores: []n08VulnerabilityMailIgnore{},
			Servers: []n08VulnerabilityMailServer{},
			URL:     n.mailURL(),
		},
	}

	return n08Assemble(recipient.Settings.EnabledChannels(n.Event()), mailMessage, func(channel models.NotificationChannel) any {
		switch channel {
		case models.NotificationChannelDiscord:
			description := n.fit(func(name, sentence string) string {
				escaped := n08DiscordText(name)
				if n.URL != nil {
					escaped = "[" + escaped + "](" + *n.URL + ")"
				}

				return escaped + ": " + n08DiscordText(sentence)
			}, vulnerabilityDigestDiscordLimit)

			return NewDiscordMessage(title, description, DiscordErrorColor()).n08WithCritical(true)
		case models.NotificationChannelTelegram:
			message := n.fit(func(name, sentence string) string {
				return "Coolify: " + title + "\n\n" + name + ": " + sentence
			}, vulnerabilityDigestTelegramLimit)

			return TelegramMessage{Message: message, Buttons: n.buttons()}
		case models.NotificationChannelSlack:
			description := n.fit(func(name, sentence string) string {
				escaped := n08SlackText(name)
				if n.URL != nil {
					escaped = "<" + *n.URL + "|" + escaped + ">"
				}

				return escaped + ": " + n08SlackText(sentence)
			}, vulnerabilityDigestSlackLimit)

			return SlackMessage{Title: title, Description: description, Color: SlackErrorColor()}
		case models.NotificationChannelPushover:
			buttonLength := 0
			if n.URL != nil {
				buttonLength = utf8.RuneCountInString("&nbsp;<a href='" + *n.URL + "'>" + VulnerabilityDigestButton + "</a>")
			}
			message := n.fit(func(name, sentence string) string {
				return n08HTMLText(name) + ": " + n08HTMLText(sentence)
			}, vulnerabilityDigestPushoverLimit-buttonLength)

			return PushoverMessage{
				Title:   title,
				Message: message,
				Level:   "error",
				Buttons: n.pushoverButtons(),
			}
		case models.NotificationChannelWebhook:
			return WebhookMessage{
				"success":       false,
				"message":       title,
				"event":         "image_exploited_problem",
				"resource_name": n.ResourceName,
				"resource_uuid": n.ResourceUUID,
				"url":           n.URL,
				"status":        n.status(),
				"text":          n.text(false),
				"action":        n.Action,
			}
		default:
			return nil
		}
	}), nil
}

// title is the badge of the status the problems give.
func (n ExploitedProblemFound) title() string {
	switch {
	case n.Action != nil:
		return "Update now"
	case n.CheckIncomplete:
		return "Check needed"
	default:
		return "No fix yet"
	}
}

// status is the status value of the title.
func (n ExploitedProblemFound) status() string {
	switch {
	case n.Action != nil:
		return "update_now"
	case n.CheckIncomplete:
		return "check_needed"
	default:
		return "no_fix"
	}
}

// text is the plain text of the webhook payload.
func (n ExploitedProblemFound) text(withCount bool) string {
	return n08PlainText(n.ResourceName) + ": " + n.sentence(withCount)
}

// sentence describes the problems and what fixes them.
func (n ExploitedProblemFound) sentence(withCount bool) string {
	var problems string
	if withCount {
		problems = strconv.Itoa(n.Count) + " problems"
		if n.Count == 1 {
			problems = "1 problem"
		}
	} else if n.Count == 1 {
		problems = "a problem"
	} else {
		problems = "problems"
	}

	use := "are likely to use"
	if n.Exploited {
		use = "are using"
	}

	switch {
	case n.Action != nil:
		return fmt.Sprintf("%s that attackers %s. %s", problems, use, *n.Action)
	case n.CheckIncomplete:
		return fmt.Sprintf("%s that attackers %s. Coolify could not check for a fixed version yet.", problems, use)
	default:
		return fmt.Sprintf("%s that attackers %s, and no fixed version exists yet.", problems, use)
	}
}

// fit builds a channel text within budget, shortening the name and the
// sentence when the escaped text does not fit.
func (n ExploitedProblemFound) fit(build func(name, sentence string) string, budget int) string {
	text := ""
	for _, limits := range [][2]int{{100, 600}, {60, 200}, {30, 80}} {
		text = build(n08LimitText(n.ResourceName, limits[0]), n08LimitText(n.sentence(false), limits[1]))
		if utf8.RuneCountInString(text) <= budget {
			break
		}
	}

	return text
}

// buttons is the Telegram button list of the message.
func (n ExploitedProblemFound) buttons() []TelegramButton {
	if n.URL == nil {
		return []TelegramButton{}
	}

	return []TelegramButton{{Text: VulnerabilityDigestButton, URL: *n.URL}}
}

// pushoverButtons is the Pushover button list of the message.
func (n ExploitedProblemFound) pushoverButtons() []PushoverButton {
	if n.URL == nil {
		return nil
	}

	return []PushoverButton{{Text: VulnerabilityDigestButton, URL: *n.URL}}
}

// mailURL is the link of the email: the resource page, or the security page.
func (n ExploitedProblemFound) mailURL() string {
	if n.URL != nil {
		return *n.URL
	}

	return n08VulnerabilitiesURL(n.AppURL)
}

// DigestResource is one resource row of the daily security digest.
type DigestResource struct {
	Name   string             `json:"name"`
	UUID   string             `json:"uuid"`
	URL    *string            `json:"url"`
	Status string             `json:"status"`
	Badge  string             `json:"badge"`
	Action *string            `json:"action"`
	Why    []VulnerabilityWhy `json:"why"`
}

// DigestIgnore is one ignore that ends within seven days.
type DigestIgnore struct {
	Resource  *string `json:"resource"`
	ID        *string `json:"id"`
	Package   *string `json:"package"`
	ExpiresAt string  `json:"expires_at"`
}

// DigestServer is one server whose image scans keep failing.
type DigestServer struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// VulnerabilityDigestData is the digest a digest notification carries.
type VulnerabilityDigestData struct {
	Resources []DigestResource `json:"resources"`
	Ignores   []DigestIgnore   `json:"ignores"`
	Servers   []DigestServer   `json:"servers"`
}

// VulnerabilityDigest is the daily security digest of a team. PHP's
// ImageScan\VulnerabilityDigest.
type VulnerabilityDigest struct {
	CustomEmailNotification

	// TeamURL is base_url() plus the security page path.
	TeamURL string
	Digest  VulnerabilityDigestData
}

// NewVulnerabilityDigest builds the digest with the team's security page link.
func NewVulnerabilityDigest(digest VulnerabilityDigestData, appURL string) VulnerabilityDigest {
	return VulnerabilityDigest{TeamURL: n08VulnerabilitiesURL(appURL), Digest: digest}
}

// Event is the notification event of the security digest.
func (VulnerabilityDigest) Event() string { return "image_vulnerabilities" }

// Messages builds the message for every channel the team receives
// image_vulnerabilities notifications on.
func (n VulnerabilityDigest) Messages(recipient *Recipient) (notification.Messages, error) {
	mailMessage := n08Mailable{
		Subject: "Coolify: " + VulnerabilityDigestTitle,
		View:    "emails.image-vulnerabilities",
		Data:    n.mailData(),
	}

	return n08Assemble(recipient.Settings.EnabledChannels(n.Event()), mailMessage, func(channel models.NotificationChannel) any {
		switch channel {
		case models.NotificationChannelDiscord:
			suffix := "\n\n[" + VulnerabilityDigestButton + "](" + n.TeamURL + ")"
			lines := n.chatLines(func(resource DigestResource) string {
				name := n08DiscordText(n.name(resource))
				if resource.URL != nil {
					name = "[" + name + "](" + *resource.URL + ")"
				}

				return "• " + name + ": " + n08DiscordText(n.resourceSentence(resource))
			}, n08DiscordText, vulnerabilityDigestDiscordLimit-utf8.RuneCountInString(suffix))

			return DiscordMessage{
				Title:       VulnerabilityDigestTitle,
				Description: strings.Join(lines, "\n") + suffix,
				Color:       DiscordWarningColor(),
			}
		case models.NotificationChannelTelegram:
			prefix := "Coolify: " + VulnerabilityDigestTitle + "\n\n"
			lines := n.chatLines(func(resource DigestResource) string {
				line := "• " + n08PlainText(n.name(resource)) + ": " + n08PlainText(n.resourceSentence(resource))
				if resource.URL != nil {
					line += "\n  " + *resource.URL
				}

				return line
			}, n08PlainText, vulnerabilityDigestTelegramLimit-utf8.RuneCountInString(prefix))

			return TelegramMessage{
				Message: prefix + strings.Join(lines, "\n"),
				Buttons: []TelegramButton{{Text: VulnerabilityDigestButton, URL: n.TeamURL}},
			}
		case models.NotificationChannelSlack:
			suffix := "\n\n<" + n.TeamURL + "|" + VulnerabilityDigestButton + ">"
			lines := n.chatLines(func(resource DigestResource) string {
				name := n08SlackText(n.name(resource))
				if resource.URL != nil {
					name = "<" + *resource.URL + "|" + name + ">"
				}

				return "• " + name + ": " + n08SlackText(n.resourceSentence(resource))
			}, n08SlackText, vulnerabilityDigestSlackLimit-utf8.RuneCountInString(suffix))

			return SlackMessage{
				Title:       VulnerabilityDigestTitle,
				Description: strings.Join(lines, "\n") + suffix,
				Color:       SlackWarningColor(),
			}
		case models.NotificationChannelPushover:
			buttonLength := utf8.RuneCountInString("&nbsp;<a href='" + n.TeamURL + "'>" + VulnerabilityDigestButton + "</a>")
			lines := n.chatLines(func(resource DigestResource) string {
				name := n08HTMLText(n.name(resource))
				if resource.URL != nil {
					name = "<a href='" + n08HTMLText(*resource.URL) + "'>" + name + "</a>"
				}

				return "• " + name + ": " + n08HTMLText(n.resourceSentence(resource))
			}, n08HTMLText, vulnerabilityDigestPushoverLimit-buttonLength)

			return PushoverMessage{
				Title:   VulnerabilityDigestTitle,
				Message: strings.Join(lines, "\n"),
				Level:   "warning",
				Buttons: []PushoverButton{{Text: VulnerabilityDigestButton, URL: n.TeamURL}},
			}
		case models.NotificationChannelWebhook:
			resources := make([]map[string]any, 0, len(n.Digest.Resources))
			for _, resource := range n.Digest.Resources {
				resources = append(resources, map[string]any{
					"name":   resource.Name,
					"uuid":   resource.UUID,
					"url":    resource.URL,
					"status": resource.Status,
					"action": resource.Action,
				})
			}
			servers := make([]map[string]any, 0, len(n.Digest.Servers))
			for _, server := range n.Digest.Servers {
				servers = append(servers, map[string]any{"name": server.Name, "url": server.URL})
			}

			return WebhookMessage{
				"success":         false,
				"message":         VulnerabilityDigestTitle,
				"event":           "image_vulnerabilities_digest",
				"url":             n.TeamURL,
				"resources":       resources,
				"ignores_ending":  len(n.Digest.Ignores) > 0,
				"servers_failing": servers,
			}
		default:
			return nil
		}
	}), nil
}

// mailData builds the email view data, spending the mail ID budget on the
// why-list of the resources first, then on the ignores.
func (n VulnerabilityDigest) mailData() n08ImageVulnerabilitiesMail {
	budget := vulnerabilityDigestMailIDLimit
	resources := make([]n08VulnerabilityMailResource, 0, len(n.Digest.Resources))
	for _, resource := range n.Digest.Resources {
		take := min(len(resource.Why), max(budget, 0))
		why := n08MailWhyList(resource.Why[:take])
		budget -= take

		resources = append(resources, n08VulnerabilityMailResource{
			Name:    n08MailMarkdown(resource.Name),
			URL:     resource.URL,
			Summary: n08MailMarkdown(n.resourceSentence(resource)),
			Why:     why,
		})
	}

	ignores := make([]n08VulnerabilityMailIgnore, 0, len(n.Digest.Ignores))
	for _, ignore := range n.Digest.Ignores {
		id := ignore.ID
		switch {
		case id != nil && budget > 0:
			budget--
		case id != nil:
			replaced := "A vulnerability"
			id = &replaced
		}

		subject := "Package " + n08StringValue(ignore.Package)
		switch {
		case id != nil && ignore.Package != nil:
			subject = *id + " in " + *ignore.Package
		case id != nil:
			subject = *id
		}

		var resource *string
		if ignore.Resource != nil {
			escaped := n08MailMarkdown(*ignore.Resource)
			resource = &escaped
		}

		ignores = append(ignores, n08VulnerabilityMailIgnore{
			Subject:   n08MailMarkdown(subject),
			Resource:  resource,
			ExpiresAt: ignore.ExpiresAt,
		})
	}

	servers := make([]n08VulnerabilityMailServer, 0, len(n.Digest.Servers))
	for _, server := range n.Digest.Servers {
		servers = append(servers, n08VulnerabilityMailServer{Name: n08MailMarkdown(server.Name), URL: server.URL})
	}

	return n08ImageVulnerabilitiesMail{
		Intro:     "Changes in the security status of your resources since the last digest.",
		Resources: resources,
		Ignores:   ignores,
		Servers:   servers,
		URL:       n.TeamURL,
	}
}

// chatLines builds the chat lines that fit in budget: resources, then ignores
// and failing servers, without vulnerability IDs.
func (n VulnerabilityDigest) chatLines(resourceLine func(DigestResource) string, escape func(string) string, budget int) []string {
	lines := make([]string, 0, len(n.Digest.Resources)+1+len(n.Digest.Servers))
	for _, resource := range n.Digest.Resources {
		lines = append(lines, resourceLine(resource))
	}

	if ignores := len(n.Digest.Ignores); ignores > 0 {
		if ignores == 1 {
			lines = append(lines, "An ignore ends within 7 days.")
		} else {
			lines = append(lines, "Some ignores end within 7 days.")
		}
	}

	for _, server := range n.Digest.Servers {
		lines = append(lines, escape("Image scans failed for 2 days on "+n08LimitText(server.Name, vulnerabilityDigestNameLimit)+"."))
	}

	return n08FitLines(lines, budget)
}

// name is the limited name of a digest resource.
func (n VulnerabilityDigest) name(resource DigestResource) string {
	return n08LimitText(resource.Name, vulnerabilityDigestNameLimit)
}

// resourceSentence is the badge and action of a digest resource.
func (n VulnerabilityDigest) resourceSentence(resource DigestResource) string {
	action := ""
	if resource.Action != nil {
		action = *resource.Action
	}

	return n08LimitText(n08PHPTRim(resource.Badge+". "+action), vulnerabilityDigestSentenceLimit)
}

// n08ImageVulnerabilitiesMail is the data of the security email view.
type n08ImageVulnerabilitiesMail struct {
	Intro     string                         `json:"intro"`
	Resources []n08VulnerabilityMailResource `json:"resources"`
	Ignores   []n08VulnerabilityMailIgnore   `json:"ignores"`
	Servers   []n08VulnerabilityMailServer   `json:"servers"`
	URL       string                         `json:"url"`
}

// n08VulnerabilityMailResource is one resource of the security email.
type n08VulnerabilityMailResource struct {
	Name    string   `json:"name"`
	URL     *string  `json:"url"`
	Summary string   `json:"summary"`
	Why     []string `json:"why"`
}

// n08VulnerabilityMailIgnore is one expiring ignore of the security email.
type n08VulnerabilityMailIgnore struct {
	Subject   string  `json:"subject"`
	Resource  *string `json:"resource"`
	ExpiresAt string  `json:"expires_at"`
}

// n08VulnerabilityMailServer is one failing server of the security email.
type n08VulnerabilityMailServer struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// n08Mailable is an email built from a view and its data.
type n08Mailable struct {
	Subject string
	View    string
	Data    any
}

// Build returns the mail message for the notification.
func (m n08Mailable) Build() mail.Message {
	return mail.Message{Subject: m.Subject, View: m.View, Data: m.Data}
}

// n08MailWhyList renders the why-list of the email.
func n08MailWhyList(entries []VulnerabilityWhy) []string {
	lines := make([]string, 0, len(entries))
	for _, entry := range entries {
		lines = append(lines, n08MailWhy(entry))
	}

	return lines
}

// n08PHPTRim trims the characters PHP's trim strips by default.
func n08PHPTRim(value string) string {
	return strings.Trim(value, " \t\n\r\x00\x0B")
}

// n08PlainText removes control and format characters and trims the value, as
// NotificationText::plain does.
func n08PlainText(value string) string {
	var builder strings.Builder
	inControl := false
	for _, r := range value {
		if unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) {
			if !inControl {
				builder.WriteByte(' ')
				inControl = true
			}

			continue
		}
		inControl = false
		builder.WriteRune(r)
	}

	return n08PHPTRim(builder.String())
}

// n08DiscordText escapes Discord markdown.
func n08DiscordText(value string) string {
	const special = `\*_~` + "`" + `|>[]()#`

	var builder strings.Builder
	for _, r := range n08PlainText(value) {
		if strings.ContainsRune(special, r) {
			builder.WriteByte('\\')
		}
		builder.WriteRune(r)
	}

	return builder.String()
}

// n08SlackText escapes Slack mrkdwn.
func n08SlackText(value string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(n08PlainText(value))
}

// n08HTMLText escapes HTML for a Pushover message with html=1.
func n08HTMLText(value string) string {
	return strings.NewReplacer("&", "&amp;", `"`, "&quot;", "'", "&#039;", "<", "&lt;", ">", "&gt;").Replace(n08PlainText(value))
}

// n08MailMarkdown escapes the Markdown of a security email.
func n08MailMarkdown(value string) string {
	const special = "\\`*_{}[]()#+-.!|~="

	var builder strings.Builder
	for _, r := range n08PlainText(value) {
		if strings.ContainsRune(special, r) {
			builder.WriteByte('\\')
		}
		builder.WriteRune(r)
	}

	return builder.String()
}

// n08MailWhy renders one why-list row as escaped Markdown.
func n08MailWhy(entry VulnerabilityWhy) string {
	id := entry.DisplayID
	link := n08AdvisoryURL(id)
	reference := n08MailMarkdown(id)
	if link != "" {
		reference = "[" + n08MailMarkdown(id) + "](" + link + ")"
	}

	severity := n08UpperFirst(strings.ToLower(n08PlainText(entry.Severity)))
	score := severity
	if entry.Score != nil {
		score = strconv.FormatFloat(*entry.Score, 'f', 1, 64) + " " + severity
	}

	label := ""
	switch entry.Signal {
	case VulnerabilityExploited:
		label = vulnerabilityExploitedMailWhyText
	case VulnerabilityLikely:
		label = vulnerabilityLikelyMailWhyText
	}

	return n08MailMarkdown(n08LimitText(entry.Title, 200)) + " (" + reference + ", " + n08MailMarkdown(score) + ")." + label
}

// n08LimitText cuts a raw value before it is escaped.
func n08LimitText(value string, max int) string {
	value = n08PlainText(value)
	runes := []rune(value)
	if len(runes) <= max {
		return value
	}

	return strings.TrimRight(string(runes[:max-1]), " \t\n\r\x00\x0B") + "…"
}

// n08FitLines keeps the lines that fit in budget, adding "And N more." for
// the rest.
func n08FitLines(lines []string, budget int) []string {
	kept := make([]string, 0, len(lines))
	used := 0
	for index, line := range lines {
		remaining := len(lines) - index - 1
		reserve := 0
		if remaining > 0 {
			reserve = utf8.RuneCountInString("\nAnd " + strconv.Itoa(remaining) + " more.")
		}

		length := utf8.RuneCountInString(line)
		if len(kept) > 0 {
			length++
		}
		if used+length+reserve > budget {
			break
		}

		kept = append(kept, line)
		used += length
	}

	if more := len(lines) - len(kept); more > 0 {
		kept = append(kept, "And "+strconv.Itoa(more)+" more.")
	}

	return kept
}

// n08AdvisoryURL is the advisory page of a vulnerability ID, or "" when the ID
// has none.
func n08AdvisoryURL(id string) string {
	if !n08IsAdvisoryID(id) {
		return ""
	}

	switch {
	case strings.HasPrefix(id, "CVE-"):
		return "https://nvd.nist.gov/vuln/detail/" + id
	case strings.HasPrefix(id, "GHSA-"):
		return "https://github.com/advisories/" + id
	default:
		return ""
	}
}

// n08IsAdvisoryID reports whether id has the shape of an advisory ID.
func n08IsAdvisoryID(id string) bool {
	if len(id) == 0 || len(id) > 64 {
		return false
	}
	for index, r := range id {
		first := index == 0
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case !first && (r == '.' || r == '_' || r == ':' || r == '-'):
		default:
			return false
		}
	}

	return true
}

// n08VulnerabilitiesURL is the team security page link.
func n08VulnerabilitiesURL(appURL string) string {
	return strings.TrimRight(appURL, "/") + "/vulnerabilities"
}

// n08UpperFirst uppercases the first character of value.
func n08UpperFirst(value string) string {
	r, size := utf8.DecodeRuneInString(value)
	if size == 0 {
		return value
	}

	return string(unicode.ToUpper(r)) + value[size:]
}

// n08StringValue reads an optional string.
func n08StringValue(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}
