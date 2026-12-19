package config

import (
	"crypto/rand"
	"encoding/hex"
	"log"
	"os"
	"strconv"
)

type Config struct {
	ListenAddr   string
	DatabaseURL  string
	MasterKey    []byte
	NATSHost     string
	NATSPort     int
	NATSDataDir  string
	WebDir       string
	ModulesDir   string
	DockerSock   string
	MailURL      string
	CalendarURL  string
	LLMURL       string
	TailscaleURL string
	SkinsDir     string
}

func Load() Config {
	cfg := Config{
		ListenAddr:   envOr("HOMECORE_ADDR", ":8080"),
		DatabaseURL:  envOr("DATABASE_URL", "postgres://homecore:homecore@localhost:5432/homecore?sslmode=disable"),
		NATSHost:     envOr("HOMECORE_NATS_HOST", "0.0.0.0"),
		NATSPort:     envIntOr("HOMECORE_NATS_PORT", 4222),
		NATSDataDir:  envOr("HOMECORE_NATS_DIR", "./data/nats"),
		WebDir:       envOr("HOMECORE_WEB_DIR", "../web/dist"),
		ModulesDir:   envOr("HOMECORE_MODULES_DIR", "../modules"),
		DockerSock:   envOr("HOMECORE_DOCKER_SOCK", "/var/run/docker.sock"),
		CalendarURL:  envOr("HOMECORE_CALENDAR_URL", "http://localhost:8082"),
		LLMURL:       envOr("HOMECORE_LLM_URL", "http://localhost:8083"),
		TailscaleURL: envOr("HOMECORE_TAILSCALE_URL", "http://localhost:8084"),
		SkinsDir:     envOr("HOMECORE_SKINS_DIR", "../skins"),
		MailURL:      envOr("HOMECORE_MAIL_URL", "http://localhost:8081"),
	}

	rawKey := os.Getenv("HOMECORE_MASTER_KEY")
	if rawKey == "" {
		log.Println("WARN: HOMECORE_MASTER_KEY not set; generating ephemeral dev key (do not use in production)")
		key := make([]byte, 32)
		_, _ = rand.Read(key)
		cfg.MasterKey = key
	} else {
		key, err := hex.DecodeString(rawKey)
		if err != nil || len(key) != 32 {
			log.Fatalf("HOMECORE_MASTER_KEY must be a 64-character hex string (32 bytes)")
		}
		cfg.MasterKey = key
	}
	return cfg
}

func envOr(k, fallback string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return fallback
}

func envIntOr(k string, fallback int) int {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}
