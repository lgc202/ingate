package configstore

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/crypto"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

func TestCredentialEncryptDecryptWithTypeBoundAAD(t *testing.T) {
	t.Parallel()

	key := bytes.Repeat([]byte{0x42}, 32)
	ks, err := crypto.NewKeySet("v1", map[string][]byte{"v1": key})
	if err != nil {
		t.Fatalf("NewKeySet() error = %v", err)
	}

	s := New(nil, Options{KeySet: ks})
	plain := &resource.CredentialPayload{APIKey: "sk-live-secret"}

	sealed, err := s.encryptCredentialPayload("default", "prod", "openai-key", resource.CredentialTypeAPIKey, plain)
	if err != nil {
		t.Fatalf("encryptCredentialPayload() error = %v", err)
	}

	if bytes.Contains(sealed, []byte("sk-live-secret")) {
		t.Fatal("encrypted credential contains plaintext value")
	}

	got, err := s.decryptCredentialPayload("default", "prod", "openai-key", resource.CredentialTypeAPIKey, sealed)
	if err != nil {
		t.Fatalf("decryptCredentialPayload() error = %v", err)
	}

	if got.APIKey != plain.APIKey {
		t.Fatalf("decryptCredentialPayload() apiKey = %q, want %q", got.APIKey, plain.APIKey)
	}

	// 验证跨命名空间与跨类型 AAD 绑定，替换 namespace 或 credentialType 必须解密失败。
	if _, err := s.decryptCredentialPayload("default", "other", "openai-key", resource.CredentialTypeAPIKey, sealed); err == nil {
		t.Fatal("decryptCredentialPayload() with mismatched namespace succeeded, want error")
	}

	if _, err := s.decryptCredentialPayload("default", "prod", "openai-key", resource.CredentialTypeTLS, sealed); err == nil {
		t.Fatal("decryptCredentialPayload() with mismatched credential type succeeded, want error")
	}
}

func TestStripSnapshotCredentialPayloadsPreventsReleaseLeak(t *testing.T) {
	t.Parallel()

	snap := resource.Snapshot{
		Cluster:  "default",
		Revision: 7,
		Credentials: []resource.Credential{
			{
				Meta:        resource.ResourceMeta{Namespace: "default", Name: "openai-key", Version: 3},
				DisplayName: "OpenAI",
				Type:        resource.CredentialTypeAPIKey,
				KeyPrefix:   "sk-proj",
				Payload:     &resource.CredentialPayload{APIKey: "sk-proj-super-secret-value"},
			},
		},
	}

	sanitized := stripSnapshotCredentialPayloads(snap)
	if sanitized.Credentials[0].Payload != nil {
		t.Fatal("sanitized credential still retains Payload pointer")
	}

	if snap.Credentials[0].Payload == nil {
		t.Fatal("stripSnapshotCredentialPayloads mutated original snapshot slice")
	}

	raw, err := json.Marshal(sanitized)
	if err != nil {
		t.Fatalf("json.Marshal(sanitized) error = %v", err)
	}

	if strings.Contains(string(raw), "super-secret-value") {
		t.Fatalf("serialized release snapshot leaked plaintext credential: %s", raw)
	}
}

func TestMapPGError(t *testing.T) {
	t.Parallel()

	uniqueErr := &pgconn.PgError{Code: pgUniqueViolation, Message: "duplicate key"}
	mapped := mapPGError(uniqueErr, "create gateway")
	if !errors.Is(mapped, ErrAlreadyExists) {
		t.Fatalf("mapPGError(23505) = %v, want ErrAlreadyExists", mapped)
	}

	otherErr := errors.New("connection reset")
	mappedOther := mapPGError(otherErr, "create gateway")
	if errors.Is(mappedOther, ErrAlreadyExists) {
		t.Fatalf("mapPGError(other) unexpectedly matched ErrAlreadyExists")
	}
}

func TestNormalizeListParams(t *testing.T) {
	t.Parallel()

	cluster, q, page, pageSize := normalizeListParams(ListParams{
		Cluster:  "",
		Query:    "  gw-1 ",
		Page:     0,
		PageSize: 500,
	})
	if cluster != gateway.DefaultCluster || q != "gw-1" || page != 1 || pageSize != 20 {
		t.Fatalf("normalizeListParams() = (%q, %q, %d, %d), want (%q, %q, 1, 20)", cluster, q, page, pageSize, gateway.DefaultCluster, "gw-1")
	}
}

func TestEmbeddedMigrationsPresent(t *testing.T) {
	t.Parallel()

	entries, err := fs.ReadDir(embeddedMigrations, "migrations")
	if err != nil {
		t.Fatalf("ReadDir(migrations) error = %v", err)
	}

	if len(entries) == 0 {
		t.Fatal("expected at least one embedded configstore migration")
	}
}
