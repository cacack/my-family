package config

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLoad_Defaults(t *testing.T) {
	// Test Load() with no environment variables set
	cfg := Load()

	if cfg.DatabaseURL != "" {
		t.Errorf("expected DatabaseURL to be empty, got %q", cfg.DatabaseURL)
	}

	if cfg.SQLitePath != "./myfamily.db" {
		t.Errorf("expected SQLitePath to be './myfamily.db', got %q", cfg.SQLitePath)
	}

	if cfg.MediaLibraryDir != "" {
		t.Errorf("expected MediaLibraryDir to be empty, got %q", cfg.MediaLibraryDir)
	}
	if cfg.MediaDir != "" {
		t.Errorf("expected MediaDir to be empty, got %q", cfg.MediaDir)
	}

	if cfg.Port != 8080 {
		t.Errorf("expected Port to be 8080, got %d", cfg.Port)
	}

	if cfg.LogLevel != "info" {
		t.Errorf("expected LogLevel to be 'info', got %q", cfg.LogLevel)
	}

	if cfg.LogFormat != "text" {
		t.Errorf("expected LogFormat to be 'text', got %q", cfg.LogFormat)
	}

	if cfg.DemoMode {
		t.Error("expected DemoMode to be false by default")
	}
}

func TestLoad_AllEnvVarsSet(t *testing.T) {
	// Test Load() with all environment variables set
	t.Setenv("DATABASE_URL", "postgresql://user:pass@localhost:5432/mydb")
	t.Setenv("SQLITE_PATH", "/custom/path/db.sqlite")
	t.Setenv("MEDIA_DIR", "/custom/media")
	t.Setenv("MEDIA_LIBRARY_DIR", "/custom/library")
	t.Setenv("PORT", "3000")
	t.Setenv("LOG_LEVEL", "debug")
	t.Setenv("LOG_FORMAT", "json")

	cfg := Load()

	if cfg.DatabaseURL != "postgresql://user:pass@localhost:5432/mydb" {
		t.Errorf("expected DatabaseURL to be 'postgresql://user:pass@localhost:5432/mydb', got %q", cfg.DatabaseURL)
	}

	if cfg.SQLitePath != "/custom/path/db.sqlite" {
		t.Errorf("expected SQLitePath to be '/custom/path/db.sqlite', got %q", cfg.SQLitePath)
	}

	if cfg.MediaLibraryDir != "/custom/library" {
		t.Errorf("expected MediaLibraryDir to be '/custom/library', got %q", cfg.MediaLibraryDir)
	}
	if cfg.MediaDir != "/custom/media" {
		t.Errorf("expected MediaDir to be '/custom/media', got %q", cfg.MediaDir)
	}

	if cfg.Port != 3000 {
		t.Errorf("expected Port to be 3000, got %d", cfg.Port)
	}

	if cfg.LogLevel != "debug" {
		t.Errorf("expected LogLevel to be 'debug', got %q", cfg.LogLevel)
	}

	if cfg.LogFormat != "json" {
		t.Errorf("expected LogFormat to be 'json', got %q", cfg.LogFormat)
	}
}

func TestUsePostgreSQL_WithDatabaseURL(t *testing.T) {
	// Test UsePostgreSQL() returns true when DATABASE_URL is set
	cfg := &Config{
		DatabaseURL: "postgresql://localhost/test",
	}

	if !cfg.UsePostgreSQL() {
		t.Error("expected UsePostgreSQL() to return true when DatabaseURL is set")
	}
}

func TestUsePostgreSQL_WithoutDatabaseURL(t *testing.T) {
	// Test UsePostgreSQL() returns false when DATABASE_URL is empty
	cfg := &Config{
		DatabaseURL: "",
	}

	if cfg.UsePostgreSQL() {
		t.Error("expected UsePostgreSQL() to return false when DatabaseURL is empty")
	}
}

