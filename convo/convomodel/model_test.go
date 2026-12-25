package convomodel

import (
	"strings"
	"testing"
)

func TestRequestValidate(t *testing.T) {
	// 1. Missing UserID
	req := Request{}
	if err := req.Validate(); err == nil || !strings.Contains(err.Error(), "userID") {
		t.Fatalf("expected missing userID error, got: %v", err)
	}

	// 2. Missing SpaceID
	req.UserID = "u1"
	if err := req.Validate(); err == nil || !strings.Contains(err.Error(), "spaceID") {
		t.Fatalf("expected missing spaceID error, got: %v", err)
	}

	// 3. Missing Text
	req.SpaceID = "s1"
	if err := req.Validate(); err == nil || !strings.Contains(err.Error(), "text") {
		t.Fatalf("expected missing text error, got: %v", err)
	}

	// 4. Valid Request
	req.Text = "hello"
	if err := req.Validate(); err != nil {
		t.Fatalf("expected valid request, got: %v", err)
	}
}
