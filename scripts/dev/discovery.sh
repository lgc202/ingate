# 仅用于本地 ADS 接线。独立 CA 不授予 API Server 身份，客户端只取得各自角色的证书。
init_discovery() (
    set -euo pipefail
    umask 077
    local config_dir=$1 staging_dir=''
    if ! mkdir "$config_dir/.discovery-init.lock" 2>/dev/null; then
        echo '无法创建 ADS 初始化锁，请检查目录权限或正在运行的初始化命令。' >&2
        return 1
    fi
    trap 'rm -rf "$staging_dir"; rmdir "$config_dir/.discovery-init.lock"' EXIT
    staging_dir=$(mktemp -d "$config_dir/.discovery.XXXXXX")

    # 整组证书成功后才安装；重复初始化保留已有证书，避免改变运行中组件的信任关系。
    if [[ ! -d "$config_dir/discovery" ]]; then
        mkdir "$staging_dir/certs"
        cat > "$staging_dir/certs/ca.cnf" <<'EOF'
[req]
distinguished_name = subject
x509_extensions = ca
prompt = no
[subject]
CN = Ingate local ADS CA
[ca]
basicConstraints = critical,CA:TRUE
keyUsage = critical,keyCertSign,cRLSign
subjectKeyIdentifier = hash
EOF
        openssl req -x509 -newkey rsa:2048 -nodes -days 365 \
            -config "$staging_dir/certs/ca.cnf" -keyout "$staging_dir/certs/ca.key" \
            -out "$staging_dir/certs/ca.crt" >/dev/null 2>&1
        issue_discovery_certificate "$staging_dir/certs" controller serverAuth
        issue_discovery_certificate "$staging_dir/certs" envoy clientAuth
        issue_discovery_certificate "$staging_dir/certs" ai-proxy clientAuth
        rm "$staging_dir/certs/ca.cnf"
        mv "$staging_dir/certs" "$config_dir/discovery"
    fi

    # 只追加开发初始化器拥有的配置段；已有显式配置交给 Controller 严格加载。
    if ! grep -q '^discovery_security:' "$config_dir/controller-manager.yaml"; then
        cat "$config_dir/controller-manager.yaml" > "$staging_dir/controller-manager.yaml"
        cat >> "$staging_dir/controller-manager.yaml" <<'EOF'

discovery_security:
  certificate_file: .dev/discovery/controller/tls.crt
  private_key_file: .dev/discovery/controller/tls.key
  client_ca_file: .dev/discovery/controller/ca.crt
  clients:
    envoy.ingate.internal: envoy
    ai-proxy.ingate.internal: ai-proxy
EOF
        mv "$staging_dir/controller-manager.yaml" "$config_dir/controller-manager.yaml"
    fi
)

issue_discovery_certificate() {
    local cert_dir=$1 role=$2 purpose=$3
    mkdir "$cert_dir/$role"
    cat > "$cert_dir/$role/tls.ext" <<EOF
basicConstraints = critical,CA:FALSE
keyUsage = critical,digitalSignature,keyEncipherment
extendedKeyUsage = $purpose
subjectAltName = DNS:$role.ingate.internal
EOF
    openssl req -new -newkey rsa:2048 -nodes -subj "/CN=$role.ingate.internal" \
        -keyout "$cert_dir/$role/tls.key" -out "$cert_dir/$role/tls.csr" >/dev/null 2>&1
    openssl x509 -req -in "$cert_dir/$role/tls.csr" -CA "$cert_dir/ca.crt" \
        -CAkey "$cert_dir/ca.key" -set_serial "0x$(openssl rand -hex 16)" -days 365 \
        -extfile "$cert_dir/$role/tls.ext" -out "$cert_dir/$role/tls.crt" >/dev/null 2>&1
    cp "$cert_dir/ca.crt" "$cert_dir/$role/ca.crt"
    rm "$cert_dir/$role/tls.csr" "$cert_dir/$role/tls.ext"
}
