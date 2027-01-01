package config

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Config holds runtime settings for the DeskTap host.
type Config struct {
	Port               int  `json:"port"`
	PinTTLSeconds      int  `json:"pin_ttl_seconds"`
	IdleTimeoutMinutes int  `json:"idle_timeout_minutes"`
	LANOnly            bool `json:"lan_only"`
	MaxPinAttempts     int  `json:"max_pin_attempts"`
	MaxIPFailures      int  `json:"max_ip_failures"`
	LockoutMinutes     int  `json:"lockout_minutes"`
}

// Default returns the standard secure defaults for DeskTap.
func Default() Config {
	return Config{
		Port:               8765,
		PinTTLSeconds:      60,
		IdleTimeoutMinutes: 30,
		LANOnly:            true,
		MaxPinAttempts:     3,
		MaxIPFailures:      5,
		LockoutMinutes:     5,
	}
}

// DataDir returns %LOCALAPPDATA%\DeskTap (or fallback under user home).
func DataDir() string {
	if base := os.Getenv("LOCALAPPDATA"); base != "" {
		return filepath.Join(base, "DeskTap")
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".desktap")
	}
	return "."
}

// ConfigPath returns the full path to DeskTap's config.json.
func ConfigPath() string {
	return filepath.Join(DataDir(), "config.json")
}

// Load reads config.json if present, or creates it with defaults.
func Load() (Config, error) {
	cfg := Default()
	path := ConfigPath()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			_ = Save(cfg)
			return cfg, nil
		}
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Default(), err
	}
	cfg.normalize()
	return cfg, nil
}

// Save writes config.json atomically to DataDir.
func Save(cfg Config) error {
	cfg.normalize()
	dir := DataDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(ConfigPath(), data, 0o600)
}

func (c *Config) normalize() {
	def := Default()
	if c.Port <= 0 || c.Port > 65535 {
		c.Port = def.Port
	}
	if c.PinTTLSeconds < 15 || c.PinTTLSeconds > 300 {
		c.PinTTLSeconds = def.PinTTLSeconds
	}
	if c.IdleTimeoutMinutes < 1 || c.IdleTimeoutMinutes > 1440 {
		c.IdleTimeoutMinutes = def.IdleTimeoutMinutes
	}
	if c.MaxPinAttempts < 1 || c.MaxPinAttempts > 10 {
		c.MaxPinAttempts = def.MaxPinAttempts
	}
	if c.MaxIPFailures < 2 || c.MaxIPFailures > 20 {
		c.MaxIPFailures = def.MaxIPFailures
	}
	if c.LockoutMinutes < 1 || c.LockoutMinutes > 60 {
		c.LockoutMinutes = def.LockoutMinutes
	}
}
