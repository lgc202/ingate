package snapshot

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"buf.build/go/protovalidate"
	"github.com/cenkalti/backoff/v5"
	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	rpcstatus "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/lgc202/ingate/internal/pkg/crypto"
	"github.com/lgc202/ingate/internal/pkg/gateway"
	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
)

const (
	defaultMaxResponseBytes = 16 << 20
	sharedDataPlaneCluster  = "ingate-shared-data-plane"
)

// TLSConfig 配置数据面连接控制面 Delta ADS 的 mTLS 证书与服务端信任根。
type TLSConfig struct {
	CertificateFile string
	PrivateKeyFile  string
	CAFile          string
	ServerName      string
}

// ClientOptions 配置 Delta ADS 订阅客户端与可选加密磁盘缓存。
type ClientOptions struct {
	Address          string
	NodeID           string
	Cluster          string
	InstanceGroup    string
	TypeURL          string
	MaxResponseBytes int
	TLS              *TLSConfig
	CachePath        string
	CacheKeySet      *crypto.KeySet
	Logger           *slog.Logger
}

// Client 维护与控制面的 Delta ADS 双向订阅流，并无锁发布不可变运行态快照。
type Client struct {
	ads           discoveryv3.AggregatedDiscoveryServiceClient
	nodeID        string
	cluster       string
	instanceGroup string
	typeURL       string
	cachePath     string
	cacheKeySet   *crypto.KeySet
	logger        *slog.Logger
	started       atomic.Bool

	resources       map[string]*aidataplanev1.Resource
	versions        map[string]string
	snapshot        atomic.Pointer[Snapshot]
	appliedRevision atomic.Int64
	lastNACK        atomic.Value
}

// Dial 建立到控制面 xDS 的 gRPC 连接并构造快照订阅客户端。
// 返回底层连接供组合根统一关闭，不将 Close 暴露到快照客户端业务接口上。
func Dial(opts ClientOptions) (*Client, *grpc.ClientConn, error) {
	if opts.TypeURL == "" {
		opts.TypeURL = gateway.AIResourceType
	}

	if err := validateDiskCacheOptions(opts.TypeURL, opts.CachePath, opts.CacheKeySet); err != nil {
		return nil, nil, err
	}

	creds, err := discoveryCredentials(opts.TLS)
	if err != nil {
		return nil, nil, err
	}

	maxRecv := opts.MaxResponseBytes
	if maxRecv <= 0 {
		maxRecv = defaultMaxResponseBytes
	}

	conn, err := grpc.NewClient(
		"passthrough:///"+opts.Address,
		grpc.WithTransportCredentials(creds),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(maxRecv)),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("create xDS discovery connection: %w", err)
	}

	client := NewClient(discoveryv3.NewAggregatedDiscoveryServiceClient(conn), opts)

	return client, conn, nil
}

// NewClient 使用调用方提供的 ADS 客户端构造快照订阅器，并在配置了加密缓存时尝试冷启动恢复。
func NewClient(ads discoveryv3.AggregatedDiscoveryServiceClient, opts ClientOptions) *Client {
	typeURL := opts.TypeURL
	if typeURL == "" {
		typeURL = gateway.AIResourceType
	}

	cluster := opts.Cluster
	if cluster == "" {
		cluster = sharedDataPlaneCluster
	}

	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	c := &Client{
		ads:           ads,
		nodeID:        opts.NodeID,
		cluster:       cluster,
		instanceGroup: strings.TrimSpace(opts.InstanceGroup),
		typeURL:       typeURL,
		cachePath:     opts.CachePath,
		cacheKeySet:   opts.CacheKeySet,
		logger:        logger,
	}
	c.lastNACK.Store("")

	if opts.CachePath != "" {
		if loaded, rev, err := loadEncryptedCache(opts.CachePath, opts.CacheKeySet, opts.NodeID, typeURL); err == nil {
			if snap, buildErr := buildSnapshot(loaded); buildErr == nil {
				c.resources = loaded
				c.snapshot.Store(snap)
				c.appliedRevision.Store(rev)
				logger.Info("restored dataplane snapshot from encrypted disk cache", "type_url", typeURL, "revision", rev)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			logger.Warn("failed to load encrypted snapshot cache; waiting for control plane", "path", opts.CachePath, "error", err)
		}
	}

	return c
}

// Run 持续从控制面同步配置快照直至 ctx 取消，实现 serve.Runner。
func (c *Client) Run(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return nil
	}

	if !c.started.CompareAndSwap(false, true) {
		return errors.New("snapshot xDS client has already started")
	}

	retry := backoff.NewExponentialBackOff()
	retry.InitialInterval = time.Second
	retry.RandomizationFactor = 0.2
	retry.Multiplier = 2
	retry.MaxInterval = 30 * time.Second

	for ctx.Err() == nil {
		accepted, err := c.runStream(ctx)
		if ctx.Err() != nil {
			return nil
		}

		c.logger.WarnContext(ctx, "xDS snapshot subscription interrupted; retaining last-known-good snapshot",
			"type_url", c.typeURL, "error", err)
		if accepted {
			retry.Reset()
		}

		timer := time.NewTimer(retry.NextBackOff())
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}

	return nil
}

