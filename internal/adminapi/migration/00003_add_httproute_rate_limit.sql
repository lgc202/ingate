-- +goose Up
ALTER TABLE httproutes ADD COLUMN rate_limit JSON NULL COMMENT '路由限流策略';

-- +goose Down
ALTER TABLE httproutes DROP COLUMN rate_limit;
