// Package xds 是 AI Proxy 的配置热更新客户端。
// 它通过 Envoy Delta ADS（gRPC 双向流）向 Controller 订阅 AI 路由、模型后端、MCP 路由和鉴权配置，
// 整批校验通过后编译成只读 Snapshot 并通过原子指针发布，供 model/mcp 请求链路无锁读取。
// 断线或收到非法推送时会保留最近一次有效快照继续服务，直到进程退出时撤回快照。
package xds

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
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

	"github.com/lgc202/ingate/internal/aiproxy/conf"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
)

// Client 维护与 Controller 的 Delta ADS 订阅连接，并在内存中保存最新的只读配置快照。
// 单个实例只能调用一次 Run，且不能复制。
type Client struct {
	conn    *grpc.ClientConn
	ads     discoveryv3.AggregatedDiscoveryServiceClient
	nodeID  string
	logger  *slog.Logger
	started atomic.Bool

	// resources 与 versions 记录本地已生效的资源及其 xDS 版本，仅由 Run 协程串行读写；
	// snapshot 是编译后的只读运行态快照，通过原子指针无锁发布给请求链路。
	resources map[string]*aidataplanev1.Resource
	versions  map[string]string
	snapshot  atomic.Pointer[Snapshot]
}

// Dial 建立到 Controller xDS 服务的 gRPC 连接并创建 Client；调用方应在 Run 退出后调用 Close。
func Dial(cfg *conf.Discovery, logger *slog.Logger) (*Client, error) {
	creds, err := discoveryCredentials(cfg.GetTls())
	if err != nil {
		return nil, err
	}

	conn, err := grpc.NewClient(
		"passthrough:///"+cfg.GetAddress(),
		grpc.WithTransportCredentials(creds),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(int(cfg.GetMaxResponseBytes()))),
	)
	if err != nil {
		return nil, fmt.Errorf("create AI discovery connection: %w", err)
	}

	return &Client{
		conn:   conn,
		ads:    discoveryv3.NewAggregatedDiscoveryServiceClient(conn),
		nodeID: cfg.GetNodeId(),
		logger: logger,
	}, nil
}

// NewClient 使用调用方构造的 ADS 客户端创建 Client，不管理底层连接。
func NewClient(ads discoveryv3.AggregatedDiscoveryServiceClient, nodeID string, logger *slog.Logger) *Client {
	return &Client{ads: ads, nodeID: nodeID, logger: logger}
}

// Close 关闭由 Dial 建立的底层 gRPC 连接。
func (c *Client) Close() error {
	if c.conn == nil {
		return nil
	}

	return c.conn.Close()
}

// Run 持续从 Controller 同步配置直至 ctx 取消。
// 断流或收到非法配置时保留最近一次有效快照，按指数退避（1s 起，最长 30s）自动重连；
// ctx 取消后清空当前快照指针，不影响在途请求已拿到的旧快照引用。
func (c *Client) Run(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("run AI xDS client: %w", err)
	}

	if !c.started.CompareAndSwap(false, true) {
		return errors.New("AI xDS client has already run")
	}

	defer func() {
		c.resources = nil
		c.versions = nil
		c.snapshot.Store(nil)
	}()

	retry := backoff.NewExponentialBackOff()
	retry.InitialInterval = time.Second
	retry.RandomizationFactor = 0.2
	retry.Multiplier = 2
	retry.MaxInterval = 30 * time.Second

	for ctx.Err() == nil {
		accepted, err := c.runStream(ctx)
		if ctx.Err() != nil {
			break
		}

		c.logger.WarnContext(ctx, "AI configuration subscription interrupted; retaining last valid snapshot", "err", err)
		if accepted {
			retry.Reset()
		}

		timer := time.NewTimer(retry.NextBackOff())
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}

	return fmt.Errorf("run AI xDS client: %w", ctx.Err())
}

// Snapshot 无锁返回当前只读配置快照供请求路由与鉴权使用；首次同步完成前或停止后返回 false。
func (c *Client) Snapshot() (*Snapshot, bool) {
	s := c.snapshot.Load()
	return s, s != nil
}

