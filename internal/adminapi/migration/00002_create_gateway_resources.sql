-- +goose Up
CREATE TABLE gateways (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键 ID',
    namespace VARCHAR(63) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '所属命名空间',
    name VARCHAR(253) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '命名空间内的网关标识',
    display_name LONGTEXT NOT NULL COMMENT '网关名称',
    version VARCHAR(255) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '对象版本，用于并发更新校验',
    created_at DATETIME(6) NOT NULL COMMENT '网关创建时间',
    updated_at DATETIME(6) NOT NULL COMMENT '记录更新时间',
    PRIMARY KEY (id),
    UNIQUE KEY uk_gateways_namespace_name (namespace, name)
) ENGINE = InnoDB DEFAULT CHARACTER SET = utf8mb4 COLLATE = utf8mb4_bin COMMENT = '网关资源';

CREATE TABLE gateway_listeners (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键 ID',
    gateway_id BIGINT UNSIGNED NOT NULL COMMENT '所属网关 ID',
    name VARCHAR(63) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '监听入口名称',
    protocol VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '监听协议',
    port SMALLINT UNSIGNED NOT NULL COMMENT '监听端口',
    hostname VARCHAR(253) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '匹配的主机名，空字符串表示任意主机',
    certificate_name VARCHAR(253) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT 'TLS 证书 Secret 名称，HTTP 监听入口为空',
    PRIMARY KEY (id),
    UNIQUE KEY uk_gateway_listeners_gateway_name (gateway_id, name)
) ENGINE = InnoDB DEFAULT CHARACTER SET = utf8mb4 COLLATE = utf8mb4_bin COMMENT = '网关监听入口';

CREATE TABLE httproutes (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键 ID',
    namespace VARCHAR(63) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '所属命名空间',
    name VARCHAR(253) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '命名空间内的路由标识',
    display_name LONGTEXT NOT NULL COMMENT '路由名称',
    parents JSON NOT NULL COMMENT '网关引用配置',
    rules JSON NOT NULL COMMENT '路由规则配置',
    version VARCHAR(255) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '对象版本，用于并发更新校验',
    created_at DATETIME(6) NOT NULL COMMENT '路由创建时间',
    updated_at DATETIME(6) NOT NULL COMMENT '记录更新时间',
    PRIMARY KEY (id),
    UNIQUE KEY uk_httproutes_namespace_name (namespace, name)
) ENGINE = InnoDB DEFAULT CHARACTER SET = utf8mb4 COLLATE = utf8mb4_bin COMMENT = 'HTTP 路由';

CREATE TABLE backends (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键 ID',
    namespace VARCHAR(63) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '所属命名空间',
    name VARCHAR(253) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '命名空间内的后端标识',
    display_name LONGTEXT NOT NULL COMMENT '后端名称',
    tls JSON NULL COMMENT '上游 TLS 配置，NULL 表示明文 HTTP',
    version VARCHAR(255) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '对象版本，用于并发更新校验',
    created_at DATETIME(6) NOT NULL COMMENT '后端创建时间',
    updated_at DATETIME(6) NOT NULL COMMENT '记录更新时间',
    PRIMARY KEY (id),
    UNIQUE KEY uk_backends_namespace_name (namespace, name)
) ENGINE = InnoDB DEFAULT CHARACTER SET = utf8mb4 COLLATE = utf8mb4_bin COMMENT = '后端资源';

CREATE TABLE backend_endpoints (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键 ID',
    backend_id BIGINT UNSIGNED NOT NULL COMMENT '所属后端 ID',
    address VARCHAR(253) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '主机名或 IP 地址',
    port SMALLINT UNSIGNED NOT NULL COMMENT '服务端口',
    weight INT NOT NULL COMMENT '相对流量权重',
    PRIMARY KEY (id),
    UNIQUE KEY uk_backend_endpoints_address_port (backend_id, address, port)
) ENGINE = InnoDB DEFAULT CHARACTER SET = utf8mb4 COLLATE = utf8mb4_bin COMMENT = '后端节点';

