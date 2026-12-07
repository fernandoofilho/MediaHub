package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"html/template"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"mediahub/internal/config"
	"mediahub/internal/database"
	"mediahub/internal/middleware"
	"mediahub/internal/storage"
)

const sessionCookie = "mediahub_session"

type Server struct {
	cfg         config.Config
	db          *database.DB
	store       *storage.Store
	files       fs.FS
	tpl         *template.Template
	storedBase  string
	uploadLimit *middleware.Limiter
	loginLimit  *middleware.Limiter
}

func New(cfg config.Config, db *database.DB, store *storage.Store, files fs.FS) (*Server, error) {
	tpl, err := template.ParseFS(files, "templates/*.html")
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(cfg.PublicBase, "/")
	if base == "" {
		v, err := db.Meta(context.Background(), "public_base")
		if err != nil && !errors.Is(err, database.ErrNotFound) {
			return nil, err
		}
		base = strings.TrimRight(v, "/")
	}
	rate := cfg.UploadRate
	if rate <= 0 {
		rate = 30
	}
	return &Server{
		cfg:         cfg,
		db:          db,
		store:       store,
		files:       files,
		tpl:         tpl,
		storedBase:  base,
		uploadLimit: middleware.NewLimiter(rate, time.Minute),
		loginLimit:  middleware.NewLimiter(8, time.Minute),
	}, nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if _, _, err := s.session(r); err != nil {
			s.clearStaleSession(w, r)
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, s.home(r), http.StatusFound)
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /static/app.css", s.asset)
	mux.HandleFunc("GET /static/app.js", s.asset)
	mux.HandleFunc("GET /login", s.loginGet)
	mux.HandleFunc("POST /login", s.loginPost)
	mux.HandleFunc("POST /logout", s.withAuth(s.logout))
	mux.HandleFunc("GET /dashboard", s.withAuth(s.dashboard))
	mux.HandleFunc("POST /dashboard/upload", s.withAuth(s.uploadPage))
	mux.HandleFunc("POST /dashboard/images/{id}/delete", s.withAuth(s.deleteImage))
	mux.HandleFunc("GET /folders", s.withAuth(s.folders))
	mux.HandleFunc("POST /folders", s.withAuth(s.createFolder))
	mux.HandleFunc("POST /folders/{id}/public", s.withAuth(s.publishFolder))
	mux.HandleFunc("POST /folders/{id}/delete", s.withAuth(s.deleteFolder))
	mux.HandleFunc("GET /api-keys", s.withAuth(s.apiKeysGet))
	mux.HandleFunc("POST /api-keys", s.withAuth(s.apiKeysCreate))
	mux.HandleFunc("POST /api-keys/{id}/delete", s.withAuth(s.apiKeysDelete))
	mux.HandleFunc("GET /profile", s.withAuth(s.profileGet))
	mux.HandleFunc("POST /profile", s.withAuth(s.profilePost))
	mux.HandleFunc("GET /security", s.withAuth(s.securityGet))
	mux.HandleFunc("POST /security", s.withAuth(s.securityPost))
	mux.HandleFunc("POST /api/v1/images", s.uploadAPI)
	mux.HandleFunc("DELETE /api/v1/images/{id}", s.deleteAPI)
	if s.cfg.ServeFiles {
		mux.HandleFunc("GET /i/{name}", s.serveImage)
		mux.HandleFunc("HEAD /i/{name}", s.serveImage)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		middleware.ApplySecurity(w, s.baseURL())
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) baseURL() string {
	if s.cfg.PublicBase != "" {
		return strings.TrimRight(s.cfg.PublicBase, "/")
	}
	return s.storedBase
}

func (s *Server) imageURL(img database.Image) string {
	if !img.Public {
		return ""
	}
	return s.baseURL() + "/i/" + img.ID + img.Ext
}

func (s *Server) asset(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/static/")
	if name != "app.css" && name != "app.js" {
		http.NotFound(w, r)
		return
	}
	b, err := fs.ReadFile(s.files, "static/"+name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if strings.HasSuffix(name, ".css") {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	} else {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(b)
}

func (s *Server) serveImage(w http.ResponseWriter, r *http.Request) {
	full, err := s.store.PublicPath(r.PathValue("name"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, full)
}

func (s *Server) session(r *http.Request) (database.User, string, error) {
	raw := s.sessionToken(r)
	if raw == "" {
		return database.User{}, "", database.ErrNotFound
	}
	sum := sha256.Sum256([]byte(raw))
	return s.db.Session(r.Context(), hex.EncodeToString(sum[:]))
}

func (s *Server) sessionToken(r *http.Request) string {
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		return c.Value
	}
	if c, err := r.Cookie("staticbox_session"); err == nil && c.Value != "" {
		return c.Value
	}
	return ""
}

func (s *Server) requirePage(w http.ResponseWriter, r *http.Request) (database.User, string, bool) {
	user, csrf, err := s.session(r)
	if err != nil {
		s.clearStaleSession(w, r)
		loc := "/login"
		if next := safeNext(r.URL.Path); next != "" && r.Method == http.MethodGet {
			loc += "?next=" + url.QueryEscape(next)
		}
		http.Redirect(w, r, loc, http.StatusSeeOther)
		return database.User{}, "", false
	}
	return user, csrf, true
}

func (s *Server) clearStaleSession(w http.ResponseWriter, r *http.Request) {
	if raw := s.sessionToken(r); raw != "" {
		sum := sha256.Sum256([]byte(raw))
		_ = s.db.DeleteSession(r.Context(), hex.EncodeToString(sum[:]))
	}
	s.clearCookie(w)
}

func safeNext(path string) string {
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.Contains(path, "\\") {
		return ""
	}
	switch path {
	case "/login", "/healthz":
		return ""
	}
	return path
}

func (s *Server) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := s.requirePage(w, r); !ok {
			return
		}
		next(w, r)
	}
}

func (s *Server) csrfOK(r *http.Request, csrf string) bool {
	sent := r.FormValue("csrf")
	if sent == "" || csrf == "" || len(sent) != len(csrf) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(sent), []byte(csrf)) == 1
}

