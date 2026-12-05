package cli

import "errors"

// CodedError attaches a CLI exit code to an error.
type CodedError struct {
	// Code is the process exit code.
	Code int

	// Err is the wrapped error.
	Err error
}

// Error returns the wrapped error message.
func (e *CodedError) Error() string {
	return e.Err.Error()
}

// Unwrap returns the wrapped error.
func (e *CodedError) Unwrap() error {
	return e.Err
}

// ExitCode returns the process exit code.
func (e *CodedError) ExitCode() int {
	return e.Code
}

// WithCodeArgs holds the inputs for WithCode.
type WithCodeArgs struct {
	// Code is the process exit code.
	Code int

	// Err is the error to wrap.
	Err error
}

// WithCode wraps an error with a CLI exit code.
func WithCode(args WithCodeArgs) error {
	if args.Err == nil {
		return nil
	}

	return &CodedError{Code: args.Code, Err: args.Err}
}

// Code returns the first coded exit code found in err, or 1.
func Code(err error) int {
	var coded interface{ ExitCode() int }
	if errors.As(err, &coded) {
		return coded.ExitCode()
	}

	return 1
}
