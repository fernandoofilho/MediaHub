package database

import (
	"crypto/rand"
	"errors"
	"regexp"
	"strings"
	"unicode"
)

const idAlphabet = "0123456789abcdefghjkmnpqrstvwxyz"

var idPattern = regexp.MustCompile(`^[0-9a-hjkmnp-tvwxyz]{16}$`)
var slugPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

func RandomID() (string, error) {
	out := make([]byte, 16)
	buf := make([]byte, 1)
	for i := 0; i < len(out); {
		if _, err := rand.Read(buf); err != nil {
			return "", err
		}
		out[i] = idAlphabet[int(buf[0])%len(idAlphabet)]
		i++
	}
	return string(out), nil
}

func ValidID(id string) bool {
	return idPattern.MatchString(id)
}

func NormalizeFolder(name string) (string, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 60 {
		return "", "", errors.New("nome de pasta inválido")
	}
	var b strings.Builder
	dash := false
	for _, r := range name {
		switch {
		case unicode.IsLetter(r) && r <= unicode.MaxASCII || r >= '0' && r <= '9':
			b.WriteRune(unicode.ToLower(r))
			dash = false
		case r == ' ' || r == '-' || r == '_' || r == '.':
			if b.Len() > 0 && !dash {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	slug := strings.Trim(b.String(), "-")
	if !slugPattern.MatchString(slug) || len(slug) > 40 {
		return "", "", errors.New("nome de pasta inválido")
	}
	return name, slug, nil
}

func ValidSlug(slug string) bool {
	return slugPattern.MatchString(slug) && len(slug) <= 40
}
