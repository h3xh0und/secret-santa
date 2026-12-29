package main

// Logs and traces in a form Elastic (or any OpenTelemetry backend) reads.
//
// Logs: one JSON object per line on stdout with ECS field names (@timestamp, log.level, message, service.name,
// trace.id, ...). Security-relevant actions carry labels.audit = "true" (auditEvent), so a log pipeline can keep them
// apart and longer.
//
// Traces: OpenTelemetry over OTLP/HTTP to the APM server, configured only by the standard environment variables
// (OTEL_EXPORTER_OTLP_ENDPOINT, OTEL_EXPORTER_OTLP_HEADERS, OTEL_EXPORTER_OTLP_CERTIFICATE, OTEL_SERVICE_NAME,
// OTEL_RESOURCE_ATTRIBUTES). Without OTEL_EXPORTER_OTLP_ENDPOINT nothing is exported.

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
	"go.opentelemetry.io/otel/trace"
)

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// ecsHandler adds service.* and the trace and span ids of the request to every record.
type ecsHandler struct {
	slog.Handler
	service, env string
}

func (h ecsHandler) Handle(ctx context.Context, r slog.Record) error {
	r.AddAttrs(slog.String("service.name", h.service), slog.String("service.environment", h.env))
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		r.AddAttrs(slog.String("trace.id", sc.TraceID().String()), slog.String("span.id", sc.SpanID().String()))
	}
	return h.Handler.Handle(ctx, r)
}

func (h ecsHandler) WithAttrs(as []slog.Attr) slog.Handler {
	return ecsHandler{h.Handler.WithAttrs(as), h.service, h.env}
}

func (h ecsHandler) WithGroup(n string) slog.Handler {
	return ecsHandler{h.Handler.WithGroup(n), h.service, h.env}
}

// setupLogging makes slog write ECS JSON lines; returns the logger (also the default).
func setupLogging(service string) *slog.Logger {
	j := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
		if len(groups) > 0 {
			return a
		}
		switch a.Key {
		case slog.TimeKey:
			return slog.String("@timestamp", a.Value.Time().UTC().Format(time.RFC3339Nano))
		case slog.LevelKey:
			return slog.String("log.level", strings.ToLower(a.Value.String()))
		case slog.MessageKey:
			a.Key = "message"
		case "err":
			a.Key = "error.message"
		}
		return a
	}})
	l := slog.New(ecsHandler{j, envOr("OTEL_SERVICE_NAME", service), envOr("SERVICE_ENVIRONMENT", "production")})
	slog.SetDefault(l)
	return l
}

// auditEvent writes one audit record (labels.audit = true): who did what from where, and how it ended.
// category: authentication, iam, configuration, web; typ: start, end, creation, change, deletion, admin, denied, access;
// outcome: success or failure.
func auditEvent(r *http.Request, ip, action, category, typ, outcome, user string, attrs ...any) {
	level := slog.LevelInfo
	if outcome == "failure" {
		level = slog.LevelWarn
	}
	base := []any{
		"labels.audit", "true", "event.kind", "event", "event.action", action, "event.category", category,
		"event.type", typ, "event.outcome", outcome, "source.ip", ip, "user_agent.original", r.UserAgent(),
		"url.path", r.URL.Path, "http.request.method", r.Method,
	}
	if user != "" {
		base = append(base, "user.name", user)
	}
	slog.Log(r.Context(), level, action, append(base, attrs...)...)
}

// setupTracing starts the OTLP trace exporter when OTEL_EXPORTER_OTLP_ENDPOINT is set. The returned function flushes
// and stops it.
func setupTracing(ctx context.Context, service string) func() {
	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") == "" {
		return func() {}
	}
	exp, err := otlptracehttp.New(ctx)
	if err != nil {
		slog.Error("tracing disabled", "err", err)
		return func() {}
	}
	env := envOr("SERVICE_ENVIRONMENT", "production")
	res, _ := resource.Merge(resource.Default(), resource.NewWithAttributes(semconv.SchemaURL,
		semconv.ServiceName(envOr("OTEL_SERVICE_NAME", service)),
		attribute.String("deployment.environment", env),
		attribute.String("deployment.environment.name", env)))
	tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exp), sdktrace.WithResource(res))
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	slog.Info("tracing to OTLP", "endpoint", os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"))
	return func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		tp.Shutdown(c)
	}
}

// traced wraps the server handler: one transaction per request, named after the matched route (ServeMux sets
// r.Pattern on the request it gets, so it is read after the handler ran), health checks left out.
func traced(h http.Handler) http.Handler {
	named := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r)
		if r.Pattern != "" {
			s := trace.SpanFromContext(r.Context())
			s.SetName(r.Pattern)
			s.SetAttributes(semconv.HTTPRoute(r.Pattern))
		}
	})
	return otelhttp.NewHandler(named, "http",
		otelhttp.WithFilter(func(r *http.Request) bool { return r.URL.Path != "/healthz" }),
		otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string { return r.Method + " " + r.URL.Path }))
}

// tracedTransport: outgoing requests become spans (and carry the trace context).
func tracedTransport(rt http.RoundTripper) http.RoundTripper {
	if rt == nil {
		rt = http.DefaultTransport
	}
	return otelhttp.NewTransport(rt)
}

// span starts an internal span, for work that is not a request (the collectors).
func span(ctx context.Context, name string) (context.Context, trace.Span) {
	return otel.Tracer("main").Start(ctx, name)
}