// Snapshot 无锁返回当前不可变运行态快照。
func (c *Client) Snapshot() (*Snapshot, bool) {
	s := c.snapshot.Load()
	return s, s != nil
}

// AppliedRevision 返回最近一次成功安装到内存的快照修订号。
func (c *Client) AppliedRevision() int64 {
	return c.appliedRevision.Load()
}

// LastNACKReason 返回最近一次拒绝非法推送的原因（空字符串表示当前为 ACK 状态）。
func (c *Client) LastNACKReason() string {
	v, _ := c.lastNACK.Load().(string)
	return v
}

func (c *Client) runStream(ctx context.Context) (bool, error) {
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	stream, err := c.ads.DeltaAggregatedResources(streamCtx)
	if err != nil {
		return false, fmt.Errorf("open xDS stream: %w", err)
	}

	node := &corev3.Node{Id: c.nodeID, Cluster: c.cluster}
	if c.instanceGroup != "" {
		node.Metadata = &structpb.Struct{
			Fields: map[string]*structpb.Value{
				"instance_group": structpb.NewStringValue(c.instanceGroup),
			},
		}
	}

	if err := stream.Send(&discoveryv3.DeltaDiscoveryRequest{
		Node:                    node,
		TypeUrl:                 c.typeURL,
		ResourceNamesSubscribe:  []string{"*"},
		InitialResourceVersions: maps.Clone(c.versions),
	}); err != nil {
		return false, fmt.Errorf("subscribe to %s: %w", c.typeURL, err)
	}

	accepted := false
	for {
		resp, err := stream.Recv()
		if err != nil {
			return accepted, fmt.Errorf("receive %s: %w", c.typeURL, err)
		}

		feedback := &discoveryv3.DeltaDiscoveryRequest{
			TypeUrl:       c.typeURL,
			ResponseNonce: resp.Nonce,
		}
		if err := c.apply(resp); err != nil {
			c.lastNACK.Store(err.Error())
			feedback.ErrorDetail = &rpcstatus.Status{Code: int32(codes.InvalidArgument), Message: err.Error()}
			if sendErr := stream.Send(feedback); sendErr != nil {
				return accepted, errors.Join(err, fmt.Errorf("send NACK: %w", sendErr))
			}

			return accepted, fmt.Errorf("apply snapshot batch: %w", err)
		}

		c.lastNACK.Store("")
		accepted = true
		if err := stream.Send(feedback); err != nil {
			return accepted, fmt.Errorf("send ACK: %w", err)
		}
	}
}

