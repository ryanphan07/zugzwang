// Package config reads settings from the environment, with .env as a fallback.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// Config holds the settings the CLI needs. Each command validates the ones it uses.
type Config struct {
	ContactEmail  string // ZZ_CONTACT_EMAIL, sent in the User-Agent
	DataDir       string // ZZ_DATA_DIR
	PlayerSalt    string // ZZ_PLAYER_SALT, secret key material for player keys
	ChessComUser  string // ZZ_CHESSCOM_USER, the only Chess.com account read (D10)
	LichessUser   string // ZZ_LICHESS_USER, the only Lichess account read (D10)
	StockfishPath string // ZZ_STOCKFISH_PATH, the engine binary the labeler runs (D59)
	DataBucket    string // ZZ_DATA_BUCKET, the zz-data-* bucket the Lambda handler reads parts from (D63)
}

// Load reads envFile (if it exists) into the process environment without
// overriding variables that are already set, then returns the settings.
func Load(envFile string) (Config, error) {
	if err := loadEnvFile(envFile); err != nil {
		return Config{}, err
	}
	c := Config{
		ContactEmail:  os.Getenv("ZZ_CONTACT_EMAIL"),
		DataDir:       os.Getenv("ZZ_DATA_DIR"),
		PlayerSalt:    os.Getenv("ZZ_PLAYER_SALT"),
		ChessComUser:  os.Getenv("ZZ_CHESSCOM_USER"),
		LichessUser:   os.Getenv("ZZ_LICHESS_USER"),
		StockfishPath: os.Getenv("ZZ_STOCKFISH_PATH"),
		DataBucket:    os.Getenv("ZZ_DATA_BUCKET"),
	}
	if c.DataDir == "" {
		c.DataDir = "./data"
	}
	return c, nil
}

// RequireContactEmail rejects a missing or placeholder email. The error never echoes the value.
func (c Config) RequireContactEmail() error {
	if !strings.Contains(c.ContactEmail, "@") || c.ContactEmail == "you@example.com" {
		return errors.New("ZZ_CONTACT_EMAIL is unset or still the placeholder; set it in .env")
	}
	return nil
}

// RequirePlayerSalt rejects a missing or placeholder salt. The error never echoes the value.
func (c Config) RequirePlayerSalt() error {
	if c.PlayerSalt == "" || c.PlayerSalt == "change-me" {
		return errors.New("ZZ_PLAYER_SALT is unset or still the placeholder; set it in .env")
	}
	return nil
}

// RequireDataBucket rejects a missing bucket name (set by Terraform on the Lambda function).
func (c Config) RequireDataBucket() error {
	if c.DataBucket == "" {
		return errors.New("ZZ_DATA_BUCKET is unset; Terraform sets it on the zz-engine function")
	}
	return nil
}

// RequireStockfishPath rejects a missing engine path.
func (c Config) RequireStockfishPath() error {
	if c.StockfishPath == "" {
		return errors.New("ZZ_STOCKFISH_PATH is unset; set it in .env, or run the labeler with make label (the engine image sets it)")
	}
	return nil
}

// loadEnvFile handles plain KEY=VALUE lines, # comments and optional quotes.
func loadEnvFile(path string) error {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open env file: %w", err)
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		key, value, ok := strings.Cut(strings.TrimPrefix(line, "export "), "=")
		if !ok || strings.HasPrefix(line, "#") {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		if _, set := os.LookupEnv(key); !set {
			if err := os.Setenv(key, value); err != nil {
				return fmt.Errorf("set variable from env file: %w", err)
			}
		}
	}
	return sc.Err()
}
