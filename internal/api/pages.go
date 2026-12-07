package api

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"mediahub/internal/database"
	"mediahub/internal/middleware"
)

const pageSize = 24

type page struct {
	Title         string
	Nav           string
	Username      string
	CSRF          string
	Error         string
	Notice        string
	Stats         statsView
	Images        []imageRow
	Folders       []folderRow
	PublicFolders []folderRow
	Page          int
	Filter        string
	HasPrev       bool
	HasNext       bool
	PrevPage      int
	NextPage      int
	APIKeys       []apiKeyRow
	RevealedKey   string
	LoginUser     string
	LoginNext     string
}

type statsView struct {
	Count         string
	Bytes         string
	Reuse         string
	PublicFolders string
}

type imageRow struct {
	ID     string
	Name   string
	URL    string
	MIME   string
	Size   string
	Dims   string
	When   string
	Folder string
	Public bool
	Hash   string
}

type folderRow struct {
	ID      string
	Name    string
	Slug    string
	Public  bool
	Images  int64
	Created string
}

func (s *Server) loginGet(w http.ResponseWriter, r *http.Request) {
	if _, _, err := s.session(r); err == nil {
		http.Redirect(w, r, s.home(r), http.StatusSeeOther)
		return
	}
	s.render(w, "login.html", page{Title: "Entrar", LoginNext: safeNext(r.URL.Query().Get("next")), Notice: loginNotice(r)}, http.StatusOK)
}

