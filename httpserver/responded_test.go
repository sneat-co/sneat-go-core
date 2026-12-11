package httpserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sneat-co/sneat-go-core/facade"
)

func TestResponded(t *testing.T) {
	if Responded(nil) != nil {
		t.Fatal("Responded(nil) should be nil")
	}
	base := fmt.Errorf("%w: bad input", facade.ErrBadRequest)
	marked := Responded(base)
	if !IsResponded(marked) {
		t.Fatal("marked error should be responded")
	}
	if IsResponded(base) {
		t.Fatal("unmarked error should not be responded")
	}
	if Responded(marked) != marked {
		t.Fatal("marking twice should return the same error")
	}
	if marked.Error() != base.Error() {
		t.Fatalf("message changed: %q", marked.Error())
	}
	if !errors.Is(marked, facade.ErrBadRequest) {
		t.Fatal("marked error should keep its chain")
	}
	if !IsResponded(fmt.Errorf("wrapped: %w", marked)) {
		t.Fatal("a wrapped responded error is still responded")
	}
}

// A helper that already wrote the error response returns it marked; the
// caller's usual HandleError must not append a second error body.
func TestHandleError_skipsRespondedError(t *testing.T) {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodDelete, "http://localhost/v0/x", nil)
	HandleError(context.Background(), Responded(errors.New("written already")), "caller", w, r)
	if w.Body.Len() != 0 {
		t.Fatalf("expected no body, got %q", w.Body.String())
	}
	// Skipping needs neither a context nor a request.
	HandleError(nil, Responded(errors.New("written already")), "caller", w, nil) //nolint:staticcheck // nil context on purpose
}
