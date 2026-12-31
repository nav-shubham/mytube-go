// Package config loads runtime settings from environment variables and .env files.
package config

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// Config holds runtime configuration for MyTube.
type Config struct {
	DataDir                   string
	Port                      int
	YouTubeAPIKey             string
	RefreshMinutes            int
	ShortsMaxSeconds          int
	BackfillEnabled           bool
	BackfillPagesPerBatch     int
	BackfillDelaySeconds      int
	BackfillBatchPauseSeconds int
	BackfillDailyQuota        int
}

// DefaultDataDir returns the shared default data directory for the current OS.
func DefaultDataDir() string {
	if runtime.GOOS == "windows" {
		return `D:\ToolData\mytube`
	}
	return "/mnt/d/ToolData/mytube"
}

// DBPath returns the SQLite database path inside DataDir.
func (c Config) DBPath() string {
	return filepath.Join(c.DataDir, "mytube.db")
}

// ListenAddr returns the loopback-only listen address.
func (c Config) ListenAddr() string {
	return fmt.Sprintf("127.0.0.1:%d", c.Port)
}

// HasAPIKey reports whether a real YouTube API key is configured.
func (c Config) HasAPIKey() bool {
	k := strings.TrimSpace(c.YouTubeAPIKey)
	return k != "" && k != "your_youtube_api_key_here"
}

// Load loads .env files (cwd first, then MYTUBE_DATA_DIR/.env) without overriding
// already-set environment variables, and returns the resulting Config.
func Load(dataDirOverride string) Config {
	_ = loadDotEnv(".env")

	dataDir := strings.TrimSpace(dataDirOverride)
	if dataDir == "" {
		dataDir = strings.TrimSpace(os.Getenv("MYTUBE_DATA_DIR"))
	}
	if dataDir == "" {
		dataDir = DefaultDataDir()
	}

	// Also read .env from the shared data dir if present (without overriding).
	if dataDir != "" {
		_ = loadDotEnv(filepath.Join(dataDir, ".env"))
		if dataDirOverride == "" {
			if envDir := strings.TrimSpace(os.Getenv("MYTUBE_DATA_DIR")); envDir != "" {
				dataDir = envDir
			}
		}
	}

	return Config{
		DataDir:                   dataDir,
		Port:                      envInt("PORT", 5000),
		YouTubeAPIKey:             strings.TrimSpace(os.Getenv("YOUTUBE_API_KEY")),
		RefreshMinutes:            envInt("REFRESH_MINUTES", 60),
		ShortsMaxSeconds:          envInt("SHORTS_MAX_SECONDS", 60),
		BackfillEnabled:           envBool("BACKFILL_ENABLED", true),
		BackfillPagesPerBatch:     envInt("BACKFILL_PAGES_PER_BATCH", 4),
		BackfillDelaySeconds:      envInt("BACKFILL_DELAY_SECONDS", 5),
		BackfillBatchPauseSeconds: envInt("BACKFILL_BATCH_PAUSE_SECONDS", 60),
		BackfillDailyQuota:        envInt("BACKFILL_DAILY_QUOTA", 6000),
	}
}

func envInt(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return v
}

func envBool(key string, fallback bool) bool {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	switch raw {
	case "1", "true", "yes":
		return true
	case "0", "false", "no":
		return false
	default:
		return fallback
	}
}

func loadDotEnv(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		if key == "" {
			continue
		}
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		if _, exists := os.LookupEnv(key); !exists {
			_ = os.Setenv(key, val)
		}
	}
	return scanner.Err()
}
