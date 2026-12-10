# 上游模型凭据与运行配置

用户已确认采用 Secret、BackendSecurityPolicy 和受保护 Delta ADS。
当前决定见 [0018](../decisions/0018-upstream-api-key.md)，它替代本文件此前的
ConfigMap、全局版本准入和文件投射候选。

## 资源与使用方式

```text
ModelRoute → AIBackend → Backend
                ↑
      BackendSecurityPolicy
                ↓
              Secret
```

Secret 直接使用 Kubernetes core/v1，模型密钥使用 Opaque Secret 的 data.apiKey。
BackendSecurityPolicy 与目标 AIBackend、Secret 必须在同一个 Namespace。
策略可以关联多个 AIBackend，同一 AIBackend 的多策略冲突由 Controller 报告。

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: provider-key
  namespace: team-a
type: Opaque
stringData:
  apiKey: "<实际密钥>"
---
apiVersion: gateway.ingate.io/v1alpha1
kind: BackendSecurityPolicy
metadata:
  name: provider-auth
  namespace: team-a
spec:
  targetRefs:
    - group: gateway.ingate.io
      kind: AIBackend
      name: provider
  type: APIKey
  apiKey:
    secretRef:
      name: provider-key
```

以上对象保存后表达期望状态。Controller 已维护引用与冲突的 Conditions，
运行时已接通独立认证资源下发和上游 Bearer 注入，配置方式见后文。

## 引用状态

Controller 使用 Manager 的 Informer 快照计算每个策略的引用状态。

```text
BackendSecurityPolicy
    ├─ 按键查询同空间 AIBackend
    ├─ 按键查询同空间 Secret 的可用性投影
    └─ 按目标索引查询竞争 Policy
                ↓
       Accepted、ResolvedRefs
                ↓
          status 子资源
```

Accepted 表示所有目标存在且没有策略冲突。多个未删除策略声明同一目标时，
相关策略均为 Accepted=False、Reason=Conflicted，竞争策略的 Secret 是否有效不改变冲突判断。
缺失或正在删除的 AIBackend 产生 TargetNotFound。同一策略存在两种问题时优先报告冲突。

ResolvedRefs 表示全部目标存在，且同空间 Secret 可用。
缺少目标、缺少 Secret 和无效 Secret 分别使用 BackendNotFound、SecretNotFound 和 InvalidSecret。
同时存在引用问题时先报告目标，其次报告 Secret。Secret 必须为未删除的 Opaque 对象，
data.apiKey 必须满足 Bearer token 字符语法，包含空格、换行或非 ASCII 字符的值会被拒绝。
值按原文校验，修复由凭据管理方完成。[RFC 6750 第 2.1 节](https://www.rfc-editor.org/rfc/rfc6750#section-2.1)

凭据投影保存私有的只读密钥与有效性结果，状态计算只读取有效性，
Conditions 只包含固定原因及对象名称。集合未注册调试转储，敏感字段禁止写入日志。
缺失引用的后续创建、删除、删除中的对象及策略冲突解除均由依赖事件重新裁决。
有效密钥之间的轮换保持相同引用状态，凭据编译单独跟踪密钥内容。
状态写回核对实例 UID 与 Generation，保留其他 Condition，并跳过内容相同的更新。
Accepted 与 ResolvedRefs 确认引用裁决；数据面接受与真实上游调用分别验证。

## API Server 存储与权限

API Server 安装官方 Secret Registry，获得原生 CRUD、List/Watch、字段筛选、
版本冲突及 immutable 语义。Secret 的字段校验由 Kubernetes 拥有，
策略的对象内约束由 pkg/apis/gateway/validation 拥有。
创建允许引用暂时不存在的对象，Controller 在状态中报告引用问题，引用恢复后重新裁决。

存储加密继续通过已有标准参数开启。

```sh
ingate-apiserver \
  --encryption-provider-config=/absolute/path/encryption.yaml \
  --authentication-kubeconfig=/absolute/path/authentication.kubeconfig \
  --authorization-kubeconfig=/absolute/path/authorization.kubeconfig \
  --authentication-skip-lookup=true
