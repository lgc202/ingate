package aiconfig

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

var (
	// ErrModelRouteNotFound 表示指定 Listener 内没有命中的模型路由。
	ErrModelRouteNotFound = errors.New("model route not found")
	// ErrModelBackendUnavailable 表示首个命中路由的后端不可用，禁止跳到下一候选。
	ErrModelBackendUnavailable = errors.New("model backend unavailable")
	// ErrConsumerUnauthorized 表示下游调用方密钥缺失、格式非法、不存在、已停用或已过期。
	ErrConsumerUnauthorized = errors.New("consumer key unauthorized")
	// ErrConsumerForbidden 表示下游调用方密钥有效，但无权访问命中的路由或模型。
	ErrConsumerForbidden = errors.New("consumer key forbidden")
	// ErrMCPRouteNotFound 表示指定入口没有路径完全相等的 MCP 路由。
	ErrMCPRouteNotFound = errors.New("MCP route not found")
)

// Config 是已接受资源生成的不可变查询视图，可由多个在途请求共同持有。
// 更新只替换实例，不修改已发布的入口 map 或 entryConfig；查询结果不携带可变引用。
// Loader 保护指针交接，解锁后的安全性依赖此只读约束，不是继续持有 Loader 的锁。
type Config struct {
	entries             map[hostKey]*entryConfig
	consumerKeys        *consumerKeyTable
	modelAuthorizations *modelAuthorizationTable
}

// ModelBackend 是一次模型匹配的完整协议与网络绑定，不包含可变引用或网络端点。
// Schema 与 ModelNameOverride 用于出站协议处理，网络连接仍由 Envoy 管理。
type ModelBackend struct {
	RouteName string
	// ConsumerName 只在授权成功时填写，匿名路由保持为空。
	ConsumerName string
	// Name 是规则级协议后端的编译标识，不是 AIBackend 资源名称。
	Name   string
	Schema aidataplane.APISchema
	// ModelNameOverride 非空时是出站请求应使用的模型名；为空时保留请求原模型名。
	// 这里只交付覆盖值，实际请求体改写由模型请求处理方完成。
	ModelNameOverride  string
	NetworkBackendName string
	// TargetName 同时绑定协议参数和网络快照，只能交给专用 Envoy 出口。
	TargetName string
	// 上游认证随请求捕获的视图固定，凭据不能进入查询或日志。
	authHeader string
	authPrefix string
	apiKey     string
}

// Model 是当前入口可列出的模型。ID 是对外模型名，CreatedAt 是路由创建时间的 Unix 秒数。
type Model struct {
	ID        string
	CreatedAt int64
}

// MCPRouteView 保存命中路由、调用方授权和有序的目标副本。
type MCPRouteView struct {
	RouteName    string
	ConsumerName string
	Targets      []MCPTarget
	grant        *aidataplanev1.MCPRouteGrant
	byPrefix     map[string]int
}

// MCPTarget 保存一个上游的工具范围、固定路径和出口。
type MCPTarget struct {
	ToolPrefix         string
	Unavailable        bool
	NetworkBackendName string
	BackendPath        string
	TargetName         string
	allowedTools       []string
	authHeader         string
	authPrefix         string
	apiKey             string
}

type hostKey struct {
	port int32
	name string
}

// ResolveModel 根据入口和请求模型名，查出应使用的上游协议、模型名覆盖值与网络后端标识。
//
// 调用方须先确定可信的入口：port 对应 Entry.port，hostName 对应 Entry.host_name
// 的完整编译标识，不是公网域名或客户端 Host Header。
// modelName 是调用方从请求体顶层 model 字段提取的原始模型名，尚未应用模型名覆盖；
// 不能用客户端自报的 x-ai-eg-model Header 代替它。
//
// 本方法按精确模型优先、来源创建时间、Namespace、名称、规则与匹配位置寻找首个候选，
// catch-all 匹配任意模型。匹配后交付规则携带的协议、覆盖值与受保护的出口。
// 认证引用在构建视图时解析；返回结果私有持有同一视图的凭据，由 ApplyAuthentication 注入出站 Header。
// 没有匹配返回 ErrModelRouteNotFound；首个命中为 unavailable 则返回 ErrModelBackendUnavailable，
// 不继续尝试后面的候选，也不跨入口回退。
//
// 例如已有示例中，8080 / gateway/team-a/public/listener/api 入口收到 model=coding，
// 返回 OpenAI 协议、前缀 /v1、覆盖值 code-v2，以及网络后端 team-a/model-network。
// 这里只选择目标，不解析或改写 HTTP 请求、不连接上游，也不重新读取领域资源。
func (c *Config) ResolveModel(port int32, hostName, modelName string) (ModelBackend, error) {
	return c.ResolveModelForRequest(port, hostName, modelName, nil, time.Now().UTC())
}

