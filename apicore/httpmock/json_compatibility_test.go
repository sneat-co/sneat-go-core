package httpmock

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"
)

func TestNewPostJSONRequestPreservesLegacyEncoding(t *testing.T) {
	body := map[string]any{"z": []string(nil), "a": "<html>&"}
	var expected bytes.Buffer
	if err := json.NewEncoder(&expected).Encode(body); err != nil {
		t.Fatal(err)
	}
	request := NewPostJSONRequest(http.MethodPost, "/", body)
	got, err := io.ReadAll(request.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, expected.Bytes()) {
		t.Fatalf("body = %q, want %q", got, expected.Bytes())
	}
}
