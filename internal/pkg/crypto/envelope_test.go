package crypto

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestNewKeySetRejectsInvalidConfig(t *testing.T) {
	validKey := bytes.Repeat([]byte{0x42}, 32)
	longID := strings.Repeat("k", 256)

	tests := []struct {
		name        string
		activeKeyID string
		keys        map[string][]byte
	}{
		{
			name:        "empty active key ID",
			activeKeyID: "",
			keys:        map[string][]byte{"k1": validKey},
		},
		{
			name:        "too long active key ID",
			activeKeyID: longID,
			keys:        map[string][]byte{longID: validKey},
		},
		{
			name:        "empty key map",
			activeKeyID: "k1",
			keys:        nil,
		},
		{
			name:        "missing active key in map",
			activeKeyID: "k2",
			keys:        map[string][]byte{"k1": validKey},
		},
		{
			name:        "short key bytes",
			activeKeyID: "k1",
			keys:        map[string][]byte{"k1": bytes.Repeat([]byte{0x01}, 16)},
		},
		{
			name:        "empty key ID in map",
			activeKeyID: "k1",
			keys:        map[string][]byte{"k1": validKey, "": validKey},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := NewKeySet(tt.activeKeyID, tt.keys); err == nil {
				t.Fatal("NewKeySet() error = nil, want validation error")
			}
		})
	}
}

func TestKeySetEncryptDecryptAndRotation(t *testing.T) {
	key1 := bytes.Repeat([]byte{0x11}, 32)
	key2 := bytes.Repeat([]byte{0x22}, 32)
	aad := []byte("node=dp-1;rev=42")
	plaintext := []byte("sk-live-upstream-secret-token")

	ks1, err := NewKeySet("k1", map[string][]byte{"k1": key1})
	if err != nil {
		t.Fatalf("NewKeySet(k1) error = %v", err)
	}

	if ks1.ActiveKeyID() != "k1" {
		t.Errorf("ActiveKeyID() = %q, want k1", ks1.ActiveKeyID())
	}

	envelope1, err := ks1.Encrypt(plaintext, aad)
	if err != nil {
		t.Fatalf("Encrypt() error = %v", err)
	}

	gotID, err := KeyID(envelope1)
	if err != nil || gotID != "k1" {
		t.Fatalf("KeyID() = (%q, %v), want (k1, nil)", gotID, err)
	}

	// 双密钥滚动轮换：活跃密钥切到 k2 后，仍能解密 k1 密文，且新密文使用 k2。
	ksDual, err := NewKeySet("k2", map[string][]byte{"k1": key1, "k2": key2})
	if err != nil {
		t.Fatalf("NewKeySet(dual) error = %v", err)
	}

	gotPlain, err := ksDual.Decrypt(envelope1, aad)
	if err != nil {
		t.Fatalf("Decrypt(k1 envelope under dual KeySet) error = %v", err)
	}

	if !bytes.Equal(gotPlain, plaintext) {
		t.Errorf("Decrypt() plaintext = %q, want %q", gotPlain, plaintext)
	}

	envelope2, err := ksDual.Encrypt(plaintext, aad)
	if err != nil {
		t.Fatalf("Encrypt(k2) error = %v", err)
	}

	if bytes.Equal(envelope1, envelope2) {
		t.Error("Encrypt() under rotated key produced identical envelope")
	}

	gotID2, err := KeyID(envelope2)
	if err != nil || gotID2 != "k2" {
		t.Fatalf("KeyID(envelope2) = (%q, %v), want (k2, nil)", gotID2, err)
	}

	// 退役 k1 后，k1 密文返回 ErrUnknownKeyID，k2 密文正常解密。
	ks2Only, err := NewKeySet("k2", map[string][]byte{"k2": key2})
	if err != nil {
		t.Fatalf("NewKeySet(k2) error = %v", err)
	}

	if _, err := ks2Only.Decrypt(envelope1, aad); !errors.Is(err, ErrUnknownKeyID) {
		t.Errorf("Decrypt(retired k1) error = %v, want ErrUnknownKeyID", err)
	}

	gotPlain2, err := ks2Only.Decrypt(envelope2, aad)
	if err != nil || !bytes.Equal(gotPlain2, plaintext) {
		t.Errorf("Decrypt(k2) = (%q, %v), want (%q, nil)", gotPlain2, err, plaintext)
	}
}

func TestKeySetDecryptRejectsTamperingAndInvalidEnvelopes(t *testing.T) {
	key1 := bytes.Repeat([]byte{0x11}, 32)
	key2 := bytes.Repeat([]byte{0x22}, 32)
	aad := []byte("scope=ai-snapshot")

	ks, err := NewKeySet("k1", map[string][]byte{"k1": key1, "k2": key2})
	if err != nil {
		t.Fatalf("NewKeySet() error = %v", err)
	}

	envelope, err := ks.Encrypt([]byte("top-secret"), aad)
	if err != nil {
		t.Fatalf("Encrypt() error = %v", err)
	}

	t.Run("mismatched AAD", func(t *testing.T) {
		if _, err := ks.Decrypt(envelope, []byte("scope=other")); !errors.Is(err, ErrDecryptFailed) {
			t.Errorf("Decrypt(wrong AAD) error = %v, want ErrDecryptFailed", err)
		}
	})

	t.Run("tampered key_id header", func(t *testing.T) {
		tampered := bytes.Clone(envelope)
		tampered[3] = '2' // "k1" -> "k2"
		if _, err := ks.Decrypt(tampered, aad); !errors.Is(err, ErrDecryptFailed) {
			t.Errorf("Decrypt(tampered key_id) error = %v, want ErrDecryptFailed", err)
		}
	})

	t.Run("tampered ciphertext byte", func(t *testing.T) {
		tampered := bytes.Clone(envelope)
		tampered[len(tampered)-1] ^= 0xff
		if _, err := ks.Decrypt(tampered, aad); !errors.Is(err, ErrDecryptFailed) {
			t.Errorf("Decrypt(tampered ciphertext) error = %v, want ErrDecryptFailed", err)
		}
	})

	t.Run("invalid envelope formats", func(t *testing.T) {
		cases := [][]byte{
			nil,
			{1},
			{2, 2, 'k', '1'},            // unsupported version
			{1, 0},                      // zero key ID length
			{1, 5, 'k', '1'},            // truncated key ID
			envelope[:len(envelope)-20], // truncated ciphertext
		}
		for i, raw := range cases {
			if _, err := ks.Decrypt(raw, aad); !errors.Is(err, ErrInvalidEnvelope) {
				t.Errorf("case %d Decrypt() error = %v, want ErrInvalidEnvelope", i, err)
			}
		}
	})
}
