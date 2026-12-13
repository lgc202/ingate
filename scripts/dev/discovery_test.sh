#!/usr/bin/env bash
# 隔离验证证书角色、重复初始化与失败清理，不连接数据库或重启组件。
set -euo pipefail
umask 077

source_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd -P)
test_dir=$(mktemp -d /tmp/ingate-discovery.XXXXXX)
trap 'rm -rf "$test_dir"' EXIT
source "$source_dir/scripts/dev/discovery.sh"
config_dir="$test_dir/config with spaces"
mkdir "$config_dir"
printf 'postgres:\n  dsn: test-only\n' > "$config_dir/controller-manager.yaml"

init_discovery "$config_dir"
for role in controller envoy ai-proxy; do
    openssl verify -CAfile "$config_dir/discovery/ca.crt" \
        -verify_hostname "$role.ingate.internal" "$config_dir/discovery/$role/tls.crt" >/dev/null
    [[ $(find "$config_dir/discovery/$role" -type f | wc -l | tr -d ' ') == 3 ]]
done
if openssl verify -CAfile "$config_dir/discovery/ca.crt" \
    -verify_hostname wrong.ingate.internal "$config_dir/discovery/controller/tls.crt" >/dev/null 2>&1; then
    echo 'FAIL: certificate hostname mismatch was accepted' >&2
    exit 1
fi
openssl verify -CAfile "$config_dir/discovery/ca.crt" -purpose sslserver \
    "$config_dir/discovery/controller/tls.crt" >/dev/null
for role in envoy ai-proxy; do
    openssl verify -CAfile "$config_dir/discovery/ca.crt" -purpose sslclient \
        "$config_dir/discovery/$role/tls.crt" >/dev/null
done
if openssl verify -CAfile "$config_dir/discovery/ca.crt" -purpose sslclient \
    "$config_dir/discovery/controller/tls.crt" >/dev/null 2>&1; then
    echo 'FAIL: server certificate accepted for a client role' >&2
    exit 1
fi
echo 'PASS: certificate SANs, roles and scoped mount contents'

before=$(find "$config_dir" -type f -exec shasum -a 256 {} \; | sort)
init_discovery "$config_dir"
after=$(find "$config_dir" -type f -exec shasum -a 256 {} \; | sort)
[[ "$before" == "$after" ]]
[[ $(grep -c '^discovery_security:' "$config_dir/controller-manager.yaml") == 1 ]]
echo 'PASS: repeated initialization preserves certificates and configuration'

concurrent_dir="$test_dir/concurrent"
mkdir "$concurrent_dir" "$concurrent_dir/.discovery-init.lock"
printf 'postgres:\n  dsn: test-only\n' > "$concurrent_dir/controller-manager.yaml"
init_discovery "$concurrent_dir" 2>"$test_dir/first-init.log" &
first_init=$!
init_discovery "$concurrent_dir" 2>"$test_dir/second-init.log" &
second_init=$!
wait "$first_init"
wait "$second_init"
[[ $(grep -c '^discovery_security:' "$concurrent_dir/controller-manager.yaml") == 1 ]]
[[ $(find "$concurrent_dir/discovery" -mindepth 1 -maxdepth 1 -type d | wc -l | tr -d ' ') == 3 ]]
for role in controller envoy ai-proxy; do
    openssl verify -CAfile "$concurrent_dir/discovery/ca.crt" "$concurrent_dir/discovery/$role/tls.crt" >/dev/null
done
echo 'PASS: concurrent initialization publishes a single complete certificate set'

failure_dir="$test_dir/failure"
mkdir "$failure_dir"
printf 'postgres:\n  dsn: unchanged\n' > "$failure_dir/controller-manager.yaml"
# 在新 Bash 中注入失败，确保 set -e 仍按正式调用路径执行。
if bash -c 'source "$1"; openssl() { echo "injected OpenSSL failure" >&2; return 1; }; init_discovery "$2"' \
    _ "$source_dir/scripts/dev/discovery.sh" "$failure_dir" 2>"$test_dir/openssl-error.log"; then
    echo 'FAIL: certificate generation failure was ignored' >&2
    exit 1
fi
grep -Fxq 'injected OpenSSL failure' "$test_dir/openssl-error.log"
[[ ! -e "$failure_dir/discovery" ]]
[[ $(find "$failure_dir" -mindepth 1 -maxdepth 1 | wc -l | tr -d ' ') == 1 ]]
[[ $(cat "$failure_dir/controller-manager.yaml") == $'postgres:\n  dsn: unchanged' ]]
echo 'PASS: generation failure preserves configuration and cleans staging files'
