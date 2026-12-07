package httpclient

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// The variables that name a file of certificates.
const (
	// CAVar names a file of certificates to trust besides the system's:
	// the CA of a company's proxy that re-signs HTTPS, say. Codex's is
	// CODEX_CA_CERTIFICATE.
	CAVar = "KCODEX_CA_CERTIFICATE"
	// CertFileVar names a file of certificates to trust instead of the
	// system's, as OpenSSL and curl take it.
	CertFileVar = "SSL_CERT_FILE"
)

// caHint ends every error about a file of certificates. Codex's says the
// same (CA_CERT_HINT in custom_ca.rs).
const caHint = "Make it a PEM file of one or more CERTIFICATE blocks, or unset it to use the system's certificates."

// Trust is which certificates a server's must chain to, as the
// environment says. Read it with TrustFromEnv; the zero Trust is the
// system's.
//
// SSL_CERT_FILE, if set, names the file to trust instead of the system's
// certificates; KCODEX_CA_CERTIFICATE, if set, a file to trust besides
// them (besides SSL_CERT_FILE's, if both are set). A blank value is no
// value. A file that cannot be read, or holds no certificate, is an
// error: kcodex does not start, rather than send requests that fail.
//
// Codex reads CODEX_CA_CERTIFICATE, or SSL_CERT_FILE if that is not set,
// and trusts the file besides Mozilla's list of roots built into it
// (reqwest's webpki-roots) and the system's, which SSL_CERT_FILE, if
// set, stands in for (custom_ca.rs; rustls-native-certs). So for it a
// file in SSL_CERT_FILE adds too. A request for a model that finds the
// file bad warns, and goes on with the system's roots.
//
// Go itself reads SSL_CERT_FILE on Linux and the other Unixes, but a
// program whose go.mod says go 1.26 or older, as kcodex's does, ignores
// it on macOS and Windows (GODEBUG x509sslcertoverrideplatform). kcodex
// reads it itself, so it means one thing on every system.
type Trust struct {
	// Pool is what a server's certificate must chain to; nil for the
	// system's, as Go has it by default.
	Pool *x509.CertPool
	// Files are the files read, in the order read.
	Files []CAFile
}

// CAFile is a file of certificates a variable named.
type CAFile struct {
	Var   string // CertFileVar or CAVar
	Path  string
	Certs []*x509.Certificate
}

// SystemRoots returns the system's certificates: x509.SystemCertPool,
// or a test's.
type SystemRoots func() (*x509.CertPool, error)

// TrustFromEnv reads which certificates to trust from env. system is
// called only if KCODEX_CA_CERTIFICATE adds to the system's.
func TrustFromEnv(env LookupEnv, system SystemRoots) (*Trust, error) {
	t := &Trust{}
	instead, besides := value(env, CertFileVar), value(env, CAVar)
	if instead == "" && besides == "" {
		return t, nil
	}
	var pool *x509.CertPool
	if instead != "" {
		f, err := readCAFile(CertFileVar, instead)
		if err != nil {
			return nil, err
		}
		pool = x509.NewCertPool()
		f.addTo(pool)
		t.Files = append(t.Files, f)
	} else {
		var err error
		if pool, err = system(); err != nil {
			return nil, fmt.Errorf("reading the system's certificates, to add %s to: %w", CAVar, err)
		}
	}
	if besides != "" {
		f, err := readCAFile(CAVar, besides)
		if err != nil {
			return nil, err
		}
		f.addTo(pool)
		t.Files = append(t.Files, f)
	}
	t.Pool = pool
	return t, nil
}

// value reads the variable name from env; blank is not set.
func value(env LookupEnv, name string) string {
	v, _ := env(name)
	return strings.TrimSpace(v)
}

// readCAFile reads the certificates in the file at path, which the
// variable name named.
func readCAFile(name, path string) (CAFile, error) {
	f := CAFile{Var: name, Path: path}
	data, err := os.ReadFile(path)
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err // the path is said already
		}
		return f, fmt.Errorf("%s = %s: %w. %s", name, path, err, caHint)
	}
	if f.Certs, err = parseCerts(data); err != nil {
		return f, fmt.Errorf("%s = %s: %w. %s", name, path, err, caHint)
	}
	return f, nil
}

// parseCerts reads the certificates in a PEM file. It takes what Codex
// takes (custom_ca.rs): CERTIFICATE blocks, and OpenSSL's TRUSTED
// CERTIFICATE ones, a certificate with OpenSSL's trust settings after
// it; text between blocks, a list of revoked certificates (X509 CRL), a
// key, it skips.
func parseCerts(data []byte) ([]*x509.Certificate, error) {
	var certs []*x509.Certificate
	for {
		var b *pem.Block
		if b, data = pem.Decode(data); b == nil {
			break
		}
		der := b.Bytes
		switch b.Type {
		case "CERTIFICATE":
		case "TRUSTED CERTIFICATE":
			// The certificate is the first DER value; the trust
			// settings after it Go does not read.
			var first asn1.RawValue
			if _, err := asn1.Unmarshal(der, &first); err != nil {
				return nil, fmt.Errorf("certificate %d: %w", len(certs)+1, err)
			}
			der = first.FullBytes
		default:
			continue
		}
		c, err := x509.ParseCertificate(der)
		if err != nil {
			return nil, fmt.Errorf("certificate %d: %w", len(certs)+1, err)
		}
		certs = append(certs, c)
	}
	if len(certs) == 0 {
		return nil, errors.New("no certificates in it")
	}
	return certs, nil
}

func (f CAFile) addTo(pool *x509.CertPool) {
	for _, c := range f.Certs {
		pool.AddCert(c)
	}
}

// Untrusted reports whether err says a server's certificate was refused:
// it does not chain to one trusted, or is not for the host asked for.
func Untrusted(err error) bool {
	var ce *tls.CertificateVerificationError
	return errors.As(err, &ce)
}
