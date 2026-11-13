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

Controller 使用已有 Manager 缓存和 krt 计算每个策略的引用状态。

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

Controller 通过 krt 解析策略引用与冲突，编译独立认证资源，模型目标保存认证引用。
密钥轮转只更新相关认证资源。Delta ADS 已支持 mTLS 和证书 SAN 订阅授权，
配置方式见[初始化说明](../control-plane-initialization.md#ads-mtls)。未启用 mTLS 的开发通道过滤凭据资源，
保留认证引用并拒绝依赖凭据的请求。
AI Proxy 捕获不可变视图并注入 Authorization Bearer，网络出口仍交给 Envoy。

控制台提供凭据创建、替换和删除，模型服务选择凭据。查询返回元数据与配置状态，
Secret 原文不进入 MySQL、普通查询响应、日志或公开配置转储。
凭据管理 API 和控制台操作在后续阶段接入，当前通过原生 Secret 和 Policy API 配置。

更新、删除、在途流和失联行为以 0018 为准。配置传播期间可能仍使用旧密钥，
需要立即作废时应同时在提供商侧撤销。