func TestGetEnvOrDefault_EnvVarSet(t *testing.T) {
	// Test getEnvOrDefault() with environment variable set
	t.Setenv("TEST_VAR", "custom_value")

	result := getEnvOrDefault("TEST_VAR", "default_value")

	if result != "custom_value" {
		t.Errorf("expected 'custom_value', got %q", result)
	}
}

func TestGetEnvOrDefault_EnvVarUnset(t *testing.T) {
	// Test getEnvOrDefault() with environment variable unset
	result := getEnvOrDefault("NONEXISTENT_VAR", "default_value")

	if result != "default_value" {
		t.Errorf("expected 'default_value', got %q", result)
	}
}

func TestGetEnvOrDefault_EnvVarEmpty(t *testing.T) {
	// Test getEnvOrDefault() with environment variable set to empty string
	t.Setenv("EMPTY_VAR", "")

	result := getEnvOrDefault("EMPTY_VAR", "default_value")

	if result != "default_value" {
		t.Errorf("expected 'default_value', got %q", result)
	}
}

func TestGetEnvIntOrDefault_ValidInt(t *testing.T) {
	// Test getEnvIntOrDefault() with valid integer
	t.Setenv("TEST_INT", "9000")

	result := getEnvIntOrDefault("TEST_INT", 1234)

	if result != 9000 {
		t.Errorf("expected 9000, got %d", result)
	}
}

func TestGetEnvIntOrDefault_InvalidInt(t *testing.T) {
	// Test getEnvIntOrDefault() with invalid integer (should return default)
	t.Setenv("TEST_INVALID_INT", "not_a_number")

	result := getEnvIntOrDefault("TEST_INVALID_INT", 1234)

	if result != 1234 {
		t.Errorf("expected default value 1234, got %d", result)
	}
}

func TestGetEnvIntOrDefault_EnvVarUnset(t *testing.T) {
	// Test getEnvIntOrDefault() with environment variable unset
	result := getEnvIntOrDefault("NONEXISTENT_INT_VAR", 5678)

	if result != 5678 {
		t.Errorf("expected default value 5678, got %d", result)
	}
}

func TestGetEnvIntOrDefault_EmptyString(t *testing.T) {
	// Test getEnvIntOrDefault() with environment variable set to empty string
	t.Setenv("EMPTY_INT_VAR", "")

	result := getEnvIntOrDefault("EMPTY_INT_VAR", 4321)

	if result != 4321 {
		t.Errorf("expected default value 4321, got %d", result)
	}
}

func TestGetEnvBoolOrDefault_TrueValues(t *testing.T) {
	for _, val := range []string{"true", "1", "yes", "TRUE", "Yes"} {
		t.Setenv("TEST_BOOL", val)
		if !getEnvBoolOrDefault("TEST_BOOL", false) {
			t.Errorf("expected true for %q", val)
		}
	}
}

func TestGetEnvBoolOrDefault_FalseValues(t *testing.T) {
	for _, val := range []string{"false", "0", "no", "FALSE", "No"} {
		t.Setenv("TEST_BOOL", val)
		if getEnvBoolOrDefault("TEST_BOOL", true) {
			t.Errorf("expected false for %q", val)
		}
	}
}

func TestGetEnvBoolOrDefault_Default(t *testing.T) {
	if getEnvBoolOrDefault("NONEXISTENT_BOOL", true) != true {
		t.Error("expected default true")
	}
	if getEnvBoolOrDefault("NONEXISTENT_BOOL", false) != false {
		t.Error("expected default false")
	}
}

func TestLoad_DemoMode(t *testing.T) {
	t.Setenv("DEMO_MODE", "true")
	cfg := Load()
	if !cfg.DemoMode {
		t.Error("expected DemoMode to be true when DEMO_MODE=true")
	}
}

