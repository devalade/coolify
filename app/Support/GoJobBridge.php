<?php

namespace App\Support;

use InvalidArgumentException;
use RuntimeException;
use Throwable;

/**
 * Sends a job that runs on the Go application, and verifies a job that Go sends.
 *
 * The queue stays in PHP until the last job has moved, so a job that Go owns
 * travels as a signed JSON envelope over the private network. The signature is
 * an HMAC-SHA256 over "v1", the unix timestamp and the SHA-256 of the body,
 * keyed with a subkey of APP_KEY. The receiver runs one job per envelope id, so
 * a retry that keeps the id runs once: dispatch() keeps it for its own retries.
 *
 * Go signs and verifies with go/internal/bridge. A class built without a URL
 * only verifies, which is what the PHP endpoint of the Go-to-PHP direction needs.
 */
final class GoJobBridge
{
    public const VERSION = 'v1';

    public const TIMESTAMP_HEADER = 'X-Coolify-Bridge-Timestamp';

    public const SIGNATURE_HEADER = 'X-Coolify-Bridge-Signature';

    public const MAX_SKEW = 300;

    private string $key;

    /**
     * @var callable(string, array<string, string>, string): array{status: int, body: string}
     */
    private $transport;

    public function __construct(
        string $appKey,
        private readonly ?string $url = null,
        private readonly int $tries = 3,
        ?callable $transport = null,
    ) {
        $this->key = self::subkey($appKey);
        $this->transport = $transport ?? self::send(...);
    }

    /**
     * Sends one job and returns its id. Pass the id of a failed attempt to keep
     * the job to one run when the receiver may already have run it.
     *
     * @param  array<string, mixed>  $payload
     */
    public function dispatch(string $job, array $payload = [], ?string $id = null): string
    {
        $url = $this->url;
        if ($url === null || $url === '') {
            throw new RuntimeException('The Go job bridge has no URL to dispatch to.');
        }
        if (preg_match('/\A[a-z0-9][a-z0-9._-]{0,127}\z/', $job) !== 1) {
            throw new InvalidArgumentException("The Go job name [{$job}] is invalid.");
        }

        $id ??= bin2hex(random_bytes(16));
        if (preg_match('/\A[A-Za-z0-9_-]{8,64}\z/', $id) !== 1) {
            throw new InvalidArgumentException("The Go job id [{$id}] is invalid.");
        }

        $body = json_encode([
            'id' => $id,
            'job' => $job,
            'payload' => $payload,
            'created_at' => time(),
        ], JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);

        $tries = max(1, $this->tries);
        $failure = null;

        for ($attempt = 1; $attempt <= $tries; $attempt++) {
            $timestamp = time();

            try {
                $response = ($this->transport)($url, [
                    'Content-Type' => 'application/json',
                    self::TIMESTAMP_HEADER => (string) $timestamp,
                    self::SIGNATURE_HEADER => $this->sign($timestamp, $body),
                ], $body);
            } catch (Throwable $exception) {
                $failure = $exception;
                if ($attempt < $tries) {
                    $this->pause($attempt);
                }

                continue;
            }

            if ($response['status'] < 300 || $response['status'] === 409) {
                return $id;
            }

            $failure = new RuntimeException(sprintf(
                'The Go job bridge answered %s with HTTP %d: %s',
                $job,
                $response['status'],
                substr($response['body'], 0, 500),
            ));

            if ($response['status'] !== 429 && $response['status'] < 500) {
                throw $failure;
            }

            if ($attempt < $tries) {
                $this->pause($attempt);
            }
        }

        throw new RuntimeException(
            "The Go job bridge did not accept {$job} after {$tries} attempts.",
            0,
            $failure,
        );
    }

    /**
     * The lower-case hex HMAC of the canonical string.
     */
    public function sign(int $timestamp, string $body): string
    {
        return bin2hex(hash_hmac('sha256', self::canonical($timestamp, $body), $this->key, true));
    }

    /**
     * Checks a signature this bridge would have produced, and that it is recent.
     */
    public function verify(int $timestamp, string $body, string $signature, int $maxSkew = self::MAX_SKEW, ?int $now = null): bool
    {
        if (abs(($now ?? time()) - $timestamp) > $maxSkew) {
            return false;
        }

        return hash_equals($this->sign($timestamp, $body), $signature);
    }

    /**
     * The signed string: the scheme version, the unix timestamp and the
     * SHA-256 of the exact body bytes.
     */
    public static function canonical(int $timestamp, string $body): string
    {
        return self::VERSION."\n".$timestamp."\n".hash('sha256', $body);
    }

    /**
     * The HMAC key of the bridge, derived from APP_KEY the way Go derives it.
     */
    public static function subkey(string $appKey): string
    {
        $raw = str_starts_with($appKey, 'base64:')
            ? base64_decode(substr($appKey, 7), true)
            : $appKey;

        if ($raw === false || $raw === '') {
            throw new InvalidArgumentException('APP_KEY is empty or not valid base64, so the Go job bridge cannot sign.');
        }

        return hash_hmac('sha256', 'coolify-go-bridge/'.self::VERSION, $raw, true);
    }

    /**
     * @param  array<string, string>  $headers
     * @return array{status: int, body: string}
     */
    private static function send(string $url, array $headers, string $body): array
    {
        $lines = [];
        foreach ($headers as $name => $value) {
            $lines[] = $name.': '.$value;
        }

        if (function_exists('curl_init')) {
            $handle = curl_init($url);
            curl_setopt_array($handle, [
                CURLOPT_POST => true,
                CURLOPT_POSTFIELDS => $body,
                CURLOPT_HTTPHEADER => $lines,
                CURLOPT_RETURNTRANSFER => true,
                CURLOPT_CONNECTTIMEOUT => 5,
                CURLOPT_TIMEOUT => 30,
            ]);
            $reply = curl_exec($handle);

            if ($reply === false) {
                $error = curl_error($handle);

                throw new RuntimeException('The Go job bridge request failed: '.$error);
            }

            $status = (int) curl_getinfo($handle, CURLINFO_RESPONSE_CODE);

            return ['status' => $status, 'body' => (string) $reply];
        }

        $context = stream_context_create(['http' => [
            'method' => 'POST',
            'header' => implode("\r\n", $lines),
            'content' => $body,
            'timeout' => 30,
            'ignore_errors' => true,
        ]]);
        $reply = @file_get_contents($url, false, $context);

        if ($reply === false) {
            $error = error_get_last();

            throw new RuntimeException('The Go job bridge request failed: '.($error['message'] ?? 'unknown error'));
        }

        $status = 0;
        foreach ($http_response_header ?? [] as $line) {
            if (preg_match('#^HTTP/\S+\s+(\d{3})#', $line, $matches) === 1) {
                $status = (int) $matches[1];
            }
        }

        return ['status' => $status, 'body' => $reply];
    }

    private function pause(int $attempt): void
    {
        usleep(min(2_000_000, 250_000 * $attempt));
    }
}
