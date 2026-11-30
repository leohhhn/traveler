// Package web serves the pages and the JSON API.
package web

import (
	"bytes"
	"compress/gzip"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/leohhhn/traveler/internal/geo"
	"github.com/leohhhn/traveler/internal/store"
	"github.com/leohhhn/traveler/internal/travel"
)

//go:embed templates/*.html
var templates embed.FS

var pageNames = []string{"globe", "places", "trips", "trip", "tripform", "error"}

// Config holds what the server needs.
type Config struct {
	Store  *store.Store
	Geo    *geo.Data
	Static fs.FS            // contains the "static" directory
	Hosts  []string         // accepted Host header values
	Now    func() time.Time // defaults to time.Now
	Log    *slog.Logger     // defaults to slog.Default
}

type server struct {
	Config
	pages  map[string]*template.Template
	panel  *template.Template
	shapes []byte // uncompressed GeoJSON
}

// New builds the HTTP handler.
func New(cfg Config) (http.Handler, error) {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	s := &server{Config: cfg, pages: map[string]*template.Template{}}
	for _, name := range pageNames {
		t, err := template.ParseFS(templates, "templates/layout.html", "templates/"+name+".html")
		if err != nil {
			return nil, err
		}
		s.pages[name] = t
	}
	var err error
	if s.panel, err = template.ParseFS(templates, "templates/panel.html"); err != nil {
		return nil, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(geo.ShapesGzip))
	if err != nil {
		return nil, err
	}
	if s.shapes, err = io.ReadAll(zr); err != nil {
		return nil, err
	}
	static, err := fs.Sub(cfg.Static, "static")
	if err != nil {
		return nil, err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.page(s.globePage))
	mux.HandleFunc("GET /places", s.page(s.placesPage))
	mux.HandleFunc("GET /trips", s.page(s.tripsPage))
	mux.HandleFunc("GET /trips/new", s.page(s.newTripPage))
	mux.HandleFunc("GET /trips/{id}", s.page(s.tripPage))
	mux.HandleFunc("GET /trips/{id}/edit", s.page(s.editTripPage))
	mux.HandleFunc("GET /panel", s.page(s.panelFragment))

	mux.HandleFunc("GET /api/map", s.api(s.mapState))
	mux.HandleFunc("GET /api/search", s.api(s.search))
	mux.HandleFunc("GET /api/cities", s.api(s.cities))
	mux.HandleFunc("GET /api/trips/{id}", s.api(s.tripPlaces))
	mux.HandleFunc("POST /api/places/mark", s.api(s.mark))
	mux.HandleFunc("POST /api/trips", s.api(s.saveTrip))
	mux.HandleFunc("PUT /api/trips/{id}", s.api(s.saveTrip))
	mux.HandleFunc("DELETE /api/trips/{id}", s.api(s.deleteTrip))
	mux.HandleFunc("GET /api/export", s.api(s.export))
	mux.HandleFunc("POST /api/import", s.api(s.importBackup))

	mux.HandleFunc("GET /geo/countries.geojson", s.countryShapes)
	files := http.StripPrefix("/static/", http.FileServerFS(static))
	mux.HandleFunc("GET /static/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") { // no directory listings
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})
	return secure(cfg.Hosts, mux), nil
}

// statusOf maps an error to an HTTP status and a message that is safe to show.
func (s *server) statusOf(r *http.Request, err error) (int, string) {
	var tooLarge *http.MaxBytesError
	switch {
	case errors.Is(err, store.ErrNotFound):
		return http.StatusNotFound, "not found"
	case errors.Is(err, store.ErrStale):
		return http.StatusConflict, "the data changed after this page was loaded; reload the page and try again"
	case errors.As(err, &tooLarge):
		return http.StatusRequestEntityTooLarge, "the request is too large"
	case errors.Is(err, travel.ErrInvalid):
		return http.StatusBadRequest, strings.TrimPrefix(err.Error(), travel.ErrInvalid.Error()+": ")
	}
	s.Log.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	if errors.Is(err, store.ErrBackup) {
		return http.StatusInternalServerError,
			"nothing was imported: a copy of the current data could not be saved; see the server log"
	}
	return http.StatusInternalServerError, "something went wrong; see the server log"
}

type handler func(w http.ResponseWriter, r *http.Request) error

// page wraps a handler that renders HTML.
func (s *server) page(h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := h(w, r); err != nil {
			status, msg := s.statusOf(r, err)
			if err := s.render(w, status, "error", view{Title: "Error", Data: msg}); err != nil {
				s.Log.Error("render error page", "error", err)
				http.Error(w, msg, status)
			}
		}
	}
}

// api wraps a handler that answers with JSON.
func (s *server) api(h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := h(w, r); err != nil {
			status, msg := s.statusOf(r, err)
			writeJSON(w, status, map[string]string{"error": msg})
		}
	}
}

// view is the data every page template receives.
type view struct {
	Title string
	Nav   string
	Data  any
}

// render executes into a buffer first, so a template error never produces a
// half-written page.
func (s *server) render(w http.ResponseWriter, status int, name string, v view) error {
	return execute(w, status, s.pages[name], "layout", v)
}

func execute(w http.ResponseWriter, status int, t *template.Template, name string, data any) error {
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, name, data); err != nil {
		return fmt.Errorf("template %s: %w", name, err)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes()) // the client has gone away if this fails
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // the client has gone away if this fails
}

func (s *server) countryShapes(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/geo+json")
	w.Header().Set("Cache-Control", "max-age=3600")
	w.Header().Set("Vary", "Accept-Encoding")
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(geo.ShapesGzip)
		return
	}
	_, _ = w.Write(s.shapes)
}
