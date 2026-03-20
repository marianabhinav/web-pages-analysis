package main

import (
	"context"
	"embed"
	"flag"
	"html/template"
	"io/fs"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/yourorg/web-pages-analysis/analysis"
	"github.com/yourorg/web-pages-analysis/cache"
	"github.com/yourorg/web-pages-analysis/server"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	"go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.17.0"
	oteltrace "go.opentelemetry.io/otel/trace"
)

//go:embed templates/*.html static/*
var assets embed.FS

var (
	// Prometheus metrics
	metricRequests = prometheus.NewCounterVec(
		prometheus.CounterOpts{Name: "wpa_requests_total", Help: "Total HTTP requests by path and method."},
		[]string{"path", "method"},
	)
	metricAnalyzeDuration = prometheus.NewHistogram(
		prometheus.HistogramOpts{Name: "wpa_analyze_duration_seconds", Help: "Duration of AnalyzeURL calls."},
	)
	metricAnalyzeErrors = prometheus.NewCounter(
		prometheus.CounterOpts{Name: "wpa_analyze_errors_total", Help: "Total analysis errors."},
	)
	// concurrency metrics
	analyzeConcurrentGauge = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "wpa_analyze_concurrent_inflight",
		Help: "Number of in-flight analyze requests.",
	})
	analyzeRejectedCounter = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "wpa_analyze_rejected_total",
		Help: "Total number of analyze requests rejected due to concurrency limit.",
	})
)

func init() {
	prometheus.MustRegister(metricRequests, metricAnalyzeDuration, metricAnalyzeErrors, analyzeConcurrentGauge, analyzeRejectedCounter)
}

func main() {
	addr := flag.String("addr", ":8080", "HTTP bind address")
	flag.Parse()

	// high-level orchestration using small helpers
	logger := setupLogger()

	// metrics
	registerCacheMetrics(logger)

	// tracing (optional)
	tp := setupTracing(logger)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tp.Shutdown(ctx)
	}()

	// environment-based configuration
	concurrency, cacheTTL := parseEnvConfig()
	_ = concurrency

	// configure analyzer behavior from env
	configureMaxBodySizeFromEnv(logger)

	// build cache and assets
	c := cache.New(cacheTTL)
	tmpl, staticHTTPFS := loadTemplatesAndStatic(logger)

	// analyzer + handler
	analyzer := buildAnalyzer(c)
	h := server.NewHandler(tmpl, staticHTTPFS, c, analyzer, logger)

	// compose middleware and handler (limit concurrent /analyze requests)
	handler := server.Chain(metricsMiddleware, concurrencyMiddleware(concurrency), tracingMiddleware, securityMiddleware, loggingMiddlewareWithLogger(logger))(h)

	// server
	srv := &http.Server{
		Addr:         *addr,
		Handler:      handler,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	runServer(srv, logger)
}

// setupLogger centralizes logrus setup.
func setupLogger() *logrus.Logger {
	logger := logrus.New()
	logger.SetFormatter(&logrus.JSONFormatter{})
	logger.SetOutput(os.Stdout)
	// allow overriding log level via LOG_LEVEL env var (debug, info, warn, error)
	lvl := os.Getenv("LOG_LEVEL")
	if lvl != "" {
		if l, err := logrus.ParseLevel(lvl); err == nil {
			logger.SetLevel(l)
		} else {
			logger.SetLevel(logrus.InfoLevel)
		}
	} else {
		logger.SetLevel(logrus.InfoLevel)
	}
	return logger
}

// registerCacheMetrics registers cache package metrics into the provided registry (default registerer used here).
func registerCacheMetrics(logger *logrus.Logger) {
	if err := cache.RegisterMetrics(prometheus.DefaultRegisterer); err != nil {
		logger.WithError(err).Warn("failed to register cache metrics")
	}
}

