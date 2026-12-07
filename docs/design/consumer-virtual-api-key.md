# 调用方身份、密钥和路由授权

「研发测试客户端」代表一个调用方。管理员为它签发调用密钥，然后在「测试模型2」模型路由中授权它访问 `deepseek-test-2`。客户端更换密钥时继续使用原有的路由授权。另一条路由发布相同的模型名时，需要在那条路由上单独授权。

## 资源及生命周期

| 资源 | 保存内容 | 修改影响 |
| --- | --- | --- |
| `Consumer` | 命名空间、稳定资源名称、展示名称 | 删除后，Controller 撤销该调用方的全部密钥 |
| `ConsumerKey` | 同命名空间的调用方引用、密钥哈希、展示前缀、名称、启停、过期时间 | 停用或删除只撤销这一把密钥 |
| `ModelRoute.spec.authentication` | 鉴权模式及授权名单。名单按调用方记录可访问的对外模型 | 修改只影响这一条路由 |
| `MCPRoute.spec.authentication` | 鉴权模式及授权名单。名单按调用方记录允许的工具 | 修改只影响这一条路由 |

Admin API 自动分配调用方和密钥的资源名称，权限引用使用稳定名称。创建密钥时校验调用方存在。
一个调用方可同时持有多把密钥。密钥包含 256 位随机量，明文仅在创建响应中返回。
API Server 保存 SHA-256 摘要，常规管理查询返回前缀和管理元数据。

以下是直接向 Ingate API Server 提交的模型路由 **Spec 片段**。示例中的调用方及后端由管理员在同一命名空间中创建。

```yaml
authentication:
  mode: Required
  grants:
    - consumerName: consumer-sample
      models:
        - deepseek-test-2
```

在 `Required` 模式下，省略授权名单会拒绝所有调用方。授权条目中的 `models` 使用请求原始模型名精确匹配。
单条授权省略 `models` 时，允许该调用方请求这条路由匹配的全部模型。公开路由可使用 `None`，或者省略整个鉴权配置。
MCP 路由使用同样的访问模式。给「研发助手」配置 `tools: [search_docs]` 后，它用有效密钥查询
`/mcp/docs` 的工具列表时，只能看到 `search_docs`，直接调用其他工具也会返回 `403`。
指定工具的调用方还可以发现服务及发送 `ping`。省略 `tools` 则允许该调用方使用路由上的所有 MCP 操作。
缺失或无效密钥返回 `401`，有效密钥未获得路由授权时返回 `403`。
普通 HTTP 路由沿用现有请求处理流程。

## 请求决策

```mermaid
flowchart LR
    Match["按入口和对外模型名匹配路由"] --> Mode{"要求调用密钥？"}
    Mode -- "是" --> Key{"密钥有效？"}
    Key -- "否" --> Unauthorized["401"]
    Key -- "是" --> Grant{"命中路由已授权该调用方和模型？"}
    Grant -- "否" --> Forbidden["403"]
    Grant -- "是" --> Forward["使用命中路由的上游目标"]
    Mode -- "否" --> Forward
```

AI Proxy 在处理请求时捕获同一个配置视图。鉴权按命中路由的命名空间查找密钥，然后按该路由的稳定名称和调用方查找授权。
命中结果无可用后端时返回 503。模型映射在放行后用于生成上游请求。客户端密钥留在入口处理链，上游调用只使用该模型服务配置的认证信息。

## 配置发布和撤销

Controller 监听调用方、密钥和路由。只有引用的调用方仍存在且未在删除、密钥已启用时，Controller 才发布密钥资源。
同一条模型路由只发布一份 `ModelRouteAuthorization`。授权变化更新这份 Delta ADS 资源，关联的模型规则、入口及密钥保留各自的资源版本。
MCP 路由的鉴权模式与授权名单随对应 `MCPRoute` 资源一并发布。
AI Proxy 验证整批资源后构建查询视图。已受保护的路由缺少授权资源时拒绝访问。配置撤销在数据面接收并应用更新后生效。

调用方与调用密钥管理走 API Server 原生游标。路由列表和详情从 MySQL 投影读取，`modelroutes.authentication` 和 `mcproutes.authentication` 分别保存对应路由的鉴权与授权配置。
开发与验收环境使用当前初始建表和资源定义。

## 控制台操作

1. 在「凭据 → 调用方」新建「研发测试客户端」。
2. 打开该调用方的「管理密钥」，生成密钥并复制一次性明文。
3. 打开「测试模型2」的「访问权限」，将访问方式设为「要求调用密钥」。添加该调用方，勾选 `deepseek-test-2` 后保存授权。新建时也可以直接选择「要求调用密钥」，保存后进入权限页签。
4. 客户端用新密钥请求该模型。轮换时在同一个调用方下生成新密钥，验证调用后停用旧密钥。

调用方详情列出显式授权它的模型路由和 MCP 路由。路由名称、密钥名称和调用方名称在界面各自承担辨认用途。

## 代码入口

- [调用方资源](../../pkg/apis/gateway/v1alpha1/consumer.go)与[调用密钥资源](../../pkg/apis/gateway/v1alpha1/consumerkey.go)
- [模型路由和授权](../../pkg/apis/gateway/v1alpha1/modelroute.go)
- [配置发布](../../internal/controllermanager/controller/gateway/publication.go)与[资源翻译](../../internal/controllermanager/controller/gateway/ai_resource_translation.go)
- [AI Proxy 请求鉴权](../../internal/aiproxy/pkg/aiconfig/config.go)
- [配置轮换和同名路由隔离用例](../../internal/aiproxy/pkg/aiconfig/consumerkey_test.go)
