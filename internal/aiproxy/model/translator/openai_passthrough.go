package translator

import (
	"encoding/json"
	"net/http"
)

type openAIPassthrough struct {
	op Operation
}

type openAIPassthroughState struct {
	injectedStreamUsage bool
}

func (t openAIPassthrough) PrepareRequest(params RequestParams) (OutboundSpec, error) {
	body, injected, err := prepareOpenAIBody(
		params.Envelope,
		params.ModelOverride,
		t.op,
		params.EnsureStreamUsage,
	)
	if err != nil {
		return OutboundSpec{}, err
	}

	path := "chat/completions"
	if t.op == OpResponses {
		path = "responses"
	}

	return OutboundSpec{
		Path:   path,
		Body:   body,
		Accept: params.ClientHeaders.Values("Accept"),
		State:  openAIPassthroughState{injectedStreamUsage: injected},
	}, nil
}

func (t openAIPassthrough) WrapResponse(resp *http.Response, params ResponseParams) (func() *TokenUsage, error) {
	if !params.TrackUsage {
		return nil, nil
	}

	state, _ := params.State.(openAIPassthroughState)
	tracker := newUsageTracker(resp, t.op, state.injectedStreamUsage)
	if tracker == nil {
		return nil, nil
	}

	resp.Body = tracker

	return tracker.result, nil
}

func prepareOpenAIBody(
	env *RequestEnvelope,
	modelOverride string,
	op Operation,
	ensureStreamUsage bool,
) ([]byte, bool, error) {
	mutated := false
	if modelOverride != "" && modelOverride != env.Model {
		encoded, _ := json.Marshal(modelOverride)
		env.Fields["model"] = encoded
		mutated = true
	}

	injectedStreamUsage := false
	if op == OpChatCompletions && ensureStreamUsage && isStreamEnabled(env.Fields["stream"]) {
		if updated, injected := ensureIncludeUsage(env.Fields["stream_options"]); injected {
			env.Fields["stream_options"] = updated
			injectedStreamUsage = true
			mutated = true
		}
	}

	if !mutated {
		return env.RawBody, false, nil
	}

	encoded, err := json.Marshal(env.Fields)
	if err != nil {
		return nil, false, err
	}

	return encoded, injectedStreamUsage, nil
}

func ensureIncludeUsage(raw json.RawMessage) (json.RawMessage, bool) {
	var options map[string]json.RawMessage
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &options); err != nil {
			// 非对象格式保持原样交由上游报错，不擅自覆盖。
			return nil, false
		}
	}

	if options == nil {
		options = make(map[string]json.RawMessage, 1)
	}

	if existing, ok := options["include_usage"]; ok {
		var already bool
		if json.Unmarshal(existing, &already) == nil && already {
			return nil, false
		}
	}

	options["include_usage"] = json.RawMessage("true")
	encoded, err := json.Marshal(options)
	if err != nil {
		return nil, false
	}

	return encoded, true
}