// setupTracing sets up an OTLP exporter for OpenTelemetry (sends traces to Tempo).
// Tracing is enabled by default. Configure the protocol with OTLP_PROTOCOL
// ("grpc" or "http") and the endpoint with OTLP_ENDPOINT. Defaults:
// - grpc -> tempo:4317
// - http  -> tempo:4318
func setupTracing(logger *logrus.Logger) *trace.TracerProvider {
	ctx := context.Background()
	// choose protocol: "grpc" (default) or "http"
	protocol := os.Getenv("OTLP_PROTOCOL")
	if protocol == "" {
		protocol = "grpc"
	}

	endpoint := os.Getenv("OTLP_ENDPOINT")
	var exp trace.SpanExporter
	var err error
	switch protocol {
	case "grpc":
		if endpoint == "" {
			endpoint = "tempo:4317"
		}
		exp, err = otlptracegrpc.New(ctx,
			otlptracegrpc.WithEndpoint(endpoint),
			otlptracegrpc.WithInsecure(),
		)
		if err != nil {
			logger.WithError(err).Warn("failed to create OTLP gRPC exporter for Tempo; continuing without remote tracing")
		}
	case "http", "http/protobuf", "http/proto":
		if endpoint == "" {
			endpoint = "tempo:4318"
		}
		exp, err = otlptracehttp.New(ctx,
			otlptracehttp.WithEndpoint(endpoint),
			otlptracehttp.WithInsecure(),
		)
		if err != nil {
			logger.WithError(err).Warn("failed to create OTLP HTTP exporter for Tempo; continuing without remote tracing")
		}
	default:
		logger.WithField("protocol", protocol).Fatal("unsupported OTLP_PROTOCOL; must be 'grpc' or 'http'")
	}

	res, err := resource.New(ctx,
		resource.WithAttributes(
			semconv.ServiceNameKey.String("web-pages-analysis"),
			semconv.ServiceNamespaceKey.String("web-pages-analysis"),
		),
	)
	if err != nil {
		logger.WithError(err).Fatal("failed to create resource for tracing")
	}

	logger.WithFields(logrus.Fields{
		"service.name":    "web-pages-analysis",
		"rootServiceName": "web-pages-analysis",
		"otlp.endpoint":   endpoint,
		"otlp.protocol":   protocol,
	}).Info("Tracing resource attributes set")
	// If exporter creation failed, exp may be nil. Use a no-op tracer provider in that case.
	if exp == nil {
		logger.Info("no OTLP exporter available; installing no-op tracer provider")
		noop := trace.NewTracerProvider()
		otel.SetTracerProvider(noop)
		return noop
	}
	p := trace.NewTracerProvider(
		trace.WithBatcher(exp),
		trace.WithResource(res),
	)
	otel.SetTracerProvider(p)
	return p
}

// parseEnvConfig reads simple runtime configuration from env vars.
func parseEnvConfig() (int, time.Duration) {
	concurrency := 10
	if v := os.Getenv("ANALYZE_CONCURRENCY"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			concurrency = n
		}
	}

	cacheTTL := 60 * time.Second
	if v := os.Getenv("CACHE_TTL_SECONDS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cacheTTL = time.Duration(n) * time.Second
		}
	}
	return concurrency, cacheTTL
}

// configureMaxBodySizeFromEnv reads MAX_BODY_SIZE_BYTES and applies it to the analyzer.
func configureMaxBodySizeFromEnv(logger *logrus.Logger) {
	if v := os.Getenv("MAX_BODY_SIZE_BYTES"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			analysis.SetMaxBodySizeBytes(n)
			logger.WithField("max_body_size_bytes", n).Info("configured max body size")
		} else {
			logger.WithField("val", v).Warn("invalid MAX_BODY_SIZE_BYTES; using default")
		}
	}
}

// loadTemplatesAndStatic returns parsed templates and an http.FileSystem for static assets.
func loadTemplatesAndStatic(logger *logrus.Logger) (*template.Template, http.FileSystem) {
	tmplFS, err := fsSub(assets, "templates")
	if err != nil {
		logger.WithError(err).Fatal("failed to load templates")
	}
	tmpl := template.Must(template.New("index.html").ParseFS(tmplFS, "*.html"))

	staticFSsub, err := fs.Sub(assets, "static")
	if err != nil {
		logger.WithError(err).Fatal("failed to load static files")
	}
	return tmpl, http.FS(staticFSsub)
}

