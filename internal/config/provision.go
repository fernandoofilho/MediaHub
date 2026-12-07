package config

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/term"

	"mediahub/internal/database"
	"mediahub/internal/storage"
)

const bcryptCost = 12

var (
	ErrPasswordMismatch = errors.New("as senhas não conferem")
	ErrWeakPassword     = errors.New("a senha precisa ter entre 10 e 72 caracteres")
	ErrBadUsername      = errors.New("usuário inválido")
	ErrBadURL           = errors.New("url pública inválida")
	ErrSamePassword     = errors.New("a senha não pode ser igual ao usuário")
)

func Provision(cfg Config, in io.Reader, out io.Writer, hidden bool) error {
	db, err := open(cfg)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx := context.Background()
	ok, err := db.Provisioned(ctx)
	if err != nil {
		return err
	}
	if ok {
		already(out)
		return nil
	}
	br := bufio.NewReader(in)
	username, err := ask(br, out, "Nome de usuário: ")
	if err != nil {
		return err
	}
	username, err = NormalizeUsername(username)
	if err != nil {
		return err
	}
	password, err := askSecret(br, out, "Senha (Enter gera uma senha): ", hidden)
	if err != nil {
		return err
	}
	generated := strings.TrimSpace(password) == ""
	if generated {
		password, err = generatePassword()
		if err != nil {
			return err
		}
	} else {
		confirm, err := askSecret(br, out, "Confirme a senha: ", hidden)
		if err != nil {
			return err
		}
		if password != confirm {
			return ErrPasswordMismatch
		}
	}
	if err := validatePassword(username, password); err != nil {
		return err
	}
	baseInput, err := ask(br, out, "URL pública ["+cfg.DefaultPublicBase()+"]: ")
	if err != nil {
		return err
	}
	if strings.TrimSpace(baseInput) == "" {
		baseInput = cfg.DefaultPublicBase()
	}
	base, err := normalizeBase(baseInput)
	if err != nil {
		return err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	if err != nil {
		return err
	}
	apiKey, prefix, keyHash, err := APIKeyMaterial()
	if err != nil {
		return err
	}
	err = db.Provision(ctx, username, string(hash), prefix, keyHash, base)
	if errors.Is(err, database.ErrProvisioned) {
		already(out)
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "\nMediaHub provisionado\n\n")
	fmt.Fprintf(out, "Usuário: %s\n", username)
	fmt.Fprintf(out, "Senha: %s\n", password)
	fmt.Fprintf(out, "API key: %s\n\n", apiKey)
	if generated {
		fmt.Fprintln(out, "A senha foi gerada agora e não volta a ser exibida.")
	} else {
		fmt.Fprintln(out, "A senha não volta a ser exibida.")
	}
	fmt.Fprintln(out, "Para redefinir no servidor: ./bin/mediahub reset-password")
	fmt.Fprintln(out, "Novas API keys também podem ser criadas no painel.")
	fmt.Fprintf(out, "Painel: %s/login\n", base)
	fmt.Fprintln(out, "Depois de entrar, publique as pastas que terão link público.")
	return nil
}

func ResetPassword(cfg Config, in io.Reader, out io.Writer, hidden bool) error {
	db, err := open(cfg)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx := context.Background()
	ok, err := db.Provisioned(ctx)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("mediahub ainda não foi provisionado")
	}
	br := bufio.NewReader(in)
	username, err := ask(br, out, "Nome de usuário: ")
	if err != nil {
		return err
	}
	username = strings.ToLower(strings.TrimSpace(username))
	password, err := askSecret(br, out, "Nova senha (Enter gera uma senha): ", hidden)
	if err != nil {
		return err
	}
	generated := strings.TrimSpace(password) == ""
	if generated {
		password, err = generatePassword()
		if err != nil {
			return err
		}
	} else {
		confirm, err := askSecret(br, out, "Confirme a senha: ", hidden)
		if err != nil {
			return err
		}
		if password != confirm {
			return ErrPasswordMismatch
		}
	}
	if err := validatePassword(username, password); err != nil {
		return err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	if err != nil {
		return err
	}
	if err := db.UpdatePassword(ctx, username, string(hash)); err != nil {
		return err
	}
	fmt.Fprintf(out, "Senha redefinida para %s.\n", username)
	if generated {
		fmt.Fprintf(out, "Senha: %s\n", password)
		fmt.Fprintln(out, "Ela não volta a ser exibida.")
	}
	fmt.Fprintln(out, "As sessões do painel foram encerradas.")
	return nil
}

func RotateKey(cfg Config, in io.Reader, out io.Writer) error {
	db, err := open(cfg)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx := context.Background()
	ok, err := db.Provisioned(ctx)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("mediahub ainda não foi provisionado")
	}
	br := bufio.NewReader(in)
	answer, err := ask(br, out, "Gerar nova API key? [s/N]: ")
	if err != nil {
		return err
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "s", "sim":
	default:
		fmt.Fprintln(out, "Nada foi alterado.")
		return nil
	}
	apiKey, prefix, keyHash, err := APIKeyMaterial()
	if err != nil {
		return err
	}
	if _, err := db.InsertAPIKey(ctx, prefix, keyHash); err != nil {
		return err
	}
	fmt.Fprintf(out, "Nova API key: %s\n", apiKey)
	fmt.Fprintln(out, "As chaves anteriores continuam válidas. Esta não volta a ser exibida.")
	return nil
}

func open(cfg Config) (*database.DB, error) {
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return nil, err
	}
	db, err := database.Open(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	if _, err := storage.New(db, cfg.DataDir, cfg.UploadMax); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func already(out io.Writer) {
	fmt.Fprintln(out, "MediaHub já está provisionado. A senha não é exibida novamente.")
	fmt.Fprintln(out, "Redefinir senha: ./bin/mediahub reset-password")
}

func ask(br *bufio.Reader, out io.Writer, label string) (string, error) {
	fmt.Fprint(out, label)
	s, err := br.ReadString('\n')
	if len(s) == 0 && err != nil {
		return "", errors.New("entrada encerrada")
	}
	return strings.TrimRight(s, "\r\n"), nil
}

func askSecret(br *bufio.Reader, out io.Writer, label string, hidden bool) (string, error) {
	fmt.Fprint(out, label)
	if hidden {
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(out)
		if err != nil {
			return "", err
		}
		return string(b), nil
	}
	s, err := br.ReadString('\n')
	if len(s) == 0 && err != nil {
		return "", errors.New("entrada encerrada")
	}
	return strings.TrimRight(s, "\r\n"), nil
}

func validatePassword(username, password string) error {
	return ValidatePassword(username, password)
}

func generatePassword() (string, error) {
	buf := make([]byte, 15)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func normalizeBase(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", ErrBadURL
	}
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/"), nil
}
