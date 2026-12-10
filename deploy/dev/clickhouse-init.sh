#!/bin/sh
# 镜像启动时执行本脚本。仅接受 dev-init 生成的十六进制口令。
set -eu

for access_log_password in "${CLICKHOUSE_PASSWORD:-}" "${CLICKHOUSE_READER_PASSWORD:-}" "${CLICKHOUSE_WRITER_PASSWORD:-}"; do
    case "$access_log_password" in
        ''|*[!0-9a-f]*)
            echo 'ClickHouse 口令未配置，请参阅开发环境文档。' >&2
            exit 1
            ;;
    esac
done

clickhouse-client --multiquery --user "$CLICKHOUSE_USER" \
    --database "$CLICKHOUSE_DB" < /etc/ingate/access-logs.sql
clickhouse-client --multiquery --user "$CLICKHOUSE_USER" <<EOF
CREATE USER IF NOT EXISTS ingate_reader IDENTIFIED WITH sha256_password BY '$CLICKHOUSE_READER_PASSWORD';
ALTER USER ingate_reader IDENTIFIED WITH sha256_password BY '$CLICKHOUSE_READER_PASSWORD';
CREATE USER IF NOT EXISTS ingate_writer IDENTIFIED WITH sha256_password BY '$CLICKHOUSE_WRITER_PASSWORD';
ALTER USER ingate_writer IDENTIFIED WITH sha256_password BY '$CLICKHOUSE_WRITER_PASSWORD';
EOF
