package plugin

import (
	"fmt"
	"net/http"
	"net/http/httptrace"
	"net/url"

	"github.com/grafana/grafana-plugin-sdk-go/backend/httpclient"
	"github.com/grafana/grafana-plugin-sdk-go/backend/tracing"
	"go.opentelemetry.io/contrib/instrumentation/net/http/httptrace/otelhttptrace"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// outgoingSpanName matches the SDK's span name, so dashboards and trace
// queries built for other datasources keep working.
const outgoingSpanName = "HTTP Outgoing Request"

// Span attribute keys, as the SDK's tracing middleware records them.
const (
	attrHTTPURL           = "http.url"
	attrHTTPMethod        = "http.method"
	attrHTTPStatusCode    = "http.status_code"
	attrHTTPContentLength = "http.content_length"
)

// redactFunc removes a connection's secret values from a string (AUTH-NFR-01).
type redactFunc func(string) string

// middlewares returns the SDK's default HTTP client middlewares with its
// tracing middleware replaced by tracingMiddleware. The SDK records the full
// request URL and the raw transport error on every span; with an API key in the
// query string or a secret field in the path that would send the secret to the
// tracing backend.
func middlewares(tracer trace.Tracer, redact redactFunc) []httpclient.Middleware {
	defaults := httpclient.DefaultMiddlewares()
	out := make([]httpclient.Middleware, 0, len(defaults))
	for _, m := range defaults {
		if named, ok := m.(httpclient.MiddlewareName); ok && named.MiddlewareName() == httpclient.TracingMiddlewareName {
			m = tracingMiddleware(tracer, redact)
		}
		out = append(out, m)
	}
	return out
}

// tracingMiddleware creates a client span for every outgoing request, like the
// SDK's, but only ever records the redacted URL and error. A nil tracer means
// the plugin's default tracer.
func tracingMiddleware(tracer trace.Tracer, redact redactFunc) httpclient.Middleware {
	if redact == nil {
		redact = redactAll
	}
	return httpclient.NamedMiddlewareFunc(httpclient.TracingMiddlewareName, func(opts httpclient.Options, next http.RoundTripper) http.RoundTripper {
		return httpclient.RoundTripperFunc(func(req *http.Request) (*http.Response, error) {
			t := tracer
			if t == nil {
				t = tracing.DefaultTracer()
			}
			ctx, span := t.Start(req.Context(), outgoingSpanName, trace.WithSpanKind(trace.SpanKindClient))
			defer span.End()

			ctx = httptrace.WithClientTrace(ctx, otelhttptrace.NewClientTrace(ctx, otelhttptrace.WithoutSubSpans(), otelhttptrace.WithoutHeaders()))
			req = req.WithContext(ctx)
			for k, v := range opts.Labels {
				span.SetAttributes(attribute.String(k, v))
			}
			otel.GetTextMapPropagator().Inject(ctx, propagation.HeaderCarrier(req.Header))

			res, err := next.RoundTrip(req)
			span.SetAttributes(
				attribute.String(attrHTTPURL, traceableURL(req.URL, redact)),
				attribute.String(attrHTTPMethod, req.Method),
			)
			recordOutcome(span, res, err, redact)
			return res, err
		})
	})
}

// recordOutcome sets the span's status from the response or the error. The
// error is recorded as its redacted message only: transport errors repeat the
// request URL.
func recordOutcome(span trace.Span, res *http.Response, err error, redact redactFunc) {
	if err != nil {
		msg := redact(err.Error())
		span.SetStatus(codes.Error, "request failed")
		span.AddEvent("exception", trace.WithAttributes(
			attribute.String("exception.type", fmt.Sprintf("%T", err)),
			attribute.String("exception.message", msg),
		))
		return
	}
	if res == nil {
		return
	}
	if res.ContentLength > 0 {
		span.SetAttributes(attribute.Int64(attrHTTPContentLength, res.ContentLength))
	}
	span.SetAttributes(attribute.Int(attrHTTPStatusCode, res.StatusCode))
	if res.StatusCode >= http.StatusBadRequest {
		span.SetStatus(codes.Error, fmt.Sprintf("error with HTTP status code %d", res.StatusCode))
	}
}

// redactAll is the fallback when a client is built without the connection's
// secrets: it records nothing that could carry one.
func redactAll(string) string { return "***" }

// traceableURL is the request URL as spans may record it: without user info,
// and with the connection's secret values replaced by ***.
func traceableURL(u *url.URL, redact redactFunc) string {
	if u == nil {
		return ""
	}
	clean := *u
	clean.User = nil
	return redact(clean.String())
}
