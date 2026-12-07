package config

import (
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Addr       string
	DataDir    string
	PublicBase string
	ServeFiles bool
	TrustProxy bool
	UploadMax  int64
	UploadRate int
}

func Load() Config {
	return Config{
		Addr:       envFirst("MEDIAHUB_ADDR", "STATICBOX_ADDR", ":8080"),
		DataDir:    envFirst("MEDIAHUB_DATA", "STATICBOX_DATA", "data"),
		PublicBase: strings.TrimRight(envFirst("MEDIAHUB_PUBLIC_BASE", "STATICBOX_PUBLIC_BASE", ""), "/"),
		ServeFiles: envBoolFirst("MEDIAHUB_SERVE_FILES", "STATICBOX_SERVE_FILES", true),
		TrustProxy: envBoolFirst("MEDIAHUB_TRUST_PROXY", "STATICBOX_TRUST_PROXY", false),
		UploadMax:  envInt64First("MEDIAHUB_UPLOAD_MAX", "STATICBOX_UPLOAD_MAX", 20<<20),
		UploadRate: envIntFirst("MEDIAHUB_UPLOAD_RATE", "STATICBOX_UPLOAD_RATE", 30),
	}
}

func envFirst(primary, legacy, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(primary)); v != "" {
		return v
	}
	return getenv(legacy, fallback)
}

func envBoolFirst(primary, legacy string, fallback bool) bool {
	if v := strings.TrimSpace(os.Getenv(primary)); v != "" {
		return envBool(primary, fallback)
	}
	return envBool(legacy, fallback)
}

func envInt64First(primary, legacy string, fallback int64) int64 {
	if v := strings.TrimSpace(os.Getenv(primary)); v != "" {
		return envInt64(primary, fallback)
	}
	return envInt64(legacy, fallback)
}

func envIntFirst(primary, legacy string, fallback int) int {
	if v := strings.TrimSpace(os.Getenv(primary)); v != "" {
		return envInt(primary, fallback)
	}
	return envInt(legacy, fallback)
}

func (c Config) DefaultPublicBase() string {
	if c.PublicBase != "" {
		return c.PublicBase
	}
	if !c.ServeFiles {
		return "http://localhost"
	}
	addr := c.Addr
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	return "http://" + addr
}

func getenv(key, fallback string) string {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	return v
}

func envBool(key string, fallback bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	switch strings.ToLower(v) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func envInt64(key string, fallback int64) int64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

func envInt(key string, fallback int) int {
	n := envInt64(key, int64(fallback))
	if n > 100000 {
		return fallback
	}
	return int(n)
}
