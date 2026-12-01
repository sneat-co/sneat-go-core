package httpmock

import (
	"bytes"
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
)

// NewPostJSONRequest creates a new POST JSON request
func NewPostJSONRequest(method, target string, body interface{}) *http.Request {
	buffer := new(bytes.Buffer)
	if err := json.MarshalEncode(jsontext.NewEncoder(buffer), body, jsonv1.DefaultOptionsV1()); err != nil {
		panic(err)
	}
	return httptest.NewRequest(method, target, buffer)
}
