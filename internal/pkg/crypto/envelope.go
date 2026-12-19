// Package crypto 提供基于标准库 AES-256-GCM 的多密钥版本信封加密。
//
// 信封二进制格式：[version=1 (1B)][keyIDLen (1B)][keyID (N B)][nonce (12B)][ciphertext+tag]。
// 信封头与调用方传入的 AAD 共同作为 GCM 认证附加数据，确保密钥版本标识不可被篡改。
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
)

const (
	envelopeVersion  = 1
	aes256KeyBytes   = 32
	maxKeyIDBytes    = 255
	envelopeMetaSize = 2 // version(1B) + keyIDLen(1B)
)

var (
	// ErrInvalidEnvelope 表示密文信封格式非法、截断或版本不受支持。
	ErrInvalidEnvelope = errors.New("invalid cipher envelope")
	// ErrUnknownKeyID 表示密文引用的密钥版本不在当前密钥集中。
	ErrUnknownKeyID = errors.New("unknown encryption key ID")
	// ErrDecryptFailed 表示密文认证失败（密钥错误、AAD 不匹配或数据被篡改）。
	ErrDecryptFailed = errors.New("decrypt cipher envelope failed")
)

// KeySet 持有当前活跃加密密钥与全部允许解密的历史密钥，支持无停机滚动轮换。
// KeySet 构造完成后只读，可并发安全地执行加密与解密。
type KeySet struct {
	activeKeyID string
	activeAEAD  cipher.AEAD
	keys        map[string]cipher.AEAD
}

// NewKeySet 构造多版本 AES-256-GCM 密钥集；所有密钥必须为 32 字节，且 activeKeyID 必须存在。
func NewKeySet(activeKeyID string, keys map[string][]byte) (*KeySet, error) {
	if activeKeyID == "" || len(activeKeyID) > maxKeyIDBytes {
		return nil, errors.New("active key ID must be 1 to 255 bytes")
	}

	if len(keys) == 0 {
		return nil, errors.New("key set must contain at least one key")
	}

	ciphers := make(map[string]cipher.AEAD, len(keys))
	for id, rawKey := range keys {
		if id == "" || len(id) > maxKeyIDBytes {
			return nil, fmt.Errorf("key ID %q must be 1 to 255 bytes", id)
		}

		if len(rawKey) != aes256KeyBytes {
			return nil, fmt.Errorf("key %q must be %d bytes for AES-256-GCM", id, aes256KeyBytes)
		}

		block, err := aes.NewCipher(rawKey)
		if err != nil {
			return nil, fmt.Errorf("create AES cipher for key %q: %w", id, err)
		}

		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, fmt.Errorf("create GCM for key %q: %w", id, err)
		}

		ciphers[id] = aead
	}

	activeAEAD, ok := ciphers[activeKeyID]
	if !ok {
		return nil, fmt.Errorf("active key ID %q not found in key set", activeKeyID)
	}

	return &KeySet{
		activeKeyID: activeKeyID,
		activeAEAD:  activeAEAD,
		keys:        ciphers,
	}, nil
}

// ActiveKeyID 返回当前用于新密文加密的活跃密钥标识。
func (k *KeySet) ActiveKeyID() string {
	return k.activeKeyID
}

// Encrypt 使用当前活跃密钥加密明文并返回自描述二进制信封；aad 可为空。
func (k *KeySet) Encrypt(plaintext, aad []byte) ([]byte, error) {
	nonceSize := k.activeAEAD.NonceSize()
	headerLen := envelopeMetaSize + len(k.activeKeyID)
	envelope := make([]byte, headerLen+nonceSize, headerLen+nonceSize+len(plaintext)+k.activeAEAD.Overhead())

	envelope[0] = envelopeVersion
	envelope[1] = byte(len(k.activeKeyID))
	copy(envelope[envelopeMetaSize:headerLen], k.activeKeyID)

	nonce := envelope[headerLen : headerLen+nonceSize]
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("generate GCM nonce: %w", err)
	}

	boundAAD := bindAAD(envelope[:headerLen], aad)

	return k.activeAEAD.Seal(envelope, nonce, plaintext, boundAAD), nil
}

// Decrypt 解析信封中的密钥版本，使用对应密钥验证 AAD 与密文并返回明文。
func (k *KeySet) Decrypt(envelope, aad []byte) ([]byte, error) {
	keyID, headerLen, err := parseHeader(envelope)
	if err != nil {
		return nil, err
	}

	aead, ok := k.keys[keyID]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnknownKeyID, keyID)
	}

	nonceSize := aead.NonceSize()
	if len(envelope) < headerLen+nonceSize+aead.Overhead() {
		return nil, ErrInvalidEnvelope
	}

	nonce := envelope[headerLen : headerLen+nonceSize]
	ciphertext := envelope[headerLen+nonceSize:]
	boundAAD := bindAAD(envelope[:headerLen], aad)

	plaintext, err := aead.Open(nil, nonce, ciphertext, boundAAD)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDecryptFailed, err)
	}

	return plaintext, nil
}

// KeyID 解析信封头部的密钥版本标识而不执行解密，供密钥轮换重加密任务使用。
func KeyID(envelope []byte) (string, error) {
	keyID, _, err := parseHeader(envelope)

	return keyID, err
}

func parseHeader(envelope []byte) (string, int, error) {
	if len(envelope) < envelopeMetaSize {
		return "", 0, ErrInvalidEnvelope
	}

	if envelope[0] != envelopeVersion {
		return "", 0, ErrInvalidEnvelope
	}

	keyIDLen := int(envelope[1])
	headerLen := envelopeMetaSize + keyIDLen
	if keyIDLen == 0 || len(envelope) < headerLen {
		return "", 0, ErrInvalidEnvelope
	}

	return string(envelope[envelopeMetaSize:headerLen]), headerLen, nil
}

func bindAAD(header, callerAAD []byte) []byte {
	bound := make([]byte, len(header)+len(callerAAD))
	copy(bound, header)
	copy(bound[len(header):], callerAAD)

	return bound
}