// ResolveModelForRequest 验证下游调用方密钥和命中路由的授权。
//
// 先匹配模型路由。受保护路由校验 Bearer 凭据的命名空间、哈希和有效期（ErrConsumerUnauthorized），
// 再核对调用方在该路由上的原始模型名授权（ErrConsumerForbidden）。最后检查后端是否不可用
// （ErrModelBackendUnavailable），避免向未认证请求泄露后端健康状态。
// 后端不可用时仅交付已匹配的路由和已授权调用方，供诊断记录。
func (c *Config) ResolveModelForRequest(
	port int32,
	hostName, modelName string,
	authorization []string,
	now time.Time,
) (ModelBackend, error) {
	entry := c.entries[hostKey{port: port, name: hostName}]
	if entry != nil {
		for _, candidate := range entry.models {
			if !candidate.all && candidate.model != modelName {
				continue
			}

			backend := candidate.backend
			if candidate.requireConsumerAuth {
				consumerName, err := c.authorizeConsumer(candidate, modelName, authorization, now)
				if err != nil {
					return ModelBackend{}, err
				}

				backend.ConsumerName = consumerName
			}

			if candidate.unavailable {
				return ModelBackend{RouteName: backend.RouteName, ConsumerName: backend.ConsumerName},
					fmt.Errorf("route %q: %w", backend.RouteName, ErrModelBackendUnavailable)
			}

			return backend, nil
		}
	}

	return ModelBackend{}, fmt.Errorf("port %d host %q: %w", port, hostName, ErrModelRouteNotFound)
}

// ListModels 返回指定入口下调用方可访问的显式模型名，按名称排序。
// 通配规则没有可枚举的名称。同名规则只考虑与调用时一致的首个候选，
// 即使它的后端不可用或调用方无权访问，也不会用后续规则补上。
func (c *Config) ListModels(
	port int32,
	hostName string,
	authorization []string,
	now time.Time,
) ([]Model, error) {
	entry := c.entries[hostKey{port: port, name: hostName}]
	if entry == nil || len(entry.models) == 0 {
		return nil, fmt.Errorf("port %d host %q: %w", port, hostName, ErrModelRouteNotFound)
	}

	hasKey := len(authorization) != 0
	var digest [32]byte
	if hasKey {
		token, ok := parseBearerToken(authorization)
		if !ok {
			return nil, ErrConsumerUnauthorized
		}

		digest = sha256.Sum256([]byte(token))
	}

	models := make([]Model, 0)
	seen := make(map[string]struct{})
	validKey := false
	for _, candidate := range entry.models {
		// 通配规则也可确定密钥所属命名空间是否服务于当前入口。
		var key consumerKey
		var valid bool
		if hasKey {
			key, valid = c.lookupActiveConsumerKey(candidate.origin.Namespace, digest, now)
			validKey = validKey || valid
		}

		if candidate.all {
			continue
		}

		if _, exists := seen[candidate.model]; exists {
			continue
		}

		seen[candidate.model] = struct{}{}
		if candidate.unavailable {
			continue
		}

		if candidate.requireConsumerAuth && (!valid || !c.modelAuthorized(candidate, key.consumerName, candidate.model)) {
			continue
		}

		models = append(models, Model{ID: candidate.model, CreatedAt: candidate.origin.CreationTime.GetSeconds()})
	}

	if hasKey && !validKey {
		return nil, ErrConsumerUnauthorized
	}

	slices.SortFunc(models, func(a, b Model) int { return strings.Compare(a.ID, b.ID) })

	return models, nil
}