// buildAnalyzer constructs the default analyzer and wraps it with caching.
func buildAnalyzer(c *cache.Cache) analysis.Analyzer {
	logger := setupLogger() // Use the same logger as main
	var a analysis.Analyzer = analysis.NewDefaultAnalyzer(nil, logger)
	a = analysis.NewCachingAnalyzer(a, c, 0)
	return a
}

// runServer starts the server and handles graceful shutdown on signals.
func runServer(srv *http.Server, logger *logrus.Logger) {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		logger.WithField("addr", srv.Addr).Info("listening")
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.WithError(err).Fatal("server error")
		}
	}()

	// wait for termination signal
	<-ctx.Done()
	logger.Info("shutdown signal received, shutting down...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.WithError(err).Error("graceful shutdown failed")
	} else {
		logger.Info("server shutdown complete")
	}
}

func loggingMiddlewareWithLogger(logger *logrus.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			next.ServeHTTP(w, r)
			logger.WithFields(logrus.Fields{
				"method":  r.Method,
				"path":    r.URL.Path,
				"latency": time.Since(start),
			}).Info("request")
		})
	}
}

func metricsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pathLabel := mapPathLabel(r.URL.Path)
		metricRequests.WithLabelValues(pathLabel, r.Method).Inc()
		next.ServeHTTP(w, r)
	})
}

// concurrencyMiddleware limits the number of concurrent Analyze requests.
// It uses a buffered channel as a semaphore with size 'limit'. If the limit
// is reached, it returns HTTP 429 Too Many Requests for POST /analyze.
func concurrencyMiddleware(limit int) func(http.Handler) http.Handler {
	sem := make(chan struct{}, limit)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Only apply limit to POST /analyze
			if r.Method == http.MethodPost && r.URL.Path == "/analyze" {
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
					next.ServeHTTP(w, r)
				default:
					w.WriteHeader(http.StatusTooManyRequests)
					_, _ = w.Write([]byte("Too many concurrent analyzes, try again later."))
				}
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func mapPathLabel(path string) string {
	switch {
	case path == "/":
		return "/"
	case path == "/analyze":
		return "/analyze"
	case path == "/metrics":
		return "/metrics"
	case len(path) >= 8 && path[:8] == "/static/":
		return "/static"
	default:
		return "other"
	}
}

func tracingMiddleware(next http.Handler) http.Handler {
	tracer := otel.Tracer("web-pages-analysis")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Capture response status
		rw := &statusCapturingResponseWriter{ResponseWriter: w, status: 200}
		ctx, span := tracer.Start(r.Context(), r.Method+" "+r.URL.Path,
			oteltrace.WithSpanKind(oteltrace.SpanKindServer),
		)
		// Add semantic HTTP attributes
		span.SetAttributes(
			semconv.HTTPMethodKey.String(r.Method),
			semconv.HTTPTargetKey.String(r.URL.Path),
			semconv.HTTPRouteKey.String(r.URL.Path),
			semconv.HTTPUserAgentKey.String(r.UserAgent()),
			semconv.NetHostNameKey.String(r.Host),
			attribute.String("rootServiceName", "web-pages-analysis"),
		)
		// Call next handler
		r = r.WithContext(ctx)
		next.ServeHTTP(rw, r)
		// Set status code attribute and span status
		span.SetAttributes(semconv.HTTPStatusCodeKey.Int(rw.status))
		if rw.status >= 500 {
			span.SetStatus(codes.Error, "server error")
		} else {
			span.SetStatus(codes.Ok, "")
		}
		span.End()
	})
}

// statusCapturingResponseWriter captures the status code for tracing
type statusCapturingResponseWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusCapturingResponseWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func securityMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self' 'unsafe-inline' data:")
		w.Header().Set("X-XSS-Protection", "1; mode=block")
		next.ServeHTTP(w, r)
	})
}

func fsSub(fsys embed.FS, dir string) (fs.FS, error) {
	return fs.Sub(fsys, dir)
}