func TestAuthMode(t *testing.T) {
	tests := []struct {
		name     string
		authMode string
		demo     string
		wantOpen bool
		wantErr  bool
	}{
		{name: "unset requires accounts", wantOpen: false},
		{name: "accounts", authMode: "accounts", wantOpen: false},
		{name: "open", authMode: "open", wantOpen: true},
		{name: "open is case-insensitive", authMode: " OPEN ", wantOpen: true},
		{name: "demo mode implies open", demo: "true", wantOpen: true},
		{name: "unknown value is refused", authMode: "off", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("AUTH_MODE", tt.authMode)
			t.Setenv("DEMO_MODE", tt.demo)
			cfg := Load()
			if got := cfg.OpenMode(); got != tt.wantOpen && !tt.wantErr {
				t.Errorf("OpenMode() = %v, want %v", got, tt.wantOpen)
			}
			if err := cfg.Validate(); (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestOpenMode_ZeroConfigFailsClosed(t *testing.T) {
	if (&Config{}).OpenMode() {
		t.Error("a Config built without AuthMode must require accounts")
	}
}

func TestTrustedProxyRanges(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		want    []string
		wantErr bool
	}{
		{name: "unset trusts no one", want: nil},
		{name: "blank entries are skipped", value: " , ", want: nil},
		{name: "single IPv4 address", value: "10.0.0.1", want: []string{"10.0.0.1/32"}},
		{name: "single IPv6 address", value: "fd00::1", want: []string{"fd00::1/128"}},
		{name: "CIDR ranges and an address", value: "10.0.0.0/8, 192.168.1.5 ,fd00::/64",
			want: []string{"10.0.0.0/8", "192.168.1.5/32", "fd00::/64"}},
		{name: "a hostname is refused", value: "proxy.local", wantErr: true},
		{name: "a bad prefix is refused", value: "10.0.0.0/33", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("TRUSTED_PROXIES", tt.value)
			cfg := Load()
			if err := cfg.Validate(); (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
			ranges, err := cfg.TrustedProxyRanges()
			if tt.wantErr {
				if err == nil {
					t.Fatal("TrustedProxyRanges() error = nil, want one")
				}
				return
			}
			var got []string
			for _, r := range ranges {
				got = append(got, r.String())
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("TrustedProxyRanges() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestAuthAuditRetention(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		want    time.Duration
		wantErr bool
	}{
		{name: "unset keeps a year", want: DefaultAuthAuditRetentionDays * 24 * time.Hour},
		{name: "a number of days", value: "90", want: 90 * 24 * time.Hour},
		{name: "zero is refused", value: "0", wantErr: true},
		{name: "a negative number is refused", value: "-5", wantErr: true},
		{name: "a unit suffix is refused", value: "30d", wantErr: true},
		{name: "a word is refused", value: "forever", wantErr: true},
		{name: "the maximum is accepted", value: "36500", want: 36500 * 24 * time.Hour},
		{name: "more than the maximum is refused", value: "213504", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("AUTH_AUDIT_RETENTION_DAYS", tt.value)
			cfg := Load()
			if err := cfg.Validate(); (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				if got := cfg.AuthAuditRetention(); got != 0 {
					t.Errorf("AuthAuditRetention() = %v for a refused value, want 0", got)
				}
				return
			}
			if cfg.AuthAuditRetention() != tt.want {
				t.Errorf("AuthAuditRetention() = %v, want %v", cfg.AuthAuditRetention(), tt.want)
			}
		})
	}
}

func TestMediaMaxFileSize(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		want    int64
		wantErr bool
	}{
		{name: "unset keeps 10 MB", want: 10 << 20},
		{name: "a number of megabytes", value: "50", want: 50 << 20},
		{name: "spaces are trimmed", value: " 25 ", want: 25 << 20},
		{name: "the maximum is accepted", value: "100", want: 100 << 20},
		{name: "zero is refused", value: "0", wantErr: true},
		{name: "a negative number is refused", value: "-5", wantErr: true},
		{name: "a unit suffix is refused", value: "50MB", wantErr: true},
		{name: "more than the maximum is refused", value: "101", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("MEDIA_MAX_FILE_SIZE_MB", tt.value)
			cfg := Load()
			if err := cfg.Validate(); (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				if got := cfg.MediaMaxFileSize(); got != DefaultMediaMaxFileSizeMB<<20 {
					t.Errorf("MediaMaxFileSize() = %d for a refused value, want the default", got)
				}
				return
			}
			if got := cfg.MediaMaxFileSize(); got != tt.want {
				t.Errorf("MediaMaxFileSize() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestGedcomMaxImportSize(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		want    int64
		wantErr bool
	}{
		{name: "unset keeps 50 MB", want: 50 << 20},
		{name: "a number of megabytes", value: "200", want: 200 << 20},
		{name: "spaces are trimmed", value: " 25 ", want: 25 << 20},
		{name: "the minimum is accepted", value: "1", want: 1 << 20},
		{name: "the maximum is accepted", value: "2048", want: 2048 << 20},
		{name: "zero is refused", value: "0", wantErr: true},
		{name: "a negative number is refused", value: "-5", wantErr: true},
		{name: "a fraction is refused", value: "1.5", wantErr: true},
		{name: "a unit suffix is refused", value: "50MB", wantErr: true},
		{name: "more than the maximum is refused", value: "2049", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GEDCOM_MAX_IMPORT_MB", tt.value)
			cfg := Load()
			err := cfg.Validate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				if !strings.Contains(err.Error(), "GEDCOM_MAX_IMPORT_MB") {
					t.Errorf("Validate() error = %q, want it to name GEDCOM_MAX_IMPORT_MB", err)
				}
				if got := cfg.GedcomMaxImportSize(); got != DefaultGedcomMaxImportMB<<20 {
					t.Errorf("GedcomMaxImportSize() = %d for a refused value, want the default", got)
				}
				return
			}
			if got := cfg.GedcomMaxImportSize(); got != tt.want {
				t.Errorf("GedcomMaxImportSize() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestGeocoder(t *testing.T) {
	tests := []struct {
		name                  string
		enabled, url, contact string
		wantEnabled           bool
		wantURL               string
		wantErr               bool
	}{
		{name: "unset is off at the public endpoint", wantURL: DefaultGeocoderURL},
		{name: "off ignores a bad URL", url: "not a url", wantURL: "not a url"},
		{name: "on with a contact", enabled: "true", contact: "ada@example.com", wantEnabled: true, wantURL: DefaultGeocoderURL},
		{name: "on with a custom URL", enabled: "1", url: "http://nominatim.local:8080", contact: "ada@example.com",
			wantEnabled: true, wantURL: "http://nominatim.local:8080"},
		{name: "on without a contact is refused", enabled: "true", wantEnabled: true, wantURL: DefaultGeocoderURL, wantErr: true},
		{name: "on with a relative URL is refused", enabled: "true", url: "nominatim", contact: "ada@example.com",
			wantEnabled: true, wantURL: "nominatim", wantErr: true},
		{name: "on with another scheme is refused", enabled: "true", url: "ftp://example.com", contact: "ada@example.com",
			wantEnabled: true, wantURL: "ftp://example.com", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GEOCODER_ENABLED", tt.enabled)
			t.Setenv("GEOCODER_URL", tt.url)
			t.Setenv("GEOCODER_CONTACT", tt.contact)
			cfg := Load()
			if cfg.GeocoderEnabled != tt.wantEnabled || cfg.GeocoderURL != tt.wantURL || cfg.GeocoderContact != tt.contact {
				t.Errorf("Load() = enabled %v, URL %q, contact %q", cfg.GeocoderEnabled, cfg.GeocoderURL, cfg.GeocoderContact)
			}
			if err := cfg.Validate(); (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestUpdateCheck(t *testing.T) {
	tests := []struct {
		value string
		want  bool
	}{
		{value: "", want: false},
		{value: "true", want: true},
		{value: "1", want: true},
		{value: "yes", want: true},
		{value: "false", want: false},
		{value: "0", want: false},
		{value: "maybe", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			t.Setenv("UPDATE_CHECK_ENABLED", tt.value)
			if got := Load().UpdateCheckEnabled; got != tt.want {
				t.Errorf("UPDATE_CHECK_ENABLED=%q: UpdateCheckEnabled = %v, want %v", tt.value, got, tt.want)
			}
		})
	}
}
