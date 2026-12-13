package types

// Account 表示管理员账户及其认证状态。
type Account struct {
	ID             uint64
	Username       string
	PasswordHash   string
	SessionVersion uint64
}

// Session 表示持久化登录态绑定的账户和密码版本。
type Session struct {
	AccountID      uint64
	AccountVersion uint64
}
