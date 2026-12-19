// Package tlscert 校验供 HTTPS 入口使用的证书链和私钥。
package tlscert

import (
	"bytes"
	"crypto"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"time"
)

// Chain 保存规范化的 PEM、叶证书和整条链的共同有效期。
type Chain struct {
	PEM       []byte
	Leaf      *x509.Certificate
	NotBefore time.Time
	NotAfter  time.Time
}

// Parse 解析整条证书链并核对叶证书与私钥。
// 客户端根据自身信任根验证证书链，入口无需持有信任根。
func Parse(certificate, key []byte) (Chain, error) {
	keyBlock, rest := decodePEM(key)
	if keyBlock == nil || len(bytes.TrimSpace(rest)) != 0 {
		return Chain{}, errors.New("expected exactly one private key PEM block")
	}

	privateKey, err := parsePrivateKey(keyBlock)
	if err != nil {
		return Chain{}, fmt.Errorf("parse private key: %w", err)
	}

	var chain Chain
	for len(bytes.TrimSpace(certificate)) != 0 {
		block, rest := decodePEM(certificate)
		if block == nil || block.Type != "CERTIFICATE" {
			return Chain{}, errors.New("expected a CERTIFICATE PEM block")
		}

		parsed, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return Chain{}, fmt.Errorf("parse certificate: %w", err)
		}

		if chain.Leaf == nil {
			chain.Leaf = parsed
			chain.NotBefore = parsed.NotBefore
			chain.NotAfter = parsed.NotAfter
		}

		if parsed.NotBefore.After(chain.NotBefore) {
			chain.NotBefore = parsed.NotBefore
		}

		if parsed.NotAfter.Before(chain.NotAfter) {
			chain.NotAfter = parsed.NotAfter
		}

		chain.PEM = append(chain.PEM, pem.EncodeToMemory(&pem.Block{Type: block.Type, Bytes: block.Bytes})...)
		certificate = rest
	}

	if chain.Leaf == nil {
		return Chain{}, errors.New("expected a leaf certificate")
	}

	publicKey, ok := chain.Leaf.PublicKey.(interface{ Equal(crypto.PublicKey) bool })
	if !ok || !publicKey.Equal(privateKey.Public()) {
		return Chain{}, errors.New("private key does not match the leaf certificate")
	}

	if !chain.NotBefore.Before(chain.NotAfter) {
		return Chain{}, errors.New("certificate chain has no common validity period")
	}

	return chain, nil
}

// ParseCABundle 校验并规范化一个或多个用于上游 TLS 验证的 PEM 根/中间 CA 证书。
func ParseCABundle(bundle []byte) (Chain, error) {
	var chain Chain
	for len(bytes.TrimSpace(bundle)) != 0 {
		block, rest := decodePEM(bundle)
		if block == nil || block.Type != "CERTIFICATE" {
			return Chain{}, errors.New("expected a CERTIFICATE PEM block")
		}

		parsed, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return Chain{}, fmt.Errorf("parse ca certificate: %w", err)
		}

		if chain.Leaf == nil {
			chain.Leaf = parsed
			chain.NotBefore = parsed.NotBefore
			chain.NotAfter = parsed.NotAfter
		}

		if parsed.NotBefore.After(chain.NotBefore) {
			chain.NotBefore = parsed.NotBefore
		}

		if parsed.NotAfter.Before(chain.NotAfter) {
			chain.NotAfter = parsed.NotAfter
		}

		chain.PEM = append(chain.PEM, pem.EncodeToMemory(&pem.Block{Type: block.Type, Bytes: block.Bytes})...)
		bundle = rest
	}

	if chain.Leaf == nil {
		return Chain{}, errors.New("expected at least one CA certificate")
	}

	return chain, nil
}

func parsePrivateKey(block *pem.Block) (crypto.Signer, error) {
	switch block.Type {
	case "RSA PRIVATE KEY":
		return x509.ParsePKCS1PrivateKey(block.Bytes)
	case "EC PRIVATE KEY":
		return x509.ParseECPrivateKey(block.Bytes)
	case "PRIVATE KEY":
		key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, err
		}

		if signer, ok := key.(crypto.Signer); ok {
			return signer, nil
		}

		return nil, errors.New("key does not support signing")
	default:
		return nil, errors.New("unsupported private key PEM block")
	}
}

// decodePEM 接受前导文字，但拒绝 pem.Decode 在有效块之前跳过的损坏 PEM 边界。
func decodePEM(data []byte) (*pem.Block, []byte) {
	block, rest := pem.Decode(data)
	if block == nil {
		return nil, nil
	}

	consumed := data[:len(data)-len(rest)]
	start := bytes.LastIndex(consumed, []byte("\n-----BEGIN "))
	if start < 0 {
		return block, rest
	}

	for line := range bytes.Lines(consumed[:start+1]) {
		if line[0] == '-' && bytes.HasPrefix(bytes.TrimLeft(line, "-"), []byte("BEGIN ")) {
			return nil, nil
		}
	}

	return block, rest
}