CREATE TABLE aibackends (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键 ID',
    namespace VARCHAR(63) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '所属命名空间',
    name VARCHAR(253) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '命名空间内的模型服务标识',
    display_name LONGTEXT NOT NULL COMMENT '模型服务名称',
    backend_name VARCHAR(253) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '网络后端标识',
    schema_name VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '上游 API 格式',
    schema_prefix LONGTEXT NOT NULL COMMENT '上游 API 路径前缀',
    security_policy JSON NULL COMMENT '上游模型服务认证策略',
    version VARCHAR(255) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '对象版本，用于并发更新校验',
    created_at DATETIME(6) NOT NULL COMMENT '模型服务创建时间',
    updated_at DATETIME(6) NOT NULL COMMENT '记录更新时间',
    PRIMARY KEY (id),
    UNIQUE KEY uk_aibackends_namespace_name (namespace, name)
) ENGINE = InnoDB DEFAULT CHARACTER SET = utf8mb4 COLLATE = utf8mb4_bin COMMENT = '模型服务';

CREATE TABLE mcpbackends (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键 ID',
    namespace VARCHAR(63) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '所属命名空间',
    name VARCHAR(253) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '命名空间内的MCP 服务标识',
    display_name LONGTEXT NOT NULL COMMENT 'MCP 服务名称',
    backend_name VARCHAR(253) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '网络后端标识',
    path VARCHAR(1024) NOT NULL COMMENT '上游 MCP 路径',
    security_policy JSON NULL COMMENT '上游MCP 服务认证策略',
    version VARCHAR(255) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '对象版本，用于并发更新校验',
    created_at DATETIME(6) NOT NULL COMMENT 'MCP 服务创建时间',
    updated_at DATETIME(6) NOT NULL COMMENT '记录更新时间',
    PRIMARY KEY (id),
    UNIQUE KEY uk_mcpbackends_namespace_name (namespace, name)
) ENGINE = InnoDB DEFAULT CHARACTER SET = utf8mb4 COLLATE = utf8mb4_bin COMMENT = 'MCP 服务';

CREATE TABLE modelroutes (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键 ID',
    namespace VARCHAR(63) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '所属命名空间',
    name VARCHAR(253) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '命名空间内的模型路由标识',
    display_name LONGTEXT NOT NULL COMMENT '模型路由名称',
    parents JSON NOT NULL COMMENT '网关引用配置',
    rules JSON NOT NULL COMMENT '模型路由规则配置',
    authentication JSON NULL COMMENT '调用方鉴权模式和路由授权',
    version VARCHAR(255) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '对象版本，用于并发更新校验',
    created_at DATETIME(6) NOT NULL COMMENT '模型路由创建时间',
    updated_at DATETIME(6) NOT NULL COMMENT '记录更新时间',
    PRIMARY KEY (id),
    UNIQUE KEY uk_modelroutes_namespace_name (namespace, name)
) ENGINE = InnoDB DEFAULT CHARACTER SET = utf8mb4 COLLATE = utf8mb4_bin COMMENT = '模型路由';

CREATE TABLE mcproutes (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键 ID',
    namespace VARCHAR(63) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '所属命名空间',
    name VARCHAR(253) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '命名空间内的 MCP 路由标识',
    display_name LONGTEXT NOT NULL COMMENT 'MCP 路由名称',
    parents JSON NOT NULL COMMENT '网关引用配置',
    path VARCHAR(1024) NOT NULL COMMENT '入口 MCP 路径',
    mcp_backend_name VARCHAR(253) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'MCP 服务标识',
    authentication JSON NULL COMMENT '调用方鉴权模式和路由授权',
    version VARCHAR(255) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '对象版本，用于并发更新校验',
    created_at DATETIME(6) NOT NULL COMMENT 'MCP 路由创建时间',
    updated_at DATETIME(6) NOT NULL COMMENT '记录更新时间',
    PRIMARY KEY (id),
    UNIQUE KEY uk_mcproutes_namespace_name (namespace, name)
) ENGINE = InnoDB DEFAULT CHARACTER SET = utf8mb4 COLLATE = utf8mb4_bin COMMENT = 'MCP 路由';

-- +goose Down
DROP TABLE mcproutes;
DROP TABLE modelroutes;
DROP TABLE mcpbackends;
DROP TABLE aibackends;
DROP TABLE backend_endpoints;
DROP TABLE backends;
DROP TABLE httproutes;
DROP TABLE gateway_listeners;
DROP TABLE gateways;
