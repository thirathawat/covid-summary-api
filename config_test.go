package main

import (
	"os"
	"strings"
	"testing"
)

func TestReadConfigDefaults(t *testing.T) {
	clearConfig(t)
	got, err := readConfig()
	if err != nil {
		t.Fatalf("readConfig(no environment or file) failed: %v", err)
	}
	want := config{addr: ":8080", source: "https://static.wongnai.com/devinterview/covid-cases.json"}
	if got != want {
		t.Errorf("readConfig(no environment or file) = %+v, want %+v", got, want)
	}
}

func TestReadConfigFile(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want config
	}{
		{
			name: "file only with decimal port",
			want: config{addr: "localhost:10", source: "http://localhost/cases?key=$ABC"},
		},
		{
			name: "environment overrides all file values",
			env:  map[string]string{"HOST": "::1", "PORT": "65535", "COVID_URL": "https://example.org/feed"},
			want: config{addr: "[::1]:65535", source: "https://example.org/feed"},
		},
		{
			name: "explicit empty host overrides file",
			env:  map[string]string{"HOST": ""},
			want: config{addr: ":10", source: "http://localhost/cases?key=$ABC"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearConfig(t)
			const file = "HOST=localhost\nPORT=010\nCOVID_URL='http://localhost/cases?key=$ABC'\n"
			if err := os.WriteFile(".env", []byte(file), 0600); err != nil {
				t.Fatalf("write .env: %v", err)
			}
			for key, value := range tt.env {
				t.Setenv(key, value)
			}
			got, err := readConfig()
			if err != nil {
				t.Fatalf("readConfig(%s) failed: %v", tt.name, err)
			}
			if got != tt.want {
				t.Errorf("readConfig(%s) = %+v, want %+v", tt.name, got, tt.want)
			}
		})
	}
}

func TestInvalidPort(t *testing.T) {
	clearConfig(t)
	for _, port := range []string{"", "-1", "0", "65536", "false"} {
		t.Setenv("PORT", port)
		if _, err := readConfig(); err == nil {
			t.Errorf("readConfig(PORT=%q) succeeded, want error", port)
		}
	}
}

func TestMalformedEnv(t *testing.T) {
	clearConfig(t)
	if err := os.WriteFile(".env", []byte("COVID_URL='secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readConfig(); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("readConfig(malformed file) error = %v, want sanitized error", err)
	}
}

func clearConfig(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	for _, key := range []string{"HOST", "PORT", "COVID_URL"} {
		// Setenv restores the caller's original value at cleanup.
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unset %s: %v", key, err)
		}
	}
}
