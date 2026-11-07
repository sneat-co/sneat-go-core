package httpmock

import (
	"bytes"
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
)

// NewPostJSONRequest creates a new POST JSON request
func NewPostJSONRequest(method, target string, body interface{}) *http.Request {
	buffer := new(bytes.Buffer)
	if err := json.MarshalWrite(buffer, body); err != nil {
		panic(err)
	}
	return httptest.NewRequest(method, target, buffer)
}
