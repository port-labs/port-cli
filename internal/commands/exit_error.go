package commands

// ExitError is an error that makes the CLI exit with Code instead of 1, after printing Message.
type ExitError struct {
	Code    int
	Message string
}

func (e *ExitError) Error() string {
	return e.Message
}
