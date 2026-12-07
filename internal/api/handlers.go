package api

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"mediahub/internal/database"
	"mediahub/internal/middleware"
	"mediahub/internal/storage"
)

func newJSON(w io.Writer) *json.Encoder {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(true)
	return enc
}

func (s *Server) uploadAPI(w http.ResponseWriter, r *http.Request) {
	if !s.uploadLimit.Allow(middleware.ClientIP(r, s.cfg.TrustProxy)) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "limite de envios excedido"})
		return
	}
	if !s.apiKeyOK(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "api key inválida"})
		return
	}
	slug, file, name, status, msg := s.readUpload(w, r)
	if status != 0 {
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	defer file.Close()
	img, dedup, err := s.store.Put(r.Context(), slug, name, file)
	if err != nil {
		log.Printf("upload: %v", err)
		status, msg = storeStatus(err)
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	code := http.StatusCreated
	if dedup {
		code = http.StatusOK
	}
	writeJSON(w, code, s.uploadPayload(img, dedup))
}

func (s *Server) deleteAPI(w http.ResponseWriter, r *http.Request) {
	if !s.apiKeyOK(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "api key inválida"})
		return
	}
	if err := s.store.Delete(r.Context(), r.PathValue("id")); err != nil {
		if errors.Is(err, database.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "arquivo não encontrado"})
			return
		}
		log.Printf("delete: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "falha ao excluir"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) readUpload(w http.ResponseWriter, r *http.Request) (string, io.ReadCloser, string, int, string) {
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.UploadMax+(1<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		var max *http.MaxBytesError
		if errors.As(err, &max) {
			return "", nil, "", http.StatusRequestEntityTooLarge, "arquivo excede o limite"
		}
		return "", nil, "", http.StatusBadRequest, "envio inválido"
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		return "", nil, "", http.StatusBadRequest, "escolha um arquivo"
	}
	return r.FormValue("folder"), file, hdr.Filename, 0, ""
}

func (s *Server) uploadPayload(img database.Image, dedup bool) map[string]any {
	return map[string]any{
		"id":           img.ID,
		"url":          s.imageURL(img),
		"hash":         img.Hash,
		"mime":         img.MIME,
		"size":         img.Size,
		"width":        img.Width,
		"height":       img.Height,
		"deduplicated": dedup,
		"folder":       img.FolderSlug,
	}
}

func storeStatus(err error) (int, string) {
	switch {
	case errors.Is(err, storage.ErrTooLarge):
		return http.StatusRequestEntityTooLarge, "arquivo excede o limite"
	case errors.Is(err, storage.ErrType):
		return http.StatusUnsupportedMediaType, "tipo de arquivo não permitido"
	case errors.Is(err, storage.ErrSVG):
		return http.StatusUnsupportedMediaType, "svg recusado"
	case errors.Is(err, storage.ErrFolder):
		return http.StatusConflict, "pasta não publicada ou inexistente"
	case errors.Is(err, storage.ErrPath):
		return http.StatusBadRequest, "caminho inválido"
	default:
		return http.StatusInternalServerError, "falha ao armazenar"
	}
}