```

这些参数需要与 etcd、HTTPS 等部署参数组合。两个 kubeconfig 指向提供 TokenReview
和 SubjectAccessReview 的授权系统，Manager、Admin API 的业务 kubeconfig 指向
Ingate 自身。上游 TokenReview/SAR API 可以由已有 Kubernetes 提供。
当前没有在 Ingate 安装 RBAC 资源或实现新的授权服务器。
已有认证集群动态提供请求头或客户端 CA 配置时，按上游参数配置 lookup，
示例 skip-lookup 适用于仅使用显式配置及委托 TokenReview 的场景。

授权服务应限制 Admin API 的凭据管理权限和 Controller 的只读权限，
明确允许的 Namespace。AI Proxy 通过受保护 ADS 的独立认证资源取得凭据。
部署环境必须提供相应身份和规则，开发环境关闭认证授权时只能使用测试凭据。

加密配置使用 Kubernetes 原生 EncryptionConfiguration。以下配置中的密钥
由部署侧生成并保存为受保护文件，替换占位符后使用。

```yaml
apiVersion: apiserver.config.k8s.io/v1
kind: EncryptionConfiguration
resources:
  - resources: [secrets]
    providers:
      - aescbc:
          keys:
            - name: key1
              secret: "<32 字节随机密钥的 Base64 编码>"
