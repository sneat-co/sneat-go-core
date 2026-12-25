package convoruntime

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/sneat-co/sneat-go-core/convospec"
)

func TestSpecJSONPreservesLegacyIndentedBytes(t *testing.T) {
	var executed []string
	catalog := testCatalog(&executed)
	catalog.Title = "<catalog>&"
	registry, err := NewRegistry(catalog)
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewWithRegistry(&fakeLLM{}, registry)
	if err != nil {
		t.Fatal(err)
	}
	want, err := json.MarshalIndent([]convospec.Catalog{catalog.Spec()}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	for _, encode := range []func([]string) ([]byte, error){registry.SpecJSON, runtime.SpecJSON} {
		got, err := encode(nil)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("spec JSON = %q, legacy = %q", got, want)
		}
	}
}
