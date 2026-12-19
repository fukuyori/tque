// Package serverdir manages the server's private folder (§8.4): the shared
// token, the self-signed certificate and key, and server-state.json.
package serverdir

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"tque/internal/fsutil"
)

// File names inside the server folder.
const (
	TokenFile = "token"
	CertFile  = "server.crt"
	KeyFile   = "server.key"
	StateFile = "server-state.json"
)

// base is the per-user folder for data that must persist and stay on this PC:
//
//	Windows  %LOCALAPPDATA%\tque
//	macOS    ~/Library/Application Support/tque
//	others   ~/.local/share/tque
//
// XDG_DATA_HOME is not used: a service manager does not see variables set in
// the shell's start-up files, and the server and the clients on the server PC
// must agree on the folder.
func base() (string, error) {
	if runtime.GOOS == "windows" {
		d, err := os.UserCacheDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(d, "tque"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "tque"), nil
	}
	return filepath.Join(home, ".local", "share", "tque"), nil
}

// Dir is the server folder, "server" under base.
func Dir() (string, error) {
	b, err := base()
	if err != nil {
		return "", err
	}
	return filepath.Join(b, "server"), nil
}

// DefaultDBDir is the default db_dir, "db" under base.
func DefaultDBDir() (string, error) {
	b, err := base()
	if err != nil {
		return "", err
	}
	return filepath.Join(b, "db"), nil
}

// Identity is the server's credentials.
type Identity struct {
	Token       string
	Cert        tls.Certificate
	Fingerprint string
}

func newToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// ReadToken reads the token; clients on the server PC use it (§8.4).
func ReadToken(dir string) (string, error) {
	b, err := os.ReadFile(filepath.Join(dir, TokenFile))
	if err != nil {
		return "", err
	}
	t := strings.TrimSpace(string(b))
	if t == "" {
		return "", errors.New("empty token file")
	}
	return t, nil
}

// RenewToken replaces the token; the old one stops working at once.
func RenewToken(dir string) (string, error) {
	if err := fsutil.MakePrivate(dir); err != nil {
		return "", err
	}
	t, err := newToken()
	if err != nil {
		return "", err
	}
	return t, fsutil.WriteFile(filepath.Join(dir, TokenFile), []byte(t+"\n"), 0o600)
}

// Fingerprint is "sha256:" and the hex SHA-256 of the certificate's
// SubjectPublicKeyInfo (§8.3).
func Fingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Ensure creates the folder with owner-only access and any missing token,
// certificate or key, then loads them.
func Ensure(dir string) (Identity, error) {
	if err := fsutil.MakePrivate(dir); err != nil {
		return Identity{}, err
	}
	if _, err := os.Stat(filepath.Join(dir, TokenFile)); errors.Is(err, os.ErrNotExist) {
		if _, err := RenewToken(dir); err != nil {
			return Identity{}, err
		}
	}
	_, ce := os.Stat(filepath.Join(dir, CertFile))
	_, ke := os.Stat(filepath.Join(dir, KeyFile))
	if errors.Is(ce, os.ErrNotExist) || errors.Is(ke, os.ErrNotExist) {
		if err := newCert(dir); err != nil {
			return Identity{}, err
		}
	}
	return Load(dir)
}

// Load reads an existing identity.
func Load(dir string) (Identity, error) {
	tok, err := ReadToken(dir)
	if err != nil {
		return Identity{}, err
	}
	cert, err := tls.LoadX509KeyPair(filepath.Join(dir, CertFile), filepath.Join(dir, KeyFile))
	if err != nil {
		return Identity{}, err
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return Identity{}, err
	}
	cert.Leaf = leaf
	return Identity{Token: tok, Cert: cert, Fingerprint: Fingerprint(leaf)}, nil
}

func newCert(dir string) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return err
	}
	host, _ := os.Hostname()
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "tque server " + host},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.AddDate(20, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
	}
	if host != "" {
		tmpl.DNSNames = append(tmpl.DNSNames, host)
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	if err := fsutil.WriteFile(filepath.Join(dir, KeyFile), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
		return fmt.Errorf("write key: %w", err)
	}
	return fsutil.WriteFile(filepath.Join(dir, CertFile), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
}
