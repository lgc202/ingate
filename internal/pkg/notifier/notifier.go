// Package notifier 定义配置变更唤醒通知契约。
//
// 通知仅承担尽力而为（best-effort）的唤醒职责，不承载完整配置数据；
// 订阅端必须配合持久层版本号/摘要兜底以保证最终一致。
// 具体实现位于子包：memory、pg、redis。
package notifier

import "context"

// Notifier 定义配置变更的发布与订阅唤醒接口。
type Notifier interface {
	Notify(ctx context.Context) error
	Subscribe(ctx context.Context) (<-chan struct{}, error)
}