```

加密没有默认开启。上游 ApplyWithStorageFactoryTo 负责连接资源 Transformer，
当前自定义 StorageFactory 继续复用这条链。已有明文数据需要按 Kubernetes 的迁移
流程重写，变更加密密钥时须保留旧解密密钥直到数据迁移完成。

## 编译、分发和界面

Controller 从同一份快照解析策略引用与冲突，编译独立认证资源，模型目标保存认证引用。
密钥轮转只更新相关认证资源。Delta ADS 已支持 mTLS 和证书 SAN 订阅授权，
配置方式见[初始化说明](../control-plane-initialization.md#ads-mtls)。未启用 mTLS 的开发通道过滤凭据资源，
保留认证引用并拒绝依赖凭据的请求。
AI Proxy 捕获不可变视图并注入 Authorization Bearer，网络出口仍交给 Envoy。

控制台提供凭据创建、替换和删除，模型服务选择凭据。查询返回元数据与配置状态，
Secret 原文不进入 MySQL、普通查询响应、日志或公开配置转储。
凭据与策略绑定的管理 API、控制台操作已接入。

## 管理 API 接入

Admin API 在现有管理员 Session 链下提供 Namespace 级 credentials 资源。
创建时生成 credential- 前缀的稳定名称，展示名称允许重复，保存在
gateway.ingate.io/display-name 注解中。原生 Opaque Secret 使用
gateway.ingate.io/credential-type=api-key 标签标明凭据管理范围。
接口只管理带该标签的 Secret，Secret 的稳定名称供 Policy 引用。

创建提交 display_name 与 api_key。详情及列表只返回 Namespace、稳定名称、展示名称、
创建时间与 version，使用 Kubernetes 官方元数据客户端读取 PartialObjectMetadata。
列表使用 page_size、page_token 与 next_page_token，直接使用原生 Limit/Continue，
默认每页 50 项，上限 200 项。元数据与密钥保存在同一个权威 Secret 中。
原生响应协商保证详情、列表和更新响应只包含元数据。[Kubernetes 元数据查询](https://kubernetes.io/docs/reference/using-api/api-concepts/#metadata-only-fetches)

HTTP 入口为 `/api/admin/v1/namespaces/{namespace}/credentials`，共用现有 Session、
请求校验和错误响应。gRPC 入口为 `admin.v1.CredentialService`，使用同一条认证与校验链。

| 操作 | HTTP 方法与路径 | 主要字段 |
| --- | --- | --- |
| 创建 | `POST /credentials` | `display_name`、`api_key` |
| 详情 | `GET /credentials/{name}` | 返回元数据 |
| 列表 | `GET /credentials` | `page_size`、`page_token`，返回 `next_page_token` |
| 更新 | `PUT /credentials/{name}` | `version`、`display_name`、可选 `api_key` |
| 删除 | `DELETE /credentials/{name}` | 删除指定凭据 |

表中路径均相对于同一 Namespace 前缀。HTTP JSON 同时接受 protobuf 的 snake_case 与 camelCase 字段名。

更新提交 version 和 display_name，可选提交 api_key。
省略密钥保留原值，显式提交时按 RFC 6750 Bearer 语法校验并执行替换。原生 Merge Patch 携带 resourceVersion，
由 API Server 原子裁决并发版本，响应按元数据协商。
删除先读取元数据核对管理标签，再携带 UID 与资源版本前置条件，避免删除期间的并发替换。
存储错误对上层提供固定的错误文本并保留进程内原因链，防止外部错误回显密钥。

Secret 的创建、替换、查询和删除由 credentials 接口负责，模型服务的绑定使用下述策略接口。

### 策略绑定管理

绑定使用现有 BackendSecurityPolicy 的 Namespace 级 CRUD，HTTP 路径为
`/api/admin/v1/namespaces/{namespace}/backend-security-policies`。
创建由服务端生成稳定名称。写入字段直接对应原生 Spec 的 target_refs、type 和 api_key.secret_ref，
一个策略可以引用多个同 Namespace 的 AIBackend，并共享同一 Secret。

创建请求中的 Spec 与原生策略使用相同结构。

```json
{
  "spec": {
    "targetRefs": [
      {"group": "gateway.ingate.io", "kind": "AIBackend", "name": "model-a"},
      {"group": "gateway.ingate.io", "kind": "AIBackend", "name": "model-b"}
    ],
    "type": "APIKey",
    "apiKey": {"secretRef": {"name": "credential-example"}}
  }
}
```

示例中的模型和凭据名称须替换为对应接口返回的稳定名称。

详情及列表直接查询 API Server，列表使用 page_size、page_token 和 next_page_token，默认每页 50 项，
上限 200 项。查询返回 Spec、generation、
只读 Conditions 和版本，调用方结合 Condition 的 observed_generation 判断观测结果是否对应当前配置。
更新完整替换 Spec 并提交 version，保留原生元数据和 Controller 状态。
删除先读取当前对象，再携带 UID 与版本前置条件，原生 API Server 裁决并发替换。
目标缺失、凭据缺失及竞争策略沿用 Controller 的裁决，写入成功表示期望配置已保存。
删除策略显式取消其认证配置，模型服务的其它附着策略继续参与裁决。

此接口沿用已有 Session、协议校验、Service 错误和原生 API Server 存储边界。
策略只携带引用，密钥管理继续使用 credentials 接口。

### 控制台交互

控制台在“凭据”页提供 API Key 与认证策略两个页签，沿用既有列表、抽屉和行操作样式。
凭据创建时输入名称与密钥，编辑时显式选择替换密钥，普通详情只显示元数据。
认证策略抽屉选择一个凭据和多个模型服务，写入一个既有 Policy 资源。
关联选择器支持名称查找与行内创建，创建阶段在同一面板内切换，返回后保留策略草稿并自动选中。
新模型服务接入可复用或创建网络连接、凭据，并创建既有认证策略。各资源按成功响应逐项登记，
失败保留已创建对象，后续重试跳过成功项；写入结果无法确认时暂停当前创建并提示核对。
服务创建结束后返回路由配置；取消路由配置时，已保存服务与凭据继续独立存在。
策略详情展示 Conditions 及观测代数，引用解析成功显示为“引用已解析”。

列表及凭据选择器使用 API 的原生游标，显示上一页、下一页与当前页码。
保存、删除、切换页签和手动刷新会重置游标并重新查询第一页，获得新的资源快照。
展示名称重复时，选择器保留稳定标识帮助辨认。Namespace 切换与关闭抽屉释放在途查询和编辑状态。

更新、删除、在途流和失联行为以 0018 为准。配置传播期间可能仍使用旧密钥，
需要立即作废时应同时在提供商侧撤销。
