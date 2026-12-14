package translator

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/lgc202/ingate/internal/aiproxy/model/schema/anthropic"
)

type anthropicPassthrough struct{}

func (anthropicPassthrough) PrepareRequest(params RequestParams) (OutboundSpec, error) {
	body := params.Envelope.RawBody
	if params.ModelOverride != "" && params.ModelOverride != params.Envelope.Model {
		encodedModel, _ := json.Marshal(params.ModelOverride)
		params.Envelope.Fields["model"] = encodedModel

		encoded, err := json.Marshal(params.Envelope.Fields)
		if err != nil {
			return OutboundSpec{}, err
		}

		body = encoded
	}

	headers := make(http.Header, 2)
	version := anthropic.DefaultVersion
	if values := params.ClientHeaders.Values("anthropic-version"); len(values) == 1 {
		if trimmed := strings.TrimSpace(values[0]); trimmed != "" {
			version = trimmed
		}
	}

	headers.Set("anthropic-version", version)
	if betas := params.ClientHeaders.Values("anthropic-beta"); len(betas) > 0 {
		headers["Anthropic-Beta"] = append([]string(nil), betas...)
	}

	return OutboundSpec{
		Path:    "messages",
		Body:    body,
		Accept:  params.ClientHeaders.Values("Accept"),
		Headers: headers,
	}, nil
}

func (anthropicPassthrough) WrapResponse(resp *http.Response, params ResponseParams) (func() *TokenUsage, error) {
	if !params.TrackUsage {
		return nil, nil
	}

	tracker := newUsageTracker(resp, OpMessages, false)
	if tracker == nil {
		return nil, nil
	}

	resp.Body = tracker

	return tracker.result, nil
}
