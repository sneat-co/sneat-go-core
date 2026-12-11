package apicore

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sneat-co/sneat-go-core/apicore/verify"
	"github.com/sneat-co/sneat-go-core/facade"
	"github.com/sneat-co/sneat-go-core/httpserver"
	"github.com/sneat-co/sneat-go-core/sneatauth"
)

func withSignedInUser(t *testing.T) {
	t.Helper()
	orig := GetAuthTokenFromHttpRequest
	t.Cleanup(func() { GetAuthTokenFromHttpRequest = orig })
	GetAuthTokenFromHttpRequest = func(r *http.Request, authRequired bool) (*sneatauth.Token, error) {
		return &sneatauth.Token{UID: "u1"}, nil
	}
}

// jsonValues counts the JSON values written to a response body.
func jsonValues(t *testing.T, body []byte) int {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(body))
	n := 0
	for {
		var v any
		if err := dec.Decode(&v); err == io.EOF {
			return n
		} else if err != nil {
			t.Fatalf("body is not a sequence of JSON values: %q: %v", body, err)
		}
		n++
	}
}

// sneat.work, 2026-12-11: a body-less DELETE verified as a JSON request got
// "bad request: 'Content-Length' should be greater then 2, got 0" followed by
// two JSON error bodies, one from the verify helper and one from the handler.
func TestVerifyRequestAndCreateUserContext_writesOneErrorBody(t *testing.T) {
	withSignedInUser(t)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodDelete, "http://localhost/v0/scrum/delete_task?id=t1", nil)

	ctx, err := VerifyRequestAndCreateUserContext(w, r, verify.DefaultJsonWithAuthRequired)
	if err == nil {
		t.Fatal("expected a content length error")
	}
	if !errors.Is(err, facade.ErrBadRequest) || !httpserver.IsResponded(err) {
		t.Fatalf("expected a responded bad request error, got %v", err)
	}
	// A handler's usual error handling after a failed verification.
	httpserver.HandleError(ctx, err, "handler", w, r)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
	if n := jsonValues(t, w.Body.Bytes()); n != 1 {
		t.Fatalf("expected one JSON error body, got %d: %s", n, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"from":"VerifyRequestAndCreateUserContext"`) {
		t.Fatalf("unexpected body: %s", w.Body.String())
	}
}

func TestVerifyRequestAndCreateUserContext_blankUIDIsResponded(t *testing.T) {
	orig := GetAuthTokenFromHttpRequest
	t.Cleanup(func() { GetAuthTokenFromHttpRequest = orig })
	GetAuthTokenFromHttpRequest = func(r *http.Request, authRequired bool) (*sneatauth.Token, error) {
		return &sneatauth.Token{UID: " "}, nil
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "http://localhost/", nil)
	_, err := VerifyRequestAndCreateUserContext(w, r, verify.NoContentAuthRequired)
	if !httpserver.IsResponded(err) || w.Code != http.StatusUnauthorized {
		t.Fatalf("expected a responded 401, got %v (%d)", err, w.Code)
	}
}

// Body-less DELETE and GET endpoints verify with NoContentAuthRequired.
func TestVerifyRequestAndCreateUserContext_bodylessDeleteWithNoContentOptions(t *testing.T) {
	withSignedInUser(t)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodDelete, "http://localhost/v0/scrum/delete_task?id=t1", nil)
	ctx, err := VerifyRequestAndCreateUserContext(w, r, verify.NoContentAuthRequired)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ctx.User().GetUserID() != "u1" || w.Body.Len() != 0 {
		t.Fatalf("expected the user context and nothing written, got %q", w.Body.String())
	}
}

func TestVerifyRequest_writesNothingOnContentLengthError(t *testing.T) {
	withSignedInUser(t)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodDelete, "http://localhost/", nil)
	if _, err := VerifyRequest(w, r, verify.DefaultJsonWithAuthRequired); err == nil {
		t.Fatal("expected a content length error")
	}
	if w.Body.Len() != 0 {
		t.Fatalf("expected nothing written, got %q", w.Body.String())
	}
}

type validatedRequest struct {
	Name string `json:"name"`
}

func (v validatedRequest) Validate() error {
	if v.Name == "" {
		return errors.New("name is required")
	}
	return nil
}

func TestDecodeRequestBody_errorsAreResponded(t *testing.T) {
	for _, tc := range []struct {
		name, method, body string
	}{
		{name: "method_not_allowed", method: http.MethodGet, body: `{"name":"x"}`},
		{name: "bad_json", method: http.MethodPost, body: `{`},
		{name: "invalid_request", method: http.MethodPost, body: `{"name":""}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequest(tc.method, "http://example.com/", strings.NewReader(tc.body))
			var req validatedRequest
			err := DecodeRequestBody(w, r, &req)
			if !httpserver.IsResponded(err) {
				t.Fatalf("expected a responded error, got %v", err)
			}
			written := w.Body.Len()
			httpserver.HandleError(r.Context(), err, "handler", w, r)
			if w.Body.Len() != written {
				t.Fatalf("a second error body was written: %q", w.Body.String())
			}
		})
	}
}

