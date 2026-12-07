# 0019 调用方、调用密钥与路由授权

调用方使用命名空间内的 `Consumer` 标识。每把 `ConsumerKey` 归属一个调用方，保存不可逆哈希、启停状态和有效期。`ModelRoute` 和 `MCPRoute` 的授权记录引用同命名空间的调用方。调用方可同时持有多把有效密钥，轮换时共享同一份路由授权。

路由声明授权时必须显式指定访问模式。请求先匹配入口和路由规则。受保护的路由验证密钥身份，再检查命中路由的授权。空授权列表拒绝所有调用方。模型路由的授权可限定对外模型名，同名模型由不同路由分别授权。MCP 路由的授权覆盖该路由提供的全部工具和其他 MCP 操作。

MCP 控制台在编辑页选择公开访问或要求调用密钥，并配置允许访问的调用方。详情页展示已保存的模式和名单，调试时可临时输入调用方密钥。服务发现、工具列表和直接调用执行同一条路由授权。缺失或无效密钥返回 `401`，有效密钥没有路由授权返回 `403`，两者均在访问上游之前判定。AI Proxy 从同一配置视图读取路由和密钥，出站继续剥离入口密钥。

签发时以 Kubernetes OwnerReference 绑定调用方实例，绑定不可修改。调用方的密钥列表按当前实例筛选。Controller 只发布调用方仍存在、未进入删除流程且实例 UID 一致的密钥。同名重建不会恢复旧密钥。密钥与模型路由授权各用独立 Delta ADS 资源。MCP 路由本身只编译一份资源，要求密钥的标记和调用方名单随它一起发布。删除调用方或吊销密钥停止发布对应密钥，修改授权重新发布对应的 MCP 路由或模型路由授权。

以新项目为基线，直接使用当前 API 和初始建表定义。开发及验收使用新环境，按调用方重新签发密钥并配置路由授权。控制面与 AI Proxy 使用同一版数据面契约。

参考 [Kong Consumers](https://developer.konghq.com/gateway/entities/consumer/)、[Kong ACL](https://developer.konghq.com/plugins/acl/)、[LiteLLM MCP 服务授权](https://docs.litellm.ai/docs/mcp_grant_access) 和 [agentgateway MCP 授权](https://agentgateway.dev/docs/standalone/latest/documentation/configuration/security/authorization/mcp-authz/)。
