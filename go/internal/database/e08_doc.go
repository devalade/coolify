// Package database ports the database start engines of Coolify: the command
// list that a standalone database needs on its server, the generated Compose
// file, the configuration files, the TLS certificates, and the public TCP
// proxy. Each engine builds the same commands as the PHP action, so the golden
// transcripts in tests/Fixtures/golden/databases compare byte for byte.
package database