func TestDecodeRequestBody_readErrorIsResponded(t *testing.T) {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "http://localhost/", io.NopCloser(failingReader{}))
	r.ContentLength = 10
	var req validatedRequest
	if err := DecodeRequestBody(w, r, &req); !httpserver.IsResponded(err) {
		t.Fatalf("expected a responded error, got %v", err)
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("read failed") }

// A disallowed origin is written once (403 by AccessControlAllowOrigin), by
// every path: VerifyRequestAndCreateUserContext, Execute and a handler's
// own HandleError or ReturnJSON afterwards.
func TestBadOrigin_writesOneBody(t *testing.T) {
	withSignedInUser(t)
	badOrigin := func() *http.Request {
		r := httptest.NewRequest(http.MethodPost, "http://localhost/", strings.NewReader(`{"name":"x"}`))
		r.Header.Set("Origin", "ftp://evil.com")
		return r
	}
	check := func(t *testing.T, w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != http.StatusForbidden || strings.Count(w.Body.String(), "Unsupported origin") != 1 || strings.Contains(w.Body.String(), "{") {
			t.Fatalf("expected one 403 body, got %d %q", w.Code, w.Body.String())
		}
	}
	t.Run("VerifyRequestAndCreateUserContext", func(t *testing.T) {
		w, r := httptest.NewRecorder(), badOrigin()
		ctx, err := VerifyRequestAndCreateUserContext(w, r, verify.DefaultJsonWithAuthRequired)
		if !errors.Is(err, errBadOrigin) || !httpserver.IsResponded(err) {
			t.Fatalf("expected a responded bad origin error, got %v", err)
		}
		httpserver.HandleError(ctx, err, "handler", w, r)
		ReturnJSON(ctx, w, r, http.StatusOK, err, nil)
		check(t, w)
	})
	t.Run("Execute", func(t *testing.T) {
		w := httptest.NewRecorder()
		Execute(w, badOrigin(), nil, verify.DefaultJsonWithAuthRequired, http.StatusOK, nil, nil)
		check(t, w)
	})
}

// ReturnJSON writes a 401 as raw text itself; a responded 401 must not be appended.
func TestReturnJSON_skipsRespondedUnauthorized(t *testing.T) {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "http://localhost/", nil)
	ReturnJSON(r.Context(), w, r, http.StatusOK, httpserver.Responded(facade.ErrUnauthorized), nil)
	if w.Body.Len() != 0 {
		t.Fatalf("expected nothing written, got %q", w.Body.String())
	}
}

// Execute used to log a failed verification and return an empty 200.
func TestExecute_writesVerificationError(t *testing.T) {
	withSignedInUser(t)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "http://localhost/", nil)
	Execute(w, r, nil, verify.DefaultJsonWithAuthRequired, http.StatusOK, nil, nil)
	if w.Code != http.StatusBadRequest || jsonValues(t, w.Body.Bytes()) != 1 {
		t.Fatalf("expected one 400 JSON error, got %d %q", w.Code, w.Body.String())
	}
}
