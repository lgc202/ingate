package extproc

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/url"
	"strconv"
	"strings"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	extprocsvcv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	typev3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
	"google.golang.org/grpc/metadata"

	"github.com/lgc202/ingate/internal/pkg/gateway"
)

func continueResponseBody() *extprocsvcv3.ProcessingResponse {
	return &extprocsvcv3.ProcessingResponse{
		Response: &extprocsvcv3.ProcessingResponse_ResponseBody{
			ResponseBody: &extprocsvcv3.BodyResponse{},
		},
	}
}

func immediateErrorResponse(code typev3.StatusCode, body string, retryAfterSec int64) *extprocsvcv3.ProcessingResponse {
	var setHeaders []*corev3.HeaderValueOption
	if retryAfterSec > 0 {
		setHeaders = append(setHeaders, &corev3.HeaderValueOption{
			Header:       &corev3.HeaderValue{Key: "retry-after", Value: strconv.FormatInt(retryAfterSec, 10)},
			AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
		})
	}

	return &extprocsvcv3.ProcessingResponse{
		Response: &extprocsvcv3.ProcessingResponse_ImmediateResponse{
			ImmediateResponse: &extprocsvcv3.ImmediateResponse{
				Status:  &typev3.HttpStatus{Code: code},
				Headers: &extprocsvcv3.HeaderMutation{SetHeaders: setHeaders},
				Body:    []byte(body),
			},
		},
	}
}

func appendOverwriteHeader(m *extprocsvcv3.HeaderMutation, key, value string) {
	m.SetHeaders = append(m.SetHeaders, &corev3.HeaderValueOption{
		Header:       &corev3.HeaderValue{Key: key, Value: value},
		AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
	})
}

func extractHeader(headers *corev3.HeaderMap, name string) string {
	for _, h := range headers.GetHeaders() {
		if strings.EqualFold(h.GetKey(), name) {
			if h.GetValue() != "" {
				return h.GetValue()
			}

			return string(h.GetRawValue())
		}
	}

	return ""
}

func headersToMap(headers *corev3.HeaderMap) map[string]string {
	out := make(map[string]string, len(headers.GetHeaders()))
	for _, h := range headers.GetHeaders() {
		k := strings.ToLower(h.GetKey())
		if h.GetValue() != "" {
			out[k] = h.GetValue()
		} else {
			out[k] = string(h.GetRawValue())
		}
	}

	return out
}

// extractTrustedRouteContext 仅从 Envoy 经 ExtProcPerRoute.GrpcInitialMetadata 注入的可信 gRPC 元数据中
// 提取命名空间与路由名，严禁读取客户端 HTTP 请求头（彻底阻断 x-ingate-namespace 跨租户伪造）。
func extractTrustedRouteContext(ctx context.Context) (string, string) {
	namespace := "default"
	routeName := ""
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return namespace, routeName
	}

	if vals := md.Get(gateway.ExtProcMetaNamespace); len(vals) > 0 {
		if ns := strings.TrimSpace(vals[0]); ns != "" {
			namespace = ns
		}
	}

	if vals := md.Get(gateway.ExtProcMetaRouteName); len(vals) > 0 {
		routeName = strings.TrimSpace(vals[0])
	}

	return namespace, routeName
}

func extractClientIP(headers *corev3.HeaderMap) string {
	if xff := extractHeader(headers, "x-forwarded-for"); xff != "" {
		if first, _, ok := strings.Cut(xff, ","); ok {
			return strings.TrimSpace(first)
		}

		return strings.TrimSpace(xff)
	}

	return strings.TrimSpace(extractHeader(headers, "x-real-ip"))
}

func stripQuery(path string) string {
	if idx := strings.IndexByte(path, '?'); idx >= 0 {
		return path[:idx]
	}

	return path
}

func extractJWTClaim(authHeader, claim string) string {
	scheme, token, ok := strings.Cut(strings.TrimSpace(authHeader), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}

	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) < 2 {
		return ""
	}

	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}

	return extractJSONField(payload, claim)
}

func extractCookieValue(cookieHeader, name string) string {
	for _, part := range strings.Split(cookieHeader, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && k == name {
			return strings.TrimSpace(v)
		}
	}

	return ""
}

func extractSetCookieToken(headers *corev3.HeaderMap, cookieName string) string {
	for _, h := range headers.GetHeaders() {
		if !strings.EqualFold(h.GetKey(), "set-cookie") {
			continue
		}

		val := h.GetValue()
		if val == "" {
			val = string(h.GetRawValue())
		}

		first, _, _ := strings.Cut(val, ";")
		k, v, ok := strings.Cut(strings.TrimSpace(first), "=")
		if ok && k == cookieName {
			return strings.TrimSpace(v)
		}
	}

	return ""
}

func extractBodyField(body []byte, field string) string {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || field == "" {
		return ""
	}

	if trimmed[0] == '{' {
		return extractJSONField(trimmed, field)
	}

	if values, err := url.ParseQuery(string(trimmed)); err == nil {
		return strings.TrimSpace(values.Get(field))
	}

	return ""
}

func extractJSONField(raw []byte, path string) string {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return ""
	}

	var cur any = obj
	for _, seg := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return ""
		}

		cur, ok = m[seg]
		if !ok {
			return ""
		}
	}

	switch v := cur.(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatInt(int64(v), 10)
	default:
		return ""
	}
}

func boundedGunzip(compressed []byte, maxBytes int64) ([]byte, bool) {
	zr, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, false
	}

	defer func() { _ = zr.Close() }()

	out, err := io.ReadAll(io.LimitReader(zr, maxBytes+1))
	if err != nil || int64(len(out)) > maxBytes {
		return nil, false
	}

	return out, true
}
