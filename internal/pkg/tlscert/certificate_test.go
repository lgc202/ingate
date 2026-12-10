package tlscert

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/lgc202/ingate/internal/pkg/testcert"
)

func TestParseUsesCommonValidityPeriod(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	start := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	intermediate := &x509.Certificate{
		SerialNumber: big.NewInt(1), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign, NotBefore: start, NotAfter: start.Add(time.Hour),
	}
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(2), DNSNames: []string{"api.example.com"},
		NotBefore: start.Add(-time.Hour), NotAfter: start.Add(2 * time.Hour),
	}
	intermediateDER, err := x509.CreateCertificate(rand.Reader, intermediate, intermediate, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}

	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, intermediate, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}

	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}

	certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER})
	certificate = append(certificate, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: intermediateDER})...)
	privateKey := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})

	chain, err := Parse(certificate, privateKey)
	if err != nil {
		t.Fatal(err)
	}

	if !chain.NotBefore.Equal(intermediate.NotBefore) || !chain.NotAfter.Equal(intermediate.NotAfter) {
		t.Errorf("validity = %v to %v, want %v to %v", chain.NotBefore, chain.NotAfter, intermediate.NotBefore, intermediate.NotAfter)
	}
}

func TestParseAcceptsPEMPreambles(t *testing.T) {
	ca := testcert.NewAuthority(t)
	pair := ca.Issue(t, x509.Certificate{DNSNames: []string{"api.example.com"}})
	certificate := readPEMFile(t, pair.CertificateFile)
	key := readPEMFile(t, pair.PrivateKeyFile)
	certWithPreamble := slices.Concat([]byte("# TLS certificate\nsubject=CN=api.example.com\n"), certificate)
	keyWithPreamble := slices.Concat([]byte("Bag Attributes\n    friendlyName: api\n"), key)

	chain, err := Parse(certWithPreamble, keyWithPreamble)
	if err != nil {
		t.Fatalf("Parse() with RFC 7468 preambles: %v", err)
	}

	if !bytes.Equal(chain.PEM, certificate) || chain.Leaf.DNSNames[0] != "api.example.com" {
		t.Errorf("Parse() produced a different certificate or kept the preamble")
	}
}

func TestParseRejectsInvalidPEM(t *testing.T) {
	ca := testcert.NewAuthority(t)
	pair := ca.Issue(t, x509.Certificate{DNSNames: []string{"api.example.com"}})
	other := ca.Issue(t, x509.Certificate{DNSNames: []string{"other.example.com"}})

	certificate := readPEMFile(t, pair.CertificateFile)
	key := readPEMFile(t, pair.PrivateKeyFile)
	otherKey := readPEMFile(t, other.PrivateKeyFile)
	junk := []byte("junk\n")
	malformed := []byte("-----BEGIN CERTIFICATE-----\ninvalid!\n")
	badBoundary := []byte("----BEGIN CERTIFICATE-----\ninvalid!\n")
	unknown := pem.EncodeToMemory(&pem.Block{Type: "UNKNOWN", Bytes: []byte{1}})
	badIntermediate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte{1}})
	for _, tt := range []struct {
		name        string
		certificate []byte
		key         []byte
	}{
		{name: "missing certificate", key: key},
		{name: "certificate trailing garbage", certificate: slices.Concat(certificate, junk), key: key},
		{name: "private key in certificate chain", certificate: slices.Concat(certificate, key), key: key},
		{name: "unknown PEM in certificate chain", certificate: slices.Concat(certificate, unknown), key: key},
		{name: "malformed certificate before valid block", certificate: slices.Concat(malformed, certificate), key: key},
		{name: "malformed boundary before valid block", certificate: slices.Concat(certificate, badBoundary, certificate), key: key},
		{name: "invalid intermediate DER", certificate: slices.Concat(certificate, badIntermediate), key: key},
		{name: "missing key", certificate: certificate},
		{name: "wrong key", certificate: certificate, key: otherKey},
		{name: "key trailing garbage", certificate: certificate, key: slices.Concat(key, junk)},
		{name: "extra key", certificate: certificate, key: slices.Concat(key, otherKey)},
		{name: "unexpected block before key", certificate: certificate, key: slices.Concat(certificate, key)},
		{name: "unexpected block after key", certificate: certificate, key: slices.Concat(key, unknown)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			chain, err := Parse(tt.certificate, tt.key)

			if err == nil || chain.Leaf != nil || len(chain.PEM) != 0 {
				t.Errorf("Parse(%s) returned leaf=%t and error=%v, want an empty result and error", tt.name, chain.Leaf != nil, err)
			}
		})
	}
}

func readPEMFile(t *testing.T, path string) []byte {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read test PEM: %v", err)
	}

	return data
}
