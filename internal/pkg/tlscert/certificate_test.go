package tlscert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"testing"
	"time"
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
