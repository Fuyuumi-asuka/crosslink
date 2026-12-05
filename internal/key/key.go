package key

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/ssh"
)

const FileName = "sshlink_ed25519"

func Dir(home string) string {
	return filepath.Join(home, ".ssh")
}

func PrivatePath(home string) string {
	return filepath.Join(Dir(home), FileName)
}

func PublicPath(home string) string {
	return PrivatePath(home) + ".pub"
}

type Key struct {
	PrivatePEM []byte
	PublicLine []byte
	Public     ssh.PublicKey
}

func Fingerprint(pub ssh.PublicKey) string {
	return ssh.FingerprintSHA256(pub)
}

func Fingerprint8(fp string) string {
	s := strings.TrimPrefix(fp, "SHA256:")
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

func ParsePublicLine(line string) (ssh.PublicKey, error) {
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(line)))
	if err != nil {
		return nil, fmt.Errorf("parse public key: %w", err)
	}
	return pub, nil
}

func Load(home string) (*Key, error) {
	privPath := PrivatePath(home)
	pubPath := PublicPath(home)
	priv, err := os.ReadFile(privPath)
	if err != nil {
		return nil, err
	}
	signer, err := ssh.ParsePrivateKey(priv)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", privPath, err)
	}
	var pubLine []byte
	if raw, err := os.ReadFile(pubPath); err == nil {
		pubLine = raw
	} else {
		pubLine = ssh.MarshalAuthorizedKey(signer.PublicKey())
	}
	pub, err := ParsePublicLine(string(pubLine))
	if err != nil {
		pub = signer.PublicKey()
		pubLine = ssh.MarshalAuthorizedKey(pub)
	}
	return &Key{PrivatePEM: priv, PublicLine: trimNL(pubLine), Public: pub}, nil
}

func Generate() (*Key, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate ed25519 key: %w", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		return nil, fmt.Errorf("marshal private key: %w", err)
	}
	pemBytes := pem.EncodeToMemory(block)
	pubLine := ssh.MarshalAuthorizedKey(signer.PublicKey())
	return &Key{PrivatePEM: pemBytes, PublicLine: trimNL(pubLine), Public: signer.PublicKey()}, nil
}

// LoadOrCreate reuses an existing dedicated key. It never overwrites one.
// If dryRun is set and no key exists, a key is generated in memory and not written.
func LoadOrCreate(home string, dryRun bool, w io.Writer) (k *Key, created bool, err error) {
	if _, err := os.Stat(PrivatePath(home)); err == nil {
		k, err = Load(home)
		if err != nil {
			return nil, false, err
		}
		fmt.Fprintf(w, "reused existing key: %s\n", PrivatePath(home))
		fmt.Fprintf(w, "fingerprint: %s\n", Fingerprint(k.Public))
		return k, false, nil
	} else if !os.IsNotExist(err) {
		return nil, false, err
	}
	k, err = Generate()
	if err != nil {
		return nil, false, err
	}
	if dryRun {
		fmt.Fprintf(w, "dry-run: would generate key %s (not written)\n", PrivatePath(home))
		fmt.Fprintf(w, "fingerprint: %s\n", Fingerprint(k.Public))
		return k, true, nil
	}
	if err := Write(home, k); err != nil {
		return nil, false, err
	}
	fmt.Fprintf(w, "generated key: %s\n", PrivatePath(home))
	fmt.Fprintf(w, "fingerprint: %s\n", Fingerprint(k.Public))
	return k, true, nil
}

func Write(home string, k *Key) error {
	dir := Dir(home)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	priv := PrivatePath(home)
	if err := os.WriteFile(priv, k.PrivatePEM, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", priv, err)
	}
	if err := os.Chmod(priv, 0o600); err != nil {
		return err
	}
	pub := PublicPath(home)
	line := append(append([]byte{}, k.PublicLine...), '\n')
	if err := os.WriteFile(pub, line, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", pub, err)
	}
	return nil
}

func ModeOK(path string) (os.FileMode, bool, error) {
	st, err := os.Stat(path)
	if err != nil {
		return 0, false, err
	}
	m := st.Mode().Perm()
	return m, m&^0o600 == 0, nil
}

func AuthorizedPublicLine(k *Key) string {
	return string(trimNL(k.PublicLine))
}

func trimNL(b []byte) []byte {
	return []byte(strings.TrimRight(string(b), "\r\n"))
}
