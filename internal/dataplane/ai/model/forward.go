package model

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/lgc202/ingate/internal/dataplane/ai/model/translator"
	"github.com/lgc202/ingate/internal/dataplane/snapshot"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

type forwardResult struct {
	backend       snapshot.ModelBackend
	upstreamModel string
	translator    translator.Translator
	spec          translator.OutboundSpec
	response      *http.Response
	attempts      uint32
	fallback      bool
}

type countingReader struct {
	io.ReadCloser
	n int64
}

func (r *countingReader) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	r.n += int64(n)

	return n, err
}

func (p *Proxy) forwardWithFallback(
	ctx context.Context,
	clientHeaders http.Header,
	op translator.Operation,
	env *translator.RequestEnvelope,
	resolution snapshot.ModelResolution,
	compatible []snapshot.ModelBackend,
	ensureStreamUsage bool,
	now time.Time,
	record *requestLog,
) (forwardResult, error) {
	candidates, minPriority := orderCandidates(compatible, env.Model, p.cooldown, now, p.randInt)
	var attempts uint32

	for i, backend := range candidates {
		tr, _ := translator.Lookup(op, backend.Provider)
		upstreamModel := cmp.Or(backend.ModelNameOverride, env.Model)
		record.backendName = backend.Name
		record.upstreamModel = upstreamModel

		spec, err := tr.PrepareRequest(translator.RequestParams{
			Envelope:          env,
			ClientHeaders:     clientHeaders,
			UpstreamModel:     upstreamModel,
			ModelOverride:     backend.ModelNameOverride,
			EnsureStreamUsage: ensureStreamUsage,
		})
		if err != nil {
			if errors.Is(err, translator.ErrInvalidRequest) {
				return forwardResult{}, errInvalidArgument
			}

			return forwardResult{}, errInternal
		}

		outbound, httpClient, err := p.prepareOutbound(ctx, backend, spec)
		if err != nil {
			return forwardResult{}, errUnavailable
		}

		attempts++
		record.attemptCount = attempts
		hasNext := i < len(candidates)-1
		key := cooldownKey{targetName: backend.TargetName, upstreamModel: upstreamModel}

		upstream, err := httpClient.Do(outbound)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
				return forwardResult{}, errCanceled
			}

			coolUntil := p.cooldown.markFailure(key, 0, "", p.now())
			if hasNext && ctx.Err() == nil {
				p.logFallbackAttempt(ctx, resolution.RouteName, env.Model, backend.Name, upstreamModel, 0, err, attempts, candidates[i+1].Name, coolUntil)
				continue
			}

			record.fallback = attempts > 1 || backend.Priority > minPriority
			if errors.Is(err, context.DeadlineExceeded) {
				return forwardResult{}, errDeadlineExceeded
			}

			return forwardResult{}, errForwardFailed
		}

		if isRetryableStatus(upstream.StatusCode) {
			coolUntil := p.cooldown.markFailure(key, upstream.StatusCode, upstream.Header.Get("Retry-After"), p.now())
			if hasNext && ctx.Err() == nil {
				drainAndClose(upstream.Body)
				p.logFallbackAttempt(ctx, resolution.RouteName, env.Model, backend.Name, upstreamModel, upstream.StatusCode, nil, attempts, candidates[i+1].Name, coolUntil)
				continue
			}
		} else if upstream.StatusCode >= http.StatusOK && upstream.StatusCode < http.StatusMultipleChoices {
			p.cooldown.markSuccess(key)
		}

		return forwardResult{
			backend:       backend,
			upstreamModel: upstreamModel,
			translator:    tr,
			spec:          spec,
			response:      upstream,
			attempts:      attempts,
			fallback:      attempts > 1 || backend.Priority > minPriority,
		}, nil
	}

	return forwardResult{}, errUnavailable
}

func (p *Proxy) logFallbackAttempt(
	ctx context.Context,
	routeName string,
	requestedModel string,
	failedBackend string,
	failedModel string,
	statusCode int,
	cause error,
	attempt uint32,
	nextBackend string,
	cooldownUntil time.Time,
) {
	attrs := []any{
		"route", routeName,
		"requested_model", requestedModel,
		"failed_backend", failedBackend,
		"failed_model", failedModel,
		"attempt", attempt,
		"next_backend", nextBackend,
	}
	if statusCode > 0 {
		attrs = append(attrs, "status", statusCode)
	}

	if cause != nil {
		attrs = append(attrs, "err", cause)
	}

	if !cooldownUntil.IsZero() {
		attrs = append(attrs, "cooldown_until", cooldownUntil.Format(time.RFC3339))
	}

	p.logger.WarnContext(ctx, "model upstream failed, falling back to next candidate", attrs...)
}

func (p *Proxy) prepareOutbound(ctx context.Context, backend snapshot.ModelBackend, outSpec translator.OutboundSpec) (*http.Request, *http.Client, error) {
	if p.directPool != nil && backend.DirectHost != "" {
		if directClient, ok := p.directPool.ClientForHost(backend.DirectHost); ok {
			req, err := newDirectOutboundRequest(ctx, backend, outSpec)
			if err != nil {
				return nil, nil, err
			}

			return req, directClient, nil
		}
	}

	req, err := newOutboundRequest(ctx, backend, outSpec)
	if err != nil {
		return nil, nil, err
	}

	return req, p.client, nil
}

func newOutboundRequest(
	ctx context.Context,
	backend snapshot.ModelBackend,
	outSpec translator.OutboundSpec,
) (*http.Request, error) {
	path, err := url.JoinPath("/", backend.BasePath, outSpec.Path)
	if err != nil {
		return nil, fmt.Errorf("build model operation path: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://ingate-ai-egress"+path, bytes.NewReader(outSpec.Body))
	if err != nil {
		return nil, fmt.Errorf("build model request: %w", err)
	}

	// 从零构造出站请求，不继承客户端 URL、认证、分帧、Trailer 或 Envoy 控制 Header。
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(gateway.TargetHeader, backend.TargetName)
	req.Header["Accept"] = slices.Clone(outSpec.Accept)
	req.Header["User-Agent"] = []string{""}
	for name, values := range outSpec.Headers {
		req.Header[name] = slices.Clone(values)
	}

	backend.ApplyAuthentication(req.Header)

	return req, nil
}

func newDirectOutboundRequest(ctx context.Context, backend snapshot.ModelBackend, outSpec translator.OutboundSpec) (*http.Request, error) {
	path, err := url.JoinPath("/", backend.BasePath, outSpec.Path)
	if err != nil {
		return nil, fmt.Errorf("build direct model operation path: %w", err)
	}

	targetURL := &url.URL{
		Scheme: "https",
		Host:   backend.DirectHost,
		Path:   path,
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL.String(), bytes.NewReader(outSpec.Body))
	if err != nil {
		return nil, err
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header["Accept"] = slices.Clone(outSpec.Accept)
	req.Header["User-Agent"] = []string{""}
	for name, values := range outSpec.Headers {
		req.Header[name] = slices.Clone(values)
	}

	backend.ApplyAuthentication(req.Header)

	return req, nil
}

func compatibleTargets(op translator.Operation, targets []snapshot.ModelBackend) []snapshot.ModelBackend {
	out := make([]snapshot.ModelBackend, 0, len(targets))
	for _, target := range targets {
		if _, ok := translator.Lookup(op, target.Provider); ok {
			out = append(out, target)
		}
	}

	return out
}

func drainAndClose(body io.ReadCloser) {
	if body == nil {
		return
	}

	_, _ = io.Copy(io.Discard, io.LimitReader(body, maxDrainBodyBytes))
	_ = body.Close()
}
