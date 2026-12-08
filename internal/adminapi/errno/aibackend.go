package errno

import (
	"net/http"

	kratoserrors "github.com/go-kratos/kratos/v3/errors"
)

var (
	// ErrAIBackendInvalidArgument 对应模型服务参数不合法的公开结果。
	ErrAIBackendInvalidArgument = kratoserrors.BadRequest("AI_BACKEND_INVALID_ARGUMENT", "模型服务参数不合法")
	// ErrAIBackendAlreadyExists 对应资源标识冲突，请重新创建的公开结果。
	ErrAIBackendAlreadyExists = kratoserrors.Conflict("AI_BACKEND_ALREADY_EXISTS", "资源标识冲突，请重新创建")
	// ErrAIBackendNotFound 对应模型服务不存在的公开结果。
	ErrAIBackendNotFound = kratoserrors.NotFound("AI_BACKEND_NOT_FOUND", "模型服务不存在")
	// ErrAIBackendConflict 对应模型服务已被修改，请刷新后重试的公开结果。
	ErrAIBackendConflict = kratoserrors.Conflict("AI_BACKEND_CONFLICT", "模型服务已被修改，请刷新后重试")
	// ErrAIBackendDiscoveryUnavailable 对应模型服务缺少有效上游连接无法探测的公开结果。
	ErrAIBackendDiscoveryUnavailable = kratoserrors.BadRequest("AI_BACKEND_DISCOVERY_UNAVAILABLE", "模型服务未绑定可用的网络后端或节点，无法拉取上游模型列表")
	// ErrAIBackendDiscoveryAuthFailed 对应凭据不可用或上游拒绝凭据导致探测失败的公开结果。
	ErrAIBackendDiscoveryAuthFailed = kratoserrors.New(http.StatusBadGateway, "AI_BACKEND_DISCOVERY_AUTH_FAILED", "上游鉴权失败，请检查模型服务绑定的上游 API Key")
	// ErrAIBackendDiscoveryFailed 对应上游 /models 探测失败的公开结果。
	ErrAIBackendDiscoveryFailed = kratoserrors.New(http.StatusBadGateway, "AI_BACKEND_DISCOVERY_FAILED", "拉取上游模型列表失败，请确认上游服务支持 OpenAI /models 接口且网络可达")
)
