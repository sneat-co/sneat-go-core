package apicore

import (
	"bytes"
	"context"
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"github.com/sneat-co/sneat-go-core/apicore/verify"
	"github.com/sneat-co/sneat-go-core/facade"
	"github.com/sneat-co/sneat-go-core/httpserver"
	"github.com/sneat-co/sneat-go-core/security"
	"github.com/sneat-co/sneat-go-core/sneatauth"
	"github.com/strongo/logus"
	"io"
	"net/http"
	"strings"
)

var errBadOrigin = errors.New("bad origin")

type VerifyAuthenticatedRequestAndDecodeBodyFunc = func(
	w http.ResponseWriter, r *http.Request,
	options verify.RequestOptions,
	request facade.Request,
) (ctx context.Context, userContext facade.UserContext, err error)

// VerifyAuthenticatedRequestAndDecodeBody decodes & verifies an HTTP request.
// A returned error has already been written to the response (httpserver.IsResponded).
var VerifyAuthenticatedRequestAndDecodeBody = func(
	w http.ResponseWriter, r *http.Request,
	options verify.RequestOptions,
	request facade.Request,
) (ctxWithUser facade.ContextWithUser, err error) {
	ctxWithUser, err = VerifyRequestAndCreateUserContext(w, r, options)
	if err != nil {
		return
	}
	if err = DecodeRequestBody(w, r, request); err != nil {
		return
	}
	return ctxWithUser, err
}

//var NewAuthContext func(r *http.Request) (facade.AuthContext, error)

// VerifyRequestAndCreateUserContext runs common checks.
// A returned error has already been written to the response (httpserver.IsResponded).
var VerifyRequestAndCreateUserContext = func(
	w http.ResponseWriter, r *http.Request, options verify.RequestOptions,
) (ctxWithUser facade.ContextWithUser, err error) {
	if r == nil {
		panic("request is nil")
	}
	if w == nil {
		panic("response writer is nil")
	}
	if options == nil {
		panic("options is nil")
	}
	const from = "VerifyRequestAndCreateUserContext"
	//var authContext facade.AuthContext
	//if authContext, err = NewAuthContext(r); err != nil {
	//	httpserver.HandleError(err, from, w, r)
	//	return
	//}
	// Each failure is written here once and returned marked as responded, so a
	// caller's own httpserver.HandleError does not append a second error body.
	var ctx context.Context
	if ctx, err = VerifyRequest(w, r, options); err != nil {
		httpserver.HandleError(ctx, err, from, w, r)
		err = httpserver.Responded(err)
		return
	}
	if token := sneatauth.AuthTokenFromContext(ctx); token != nil {
		if strings.TrimSpace(token.UID) == "" {
			err = fmt.Errorf("%w: auth token has a blank user ID", facade.ErrUnauthorized)
			httpserver.HandleError(ctx, err, from, w, r)
			err = httpserver.Responded(err)
			return
		}
		ctxWithUser = facade.NewContextWithUserID(ctx, token.UID)
	}
	//if ctxWithUser, err = authContext.userContext(r.Context(), options.AuthenticationRequired()); err != nil {
	//	httpserver.HandleError(err, from, w, r)
	//	return
	//}
	return
}

//type verifyRequestOptions struct {
//	minimumContentLength   int64
//	maximumContentLength   int64
//	authenticationRequired bool
//	processUserID          func(uid string) error
//}
//
//var _ RequestOptions = (*verifyRequestOptions)(nil)
//
//func (v verifyRequestOptions) MinimumContentLength() int64 {
//	return v.minimumContentLength
//}
//
//func (v verifyRequestOptions) MaximumContentLength() int64 {
//	return v.maximumContentLength
//}
//
//func (v verifyRequestOptions) AuthenticationRequired() bool {
//	return v.authenticationRequired
//}
//
//func RequestOptions(opts) RequestOptions {
//
//}

// GetAuthTokenFromHttpRequest gets an auth token from HTTP request
var GetAuthTokenFromHttpRequest func(r *http.Request, authRequired bool) (token *sneatauth.Token, err error)

// VerifyRequest runs common checks. Only a disallowed origin is written here
// (403, by httpserver.AccessControlAllowOrigin), and that error is returned
// marked as responded. Every other error is left for the caller to write
// (VerifyRequestAndCreateUserContext does).
var VerifyRequest = func(w http.ResponseWriter, r *http.Request, options verify.RequestOptions) (ctx context.Context, err error) {
	ctx = r.Context()
	if !httpserver.AccessControlAllowOrigin(w, r) {
		err = httpserver.Responded(errBadOrigin)
		return
	}
	if err = validateContentLength(r, options.MinimumContentLength(), options.MaximumContentLength()); err != nil {
		return
	}

	if GetAuthTokenFromHttpRequest == nil {
		panic("GetAuthTokenFromHttpRequest is nil")
	}

	authRequired := options.AuthenticationRequired()

	var token *sneatauth.Token
	if token, err = GetAuthTokenFromHttpRequest(r, authRequired); err != nil {
		err = fmt.Errorf("%w: %v", facade.ErrUnauthorized, fmt.Errorf("failed to get auth token from HTTP request: %w", err))
		return
	} else if token == nil && authRequired {
		err = fmt.Errorf("%w: %v", facade.ErrUnauthorized, fmt.Errorf("authentication required: %w", err))
		return
	}
	ctx = sneatauth.NewContextWithAuthToken(ctx, token)
	return
}

// DecodeRequestBody decodes body of HTTP request into a provide struct.
// A returned error has already been written to the response (httpserver.IsResponded).
func DecodeRequestBody(w http.ResponseWriter, r *http.Request, request facade.Request) (err error) {
	if r.Method != http.MethodPost && r.Method != http.MethodDelete && r.Method != http.MethodPut {
		w.WriteHeader(http.StatusMethodNotAllowed)
		err = fmt.Errorf("decoding request body is not supported for %s method", r.Method)
		_, _ = fmt.Fprint(w, err.Error())
		return httpserver.Responded(err)
	}
	if r.ContentLength > 0 {
		ctx := r.Context()
		var reader io.Reader = r.Body
		// In local dev  we log request body
		if r.Host == "local-api.sneat.ws" || security.IsLocalhostHost(r.Host) {
			var body []byte
			if body, err = io.ReadAll(r.Body); err != nil {
				_, _ = fmt.Fprintf(w, "Failed to read request body: %v", err)
				return httpserver.Responded(err)
			}
			logus.Debugf(ctx, "REQUEST BODY:\n%s", string(body))
			reader = bytes.NewReader(body)
		}
		if err = json.UnmarshalDecode(jsontext.NewDecoder(reader), request, jsonv1.DefaultOptionsV1()); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, "Failed to decode request body as JSON: %v", err)
			return httpserver.Responded(err)
		}
		if err = request.Validate(); err != nil {
			// Any failure of the request's own Validate() is the caller's fault, whichever flavour of
			// validation error it is (e.g. a "bad record" field error is still a bad request here).
			err = badRequestError{fmt.Errorf("request struct decoded from HTTP request body failed initial validation %T: %w", request, err)}
			httpserver.HandleError(r.Context(), err, "DecodeRequestBody", w, r)
			return httpserver.Responded(err)
		}
	}
	return nil
}
