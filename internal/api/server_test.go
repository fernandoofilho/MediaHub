package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"mediahub/internal/config"
	"mediahub/internal/database"
	"mediahub/internal/middleware"
	"mediahub/internal/storage"
	"mediahub/web"
)

func TestPanelAndUpload(t *testing.T) {
	srv, key := provisionServer(t)
	handler := srv.Handler()

	login := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader("username=admin&password=mediahub-pass"))
	login.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	login.RemoteAddr = "192.0.2.8:1000"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, login)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/folders" {
		t.Fatalf("login %d %s", rec.Code, rec.Header().Get("Location"))
	}
	cookie := rec.Result().Cookies()
	if len(cookie) == 0 {
		t.Fatal("sem sessão")
	}

	page := getAuth(t, handler, cookie, "/folders")
	if !strings.Contains(page, "Pastas") {
		t.Fatal(page)
	}
	csrf := csrfToken(t, page)
	create := postAuth(t, handler, cookie, "/folders", strings.NewReader("csrf="+csrf+"&name=Campanha"), "application/x-www-form-urlencoded")
	if create != http.StatusSeeOther {
		t.Fatalf("criar pasta %d", create)
	}
	page = getAuth(t, handler, cookie, "/folders")
	csrf = csrfToken(t, page)
	id := folderID(t, page)
	pub := postAuth(t, handler, cookie, "/folders/"+id+"/public", strings.NewReader("csrf="+csrf+"&public=1"), "application/x-www-form-urlencoded")
	if pub != http.StatusSeeOther {
		t.Fatalf("publicar %d", pub)
	}

	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	if err := w.WriteField("folder", "campanha"); err != nil {
		t.Fatal(err)
	}
	part, err := w.CreateFormFile("file", "../../etc/passwd.png")
	if err != nil {
		t.Fatal(err)
	}
	png := samplePNG(t)
	if _, err := part.Write(png); err != nil {
		t.Fatal(err)
	}
	w.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/images", &body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("X-API-Key", key)
	req.RemoteAddr = "192.0.2.9:1000"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload %d %s", rec.Code, rec.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	url, _ := payload["url"].(string)
	if !strings.Contains(url, "/i/") || strings.Contains(url, "passwd") {
		t.Fatal(payload)
	}
	if payload["deduplicated"] != false || payload["width"] != float64(1) {
		t.Fatal(payload)
	}

	body.Reset()
	w = multipart.NewWriter(&body)
	_ = w.WriteField("folder", "../x")
	part, _ = w.CreateFormFile("file", "a.png")
	_, _ = part.Write(png)
	w.Close()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/images", &body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("X-API-Key", key)
	req.RemoteAddr = "192.0.2.9:1000"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("traversal %d %s", rec.Code, rec.Body.String())
	}

	dash := getAuth(t, handler, cookie, "/dashboard")
	if !strings.Contains(dash, "Copiar URL") || !strings.Contains(dash, url) || !strings.Contains(dash, "1 × 1") {
		t.Fatal(dash)
	}

	noKey := httptest.NewRequest(http.MethodPost, "/api/v1/images", strings.NewReader("x"))
	noKey.RemoteAddr = "192.0.2.10:1000"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, noKey)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("sem chave %d", rec.Code)
	}
}

func TestProtectedRoutesRequireSession(t *testing.T) {
	srv, _ := provisionServer(t)
	handler := srv.Handler()
	paths := []string{"/dashboard", "/folders", "/api-keys", "/profile", "/security"}
	for _, path := range paths {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "/login") {
			t.Fatalf("%s %d %s", path, rec.Code, rec.Header().Get("Location"))
		}
	}
}

func TestUploadRateLimit(t *testing.T) {
	srv, key := provisionServer(t)
	srv.uploadLimit = middleware.NewLimiter(1, time.Minute)
	handler := srv.Handler()
	publishCampanha(t, handler)
	code1 := uploadPNG(t, handler, key, "192.0.2.20:1", "campanha")
	code2 := uploadPNG(t, handler, key, "192.0.2.20:1", "campanha")
	if code1 != http.StatusCreated && code1 != http.StatusOK {
		t.Fatalf("primeiro %d", code1)
	}
	if code2 != http.StatusTooManyRequests {
		t.Fatalf("segundo %d", code2)
	}
}

func provisionServer(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Config{DataDir: dir, Addr: ":8080", PublicBase: "http://127.0.0.1:8080", ServeFiles: true, UploadMax: 1 << 20, UploadRate: 30}
	var out bytes.Buffer
	if err := config.Provision(cfg, strings.NewReader("admin\nmediahub-pass\nmediahub-pass\nhttp://127.0.0.1:8080\n"), &out, false); err != nil {
		t.Fatal(err)
	}
	key := ""
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.HasPrefix(line, "API key: ") {
			key = strings.TrimPrefix(line, "API key: ")
		}
	}
	if !strings.HasPrefix(key, "mh_") {
		t.Fatal(out.String())
	}
	db, err := database.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	store, err := storage.New(db, dir, cfg.UploadMax)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(cfg, db, store, web.Files)
	if err != nil {
		t.Fatal(err)
	}
	return srv, key
}

func publishCampanha(t *testing.T, handler http.Handler) {
	t.Helper()
	login := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader("username=admin&password=mediahub-pass"))
	login.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	login.RemoteAddr = "192.0.2.30:1"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, login)
	cookie := rec.Result().Cookies()
	page := getAuth(t, handler, cookie, "/folders")
	csrf := csrfToken(t, page)
	if postAuth(t, handler, cookie, "/folders", strings.NewReader("csrf="+csrf+"&name=Campanha"), "application/x-www-form-urlencoded") != http.StatusSeeOther {
		t.Fatal("criar")
	}
	page = getAuth(t, handler, cookie, "/folders")
	if postAuth(t, handler, cookie, "/folders/"+folderID(t, page)+"/public", strings.NewReader("csrf="+csrfToken(t, page)+"&public=1"), "application/x-www-form-urlencoded") != http.StatusSeeOther {
		t.Fatal("publicar")
	}
}

func uploadPNG(t *testing.T, handler http.Handler, key, addr, folder string) int {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	_ = w.WriteField("folder", folder)
	part, err := w.CreateFormFile("file", "a.png")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(samplePNG(t))
	w.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/images", &body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("X-API-Key", key)
	req.RemoteAddr = addr
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec.Code
}

func getAuth(t *testing.T, handler http.Handler, cookies []*http.Cookie, path string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.RemoteAddr = "192.0.2.8:1000"
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s %d", path, rec.Code)
	}
	b, _ := io.ReadAll(rec.Body)
	return string(b)
}

func postAuth(t *testing.T, handler http.Handler, cookies []*http.Cookie, path string, body io.Reader, contentType string) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, body)
	req.Header.Set("Content-Type", contentType)
	req.RemoteAddr = "192.0.2.8:1000"
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec.Code
}

func csrfToken(t *testing.T, page string) string {
	t.Helper()
	m := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindStringSubmatch(page)
	if len(m) != 2 {
		t.Fatal("csrf ausente")
	}
	return m[1]
}

func folderID(t *testing.T, page string) string {
	t.Helper()
	m := regexp.MustCompile(`/folders/([0-9a-hjkmnp-tvwxyz]{16})/public`).FindStringSubmatch(page)
	if len(m) != 2 {
		t.Fatal("id ausente")
	}
	return m[1]
}

func samplePNG(t *testing.T) []byte {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