func (s *Server) loginPost(w http.ResponseWriter, r *http.Request) {
	if !s.loginLimit.Allow(middleware.ClientIP(r, s.cfg.TrustProxy)) {
		s.render(w, "login.html", page{Title: "Entrar", Error: "muitas tentativas, espere um minuto"}, http.StatusTooManyRequests)
		return
	}
	if err := r.ParseForm(); err != nil {
		s.render(w, "login.html", page{Title: "Entrar", Error: "pedido inválido"}, http.StatusBadRequest)
		return
	}
	next := safeNext(r.FormValue("next"))
	username := strings.ToLower(strings.TrimSpace(r.FormValue("username")))
	password := r.FormValue("password")
	user, hash, err := s.db.UserByUsername(r.Context(), username)
	if err != nil && !errors.Is(err, database.ErrNotFound) {
		log.Printf("login: %v", err)
		http.Error(w, "falha ao entrar", http.StatusInternalServerError)
		return
	}
	if !checkPassword(hash, password, err == nil) {
		s.render(w, "login.html", page{Title: "Entrar", LoginUser: username, LoginNext: next, Error: "usuário ou senha inválidos"}, http.StatusUnauthorized)
		return
	}
	raw, err := randomHex(32)
	if err != nil {
		http.Error(w, "falha ao entrar", http.StatusInternalServerError)
		return
	}
	csrf, err := randomHex(32)
	if err != nil {
		http.Error(w, "falha ao entrar", http.StatusInternalServerError)
		return
	}
	sum := sha256Hex(raw)
	if err := s.db.CreateSession(r.Context(), sum, user.ID, csrf, time.Now().Add(12*time.Hour)); err != nil {
		log.Printf("sessão: %v", err)
		http.Error(w, "falha ao entrar", http.StatusInternalServerError)
		return
	}
	s.setSessionCookie(w, raw)
	if next == "" {
		next = s.home(r)
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	_, csrf, err := s.session(r)
	if err != nil {
		s.clearCookie(w)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if err := r.ParseForm(); err != nil || !s.csrfOK(r, csrf) {
		s.forbid(w)
		return
	}
	if c, err := r.Cookie("mediahub_session"); err == nil {
		_ = s.db.DeleteSession(r.Context(), sha256Hex(c.Value))
	}
	s.clearCookie(w)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	user, csrf, ok := s.requirePage(w, r)
	if !ok {
		return
	}
	s.renderDashboard(w, r, user, csrf, "", http.StatusOK)
}

func (s *Server) uploadPage(w http.ResponseWriter, r *http.Request) {
	user, csrf, ok := s.requirePage(w, r)
	if !ok {
		return
	}
	if !s.uploadLimit.Allow(middleware.ClientIP(r, s.cfg.TrustProxy)) {
		s.renderDashboard(w, r, user, csrf, "limite de envios excedido", http.StatusTooManyRequests)
		return
	}
	slug, file, name, status, msg := s.readUpload(w, r)
	if status != 0 {
		s.renderDashboard(w, r, user, csrf, msg, status)
		return
	}
	defer file.Close()
	if !s.csrfOK(r, csrf) {
		s.forbid(w)
		return
	}
	_, dedup, err := s.store.Put(r.Context(), slug, name, file)
	if err != nil {
		log.Printf("upload: %v", err)
		status, msg = storeStatus(err)
		s.renderDashboard(w, r, user, csrf, msg, status)
		return
	}
	code := "upload"
	if dedup {
		code = "dedup"
	}
	http.Redirect(w, r, "/dashboard?ok="+code, http.StatusSeeOther)
}

func (s *Server) deleteImage(w http.ResponseWriter, r *http.Request) {
	user, csrf, ok := s.requirePage(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil || !s.csrfOK(r, csrf) {
		s.forbid(w)
		return
	}
	if err := s.store.Delete(r.Context(), r.PathValue("id")); err != nil {
		if errors.Is(err, database.ErrNotFound) {
			s.renderDashboard(w, r, user, csrf, "arquivo não encontrado", http.StatusNotFound)
			return
		}
		log.Printf("delete: %v", err)
		s.renderDashboard(w, r, user, csrf, "falha ao excluir", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/dashboard?ok=delete", http.StatusSeeOther)
}

func (s *Server) folders(w http.ResponseWriter, r *http.Request) {
	user, csrf, ok := s.requirePage(w, r)
	if !ok {
		return
	}
	s.renderFolders(w, r, user, csrf, "", http.StatusOK)
}

func (s *Server) createFolder(w http.ResponseWriter, r *http.Request) {
	user, csrf, ok := s.requirePage(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil || !s.csrfOK(r, csrf) {
		s.forbid(w)
		return
	}
	name, slug, err := database.NormalizeFolder(r.FormValue("name"))
	if err != nil {
		s.renderFolders(w, r, user, csrf, "nome de pasta inválido", http.StatusBadRequest)
		return
	}
	var id string
	for i := 0; i < 5; i++ {
		id, err = database.RandomID()
		if err != nil {
			s.renderFolders(w, r, user, csrf, "falha ao criar pasta", http.StatusInternalServerError)
			return
		}
		_, err = s.db.FolderByID(r.Context(), id)
		if errors.Is(err, database.ErrNotFound) {
			err = nil
			break
		}
		if err != nil {
			s.renderFolders(w, r, user, csrf, "falha ao criar pasta", http.StatusInternalServerError)
			return
		}
		id = ""
	}
	if id == "" {
		s.renderFolders(w, r, user, csrf, "falha ao criar pasta", http.StatusInternalServerError)
		return
	}
	if err := s.db.CreateFolder(r.Context(), id, name, slug); err != nil {
		if errors.Is(err, database.ErrDuplicate) {
			s.renderFolders(w, r, user, csrf, "já existe uma pasta com esse nome", http.StatusConflict)
			return
		}
		log.Printf("pasta: %v", err)
		s.renderFolders(w, r, user, csrf, "falha ao criar pasta", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/folders?ok=folder", http.StatusSeeOther)
}

func (s *Server) publishFolder(w http.ResponseWriter, r *http.Request) {
	user, csrf, ok := s.requirePage(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil || !s.csrfOK(r, csrf) {
		s.forbid(w)
		return
	}
	public := r.FormValue("public") == "1"
	if err := s.store.SetFolderPublic(r.Context(), r.PathValue("id"), public); err != nil {
		if errors.Is(err, database.ErrNotFound) {
			s.renderFolders(w, r, user, csrf, "pasta não encontrada", http.StatusNotFound)
			return
		}
		log.Printf("publicar: %v", err)
		s.renderFolders(w, r, user, csrf, "não foi possível atualizar a pasta", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/folders?ok=publish", http.StatusSeeOther)
}

func (s *Server) deleteFolder(w http.ResponseWriter, r *http.Request) {
	user, csrf, ok := s.requirePage(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil || !s.csrfOK(r, csrf) {
		s.forbid(w)
		return
	}
	id := r.PathValue("id")
	if !database.ValidID(id) {
		s.renderFolders(w, r, user, csrf, "pasta não encontrada", http.StatusNotFound)
		return
	}
	if err := s.db.DeleteFolder(r.Context(), id); err != nil {
		if errors.Is(err, database.ErrNotFound) {
			s.renderFolders(w, r, user, csrf, "a pasta não está vazia ou não existe", http.StatusConflict)
			return
		}
		s.renderFolders(w, r, user, csrf, "falha ao excluir pasta", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/folders?ok=folder", http.StatusSeeOther)
}

func (s *Server) renderDashboard(w http.ResponseWriter, r *http.Request, user database.User, csrf, errMsg string, status int) {
	data, err := s.dashboardPage(r, user, csrf)
	if err != nil {
		log.Printf("painel: %v", err)
		http.Error(w, "falha ao carregar", http.StatusInternalServerError)
		return
	}
	data.Error = errMsg
	if status == 0 {
		status = http.StatusOK
	}
	s.render(w, "dashboard.html", data, status)
}

func (s *Server) renderFolders(w http.ResponseWriter, r *http.Request, user database.User, csrf, errMsg string, status int) {
	data, err := s.folderPage(r, user, csrf)
	if err != nil {
		log.Printf("pastas: %v", err)
		http.Error(w, "falha ao carregar", http.StatusInternalServerError)
		return
	}
	data.Error = errMsg
	if status == 0 {
		status = http.StatusOK
	}
	s.render(w, "folders.html", data, status)
}

func (s *Server) dashboardPage(r *http.Request, user database.User, csrf string) (page, error) {
	filter := r.URL.Query().Get("folder")
	if filter != "" && !database.ValidSlug(filter) {
		filter = ""
	}
	pageN, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if pageN < 1 {
		pageN = 1
	}
	offset := (pageN - 1) * pageSize
	images, err := s.db.ListImages(r.Context(), filter, pageSize+1, offset)
	if err != nil {
		return page{}, err
	}
	hasNext := len(images) > pageSize
	if hasNext {
		images = images[:pageSize]
	}
	folders, err := s.db.ListFolders(r.Context())
	if err != nil {
		return page{}, err
	}
	stats, err := s.db.Stats(r.Context())
	if err != nil {
		return page{}, err
	}
	rows := make([]imageRow, 0, len(images))
	for _, img := range images {
		hash := img.Hash
		if len(hash) > 12 {
			hash = hash[:12] + "…"
		}
		rows = append(rows, imageRow{
			ID:     img.ID,
			Name:   img.OriginalName,
			URL:    s.imageURL(img),
			MIME:   img.MIME,
			Size:   formatBytes(img.Size),
			Dims:   dims(img.Width, img.Height),
			When:   img.UploadedAt.Local().Format("02/01/2006 15:04"),
			Folder: img.FolderName,
			Public: img.Public && s.imageURL(img) != "",
			Hash:   hash,
		})
	}
	p := page{
		Title:    "Imagens",
		Nav:      "dash",
		Username: user.Username,
		CSRF:     csrf,
		Notice:   notice(r),
		Stats:    viewStats(stats),
		Images:   rows,
		Folders:  viewFolders(folders),
		Page:     pageN,
		Filter:   filter,
		HasPrev:  pageN > 1,
		HasNext:  hasNext,
		PrevPage: pageN - 1,
		NextPage: pageN + 1,
	}
	for _, f := range p.Folders {
		if f.Public {
			p.PublicFolders = append(p.PublicFolders, f)
		}
	}
	return p, nil
}

func (s *Server) folderPage(r *http.Request, user database.User, csrf string) (page, error) {
	folders, err := s.db.ListFolders(r.Context())
	if err != nil {
		return page{}, err
	}
	stats, err := s.db.Stats(r.Context())
	if err != nil {
		return page{}, err
	}
	return page{
		Title:    "Pastas",
		Nav:      "folders",
		Username: user.Username,
		CSRF:     csrf,
		Notice:   notice(r),
		Stats:    viewStats(stats),
		Folders:  viewFolders(folders),
	}, nil
}

func viewFolders(folders []database.Folder) []folderRow {
	out := make([]folderRow, 0, len(folders))
	for _, f := range folders {
		out = append(out, folderRow{
			ID:      f.ID,
			Name:    f.Name,
			Slug:    f.Slug,
			Public:  f.Public,
			Images:  f.Images,
			Created: f.CreatedAt.Local().Format("02/01/2006"),
		})
	}
	return out
}

func viewStats(s database.Stats) statsView {
	return statsView{
		Count:         strconv.FormatInt(s.Count, 10),
		Bytes:         formatBytes(s.Bytes),
		Reuse:         strconv.FormatInt(s.Reuse, 10),
		PublicFolders: strconv.FormatInt(s.PublicFolders, 10),
	}
}

func loginNotice(r *http.Request) string {
	if r.URL.Query().Get("ok") == "password" {
		return "Senha alterada. Entre novamente."
	}
	return ""
}

func notice(r *http.Request) string {
	switch r.URL.Query().Get("ok") {
	case "upload":
		return "Imagem publicada."
	case "dedup":
		return "O mesmo arquivo já estava armazenado. O link público foi reutilizado."
	case "delete":
		return "Arquivo excluído."
	case "folder":
		return "Pastas atualizadas."
	case "publish":
		return "Publicação da pasta atualizada."
	default:
		return ""
	}
}

func formatBytes(n int64) string {
	if n < 0 {
		n = 0
	}
	f := float64(n)
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}

func dims(w, h int) string {
	if w <= 0 || h <= 0 {
		return "—"
	}
	return fmt.Sprintf("%d × %d", w, h)
}

func sha256Hex(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}

var (
	dummyOnce sync.Once
	dummyHash []byte
)

func checkPassword(hash, password string, exists bool) bool {
	if !exists {
		dummyOnce.Do(func() {
			dummyHash, _ = bcrypt.GenerateFromPassword([]byte("mediahub-not-a-real-password"), 12)
		})
		hash = string(dummyHash)
	}
	ok := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
	return ok && exists
}
