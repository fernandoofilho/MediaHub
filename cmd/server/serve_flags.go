package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

const daemonEnv = "MEDIAHUB_DAEMON"

type serveOptions struct {
	daemon    bool
	childArgs []string // argv after "serve" for re-exec (sem -m)
}

func parseServeFlags(args []string) (port string, opts serveOptions, err error) {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var p string
	var daemon bool
	fs.StringVar(&p, "p", "", "porta TCP de escuta")
	fs.BoolVar(&daemon, "m", false, "executa em segundo plano e libera o terminal")
	if err := fs.Parse(args); err != nil {
		return "", serveOptions{}, err
	}
	if fs.NArg() > 0 {
		return "", serveOptions{}, fmt.Errorf("argumento desconhecido: %s", fs.Arg(0))
	}
	p = strings.TrimSpace(p)
	if p != "" {
		if _, err := listenAddr(p); err != nil {
			return "", serveOptions{}, err
		}
	}
	child := []string{}
	if p != "" {
		child = append(child, "-p", p)
	}
	return p, serveOptions{daemon: daemon, childArgs: child}, nil
}

func listenAddr(port string) (string, error) {
	port = strings.TrimPrefix(strings.TrimSpace(port), ":")
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("porta inválida")
	}
	return ":" + strconv.Itoa(n), nil
}

func startDaemon(childArgs []string) error {
	if os.Getenv(daemonEnv) == "1" {
		return nil
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	argv := append([]string{"serve"}, childArgs...)
	cmd := exec.Command(bin, argv...)
	cmd.Env = append(os.Environ(), daemonEnv+"=1")
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	fmt.Printf("MediaHub em segundo plano (PID %d)\n", cmd.Process.Pid)
	_ = cmd.Process.Release()
	return errDaemonParent
}

var errDaemonParent = errors.New("daemon parent")