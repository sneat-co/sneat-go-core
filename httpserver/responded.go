package httpserver

import "errors"

// respondedError marks an error whose HTTP error response has already been
// written. HandleError does not write a second one for it: a request helper
// such as apicore.VerifyRequestAndCreateUserContext writes the error response
// and returns the error, and its caller's usual
//
//	if err != nil { httpserver.HandleError(ctx, err, from, w, r); return }
//
// used to append a second JSON error body to the same response.
type respondedError struct {
	err error
}

func (v respondedError) Error() string {
	return v.err.Error()
}

// Original returns the wrapped error so that error type reporting sees through this marker.
func (v respondedError) Original() error {
	return v.err
}

func (v respondedError) Unwrap() error {
	return v.err
}

// Responded marks err as already written to the HTTP response. It returns nil
// for nil and err itself when it is already marked.
func Responded(err error) error {
	if err == nil || IsResponded(err) {
		return err
	}
	return respondedError{err: err}
}

// IsResponded reports whether the HTTP error response for err has already been written.
func IsResponded(err error) bool {
	var responded respondedError
	return errors.As(err, &responded)
}
