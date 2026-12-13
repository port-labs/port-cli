package commands

// Exit codes of a workflow run watch other than 0 (SUCCESS) and 1 (a CLI or API error).
const (
	exitCodeRunFailed    = 2
	exitCodeRunCancelled = 3
	exitCodeWatchTimeout = 4
	// exitCodeInterrupted is the shell's exit code for a process stopped by SIGINT (128 + 2).
	exitCodeInterrupted = 130
)

// ExitError is an error that makes the CLI exit with Code instead of 1, after printing Message.
type ExitError struct {
	Code    int
	Message string
}

func (e *ExitError) Error() string {
	return e.Message
}
