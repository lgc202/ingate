-- +goose Up
ALTER TABLE modelroutes
    ADD COLUMN auth_mode VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '下游调用方鉴权模式' AFTER display_name;

-- +goose Down
ALTER TABLE modelroutes
    DROP COLUMN auth_mode;
