package installer

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/luqenov/DiscordPhoenixManager/internal/config"
)

func TestRemovePhoenixSafetyAndCleanup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix executable mode test")
	}

	parent := t.TempDir()
	root := filepath.Join(parent, "DiscordPhoenix")
	exePath := filepath.Join(root, "files", "DiscordCanary")
	if err := os.MkdirAll(filepath.Dir(exePath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(exePath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write exe: %v", err)
	}

	backupApp := filepath.Join(parent, "DiscordPhoenix.previous-abcd1234", "app")
	backupExe := filepath.Join(backupApp, "files", "DiscordDevelopment")
	if err := os.MkdirAll(filepath.Dir(backupExe), 0o755); err != nil {
		t.Fatalf("mkdir backup: %v", err)
	}
	if err := os.WriteFile(backupExe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write backup exe: %v", err)
	}

	if err := RemovePhoenix(root); err != nil {
		t.Fatalf("RemovePhoenix failed: %v", err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Errorf("expected root %q to be removed", root)
	}
	if _, err := os.Stat(filepath.Dir(backupApp)); !os.IsNotExist(err) {
		t.Errorf("expected backup dir %q to be removed", filepath.Dir(backupApp))
	}
}

func TestRemovePhoenixRefusesUnrelatedDirectory(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "OtherApp")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "important.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	if err := RemovePhoenix(root); err == nil {
		t.Fatalf("expected RemovePhoenix to refuse unrelated directory")
	}
	if _, err := os.Stat(filepath.Join(root, "important.txt")); err != nil {
		t.Errorf("expected unrelated file to remain intact: %v", err)
	}
}

func TestConfigUpdateJSONPreservesKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := config.UpdateJSON(path, map[string]any{"directory": "/tmp/phoenix"}, 0o600); err != nil {
		t.Fatalf("first UpdateJSON: %v", err)
	}
	if err := config.UpdateJSON(path, map[string]any{"channel": "canary"}, 0o600); err != nil {
		t.Fatalf("second UpdateJSON: %v", err)
	}
	got, err := config.ReadJSON(path)
	if err != nil {
		t.Fatalf("ReadJSON: %v", err)
	}
	if got["directory"] != "/tmp/phoenix" || got["channel"] != "canary" {
		t.Fatalf("unexpected config contents: %#v", got)
	}
}
