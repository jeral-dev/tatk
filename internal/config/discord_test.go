package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiscordRPCConfigDefaultAndRoundTrip(t *testing.T) {
	cfg := Default()
	if cfg.DiscordRPCEnabled {
		t.Fatal("Discord Rich Presence debe iniciar desactivado")
	}

	dir := t.TempDir()
	legacy := filepath.Join(dir, "legacy.json")
	if err := os.WriteFile(legacy, []byte(`{"volume":0.5,"theme":"default"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadFile(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.DiscordRPCEnabled {
		t.Fatal("config sin discord_rpc_enabled debe quedar desactivada")
	}

	path := filepath.Join(dir, "config.json")
	if err := SaveFile(path, cfg); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"discord_rpc_enabled": false`) {
		t.Fatalf("config.json debe incluir discord_rpc_enabled:\n%s", data)
	}

	cfg.DiscordRPCEnabled = true
	if err := SaveFile(path, cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err = LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.DiscordRPCEnabled {
		t.Fatal("discord_rpc_enabled=true debe persistir")
	}
}
