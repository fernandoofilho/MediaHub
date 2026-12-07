package api

import (
	"errors"
	"log"
	"net/http"
	"strconv"

	"golang.org/x/crypto/bcrypt"

	"mediahub/internal/config"
	"mediahub/internal/database"
)

type apiKeyRow struct {
	ID      int64
	Prefix  string
	Created string
}

func (s *Server) profileGet(w http.ResponseWriter, r *http.Request) {
	user, csrf, ok := s.requirePage(w, r)
	if !ok {
		return
	}
	s.render(w, "profile.html", s.basePage(user, csrf, "profile", "Perfil", "", r), http.StatusOK)
}

func (s *Server) profilePost(w http.ResponseWriter, r *http.Request) {
	user, csrf, ok := s.requirePage(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil || !s.csrfOK(r, csrf) {
		s.forbid(w)
		return
	}
	username, err := config.NormalizeUsername(r.FormValue("username"))
	if err != nil {
		s.render(w, "profile.html", s.basePage(user, csrf, "profile", "Perfil", "usuário inválido", r), http.StatusBadRequest)
		return
	}
	password := r.FormValue("password")
	_, hash, err := s.db.UserByID(r.Context(), user.ID)
	if err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		s.render(w, "profile.html", s.basePage(user, csrf, "profile", "Perfil", "senha atual inválida", r), http.StatusUnauthorized)
		return
	}
	if username == user.Username {
		http.Redirect(w, r, "/profile?ok=profile", http.StatusSeeOther)
		return
	}
	if err := s.db.SetUsername(r.Context(), user.ID, username); err != nil {
		if errors.Is(err, database.ErrDuplicate) {
			s.render(w, "profile.html", s.basePage(user, csrf, "profile", "Perfil", "esse usuário já existe", r), http.StatusConflict)
			return
		}
		log.Printf("perfil: %v", err)
		s.render(w, "profile.html", s.basePage(user, csrf, "profile", "Perfil", "falha ao atualizar", r), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/profile?ok=profile", http.StatusSeeOther)
}

func (s *Server) securityGet(w http.ResponseWriter, r *http.Request) {
	user, csrf, ok := s.requirePage(w, r)
	if !ok {
		return
	}
	s.render(w, "security.html", s.basePage(user, csrf, "security", "Segurança", "", r), http.StatusOK)
}

func (s *Server) securityPost(w http.ResponseWriter, r *http.Request) {
	user, csrf, ok := s.requirePage(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil || !s.csrfOK(r, csrf) {
		s.forbid(w)
		return
	}
	current := r.FormValue("current")
	next := r.FormValue("password")
	confirm := r.FormValue("confirm")
	_, hash, err := s.db.UserByID(r.Context(), user.ID)
	if err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(current)) != nil {
		s.render(w, "security.html", s.basePage(user, csrf, "security", "Segurança", "senha atual inválida", r), http.StatusUnauthorized)
		return
	}
	if next != confirm {
		s.render(w, "security.html", s.basePage(user, csrf, "security", "Segurança", "as senhas não conferem", r), http.StatusBadRequest)
		return
	}
	if err := config.ValidatePassword(user.Username, next); err != nil {
		s.render(w, "security.html", s.basePage(user, csrf, "security", "Segurança", err.Error(), r), http.StatusBadRequest)
		return
	}
	passHash, err := bcrypt.GenerateFromPassword([]byte(next), 12)
	if err != nil {
		http.Error(w, "falha ao atualizar", http.StatusInternalServerError)
		return
	}
	if err := s.db.SetPassword(r.Context(), user.ID, string(passHash)); err != nil {
		log.Printf("senha: %v", err)
		s.render(w, "security.html", s.basePage(user, csrf, "security", "Segurança", "falha ao atualizar", r), http.StatusInternalServerError)
		return
	}
	s.clearCookie(w)
	http.Redirect(w, r, "/login?ok=password", http.StatusSeeOther)
}

func (s *Server) apiKeysGet(w http.ResponseWriter, r *http.Request) {
	user, csrf, ok := s.requirePage(w, r)
	if !ok {
		return
	}
	data, err := s.apiKeysPage(r, user, csrf)
	if err != nil {
		log.Printf("api keys: %v", err)
		http.Error(w, "falha ao carregar", http.StatusInternalServerError)
		return
	}
	s.render(w, "api_keys.html", data, http.StatusOK)
}

func (s *Server) apiKeysCreate(w http.ResponseWriter, r *http.Request) {
	user, csrf, ok := s.requirePage(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil || !s.csrfOK(r, csrf) {
		s.forbid(w)
		return
	}
	raw, prefix, hash, err := config.APIKeyMaterial()
	if err != nil {
		http.Error(w, "falha ao gerar", http.StatusInternalServerError)
		return
	}
	if _, err := s.db.InsertAPIKey(r.Context(), prefix, hash); err != nil {
		log.Printf("api key: %v", err)
		data, derr := s.apiKeysPage(r, user, csrf)
		if derr != nil {
			http.Error(w, "falha ao gerar", http.StatusInternalServerError)
			return
		}
		data.Error = "não foi possível criar a chave"
		s.render(w, "api_keys.html", data, http.StatusInternalServerError)
		return
	}
	data, err := s.apiKeysPage(r, user, csrf)
	if err != nil {
		http.Error(w, "falha ao carregar", http.StatusInternalServerError)
		return
	}
	data.RevealedKey = raw
	data.Notice = "Nova API key criada. Copie agora; ela não volta a ser exibida."
	s.render(w, "api_keys.html", data, http.StatusOK)
}

func (s *Server) apiKeysDelete(w http.ResponseWriter, r *http.Request) {
	_, csrf, ok := s.requirePage(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil || !s.csrfOK(r, csrf) {
		s.forbid(w)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		s.forbid(w)
		return
	}
	if err := s.db.DeleteAPIKey(r.Context(), id); err != nil {
		user, _, _ := s.session(r)
		data, derr := s.apiKeysPage(r, user, csrf)
		if derr != nil {
			http.Error(w, "falha ao excluir", http.StatusInternalServerError)
			return
		}
		switch {
		case errors.Is(err, database.ErrLastAPIKey):
			data.Error = "mantenha ao menos uma api key ativa"
			s.render(w, "api_keys.html", data, http.StatusConflict)
		case errors.Is(err, database.ErrNotFound):
			data.Error = "chave não encontrada"
			s.render(w, "api_keys.html", data, http.StatusNotFound)
		default:
			data.Error = "falha ao excluir"
			s.render(w, "api_keys.html", data, http.StatusInternalServerError)
		}
		return
	}
	http.Redirect(w, r, "/api-keys?ok=deleted", http.StatusSeeOther)
}

func (s *Server) apiKeysPage(r *http.Request, user database.User, csrf string) (page, error) {
	keys, err := s.db.ListAPIKeys(r.Context())
	if err != nil {
		return page{}, err
	}
	rows := make([]apiKeyRow, 0, len(keys))
	for _, k := range keys {
		prefix := k.Prefix + "…"
		rows = append(rows, apiKeyRow{
			ID:      k.ID,
			Prefix:  prefix,
			Created: k.CreatedAt.Local().Format("02/01/2006 15:04"),
		})
	}
	p := s.basePage(user, csrf, "apikeys", "API Keys", "", r)
	p.APIKeys = rows
	return p, nil
}

func (s *Server) basePage(user database.User, csrf, nav, title, errMsg string, r *http.Request) page {
	return page{
		Title:    title,
		Nav:      nav,
		Username: user.Username,
		CSRF:     csrf,
		Error:    errMsg,
		Notice:   accountNotice(r),
	}
}

func accountNotice(r *http.Request) string {
	switch r.URL.Query().Get("ok") {
	case "profile":
		return "Perfil atualizado."
	case "password":
		return "Senha alterada. Entre novamente."
	case "created":
		return "Nova API key criada. Copie agora; ela não volta a ser exibida."
	case "deleted":
		return "API key removida."
	default:
		return notice(r)
	}
}