func (c *Client) apply(resp *discoveryv3.DeltaDiscoveryResponse) error {
	if resp.TypeUrl != c.typeURL {
		return errors.New("unexpected type URL")
	}

	if resp.Nonce == "" {
		return errors.New("missing response nonce")
	}

	resources := make(map[string]*aidataplanev1.Resource, len(c.resources)+len(resp.Resources))
	versions := make(map[string]string, len(c.versions)+len(resp.Resources))
	maps.Copy(resources, c.resources)
	maps.Copy(versions, c.versions)

	seen := make(map[string]bool, len(resp.Resources)+len(resp.RemovedResources))
	changed := false
	for _, item := range resp.Resources {
		msg, err := decodeResource(item, c.typeURL)
		if err != nil {
			return err
		}

		// Edge 快照永不允许接收上游明文凭据。
		if c.typeURL == gateway.EdgeResourceType && msg.GetAuthentication() != nil {
			return errors.New("edge snapshot forbids upstream authentication secrets")
		}

		if seen[msg.Name] {
			return fmt.Errorf("duplicate update for resource %q", msg.Name)
		}

		seen[msg.Name] = true
		versions[msg.Name] = item.Version
		if prev, ok := c.resources[msg.Name]; ok && proto.Equal(prev, msg) {
			continue
		}

		resources[msg.Name] = msg
		changed = true
	}

	for _, name := range resp.RemovedResources {
		if name == "" || seen[name] {
			return fmt.Errorf("invalid removal for resource %q", name)
		}

		seen[name] = true
		if _, existed := resources[name]; existed {
			delete(resources, name)
			delete(versions, name)
			changed = true
		}
	}

	rev, _ := strconv.ParseInt(resp.GetSystemVersionInfo(), 10, 64)
	if !changed && c.snapshot.Load() != nil {
		c.versions = versions
		if rev > 0 {
			c.appliedRevision.Store(rev)
		}

		return nil
	}

	snap, err := buildSnapshot(resources)
	if err != nil {
		return err
	}

	c.resources = resources
	c.versions = versions
	c.snapshot.Store(snap)
	if rev > 0 {
		c.appliedRevision.Store(rev)
	}

	if c.cachePath != "" {
		if err := saveEncryptedCache(c.cachePath, c.cacheKeySet, c.nodeID, c.typeURL, rev, resources); err != nil {
			c.logger.Warn("persist encrypted snapshot cache failed", "path", c.cachePath, "error", err)
		}
	}

	return nil
}

func decodeResource(item *discoveryv3.Resource, expectedTypeURL string) (*aidataplanev1.Resource, error) {
	name := item.GetName()
	if name == "" || item.GetVersion() == "" || item.GetResource() == nil {
		return nil, fmt.Errorf("missing metadata for resource %q", name)
	}

	gotTypeURL := item.Resource.GetTypeUrl()
	if gotTypeURL != expectedTypeURL && gotTypeURL != gateway.AIResourceType {
		return nil, fmt.Errorf("unexpected resource type URL %q for %q", gotTypeURL, name)
	}

	msg := new(aidataplanev1.Resource)
	if err := proto.Unmarshal(item.Resource.GetValue(), msg); err != nil {
		if strings.HasPrefix(name, "authentication/") {
			return nil, fmt.Errorf("invalid_authentication_payload: resource %q", name)
		}

		return nil, fmt.Errorf("decode resource %q: %w", name, err)
	}

	if msg.Name != name {
		return nil, fmt.Errorf("resource name mismatch for %q", name)
	}

	if auth := msg.GetAuthentication(); auth != nil {
		if err := protovalidate.Validate(auth); err != nil {
			return nil, fmt.Errorf("invalid_authentication_payload: resource %q", name)
		}
	}

	return msg, nil
}

func discoveryCredentials(cfg *TLSConfig) (credentials.TransportCredentials, error) {
	if cfg == nil || cfg.CertificateFile == "" {
		return insecure.NewCredentials(), nil
	}

	certFile, keyFile := cfg.CertificateFile, cfg.PrivateKeyFile
	if _, err := tls.LoadX509KeyPair(certFile, keyFile); err != nil {
		return nil, fmt.Errorf("load xDS client certificate: %w", err)
	}

	ca, err := os.ReadFile(cfg.CAFile)
	if err != nil {
		return nil, fmt.Errorf("read xDS CA file: %w", err)
	}

	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("xDS CA file contains no certificates")
	}

	return credentials.NewTLS(&tls.Config{
		MinVersion: tls.VersionTLS12,
		ServerName: cfg.ServerName,
		RootCAs:    roots,
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			cert, err := tls.LoadX509KeyPair(certFile, keyFile)
			if err != nil {
				return nil, fmt.Errorf("reload xDS client certificate: %w", err)
			}

			return &cert, nil
		},
	}), nil
}
