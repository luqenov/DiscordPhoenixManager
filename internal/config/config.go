package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	IsWindows = runtime.GOOS == "windows"
	ChunkSize = 1024 * 1024
)

func homeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return home
}

func XDG(variable, fallback string) string {
	if value := os.Getenv(variable); value != "" && filepath.IsAbs(value) {
		return value
	}
	return filepath.Join(homeDir(), filepath.FromSlash(fallback))
}

func ConfigFile() string {
	if IsWindows {
		return filepath.Join(XDG("LOCALAPPDATA", "AppData/Local"), "DiscordPhoenixManager", "config.json")
	}
	return filepath.Join(XDG("XDG_CONFIG_HOME", ".config"), "dpm", "config.json")
}

func ConfigDir() string {
	return filepath.Dir(ConfigFile())
}

func DefaultDirectory() string {
	if IsWindows {
		return filepath.Join(filepath.Dir(ConfigFile()), "DiscordPhoenix")
	}
	return filepath.Join(homeDir(), "DiscordPhoenix")
}

func ReadJSON(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]any{}, nil
		}
		return nil, err
	}
	var parsed map[string]any
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, err
	}
	if parsed == nil {
		return map[string]any{}, nil
	}
	return parsed, nil
}

func UpdateJSON(path string, updates map[string]any, mode os.FileMode) error {
	data, err := ReadJSON(path)
	if err != nil {
		return err
	}
	for k, v := range updates {
		data[k] = v
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return WriteFileAtomic(path, raw, mode)
}

func WriteFileAtomic(path string, content []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".dpm-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func LocalPath(value string) (string, error) {
	if value == "~" {
		value = homeDir()
	} else if strings.HasPrefix(value, "~/") || (IsWindows && strings.HasPrefix(value, `~\`)) {
		value = filepath.Join(homeDir(), value[2:])
	}
	return filepath.Abs(value)
}
