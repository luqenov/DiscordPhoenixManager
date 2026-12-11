package installed

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func createFakeExecutable(t *testing.T, root, rel string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir failed: %v", err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write failed: %v", err)
	}
}

func TestExecutableAndChannelDetection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix executable names test")
	}

	cases := []struct {
		name        string
		exeRel      string
		stateJSON   string
		wantChannel string
	}{
		{
			name:        "state file overrides filename",
			exeRel:      "files/bin/discord-phoenix",
			stateJSON:   `{"version":"2.0.101441","channel":"canary"}`,
			wantChannel: "canary",
		},
		{
			name:        "infer canary from filename",
			exeRel:      "files/DiscordCanary",
			wantChannel: "canary",
		},
		{
			name:        "infer ptb from filename",
			exeRel:      "files/bin/DiscordPTB",
			wantChannel: "ptb",
		},
		{
			name:        "infer stable from filename",
			exeRel:      "files/Discord",
			wantChannel: "stable",
		},
		{
			name:        "infer development from filename",
			exeRel:      "files/DiscordDevelopment",
			wantChannel: "development",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			createFakeExecutable(t, root, tc.exeRel)
			if tc.stateJSON != "" {
				if err := os.WriteFile(filepath.Join(root, StateFile), []byte(tc.stateJSON), 0o644); err != nil {
					t.Fatalf("write state file: %v", err)
				}
			}
			if got := Executable(root); got == "" {
				t.Fatalf("Executable(%q) returned empty", root)
			}
			if got := InstalledChannel(root); got != tc.wantChannel {
				t.Errorf("InstalledChannel(%q) = %q, want %q", root, got, tc.wantChannel)
			}
		})
	}
}
