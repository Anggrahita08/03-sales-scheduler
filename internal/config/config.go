package config

import (
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	AppEnv           string
	ServiceVersion   string
	DatabaseURL      string
	Timezone         string
	LogLevel         string
	InstanceID       string
	ShutdownTimeout  time.Duration
	RetryBackoffBase time.Duration
}

func LoadConfig() (Config, error) {
	if err := godotenv.Load(); err != nil && !os.IsNotExist(err) {
		return Config{}, fmt.Errorf("gagal membaca file .env")
	}

	hostname, err := os.Hostname()
	if err != nil || strings.TrimSpace(hostname) == "" {
		hostname = "local"
	}

	cfg := Config{
		AppEnv:         getEnv("APP_ENV", "local"),
		ServiceVersion: getEnv("SERVICE_VERSION", "dev"),
		DatabaseURL:    os.Getenv("DATABASE_URL"),
		Timezone:       getEnv("SCHEDULER_TIMEZONE", "Asia/Jakarta"),
		LogLevel:       strings.ToLower(getEnv("LOG_LEVEL", "info")),
		InstanceID:     getEnv("INSTANCE_ID", hostname),
	}

	cfg.ShutdownTimeout, err = getDuration("SHUTDOWN_TIMEOUT", "60s")
	if err != nil {
		return Config{}, err
	}

	cfg.RetryBackoffBase, err = getDuration("RETRY_BACKOFF_BASE", "30s")
	if err != nil {
		return Config{}, err
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

func getEnv(key, fallback string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}

	return value
}

func getDuration(key, fallback string) (time.Duration, error) {
	value := getEnv(key, fallback)

	duration, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("%s tidak valid", key)
	}

	if duration <= 0 {
		return 0, fmt.Errorf("%s harus lebih dari 0", key)
	}

	return duration, nil
}

func (c Config) Validate() error {
	validEnvironments := map[string]bool{
		"local":      true,
		"staging":    true,
		"production": true,
	}

	if !validEnvironments[c.AppEnv] {
		return fmt.Errorf("APP_ENV harus local, staging, atau production")
	}

	if strings.TrimSpace(c.ServiceVersion) == "" {
		return fmt.Errorf("SERVICE_VERSION tidak boleh kosong")
	}

	if strings.TrimSpace(c.InstanceID) == "" {
		return fmt.Errorf("INSTANCE_ID tidak boleh kosong")
	}

	if strings.TrimSpace(c.DatabaseURL) == "" {
		return fmt.Errorf("DATABASE_URL wajib diisi")
	}

	parsedURL, err := url.Parse(c.DatabaseURL)
	if err != nil {
		return fmt.Errorf("DATABASE_URL tidak valid")
	}

	if parsedURL.Scheme != "postgres" && parsedURL.Scheme != "postgresql" {
		return fmt.Errorf("DATABASE_URL harus menggunakan PostgreSQL")
	}

	if parsedURL.Host == "" || parsedURL.Path == "" || parsedURL.Path == "/" {
		return fmt.Errorf("DATABASE_URL harus memiliki host dan nama database")
	}

	if _, err := time.LoadLocation(c.Timezone); err != nil {
		return fmt.Errorf("timezone tidak valid")
	}

	validLogLevels := map[string]bool{
		"debug": true,
		"info":  true,
		"warn":  true,
		"error": true,
	}

	if !validLogLevels[c.LogLevel] {
		return fmt.Errorf("LOG_LEVEL harus debug, info, warn, atau error")
	}

	if c.ShutdownTimeout <= 0 {
		return fmt.Errorf("SHUTDOWN_TIMEOUT harus lebih dari 0")
	}

	if c.RetryBackoffBase <= 0 {
		return fmt.Errorf("RETRY_BACKOFF_BASE harus lebih dari 0")
	}

	return nil
}
