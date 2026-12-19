package api

import "time"

// Account 描述已认证的管理员账户元数据。
type Account struct {
	ID       uint64 `json:"id"`
	Username string `json:"username"`
}

// LoginRequest 定义管理员登录请求体。
type LoginRequest struct {
	Username string `json:"username" binding:"required,max=64"`
	Password string `json:"password" binding:"required,max=72"`
}

// LoginResponse 定义管理员登录响应体。
type LoginResponse struct {
	SessionToken string     `json:"sessionToken,omitempty"`
	ExpiresAt    *time.Time `json:"expiresAt"`
	Account      *Account   `json:"account"`
}

// ChangePasswordRequest 定义修改当前管理员密码请求体。
type ChangePasswordRequest struct {
	CurrentPassword string `json:"currentPassword" binding:"required,max=72"`
	NewPassword     string `json:"newPassword" binding:"required,max=72"`
}
