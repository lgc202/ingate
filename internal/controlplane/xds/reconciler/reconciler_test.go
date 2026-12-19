package reconciler

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/controlplane/xds/compiler"
	notifiermem "github.com/lgc202/ingate/internal/pkg/notifier/memory"
)

type stubSource struct {
	mu       sync.Mutex
	revision int64
	tag      string
	loadErr  error
}

type stubPublisher struct {
	mu        sync.Mutex
	published []int64
	failNext  bool
	notifyCh  chan int64
}

type stubReleases struct {
	saved atomic.Int32
}

type stubStatuses struct {
	recorded atomic.Int32
}

func (s *stubSource) LoadIfChanged(_ context.Context, cluster string, lastTag string) (resource.Snapshot, string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.loadErr != nil {
		return resource.Snapshot{}, "", false, s.loadErr
	}

	if lastTag == s.tag {
		return resource.Snapshot{}, s.tag, false, nil
	}

	return resource.Snapshot{Cluster: cluster, Revision: s.revision}, s.tag, true, nil
}

func (c *stubPublisher) Publish(_ context.Context, snapshot resource.Snapshot) (compiler.CompileReport, error) {
	c.mu.Lock()
	shouldFail := c.failNext
	if shouldFail {
		c.failNext = false
	} else {
		c.published = append(c.published, snapshot.Revision)
	}

	c.mu.Unlock()

	report := compiler.CompileReport{
		Revision: snapshot.Revision,
		ResourceStatuses: []compiler.ResourceStatus{
			{
				Cluster:      snapshot.Cluster,
				ResourceKind: resource.KindGateway,
				Namespace:    "default",
				Name:         "gw",
				Status:       compiler.ObservedStatus{State: compiler.ResourceStateActive, ObservedVersion: 1},
			},
		},
	}

	if shouldFail {
		return report, errors.New("compile failed")
	}

	select {
	case c.notifyCh <- snapshot.Revision:
	default:
	}

	return report, nil
}

func (r *stubReleases) SaveReleaseSnapshot(_ context.Context, _ string, _ int64, _ resource.Snapshot) error {
	r.saved.Add(1)
	return nil
}

func (s *stubStatuses) UpsertResourceStatus(_ context.Context, _ compiler.ResourceStatus) error {
	s.recorded.Add(1)
	return nil
}

