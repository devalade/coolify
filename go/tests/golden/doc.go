// Package golden is the Go adapter of Coolify's golden tests: fixture -> transcript.
//
// The fixtures in tests/Fixtures/golden/ and their expected transcripts are shared with the PHP app,
// so this package reproduces the PHP format byte for byte. The format is documented on
// tests/Golden/Support/GoldenHarness.php; in short:
//
//	operation   registry key of the user action (database.start, application.deploy)
//	now         the fixed time of the run
//	versions    coolify, helper
//	team        name
//	server      uuid, name, ip, user (root or a non-root user), port, proxy, settings
//	destination network
//	project     uuid, name, environment
//	database    type and the fields of the database API, plus environment_variables
//	application uuid, name and the fields of the application API
//	deployment  uuid, commit, pull_request_id
//	preview     uuid, pull_request_id, pull_request_url and the other preview fields
//	server_replies [{match, stdout, stderr, exit_code}] scripted answers to remote commands
//	http_replies   [{match, status, body}] scripted answers to outbound requests
//	compare     exact (default) or semantic
//	variants    name => overrides; each variant is its own case <case>-<name>
//
// A recorded process is one call through the remote transport (command, stdin, scp uploads). Decode
// turns it into what the server receives: ordered calls plus the files written, with the content of a
// write replaced by <file PATH> in the script. Normalize replaces what a fixture cannot fix: generated
// ids, PEM blocks, salted hashes, the build secrets hash and random temporary names. Document is the
// transcript that a ported operation returns:
//
//	operation  the fixture operation
//	calls      {via: batch, host, script} | {via: stdin, host, command, input} | {via: scp, host, upload}
//	           | {via: local, command, input}
//	files      '<host>:<path>' or 'helper:<path>' => the last content written
//	http       [{method, url, body}]
//	error      null, or the error that the user sees
//
// Operations are ported per area (E-01, E-08, ...) and compare their Document with
// expected/<case>.yaml through AssertMatchesExpected.
package golden