// ResolveMCP 按可信入口和完整路径匹配路由，验证调用方后交付有序上游目标。
//
// 受保护的路由使用命中路由所属命名空间验证密钥，再比对该路由的授权名单。
// 同路径只处理按创建时间和资源身份选出的首个候选。鉴权通过后由调用方按目标可用性处理请求。
func (c *Config) ResolveMCP(
	port int32,
	hostName, path string,
	authorization []string,
	now time.Time,
) (MCPRouteView, error) {
	entry := c.entries[hostKey{port: port, name: hostName}]
	var routes map[string]mcpCandidate
	if entry != nil {
		routes = entry.mcp
	}

	candidate, exists := routes[path]
	if !exists {
		return MCPRouteView{}, fmt.Errorf("port %d host %q path %q: %w", port, hostName, path, ErrMCPRouteNotFound)
	}

	route := candidate.route
	if candidate.requireConsumerAuth {
		consumerName, ok := c.authenticateConsumer(candidate.origin.Namespace, authorization, now)
		if !ok {
			return MCPRouteView{RouteName: route.RouteName},
				fmt.Errorf("route %q: %w", route.RouteName, ErrConsumerUnauthorized)
		}

		index := slices.IndexFunc(candidate.grants, func(grant *aidataplanev1.MCPRouteGrant) bool {
			return grant.GetConsumerName() == consumerName
		})
		if index < 0 {
			return MCPRouteView{RouteName: route.RouteName, ConsumerName: consumerName},
				fmt.Errorf("route %q: %w", route.RouteName, ErrConsumerForbidden)
		}

		route.ConsumerName = consumerName
		route.grant = candidate.grants[index]
	}

	route.Targets = slices.Clone(route.Targets)

	return route, nil
}

func (c *Config) authorizeConsumer(
	candidate modelCandidate,
	modelName string,
	authorization []string,
	now time.Time,
) (string, error) {
	consumerName, ok := c.authenticateConsumer(candidate.origin.Namespace, authorization, now)
	if !ok {
		return "", fmt.Errorf("route %q: %w", candidate.backend.RouteName, ErrConsumerUnauthorized)
	}

	if !c.modelAuthorized(candidate, consumerName, modelName) {
		return "", fmt.Errorf("route %q: %w", candidate.backend.RouteName, ErrConsumerForbidden)
	}

	return consumerName, nil
}

func (c *Config) authenticateConsumer(namespace string, authorization []string, now time.Time) (string, bool) {
	token, ok := parseBearerToken(authorization)
	if !ok {
		return "", false
	}

	key, found := c.lookupActiveConsumerKey(namespace, sha256.Sum256([]byte(token)), now)

	return key.consumerName, found
}

func (c *Config) modelAuthorized(candidate modelCandidate, consumerName, modelName string) bool {
	if c.modelAuthorizations == nil {
		return false
	}

	route := modelRouteID{namespace: candidate.origin.Namespace, name: candidate.origin.Name}
	models, found := c.modelAuthorizations.byRoute[route][consumerName]

	return found && (len(models) == 0 || models[modelName])
}

func (c *Config) lookupActiveConsumerKey(namespace string, digest [32]byte, now time.Time) (consumerKey, bool) {
	if c.consumerKeys == nil {
		return consumerKey{}, false
	}

	key, ok := c.consumerKeys.byNamespace[namespace][digest]
	if !ok || (key.hasExpiry && !now.Before(key.expiresAt)) {
		return consumerKey{}, false
	}

	return key, true
}

// ApplyAuthentication 向新建的出站 Header 注入当前视图持有的上游凭据。
// 匿名后端不增加认证 Header；调用方只传入自行构造的出站 Header。
func (b ModelBackend) ApplyAuthentication(header http.Header) {
	if b.authHeader != "" && b.apiKey != "" {
		header.Set(b.authHeader, b.authPrefix+b.apiKey)
	}
}

// ApplyAuthentication 将当前目标的上游凭据写入出站 Header。
func (t MCPTarget) ApplyAuthentication(header http.Header) {
	if t.authHeader != "" && t.apiKey != "" {
		header.Set(t.authHeader, t.authPrefix+t.apiKey)
	}
}

// AllowsUpstreamTool 检查上游原名是否匹配目标的路由白名单。
func (t MCPTarget) AllowsUpstreamTool(name string) bool {
	return len(t.allowedTools) == 0 || slices.Contains(t.allowedTools, name)
}

// RestrictsTools 报告调用方授权是否限定为指定工具。
func (r MCPRouteView) RestrictsTools() bool {
	return len(r.grant.GetTools()) > 0
}

// AllowsConsumerTool 检查调用方授权是否匹配对外暴露的工具名。
func (r MCPRouteView) AllowsConsumerTool(name string) bool {
	return !r.RestrictsTools() || slices.Contains(r.grant.GetTools(), name)
}

// TargetForPrefix 查找路由内工具前缀对应的目标。
func (r MCPRouteView) TargetForPrefix(prefix string) (MCPTarget, bool) {
	index, ok := r.byPrefix[prefix]
	if !ok {
		return MCPTarget{}, false
	}

	return r.Targets[index], true
}

func parseBearerToken(headers []string) (string, bool) {
	if len(headers) != 1 {
		return "", false
	}

	scheme, rest, ok := strings.Cut(strings.TrimSpace(headers[0]), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}

	token := strings.TrimSpace(rest)
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", false
	}

	return token, true
}
