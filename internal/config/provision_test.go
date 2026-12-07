package config

import (
	"bytes"
	"strings"
	"testing"
)

func TestProvisionPrintsSecretsOnce(t *testing.T) {
	cfg := Config{DataDir: t.TempDir(), Addr: ":8080", ServeFiles: true, UploadMax: 1 << 20}
	var out bytes.Buffer
	in := "admin\nmediahub-pass\nmediahub-pass\nhttp://127.0.0.1:8080\n"
	if err := Provision(cfg, strings.NewReader(in), &out, false); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if !strings.Contains(text, "Usuário: admin") || !strings.Contains(text, "Senha: mediahub-pass") || !strings.Contains(text, "API key: mh_") {
		t.Fatal(text)
	}
	out.Reset()
	if err := Provision(cfg, strings.NewReader("x\n"), &out, false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "mediahub-pass") || !strings.Contains(out.String(), "já está provisionado") {
		t.Fatal(out.String())
	}
}

func TestProvisionRejectsMismatch(t *testing.T) {
	cfg := Config{DataDir: t.TempDir(), Addr: ":8080", ServeFiles: true}
	err := Provision(cfg, strings.NewReader("admin\nabcdefghij\noutra-senha-1\n"), &bytes.Buffer{}, false)
	if err != ErrPasswordMismatch {
		t.Fatal(err)
	}
}
