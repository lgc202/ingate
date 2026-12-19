package snapshot

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"google.golang.org/protobuf/proto"

	"github.com/lgc202/ingate/internal/pkg/crypto"
	"github.com/lgc202/ingate/internal/pkg/gateway"
	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
)

type persistedSnapshot struct {
	Revision  int64             `json:"revision"`
	Resources map[string][]byte `json:"resources"`
}

func validateDiskCacheOptions(typeURL, cachePath string, keySet *crypto.KeySet) error {
	if cachePath == "" {
		return nil
	}

	if typeURL == gateway.AIResourceType && keySet == nil {
		return errors.New("AISnapshot disk cache requires KEK keySet; plaintext persistence of upstream keys is forbidden")
	}

	return nil
}

func saveEncryptedCache(
	cachePath string,
	keySet *crypto.KeySet,
	nodeID, typeURL string,
	revision int64,
	resources map[string]*aidataplanev1.Resource,
) error {
	if err := validateDiskCacheOptions(typeURL, cachePath, keySet); err != nil {
		return err
	}

	payload := persistedSnapshot{
		Revision:  revision,
		Resources: make(map[string][]byte, len(resources)),
	}
	for name, msg := range resources {
		encoded, err := proto.Marshal(msg)
		if err != nil {
			return fmt.Errorf("marshal snapshot resource %q: %w", name, err)
		}

		payload.Resources[name] = encoded
	}

	plain, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal snapshot cache payload: %w", err)
	}

	out := plain
	if keySet != nil {
		sealed, err := keySet.Encrypt(plain, cacheAAD(nodeID, typeURL))
		if err != nil {
			return fmt.Errorf("encrypt snapshot cache: %w", err)
		}

		out = sealed
	}

	dir := filepath.Dir(cachePath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create snapshot cache directory: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".snapshot-*.tmp")
	if err != nil {
		return fmt.Errorf("create snapshot cache temp file: %w", err)
	}

	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod snapshot cache temp file: %w", err)
	}

	if _, err := tmp.Write(out); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write snapshot cache temp file: %w", err)
	}

	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("fsync snapshot cache temp file: %w", err)
	}

	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close snapshot cache temp file: %w", err)
	}

	if err := os.Rename(tmpName, cachePath); err != nil {
		return fmt.Errorf("rename snapshot cache into place: %w", err)
	}

	cleanup = false

	return nil
}

func loadEncryptedCache(
	cachePath string,
	keySet *crypto.KeySet,
	nodeID, typeURL string,
) (map[string]*aidataplanev1.Resource, int64, error) {
	raw, err := os.ReadFile(cachePath)
	if err != nil {
		return nil, 0, err
	}

	plain := raw
	if keySet != nil {
		decrypted, err := keySet.Decrypt(raw, cacheAAD(nodeID, typeURL))
		if err != nil {
			return nil, 0, fmt.Errorf("decrypt snapshot cache: %w", err)
		}

		plain = decrypted
	} else if typeURL == gateway.AIResourceType {
		return nil, 0, errors.New("refusing to load unencrypted AISnapshot cache without KEK")
	}

	var payload persistedSnapshot
	if err := json.Unmarshal(plain, &payload); err != nil {
		return nil, 0, fmt.Errorf("decode snapshot cache payload: %w", err)
	}

	resources := make(map[string]*aidataplanev1.Resource, len(payload.Resources))
	for name, rawMsg := range payload.Resources {
		msg := new(aidataplanev1.Resource)
		if err := proto.Unmarshal(rawMsg, msg); err != nil {
			return nil, 0, fmt.Errorf("decode cached resource %q: %w", name, err)
		}

		resources[name] = msg
	}

	return resources, payload.Revision, nil
}

func cacheAAD(nodeID, typeURL string) []byte {
	return []byte("snapshot:" + nodeID + ":" + typeURL)
}
