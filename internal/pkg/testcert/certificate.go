// Package testcert 为 TLS 组件测试签发隔离证书和受保护的临时文件。
// 仅测试导入本包，证书与私钥随测试目录清理。
package testcert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Authority 持有单个测试的 CA 身份及信任根文件。
type Authority struct {
	File        string
	certificate *x509.Certificate
	key         *ecdsa.PrivateKey
}

// Pair 是一次签发的证书与私钥文件。
type Pair struct {
	CertificateFile string
	PrivateKeyFile  string
}

// NewAuthority 创建有效期一小时的测试 CA，文件保存在测试私有目录。
func NewAuthority(t *testing.T) *Authority {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate test CA key: %v", err)
	}

	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "ingate-test-ca"},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatalf("create test CA certificate: %v", err)
	}

	certificate, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse test CA certificate: %v", err)
	}

	path := filepath.Join(t.TempDir(), "ca.pem")
	writePEM(t, path, "CERTIFICATE", der)

	return &Authority{File: path, certificate: certificate, key: key}
}

// Issue 签发指定 SAN 和用途的证书，分配独立序号和私钥。省略有效期时使用一小时。
func (a *Authority) Issue(t *testing.T, template x509.Certificate) Pair {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate test identity key: %v", err)
	}

	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		t.Fatalf("generate test certificate serial: %v", err)
	}

	template.SerialNumber = serial
	now := time.Now()
	if template.NotBefore.IsZero() {
		template.NotBefore = now.Add(-time.Minute)
	}

	if template.NotAfter.IsZero() {
		template.NotAfter = now.Add(time.Hour)
	}

	if template.KeyUsage == 0 {
		template.KeyUsage = x509.KeyUsageDigitalSignature
	}

	der, err := x509.CreateCertificate(rand.Reader, &template, a.certificate, key.Public(), a.key)
	if err != nil {
		t.Fatalf("create test identity certificate: %v", err)
	}

	privateKey, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("encode test identity key: %v", err)
	}

	directory := t.TempDir()
	pair := Pair{
		CertificateFile: filepath.Join(directory, "certificate.pem"),
		PrivateKeyFile:  filepath.Join(directory, "key.pem"),
	}
	writePEM(t, pair.CertificateFile, "CERTIFICATE", der)
	writePEM(t, pair.PrivateKeyFile, "EC PRIVATE KEY", privateKey)

	return pair
}

func writePEM(t *testing.T, path, kind string, der []byte) {
	t.Helper()

	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}), 0600); err != nil {
		t.Fatalf("write test certificate file: %v", err)
	}
}
