package config

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/ryanphan07/zugzwang/internal/testflag" // defines -update
)

// unset removes variables for the test and restores them afterwards.
func unset(t *testing.T, keys ...string) {
	t.Helper()
	for _, k := range keys {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
}

func TestLoad(t *testing.T) {
	unset(t, "ZZ_CONTACT_EMAIL", "ZZ_DATA_DIR", "ZZ_PLAYER_SALT", "ZZ_STOCKFISH_PATH", "ZZ_DATA_BUCKET",
		"ZZ_CHESSCOM_USER", "ZZ_LICHESS_USER", "ZZ_DATABASE_URL", "ZZ_TOKEN_KEY", "ZZ_BASE_URL", "ZZ_LISTEN", "ZZ_KAFKA_BROKERS", "ZZ_FOLLOW_MAX", "ZZ_BEHIND_CLOUDFRONT", "ZZ_BACKUP_METRICS_DIR")
	path := filepath.Join(t.TempDir(), "env")
	body := "# comment\n\nZZ_CONTACT_EMAIL=\"dev@zugzwang.test\"\nexport ZZ_PLAYER_SALT = from-file\nZZ_STOCKFISH_PATH=/usr/local/bin/stockfish\nnot a setting\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := Config{ContactEmail: "dev@zugzwang.test", DataDir: "./data", PlayerSalt: "from-file", StockfishPath: "/usr/local/bin/stockfish",
		DatabaseURL: localDatabaseURL, BaseURL: "http://localhost:8080", Listen: ":8080", KafkaBrokers: localKafkaBroker}
	if c != want {
		t.Errorf("Load() = %+v, want %+v", c, want)
	}
}

func TestLoadEnvironmentWins(t *testing.T) {
	unset(t, "ZZ_CONTACT_EMAIL", "ZZ_DATA_DIR")
	t.Setenv("ZZ_PLAYER_SALT", "from-env")
	path := filepath.Join(t.TempDir(), "env")
	if err := os.WriteFile(path, []byte("ZZ_PLAYER_SALT=from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.PlayerSalt != "from-env" {
		t.Errorf("PlayerSalt = %q, want the environment's value", c.PlayerSalt)
	}
}

func TestLoadMissingFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "absent")); err != nil {
		t.Errorf("Load of a missing file: %v", err)
	}
}

func TestRequire(t *testing.T) {
	tests := []struct {
		name            string
		c               Config
		emailOK, saltOK bool
		stockfishOK     bool
	}{
		{"empty", Config{}, false, false, false},
		{"placeholders", Config{ContactEmail: "you@example.com", PlayerSalt: "change-me"}, false, false, false},
		{"set", Config{ContactEmail: "dev@zugzwang.test", PlayerSalt: "abc123", StockfishPath: "stockfish"}, true, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.c.RequireContactEmail() == nil; got != tt.emailOK {
				t.Errorf("RequireContactEmail ok = %v, want %v", got, tt.emailOK)
			}
			if got := tt.c.RequirePlayerSalt() == nil; got != tt.saltOK {
				t.Errorf("RequirePlayerSalt ok = %v, want %v", got, tt.saltOK)
			}
			if got := tt.c.RequireStockfishPath() == nil; got != tt.stockfishOK {
				t.Errorf("RequireStockfishPath ok = %v, want %v", got, tt.stockfishOK)
			}
		})
	}
}

func TestRequireDataBucket(t *testing.T) {
	if (Config{}).RequireDataBucket() == nil {
		t.Error("an empty ZZ_DATA_BUCKET passed")
	}
	if err := (Config{DataBucket: "zz-data-abc"}).RequireDataBucket(); err != nil {
		t.Error(err)
	}
}

func TestRequireServeSettings(t *testing.T) {
	good := base64.StdEncoding.EncodeToString(make([]byte, 32))
	for value, ok := range map[string]bool{
		good: true, "": false, "change-me": false, base64.StdEncoding.EncodeToString(make([]byte, 16)): false,
	} {
		key, err := Config{TokenKey: value}.RequireTokenKey()
		if (err == nil) != ok || (ok && len(key) != 32) {
			t.Errorf("a %d-character key gave %d bytes, %v; want ok %t", len(value), len(key), err, ok)
		}
		if err != nil && value != "" && strings.Contains(err.Error(), value) {
			t.Error("the error echoes the key")
		}
	}
	for value, ok := range map[string]bool{
		"http://localhost:8080": true, "https://zugzwang.example": true,
		"": false, "localhost:8080": false, "ftp://host": false, "https://host/path": false, "https://": false,
	} {
		if err := (Config{BaseURL: value}).RequireBaseURL(); (err == nil) != ok {
			t.Errorf("RequireBaseURL(%q) = %v, want ok %t", value, err, ok)
		}
	}
}

func TestMaxFollowed(t *testing.T) {
	for value, want := range map[string]int{"": 20, "1": 1, "20": 20, "0": 0, "21": 0, "-1": 0, "many": 0} {
		got, err := Config{FollowMax: value}.MaxFollowed()
		if got != want || (err == nil) != (want != 0) {
			t.Errorf("MaxFollowed(%q) = %d, %v; want %d", value, got, err, want)
		}
	}
}

func TestBehindCloudFront(t *testing.T) {
	for value, want := range map[string]struct{ behind, ok bool }{
		"": {false, true}, "false": {false, true}, "true": {true, true}, "yes": {false, false},
	} {
		if got, err := (Config{CloudFront: value}).BehindCloudFront(); got != want.behind || (err == nil) != want.ok {
			t.Errorf("BehindCloudFront(%q) = %t, %v", value, got, err)
		}
	}
}
