package middleware

// J10PHPCacheConnection names the Redis connection on PHP's cache database
// (REDIS_PHP_CACHE_DB, default 1). bootstrap registers it. The Go cache moved
// to another database (REDIS_CACHE_DB) because PHP's optimize:clear flushes
// database 1 at every start, but the maintenance flag of `artisan down` is
// still written there.
const J10PHPCacheConnection = "php-cache"
