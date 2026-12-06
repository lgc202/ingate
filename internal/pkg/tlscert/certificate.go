// Package tlscert 校验供 HTTPS 入口使用的证书链和私钥。
package tlscert

import (
	"bytes"
	"crypto/tls"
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
	begin := []byte("-----BEGIN ")
	var chain Chain
	for certificate = bytes.TrimSpace(certificate); len(certificate) != 0; {
		block, rest := pem.Decode(certificate)
		// pem.Decode 会跳过无法解析的内容；要求从开头开始，且只消费一个块。
		if !bytes.HasPrefix(certificate, begin) || block == nil || bytes.Count(certificate[:len(certificate)-len(rest)], begin) != 1 {
			return Chain{}, errors.New("malformed certificate PEM")
		}

		certificate = bytes.TrimSpace(rest)
		if block.Type != "CERTIFICATE" {
			continue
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

		chain.PEM = append(chain.PEM, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: block.Bytes})...)
	}

	if _, err := tls.X509KeyPair(chain.PEM, key); err != nil {
		return Chain{}, err
	}

	if !chain.NotBefore.Before(chain.NotAfter) {
		return Chain{}, errors.New("certificate chain has no common validity period")
	}

	return chain, nil
}
