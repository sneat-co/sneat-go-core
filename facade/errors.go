package facade

import "errors"

// ErrBadRequest an error for bad request
var ErrBadRequest = errors.New("bad request")

// ErrForbidden an error for forbidden operations
var ErrForbidden = errors.New("forbidden")

// ErrNotFound means that the requested record does not exist, or that the
// caller may not know that it does.
var ErrNotFound = errors.New("not found")

// ErrConflict means that the request contradicts the current state, for example
// because the record has changed since the caller read it. Repeating the same
// request does not help.
var ErrConflict = errors.New("conflict")

// ErrNotInitialized an error for not initialized situations
var ErrNotInitialized = errors.New("not initialized")
