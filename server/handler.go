package server

import (
	"errors"
	"net/http"

	"github.com/yourorg/web-pages-analysis/analysis"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.17.0"
)

func (h *handler) indexHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if err := h.tmpl.ExecuteTemplate(w, "index.html", nil); err != nil {
		h.logger.WithError(err).Error("template exec")
		w.WriteHeader(http.StatusInternalServerError)
	}
}

// AnalyzeResponse is used to pass either a result or an error to the template.
type AnalyzeResponse struct {
	Result *analysis.Result
	Error  string
}

func (h *handler) analyzeHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	url := r.FormValue("url")
	if url == "" {
		w.WriteHeader(http.StatusBadRequest)
		resp := AnalyzeResponse{Error: "Missing URL. Please provide a URL to analyze."}
		if err := h.tmpl.ExecuteTemplate(w, "result.html", resp); err != nil {
			h.logger.WithError(err).WithField("url", url).Error("template exec")
			w.WriteHeader(http.StatusInternalServerError)
		}
		return
	}

	ctx := r.Context()
	tracer := otel.Tracer("web-pages-analysis")
	ctx, span := tracer.Start(ctx, "AnalyzeURL")
	defer span.End()
	span.SetAttributes(
		semconv.HTTPMethodKey.String(r.Method),
		semconv.HTTPTargetKey.String(r.URL.Path),
		semconv.HTTPRouteKey.String(r.URL.Path),
		semconv.HTTPUserAgentKey.String(r.UserAgent()),
		semconv.NetHostNameKey.String(r.Host),
	)

	res, err := h.analyzer.Analyze(ctx, url)
	if err != nil {
		h.logger.WithError(err).WithField("url", url).Warn("analysis error")
		span.SetStatus(codes.Error, "analysis error")
		span.SetAttributes(semconv.HTTPStatusCodeKey.Int(http.StatusInternalServerError))
		var msg string
		var status int
		if errors.Is(err, analysis.ErrInvalidRequest) {
			msg = err.Error()
			status = http.StatusBadRequest
		} else if errors.Is(err, analysis.ErrUpstream) {
			msg = "Upstream analysis error. Please try again later."
			status = http.StatusBadGateway
		} else {
			msg = "Internal error. Please try again later."
			status = http.StatusInternalServerError
		}
		w.WriteHeader(status)
		resp := AnalyzeResponse{Error: msg}
		if err := h.tmpl.ExecuteTemplate(w, "result.html", resp); err != nil {
			h.logger.WithError(err).WithField("url", url).Error("template exec")
			w.WriteHeader(http.StatusInternalServerError)
		}
		return
	}
	span.SetStatus(codes.Ok, "")
	span.SetAttributes(semconv.HTTPStatusCodeKey.Int(http.StatusOK))
	resp := AnalyzeResponse{Result: res}
	if err := h.tmpl.ExecuteTemplate(w, "result.html", resp); err != nil {
		h.logger.WithError(err).WithField("url", url).Error("template exec")
		w.WriteHeader(http.StatusInternalServerError)
	}
}
