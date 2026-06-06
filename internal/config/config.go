// Package config загружает конфигурацию из переменных окружения и .env файла.
package config

import (
	"bufio"
	"log"
	"os"
	"strings"
)

// Config — все настройки приложения.
type Config struct {
	BotToken     string
	ClientID     string
	ClientSecret string
	GuildID      string // если задан — команды регистрируются только в этой гильдии (мгновенно)

	HTTPAddr  string
	PublicURL string

	AdminUser     string
	AdminPassword string
	SessionSecret string

	DataDir string

	AnthropicKey   string
	AnthropicModel string
}

// Load читает .env (если есть) и переменные окружения.
func Load() *Config {
	loadDotEnv(".env")

	c := &Config{
		BotToken:      os.Getenv("DISCORD_BOT_TOKEN"),
		ClientID:      os.Getenv("DISCORD_CLIENT_ID"),
		ClientSecret:  os.Getenv("DISCORD_CLIENT_SECRET"),
		GuildID:       os.Getenv("DISCORD_GUILD_ID"),
		HTTPAddr:      envDefault("HTTP_ADDR", ":8080"),
		PublicURL:     envDefault("PUBLIC_URL", "http://localhost:8080"),
		AdminUser:     envDefault("ADMIN_USER", "admin"),
		AdminPassword: envDefault("ADMIN_PASSWORD", "admin"),
		SessionSecret:  envDefault("SESSION_SECRET", "dev-secret-change-me"),
		DataDir:        envDefault("DATA_DIR", "./data"),
		AnthropicKey:   os.Getenv("ANTHROPIC_API_KEY"),
		AnthropicModel: envDefault("ANTHROPIC_MODEL", "claude-opus-4-8"),
	}
	return c
}

// LLMEnabled — true, если задан ключ Anthropic для генерации сюжета через LLM.
func (c *Config) LLMEnabled() bool { return c.AnthropicKey != "" }

// BotEnabled — true, если задан токен бота.
func (c *Config) BotEnabled() bool { return c.BotToken != "" }

// OAuthEnabled — true, если Activity может обменивать OAuth-код.
func (c *Config) OAuthEnabled() bool { return c.ClientID != "" && c.ClientSecret != "" }

func envDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// loadDotEnv — минималистичный парсер .env, не перезаписывает уже заданные переменные.
func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return // .env отсутствует — это нормально
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.Trim(strings.TrimSpace(val), `"'`)
		if _, exists := os.LookupEnv(key); !exists {
			_ = os.Setenv(key, val)
		}
	}
	if err := sc.Err(); err != nil {
		log.Printf("config: ошибка чтения %s: %v", path, err)
	}
}
