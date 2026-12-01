package apicore

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type customJSONValue struct{}

func (customJSONValue) MarshalJSON() ([]byte, error) {
	return []byte(`{"html":"<value>"}`), nil
}

func TestReturnJSONPreservesLegacyWire(t *testing.T) {
	response := struct {
		Items   []string          `json:"items"`
		Labels  map[string]string `json:"labels"`
		Enabled bool              `json:"enabled,omitempty"`
		Count   int               `json:"count,omitempty"`
		At      time.Time         `json:"at,omitempty"`
		Raw     json.RawMessage   `json:"raw"`
		Custom  customJSONValue   `json:"custom"`
	}{Raw: json.RawMessage(`{"z":1,"a":"<raw>"}`)}
	var expected bytes.Buffer
	if err := json.NewEncoder(&expected).Encode(response); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	ReturnJSON(context.Background(), recorder, httptest.NewRequest(http.MethodGet, "/", nil), http.StatusOK, nil, response)
	if recorder.Code != http.StatusOK || !bytes.Equal(recorder.Body.Bytes(), expected.Bytes()) {
		t.Fatalf("response = %d %q, want 200 %q", recorder.Code, recorder.Body.Bytes(), expected.Bytes())
	}
}

func TestDecodeRequestBodyPreservesLegacyMatchingAndStream(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/", bytes.NewBufferString(`{"NAME":"first","name":"last"} {"ignored":true}`))
	recorder := httptest.NewRecorder()
	var decoded validatableRequest
	if err := DecodeRequestBody(recorder, request, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Name != "last" {
		t.Fatalf("Name = %q, want last", decoded.Name)
	}
}