func (s *Server) setSessionCookie(w http.ResponseWriter, raw string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    raw,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   s.secureCookie(),
		MaxAge:   12 * 3600,
	})
}

func (s *Server) clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   s.secureCookie(),
		MaxAge:   -1,
	})
}

func (s *Server) secureCookie() bool {
	secure := strings.TrimSpace(os.Getenv("MEDIAHUB_SECURE_COOKIE"))
	if secure == "" {
		secure = strings.TrimSpace(os.Getenv("STATICBOX_SECURE_COOKIE"))
	}
	switch strings.ToLower(secure) {
	case "1", "true", "yes":
		return true
	case "0", "false", "no":
		return false
	}
	return strings.HasPrefix(s.baseURL(), "https://")
}

func (s *Server) apiKeyOK(r *http.Request) bool {
	raw := strings.TrimSpace(r.Header.Get("X-API-Key"))
	if raw == "" {
		auth := r.Header.Get("Authorization")
		if rest, ok := strings.CutPrefix(auth, "Bearer "); ok {
			raw = strings.TrimSpace(rest)
		}
	}
	if raw == "" {
		return false
	}
	sum := sha256.Sum256([]byte(raw))
	ok, err := s.db.ValidAPIKey(r.Context(), hex.EncodeToString(sum[:]))
	return err == nil && ok
}

func (s *Server) home(r *http.Request) string {
	n, err := s.db.CountPublicFolders(r.Context())
	if err != nil || n == 0 {
		return "/folders"
	}
	return "/dashboard"
}

func (s *Server) forbid(w http.ResponseWriter) {
	http.Error(w, "pedido recusado", http.StatusForbidden)
}

func (s *Server) render(w http.ResponseWriter, name string, data any, status int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := s.tpl.ExecuteTemplate(w, name, data); err != nil {
		log.Printf("template %s: %v", name, err)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := newJSON(w)
	_ = enc.Encode(v)
}

func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
