package runtimeui

// U16Refusal is an error of U11IssueTerminalSession that the terminal service
// means as an answer to the user: its text is safe to show, and its status is
// the one the /terminal/token route answers with.
type U16Refusal interface {
	error
	RefusalStatus() int
}
