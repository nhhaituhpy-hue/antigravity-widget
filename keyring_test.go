package main

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestEnsureUnifiedFlag(t *testing.T) {
	legacy := []byte(`{"token":{"access_token":"a","refresh_token":"r","expires_in":3600},"auth_method":"consumer","id_token_email":"alpha@gmail.com"}`)
	out := ensureUnifiedFlag(legacy)
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("re-marshaled blob is not JSON: %v", err)
	}
	if m["unified"] != true {
		t.Fatalf("expected unified:true, got %v", m["unified"])
	}
	if m["id_token_email"] != "alpha@gmail.com" {
		t.Fatalf("identity lost: %v", m["id_token_email"])
	}
	tok, _ := m["token"].(map[string]any)
	if tok["refresh_token"] != "r" || tok["access_token"] != "a" {
		t.Fatalf("token fields lost: %v", tok)
	}

	// A blob that already carries the marker is returned byte-identical.
	current := []byte(`{"unified":true,"id_token_email":"alpha@gmail.com","token":{"refresh_token":"r"}}`)
	if got := ensureUnifiedFlag(current); !bytes.Equal(got, current) {
		t.Fatalf("already-unified blob was rewritten: %s", got)
	}

	// Non-JSON input is returned untouched (no panic, no corruption).
	garbage := []byte("not-json-at-all")
	if got := ensureUnifiedFlag(garbage); !bytes.Equal(got, garbage) {
		t.Fatalf("non-JSON blob was altered: %s", got)
	}
}
