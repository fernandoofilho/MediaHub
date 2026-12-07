package main

import (
	"errors"
	"testing"
)

func TestListenAddr(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want string
		bad  bool
	}{
		{"8080", ":8080", false},
		{":9000", ":9000", false},
		{"0", "", true},
		{"70000", "", true},
		{"abc", "", true},
	}
	for _, tc := range cases {
		got, err := listenAddr(tc.in)
		if tc.bad {
			if err == nil {
				t.Fatalf("listenAddr(%q) esperava erro", tc.in)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Fatalf("listenAddr(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
}

func TestParseServeFlags(t *testing.T) {
	t.Parallel()
	port, opts, err := parseServeFlags([]string{"-p", "3000", "-m"})
	if err != nil {
		t.Fatal(err)
	}
	if port != "3000" || !opts.daemon {
		t.Fatalf("port=%q daemon=%v", port, opts.daemon)
	}
	if len(opts.childArgs) != 2 || opts.childArgs[0] != "-p" || opts.childArgs[1] != "3000" {
		t.Fatalf("childArgs=%v", opts.childArgs)
	}
	_, opts, err = parseServeFlags([]string{"-m"})
	if err != nil || !opts.daemon || len(opts.childArgs) != 0 {
		t.Fatalf("-m only: err=%v opts=%+v", err, opts)
	}
	_, _, err = parseServeFlags([]string{"-p", "x"})
	if err == nil {
		t.Fatal("porta inválida deveria falhar")
	}
	_, _, err = parseServeFlags([]string{"extra"})
	if err == nil {
		t.Fatal("argumento posicional deveria falhar")
	}
}

func TestErrDaemonParent(t *testing.T) {
	t.Parallel()
	if !errors.Is(errDaemonParent, errDaemonParent) {
		t.Fatal("sentinel inesperado")
	}
}