package paircode

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type Code struct {
	V           int    `json:"v"`
	Pubkey      string `json:"pubkey"`
	Hostname    string `json:"hostname"`
	GeneratedAt string `json:"generated_at"`
}

// PublicKeyOnly keeps only "ssh-ed25519 <base64>", dropping any comment.
func PublicKeyOnly(line string) (string, error) {
	f := strings.Fields(strings.TrimSpace(line))
	if len(f) < 2 {
		return "", fmt.Errorf("public key must be 'ssh-ed25519 <base64>'")
	}
	if f[0] != "ssh-ed25519" {
		return "", fmt.Errorf("pair code pubkey must be ssh-ed25519, got %s", f[0])
	}
	return f[0] + " " + f[1], nil
}

func New(pub, host string, at time.Time) (Code, error) {
	pubOnly, err := PublicKeyOnly(pub)
	if err != nil {
		return Code{}, err
	}
	return Code{
		V:           1,
		Pubkey:      pubOnly,
		Hostname:    host,
		GeneratedAt: at.Format(time.RFC3339),
	}, nil
}

func Encode(c Code) (string, error) {
	if c.V == 0 {
		c.V = 1
	}
	if err := validate(c); err != nil {
		return "", err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(raw), nil
}

func Decode(s string) (Code, error) {
	s = strings.TrimSpace(s)
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		var err2 error
		raw, err2 = base64.RawStdEncoding.DecodeString(s)
		if err2 != nil {
			return Code{}, fmt.Errorf("pair code is not valid base64: %w", err)
		}
	}
	var c Code
	if err := json.Unmarshal(raw, &c); err != nil {
		return Code{}, fmt.Errorf("pair code is not valid JSON: %w", err)
	}
	if err := validate(c); err != nil {
		return Code{}, err
	}
	return c, nil
}

func validate(c Code) error {
	if c.V != 1 {
		return fmt.Errorf("pair code v must be 1, got %d", c.V)
	}
	pub, err := PublicKeyOnly(c.Pubkey)
	if err != nil {
		return fmt.Errorf("pair code pubkey: %w", err)
	}
	c.Pubkey = pub
	if strings.TrimSpace(c.Hostname) == "" {
		return fmt.Errorf("pair code is missing hostname")
	}
	if strings.TrimSpace(c.GeneratedAt) == "" {
		return fmt.Errorf("pair code is missing generated_at")
	}
	blob := strings.ToUpper(c.Pubkey + " " + c.Hostname + " " + c.GeneratedAt)
	for _, mk := range []string{"BEGIN OPENSSH PRIVATE KEY", "BEGIN PRIVATE KEY", "BEGIN RSA PRIVATE KEY", "BEGIN EC PRIVATE KEY"} {
		if strings.Contains(blob, mk) {
			return fmt.Errorf("pair code must not contain a private key")
		}
	}
	return nil
}
