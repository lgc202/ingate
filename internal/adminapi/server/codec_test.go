package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	kratoserrors "github.com/go-kratos/kratos/v3/errors"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"

	"github.com/lgc202/ingate/internal/adminapi/errno"
)

func TestDecodeHTTPRequestRejectsUnknownJSONFieldsAndOversizedBody(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"displayName":"gw","unknownField":true}`))
	req.Header.Set("Content-Type", "application/json")

	var msg adminv1.CreateGatewayRequest
	err := decodeHTTPRequest(req, &msg)
	if kratoserrors.Code(err) != http.StatusBadRequest || kratoserrors.Reason(err) != "CODEC" {
		t.Errorf("decodeHTTPRequest(unknown field) = %v, want 400 CODEC", err)
	}

	oversized := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"displayName":"`+strings.Repeat("x", maxRequestBodyBytes)+`"}`))
	oversized.Header.Set("Content-Type", "application/json")
	err = decodeHTTPRequest(oversized, &msg)
	if kratoserrors.Code(err) != http.StatusRequestEntityTooLarge {
		t.Errorf("decodeHTTPRequest(oversized) code = %d, want 413; err = %v", kratoserrors.Code(err), err)
	}
}

func TestEncodeHTTPErrorSanitizesRawAndCodecErrors(t *testing.T) {
	rawRec := httptest.NewRecorder()
	encodeHTTPError(rawRec, httptest.NewRequest(http.MethodGet, "/", nil), errors.New("raw-secret-db-error"))
	if rawRec.Code != http.StatusInternalServerError || strings.Contains(rawRec.Body.String(), "raw-secret-db-error") {
		t.Errorf("encodeHTTPError(raw) = %d %s, want 500 without raw text", rawRec.Code, rawRec.Body)
	}

	codecRec := httptest.NewRecorder()
	encodeHTTPError(codecRec, httptest.NewRequest(http.MethodPost, "/", nil), kratoserrors.BadRequest("CODEC", "bad json"))
	if codecRec.Code != http.StatusBadRequest || !strings.Contains(codecRec.Body.String(), errno.InvalidArgument.Reason) {
		t.Errorf("encodeHTTPError(CODEC) = %d %s, want 400 INVALID_ARGUMENT", codecRec.Code, codecRec.Body)
	}
}
