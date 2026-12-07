package storage

import (
	"bytes"
	"encoding/xml"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"strconv"
	"strings"

	_ "golang.org/x/image/webp"
)

var (
	ErrTooLarge = errors.New("arquivo excede o limite")
	ErrType     = errors.New("tipo de arquivo não permitido")
	ErrSVG      = errors.New("svg recusado")
	ErrPath     = errors.New("caminho inválido")
	ErrFolder   = errors.New("pasta indisponível")
)

const svgMax = 1 << 20

var svgBanned = map[string]struct{}{
	"script":           {},
	"foreignobject":    {},
	"iframe":           {},
	"embed":            {},
	"object":           {},
	"audio":            {},
	"video":            {},
	"use":              {},
	"image":            {},
	"link":             {},
	"meta":             {},
	"style":            {},
	"set":              {},
	"animate":          {},
	"animatetransform": {},
	"animatemotion":    {},
	"handler":          {},
	"feimage":          {},
}

type kind struct {
	MIME   string
	Ext    string
	Width  int
	Height int
}

func inspectFile(path string, size int64) (kind, error) {
	if size <= 0 {
		return kind{}, ErrType
	}
	f, err := os.Open(path)
	if err != nil {
		return kind{}, err
	}
	defer f.Close()
	head := make([]byte, 512)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return kind{}, err
	}
	head = head[:n]
	if mime, ext, ok := rasterMagic(head); ok {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return kind{}, err
		}
		cfg, _, err := image.DecodeConfig(f)
		if err != nil {
			return kind{}, ErrType
		}
		if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 30000 || cfg.Height > 30000 {
			return kind{}, ErrType
		}
		return kind{MIME: mime, Ext: ext, Width: cfg.Width, Height: cfg.Height}, nil
	}
	if !looksLikeSVG(head) {
		return kind{}, ErrType
	}
	if size > svgMax {
		return kind{}, ErrTooLarge
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return kind{}, err
	}
	w, h, err := inspectSVG(data)
	if err != nil {
		return kind{}, err
	}
	return kind{MIME: "image/svg+xml", Ext: ".svg", Width: w, Height: h}, nil
}

func rasterMagic(head []byte) (string, string, bool) {
	if len(head) >= 3 && head[0] == 0xFF && head[1] == 0xD8 && head[2] == 0xFF {
		return "image/jpeg", ".jpg", true
	}
	if len(head) >= 8 && bytes.Equal(head[:8], []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}) {
		return "image/png", ".png", true
	}
	if len(head) >= 6 && (bytes.Equal(head[:6], []byte("GIF87a")) || bytes.Equal(head[:6], []byte("GIF89a"))) {
		return "image/gif", ".gif", true
	}
	if len(head) >= 12 && bytes.Equal(head[:4], []byte("RIFF")) && bytes.Equal(head[8:12], []byte("WEBP")) {
		return "image/webp", ".webp", true
	}
	return "", "", false
}

func looksLikeSVG(head []byte) bool {
	s := bytes.TrimSpace(head)
	if bytes.HasPrefix(s, []byte{0xEF, 0xBB, 0xBF}) {
		s = bytes.TrimSpace(s[3:])
	}
	lower := bytes.ToLower(s)
	return bytes.HasPrefix(lower, []byte("<svg")) || bytes.HasPrefix(lower, []byte("<?xml")) || bytes.HasPrefix(lower, []byte("<!doctype"))
}

func inspectSVG(data []byte) (int, int, error) {
	if len(data) == 0 || bytes.Contains(data, []byte{0}) || len(data) > svgMax {
		return 0, 0, ErrSVG
	}
	if bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		data = data[3:]
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.CharsetReader = func(charset string, in io.Reader) (io.Reader, error) {
		if strings.EqualFold(charset, "utf-8") {
			return in, nil
		}
		return nil, ErrSVG
	}
	dec.Strict = false
	var width, height int
	var saw bool
	tokens := 0
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, 0, ErrSVG
		}
		tokens++
		if tokens > 100000 {
			return 0, 0, ErrSVG
		}
		switch t := tok.(type) {
		case xml.Directive:
			return 0, 0, ErrSVG
		case xml.ProcInst:
			if strings.EqualFold(t.Target, "xml") {
				continue
			}
			return 0, 0, ErrSVG
		case xml.StartElement:
			local := strings.ToLower(t.Name.Local)
			if local == "svg" {
				saw = true
				width, height = svgSize(t.Attr)
			}
			if _, banned := svgBanned[local]; banned {
				return 0, 0, ErrSVG
			}
			if err := svgAttrs(t.Attr); err != nil {
				return 0, 0, err
			}
		}
	}
	if !saw {
		return 0, 0, ErrSVG
	}
	return width, height, nil
}

func svgAttrs(attrs []xml.Attr) error {
	for _, a := range attrs {
		local := strings.ToLower(a.Name.Local)
		if strings.HasPrefix(local, "on") {
			return ErrSVG
		}
		value := strings.ToLower(strings.TrimSpace(a.Value))
		if strings.Contains(value, "javascript:") || strings.Contains(value, "vbscript:") || strings.Contains(value, "data:") {
			return ErrSVG
		}
		switch local {
		case "href", "src", "poster", "action":
			if value != "" && !strings.HasPrefix(value, "#") {
				return ErrSVG
			}
		case "style":
			if strings.Contains(value, "url(") || strings.Contains(value, "expression") || strings.Contains(value, "@import") || strings.Contains(value, "-moz-binding") || strings.Contains(value, "behavior") {
				return ErrSVG
			}
		}
	}
	return nil
}

func svgSize(attrs []xml.Attr) (int, int) {
	var w, h, vb string
	for _, a := range attrs {
		switch strings.ToLower(a.Name.Local) {
		case "width":
			w = a.Value
		case "height":
			h = a.Value
		case "viewbox":
			vb = a.Value
		}
	}
	wi, hi := parseLength(w), parseLength(h)
	if wi > 0 && hi > 0 {
		return wi, hi
	}
	parts := strings.Fields(vb)
	if len(parts) == 4 {
		return parseLength(parts[2]), parseLength(parts[3])
	}
	return wi, hi
}

func parseLength(s string) int {
	s = strings.TrimSpace(strings.ToLower(s))
	s = strings.TrimSuffix(s, "px")
	if s == "" || strings.ContainsAny(s, "% ") {
		return 0
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f <= 0 || f > 30000 {
		return 0
	}
	return int(f)
}
