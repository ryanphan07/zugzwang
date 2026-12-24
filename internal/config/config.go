// Package config reads settings from the environment, with .env as a fallback.
package config

import (
	"bufio"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// localDatabaseURL is compose.yaml's Postgres, reachable from this machine only.
const localDatabaseURL = "postgres://zugzwang:zugzwang@127.0.0.1:5440/zugzwang?sslmode=disable"

// localKafkaBroker is compose.yaml's Kafka.
const localKafkaBroker = "127.0.0.1:5441"

// Config holds the settings the CLI needs. Each command validates the ones it uses.
type Config struct {
	ContactEmail  string // ZZ_CONTACT_EMAIL, sent in the User-Agent
	DataDir       string // ZZ_DATA_DIR
	PlayerSalt    string // ZZ_PLAYER_SALT, secret key material for player keys
	ChessComUser  string // ZZ_CHESSCOM_USER, the only Chess.com account read (D10)
	LichessUser   string // ZZ_LICHESS_USER, the only Lichess account read (D10)
	StockfishPath string // ZZ_STOCKFISH_PATH, the engine binary the labeler runs (D59)
	DataBucket    string // ZZ_DATA_BUCKET, the zz-data-* bucket the Lambda handler reads parts from (D63)
	DatabaseURL   string // ZZ_DATABASE_URL, the Postgres serve uses (D79)
	BackupDir     string // ZZ_BACKUP_DIR, where the backup task's dump is
	BackupBucket  string // ZZ_BACKUP_BUCKET, the zz-backup-* bucket
	TokenKey      string // ZZ_TOKEN_KEY, base64 of the 32-byte key that encrypts Lichess tokens (D79)
	BaseURL       string // ZZ_BASE_URL, the address players open; the OAuth redirect is under it
	Listen        string // ZZ_LISTEN, the address serve binds
	KafkaBrokers  string // ZZ_KAFKA_BROKERS, comma-separated host:port, for serve, tracker and replay-games
	FollowMax     string // ZZ_FOLLOW_MAX, the most players follow streams at once
	CloudFront    string // ZZ_BEHIND_CLOUDFRONT, true when only CloudFront can reach serve

	// BackupMetricsDir is ZZ_BACKUP_METRICS_DIR, where backup-upload notes when
	// it last succeeded; empty writes nothing.
	BackupMetricsDir string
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
		DatabaseURL:   os.Getenv("ZZ_DATABASE_URL"),
		BackupDir:     os.Getenv("ZZ_BACKUP_DIR"),
		BackupBucket:  os.Getenv("ZZ_BACKUP_BUCKET"),
		TokenKey:      os.Getenv("ZZ_TOKEN_KEY"),
		BaseURL:       strings.TrimRight(os.Getenv("ZZ_BASE_URL"), "/"),
		Listen:        os.Getenv("ZZ_LISTEN"),
		KafkaBrokers:  os.Getenv("ZZ_KAFKA_BROKERS"),
		FollowMax:     os.Getenv("ZZ_FOLLOW_MAX"),
		CloudFront:    os.Getenv("ZZ_BEHIND_CLOUDFRONT"),

		BackupMetricsDir: os.Getenv("ZZ_BACKUP_METRICS_DIR"),
	}
	if c.DataDir == "" {
		c.DataDir = "./data"
	}
	if c.DatabaseURL == "" {
		c.DatabaseURL = localDatabaseURL
	}
	if c.KafkaBrokers == "" {
		c.KafkaBrokers = localKafkaBroker
	}
	if c.BaseURL == "" {
		c.BaseURL = "http://localhost:8080"
	}
	if c.Listen == "" {
		c.Listen = ":8080"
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

// RequireTokenKey decodes the key that encrypts stored tokens. The error never echoes the value.
func (c Config) RequireTokenKey() ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(c.TokenKey)
	if err != nil || len(key) != 32 {
		return nil, errors.New("ZZ_TOKEN_KEY is unset or not 32 bytes of base64; add one to .env with: openssl rand -base64 32")
	}
	return key, nil
}

// RequireBaseURL accepts only a bare http or https origin, because cookies and
// the OAuth redirect are built from it.
func (c Config) RequireBaseURL() error {
	u, err := url.Parse(c.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Path != "" || u.RawQuery != "" {
		return errors.New("ZZ_BASE_URL must be http(s)://host[:port] with no path")
	}
	return nil
}

// maxFollowed is internal/follow's ceiling: each followed player holds a
// connection to Lichess open.
const maxFollowed = 20

// MaxFollowed is ZZ_FOLLOW_MAX, from 1 to 20; unset means 20.
func (c Config) MaxFollowed() (int, error) {
	if c.FollowMax == "" {
		return maxFollowed, nil
	}
	n, err := strconv.Atoi(c.FollowMax)
	if err != nil || n < 1 || n > maxFollowed {
		return 0, fmt.Errorf("ZZ_FOLLOW_MAX must be a number from 1 to %d", maxFollowed)
	}
	return n, nil
}

// BehindCloudFront is ZZ_BEHIND_CLOUDFRONT; unset means false. When true, serve
// believes CloudFront's headers about the visitor.
func (c Config) BehindCloudFront() (bool, error) {
	if c.CloudFront == "" {
		return false, nil
	}
	behind, err := strconv.ParseBool(c.CloudFront)
	if err != nil {
		return false, errors.New("ZZ_BEHIND_CLOUDFRONT must be true or false")
	}
	return behind, nil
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
