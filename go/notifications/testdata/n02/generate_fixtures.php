<?php

/**
 * Renders the transactional emails of N-02 with the PHP application and writes
 * the subject and the visible text of each one, so the Go port can be compared
 * with what PHP sends.
 *
 * Run from the repository root:
 *
 *   COOLIFY_PHP_AUTOLOAD=/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php \
 *     php go/notifications/testdata/n02/generate_fixtures.php
 */

$autoload = getenv('COOLIFY_PHP_AUTOLOAD');
if (! is_string($autoload) || ! is_file($autoload)) {
    fwrite(STDERR, "Set COOLIFY_PHP_AUTOLOAD to the vendor/autoload.php of the PHP application.\n");
    exit(1);
}

require $autoload;

$root = dirname(__DIR__, 4);
$app = require $root.'/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

use Illuminate\Notifications\Messages\MailMessage;

/**
 * The text a reader sees: tags removed, entities decoded, one line per block.
 */
function n02_visible_text(string $html): string
{
    $html = preg_replace('/<(br|\/p|\/h[1-6]|\/li|\/tr)\b[^>]*>/i', "\n", $html);
    $text = html_entity_decode(strip_tags($html), ENT_QUOTES | ENT_HTML5, 'UTF-8');
    $lines = [];
    foreach (preg_split('/\R/', $text) as $line) {
        $line = trim(preg_replace('/[ \t]+/', ' ', $line));
        if ($line !== '') {
            $lines[] = $line;
        }
    }

    return implode("\n", $lines);
}

$emails = [
    'email-change-verification' => (new MailMessage)
        ->subject('Coolify: Verify Your New Email Address')
        ->view('emails.email-change-verification', [
            'newEmail' => 'new-address@example.com',
            'verificationCode' => '482913',
            'expiryMinutes' => 10,
        ]),
    'invitation-link' => (new MailMessage)
        ->subject('Coolify: Invitation for Acme')
        ->view('emails.invitation-link', [
            'team' => 'Acme',
            'email' => 'invitee@example.com',
            'invitation_link' => 'https://coolify.example.com/invitations/accept?token=abc123',
        ]),
    'reset-password' => (new MailMessage)
        ->subject('Coolify: Reset Password')
        ->view('emails.reset-password', [
            'url' => 'https://coolify.example.com/password/reset?token=abc123&email=user%40example.com',
            'count' => 60,
        ]),
    'test' => (new MailMessage)
        ->subject('Coolify: Test Email')
        ->view('emails.test'),
    'email-verification' => (new MailMessage)
        ->subject('Coolify: Verify your email.')
        ->view('emails.email-verification', [
            'url' => 'https://coolify.example.com/email/verify/1/'.hash('sha256', 'user@example.com').'?expires=1800000000&signature=abc123',
        ]),
];

$fixture = [];
foreach ($emails as $name => $mail) {
    $html = (string) $mail->render();
    $fixture[$name] = [
        'subject' => $mail->subject,
        'text' => n02_visible_text($html),
    ];
}

file_put_contents(
    __DIR__.'/rendered.json',
    json_encode($fixture, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE)."\n"
);

echo "Wrote go/notifications/testdata/n02/rendered.json\n";
