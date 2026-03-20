package server

import (
	"html/template"
	"net/http"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/sirupsen/logrus"
	"github.com/yourorg/web-pages-analysis/analysis"
	"github.com/yourorg/web-pages-analysis/cache"
)

// NewHandler constructs an http.Handler with routes and middleware using the provided template FS and static FS.
func NewHandler(tmpl *template.Template, staticFS http.FileSystem, c *cache.Cache, analyzer analysis.Analyzer, logger *logrus.Logger) http.Handler {
	h := &handler{tmpl: tmpl, cache: c, analyzer: analyzer, logger: logger}
	mux := http.NewServeMux()
	mux.HandleFunc("/", h.indexHandler)
	mux.HandleFunc("/analyze", h.analyzeHandler)
	mux.Handle("/metrics", promhttp.Handler())
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(staticFS)))

	return mux
}

type handler struct {
	tmpl     *template.Template
	cache    *cache.Cache
	analyzer analysis.Analyzer
	logger   *logrus.Logger
}