func TestReconcilerCoalescesNotificationsAndRetriesAfterError(t *testing.T) {
	t.Parallel()

	src := &stubSource{revision: 1, tag: "v1"}
	pub := &stubPublisher{notifyCh: make(chan int64, 4)}
	rel := &stubReleases{}
	st := &stubStatuses{}
	bus := notifiermem.New()

	rec, err := New(Options{
		Cluster:          "default",
		Source:           src,
		Notifier:         bus,
		Publisher:        pub,
		Releases:         rel,
		Statuses:         st,
		FallbackInterval: 50 * time.Millisecond,
		DebounceWindow:   30 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- rec.Run(ctx)
	}()

	// 启动后立即完成首次发布。
	select {
	case rev := <-pub.notifyCh:
		if rev != 1 {
			t.Fatalf("initial revision = %d, want 1", rev)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for initial reconcile")
	}

	// 连续快速修改并多次唤醒，防抖应合并为一次发布，且首次编译失败后保底巡检应重试成功。
	src.mu.Lock()
	src.revision = 2
	src.tag = "v2"
	src.mu.Unlock()

	pub.mu.Lock()
	pub.failNext = true
	pub.mu.Unlock()

	for range 5 {
		if err := bus.Notify(ctx); err != nil {
			t.Fatalf("Notify() error = %v", err)
		}
	}

	select {
	case rev := <-pub.notifyCh:
		if rev != 2 {
			t.Fatalf("retried revision = %d, want 2", rev)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for retried reconcile")
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if rel.saved.Load() < 2 {
		t.Fatalf("saved releases = %d, want >= 2", rel.saved.Load())
	}

	if st.recorded.Load() < 2 {
		t.Fatalf("recorded statuses = %d, want >= 2", st.recorded.Load())
	}
}

func TestYAMLSourceResolvesExternalRefsDetectsRotationAndRejectsPlaintext(t *testing.T) {
	t.Setenv("INGATE_TEST_API_KEY", "sk-from-env")

	dir := t.TempDir()
	secretFile := filepath.Join(dir, "upstream.key")
	if err := os.WriteFile(secretFile, []byte("sk-from-file\n"), 0o600); err != nil {
		t.Fatalf("write secret file: %v", err)
	}

	validPath := filepath.Join(dir, "ingate.yaml")
	validYAML := `
namespaces:
  - name: default
credentials:
  - meta:
      namespace: default
      name: openai-key
    type: api_key
    apiKeyRef: env://INGATE_TEST_API_KEY
  - meta:
      namespace: default
      name: backup-key
    type: api_key
    apiKeyRef: file://` + secretFile + `
gateways:
  - meta:
      namespace: default
      name: edge
    listeners:
      - name: http
        port: 8080
        protocol: http
`
	if err := os.WriteFile(validPath, []byte(validYAML), 0o600); err != nil {
		t.Fatalf("write valid YAML: %v", err)
	}

	src, err := NewYAMLSource(validPath)
	if err != nil {
		t.Fatalf("NewYAMLSource() error = %v", err)
	}

	snap, tag1, changed, err := src.LoadIfChanged(context.Background(), "", "")
	if err != nil {
		t.Fatalf("LoadIfChanged() error = %v", err)
	}

	if !changed || snap.Revision != 1 {
		t.Fatalf("LoadIfChanged() changed=%v revision=%d, want true and 1", changed, snap.Revision)
	}

	if got := snap.Credentials[0].Payload.APIKey; got != "sk-from-env" {
		t.Fatalf("resolved env credential = %q, want %q", got, "sk-from-env")
	}

	if got := snap.Credentials[1].Payload.APIKey; got != "sk-from-file" {
		t.Fatalf("resolved file credential (newline trimmed) = %q, want %q", got, "sk-from-file")
	}

	// 文件未变化时应跳过重新发布。
	_, tag2, changed, err := src.LoadIfChanged(context.Background(), "", tag1)
	if err != nil {
		t.Fatalf("second LoadIfChanged() error = %v", err)
	}

	if changed || tag2 != tag1 {
		t.Fatalf("expected unchanged snapshot, got changed=%v tag=%q", changed, tag2)
	}

	// 仅轮换外部密钥文件也必须触发摘要变化。
	if err := os.WriteFile(secretFile, []byte("sk-rotated-key\n"), 0o600); err != nil {
		t.Fatalf("rotate secret file: %v", err)
	}

	snap3, tag3, changed3, err := src.LoadIfChanged(context.Background(), "", tag1)
	if err != nil {
		t.Fatalf("rotated LoadIfChanged() error = %v", err)
	}

	if !changed3 || tag3 == tag1 || snap3.Credentials[1].Payload.APIKey != "sk-rotated-key" {
		t.Fatalf("expected rotated key detection, got changed=%v key=%q", changed3, snap3.Credentials[1].Payload.APIKey)
	}

	// 明文凭据必须被拒绝。
	plaintextPath := filepath.Join(dir, "plaintext.yaml")
	plaintextYAML := `
credentials:
  - meta:
      namespace: default
      name: bad-cred
    type: api_key
    apiKeyRef: sk-raw-plaintext
`
	if err := os.WriteFile(plaintextPath, []byte(plaintextYAML), 0o600); err != nil {
		t.Fatalf("write plaintext YAML: %v", err)
	}

	badSrc, err := NewYAMLSource(plaintextPath)
	if err != nil {
		t.Fatalf("NewYAMLSource(bad) error = %v", err)
	}

	if _, _, _, err := badSrc.LoadIfChanged(context.Background(), "", ""); err == nil {
		t.Fatal("LoadIfChanged(plaintext credential) succeeded, want error")
	}
}
