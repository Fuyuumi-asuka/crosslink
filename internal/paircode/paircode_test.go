package paircode

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestRoundTripNoPrivateKey(t *testing.T) {
	pub := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIJustATestKeyAAAAAAAAAAAAAAAAAAAAAAA"
	c, err := New(pub+" leftover-comment", "alice-mac", time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	s, err := Encode(c)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decode(s)
	if err != nil {
		t.Fatal(err)
	}
	if got.V != 1 {
		t.Fatalf("v=%d", got.V)
	}
	if got.Pubkey != pub {
		t.Fatalf("pub %q", got.Pubkey)
	}
	if got.Hostname != "alice-mac" {
		t.Fatalf("host %q", got.Hostname)
	}
	if got.GeneratedAt == "" {
		t.Fatal("missing ts")
	}
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	low := strings.ToLower(string(raw))
	if strings.Contains(low, "private") || strings.Contains(low, "-----begin") {
		t.Fatalf("pair code contains private key material: %s", raw)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["v"].(float64); !ok {
		t.Fatalf("v field: %v", m["v"])
	}
}

func TestRejectPrivateKey(t *testing.T) {
	c := Code{V: 1, Pubkey: "-----BEGIN OPENSSH PRIVATE KEY-----\nabc", Hostname: "h", GeneratedAt: "2026-01-01T00:00:00Z"}
	if _, err := Encode(c); err == nil {
		t.Fatal("expected error")
	}
}

func TestNoExpiryCheck(t *testing.T) {
	c := Code{V: 1, Pubkey: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIJustATestKeyAAAAAAAAAAAAAAAAAAAAAAA", Hostname: "h", GeneratedAt: "1999-01-01T00:00:00Z"}
	s, err := Encode(c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Decode(s); err != nil {
		t.Fatalf("old timestamp should still decode: %v", err)
	}
}
