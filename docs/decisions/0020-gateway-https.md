# 0020 网关入口 HTTPS

网关监听器支持 HTTPS TLS 终止，按 Gateway API 的 `tls.certificateRefs` 引用同一命名空间的一个 `kubernetes.io/tls` Secret。HTTPS 要求精确 DNS 主机名。同端口可以共享同协议的不同主机名，HTTP 和 HTTPS 分别监听。

Envoy 按 SNI 选择证书，每个 HTTPS 主机有独立路由配置。如果请求的主机名与当前连接的 SNI 不同，Envoy 返回 `421 Misdirected Request`，客户端可建立新连接重试。

Controller 从现有 Secret 观察链解析证书，只将 PEM 证书块放进 Envoy SDS 的证书链。轮换沿用 Secret 名称，Envoy 为新连接采用更新后的证书。Controller 在编译时检查整条证书链的共同有效期和叶证书的主机名，并在最近一次生效或到期时间重新检查。检查失败或证书缺失时跳过对应 HTTPS 入口。HTTPS 证书和入口要求 ADS 使用 mTLS，否则 Gateway 状态记录 `Programmed=False`。

控制台可导入和轮换 TLS 证书，API 只返回凭据元数据。HTTP 和模型请求沿用现有路由、鉴权和日志路径。MCP 的同源校验采用 Envoy 写入的入口协议。

[Gateway API TLS](https://gateway-api.sigs.k8s.io/guides/user-guides/tls/) · [Envoy SDS](https://www.envoyproxy.io/docs/envoy/latest/configuration/security/secret)
