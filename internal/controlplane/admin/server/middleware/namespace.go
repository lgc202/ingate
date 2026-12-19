package middleware

import (
	"fmt"
	"regexp"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/controlplane/admin/service"
	"github.com/lgc202/ingate/internal/pkg/errorsx"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
)

var dnsLabelRegex = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

// RequireNamespace 校验路径参数 :namespace 符合 RFC 1123 DNS 标签规则，并将其写入请求 Context。
func RequireNamespace() gin.HandlerFunc {
	return func(c *gin.Context) {
		ns := c.Param("namespace")
		if len(ns) == 0 || len(ns) > 63 || !dnsLabelRegex.MatchString(ns) {
			core.WriteResponse(c, nil, errorsx.ErrInvalidArgument.WithCause(fmt.Errorf("invalid namespace %q", ns)))
			return
		}

		c.Request = c.Request.WithContext(service.WithNamespace(c.Request.Context(), ns))
		c.Next()
	}
}
