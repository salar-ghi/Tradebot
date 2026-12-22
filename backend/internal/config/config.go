package config

import (
	"os"
	"strconv"
)

type Config struct {
	Port             string
	DBHost           string
	DBPort           int
	DBUser           string
	DBPass           string
	DBName           string
	DBEncrypt        string
	TelegramBotToken string
	TelegramChatID   string
}

func Load() Config {
	return Config{
		Port:             getenv("PORT", "8080"),
		DBHost:           getenv("DB_HOST", "localhost"),
		DBPort:           getenvInt("DB_PORT", 1433),
		DBUser:           getenv("DB_USER", "sa"),
		DBPass:           getenv("DB_PASSWORD", "1234512345"),
		DBName:           getenv("DB_NAME", "TradebotDB"),
		DBEncrypt:        getenv("DB_ENCRYPT", "disable"),
		TelegramBotToken: getenv("TELEGRAM_BOT_TOKEN", ""),
		TelegramChatID:   getenv("TELEGRAM_CHAT_ID", ""),
	}
}

func (c Config) ConnectionString() string {
	// TrustServerCertificate is required for local SQL Server without a proper cert chain.
	return "sqlserver://" + c.DBUser + ":" + c.DBPass + "@" + c.DBHost + ":" + strconv.Itoa(c.DBPort) +
		"?database=" + c.DBName + "&encrypt=" + c.DBEncrypt + "&TrustServerCertificate=true"
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getenvInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}
