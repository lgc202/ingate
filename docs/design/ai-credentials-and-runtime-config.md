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

以上对象保存后表达期望状态。当前资源与存储阶段没有运行时凭据注入，
Conditions 将由后续 Controller 实现维护。

## API Server 存储与权限

API Server 安装官方 Secret Registry，获得原生 CRUD、List/Watch、字段筛选、
版本冲突及 immutable 语义。Secret 的字段校验由 Kubernetes 拥有，
策略的对象内约束由 pkg/apis/gateway/validation 拥有。
创建允许引用暂时不存在的对象，解析与失效处理在后续编译阶段实现。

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
明确允许的 Namespace。AI Proxy 通过后续 ADS 认证资源取得凭据。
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

后续 Controller 通过 krt 解析引用，编译独立认证资源，模型目标保存认证引用。
密钥轮转只更新相关认证资源。Delta ADS 已支持 mTLS 和证书 SAN 订阅授权，
配置方式见[初始化说明](../control-plane-initialization.md#ads-mtls)。凭据分发仍待下一切片接入。
AI Proxy 捕获不可变视图并注入 Authorization Bearer，网络出口仍交给 Envoy。

控制台提供凭据创建、替换和删除，模型服务选择凭据。查询返回元数据与配置状态，
Secret 原文不进入 MySQL、普通查询响应、日志或公开配置转储。
这些编译、分发、注入及管理操作尚待后续阶段实现。

更新、删除、在途流和失联行为以 0018 为准。配置传播期间可能仍使用旧密钥，
需要立即作废时应同时在提供商侧撤销。
