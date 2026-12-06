package errno

import kratoserrors "github.com/go-kratos/kratos/v3/errors"

// ErrAccessLogUnavailable 表示当前部署未启用访问日志查询。
var ErrAccessLogUnavailable = kratoserrors.ServiceUnavailable("ACCESS_LOG_UNAVAILABLE", "访问日志查询未配置")