// runStream 执行一次 Delta ADS 双向流会话：发订阅 -> 收增量 -> 校验应用 -> 回 ACK/NACK。
// 返回的 accepted 表示本次流是否至少成功应用过一批配置，供外层决定是否重置重连退避。
func (c *Client) runStream(ctx context.Context) (bool, error) {
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	stream, err := c.ads.DeltaAggregatedResources(streamCtx)
	if err != nil {
		return false, fmt.Errorf("open AI configuration stream: %w", err)
	}

	// 发送订阅请求：通配 "*" 表示订阅全部 AI 配置；重连时带上已生效版本，让服务端只推送差异。
	if err := stream.Send(&discoveryv3.DeltaDiscoveryRequest{
		Node:                    &corev3.Node{Id: c.nodeID, Cluster: aidataplane.SharedDataPlaneCluster},
		TypeUrl:                 aidataplane.ResourceType,
		ResourceNamesSubscribe:  []string{"*"},
		InitialResourceVersions: maps.Clone(c.versions),
	}); err != nil {
		return false, fmt.Errorf("subscribe to AI configuration: %w", err)
	}

	accepted := false
	for {
		resp, err := stream.Recv()
		if err != nil {
			return accepted, fmt.Errorf("receive AI configuration: %w", err)
		}

		// xDS 协议要求客户端用服务端下发的同一个 Nonce 回复 ACK 或 NACK。
		feedback := &discoveryv3.DeltaDiscoveryRequest{
			TypeUrl:       aidataplane.ResourceType,
			ResponseNonce: resp.Nonce,
		}
		if err := c.apply(resp); err != nil {
			// 整批校验失败：上报 NACK 并结束本次流，由外层重连重新对账，避免错误版本参与后续增量。
			feedback.ErrorDetail = &rpcstatus.Status{Code: int32(codes.InvalidArgument), Message: err.Error()}
			if sendErr := stream.Send(feedback); sendErr != nil {
				return accepted, errors.Join(err, fmt.Errorf("send AI configuration NACK: %w", sendErr))
			}

			return accepted, fmt.Errorf("apply AI configuration batch: %w", err)
		}

		accepted = true
		if err := stream.Send(feedback); err != nil {
			// 新快照已在本地原子生效；即使 ACK 没发出，下次重连也会通过 InitialResourceVersions 对账。
			return accepted, fmt.Errorf("acknowledge AI configuration: %w", err)
		}
	}
}

// apply 在副本上整批合入本轮新增/更新与删除，全部合法后再编译并原子切换 Snapshot。
// 任意一条资源非法都会直接报错，线上继续沿用上一版快照与版本表。
func (c *Client) apply(resp *discoveryv3.DeltaDiscoveryResponse) error {
	if resp.TypeUrl != aidataplane.ResourceType {
		return errors.New("unexpected type URL")
	}

	if resp.Nonce == "" {
		return errors.New("missing response nonce")
	}

	// 在当前资源与版本表的副本上演算本批变更，保证失败时零副作用。
	resources := make(map[string]*aidataplanev1.Resource, len(c.resources)+len(resp.Resources))
	versions := make(map[string]string, len(c.versions)+len(resp.Resources))
	maps.Copy(resources, c.resources)
	maps.Copy(versions, c.versions)

	seen := make(map[string]bool, len(resp.Resources)+len(resp.RemovedResources))
	changed := false
	for _, item := range resp.Resources {
		msg, err := decodeResource(item)
		if err != nil {
			return err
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

	// 资源内容未变化且已有快照（例如重连后的空差异或仅版本号变更），无需重建快照。
	if !changed && c.snapshot.Load() != nil {
		c.versions = versions
		return nil
	}

	// 整批构建新快照并一次性原子替换，请求侧下次调用 Snapshot 即看到完整的新配置。
	snapshot, err := buildSnapshot(resources)
	if err != nil {
		return err
	}

	c.resources = resources
	c.versions = versions
	c.snapshot.Store(snapshot)

	return nil
}

// decodeResource 解包单条 xDS 资源并校验元数据、名称一致性及鉴权配置合法性。
func decodeResource(item *discoveryv3.Resource) (*aidataplanev1.Resource, error) {
	name := item.GetName()
	if name == "" || item.GetVersion() == "" || item.GetResource() == nil {
		return nil, fmt.Errorf("missing metadata for resource %q", name)
	}

	msg := new(aidataplanev1.Resource)
	if err := item.Resource.UnmarshalTo(msg); err != nil {
		if msg.GetAuthentication() != nil || strings.HasPrefix(name, "authentication/") {
			return nil, fmt.Errorf("invalid_authentication_payload: resource %q", name)
		}

		return nil, fmt.Errorf("decode resource %q: %w", name, err)
	}

	if msg.Name != name {
		return nil, fmt.Errorf("resource name mismatch for %q", name)
	}

	if auth := msg.GetAuthentication(); auth != nil {
		if err := protovalidate.Validate(auth); err != nil {
			// 校验错误可能包含 API Key 原文，不保留原因链。
			return nil, fmt.Errorf("invalid_authentication_payload: resource %q", name)
		}
	}

	return msg, nil
}

// discoveryCredentials 在启动时校验 TLS 文件，并在每次握手时重新读取客户端证书以支持热轮换。
func discoveryCredentials(cfg *conf.DiscoveryTLS) (credentials.TransportCredentials, error) {
	if cfg == nil {
		return insecure.NewCredentials(), nil
	}

	certFile, keyFile := cfg.GetCertificateFile(), cfg.GetPrivateKeyFile()
	if _, err := tls.LoadX509KeyPair(certFile, keyFile); err != nil {
		return nil, fmt.Errorf("load AI discovery client certificate: %w", err)
	}

	ca, err := os.ReadFile(cfg.GetCaFile())
	if err != nil {
		return nil, fmt.Errorf("read AI discovery CA file: %w", err)
	}

	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("AI discovery CA file contains no certificates")
	}

	return credentials.NewTLS(&tls.Config{
		MinVersion: tls.VersionTLS12,
		ServerName: cfg.GetServerName(),
		RootCAs:    roots,
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			cert, err := tls.LoadX509KeyPair(certFile, keyFile)
			if err != nil {
				return nil, fmt.Errorf("reload AI discovery client certificate: %w", err)
			}

			return &cert, nil
		},
	}), nil
}
