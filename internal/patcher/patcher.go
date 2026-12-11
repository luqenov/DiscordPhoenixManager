package patcher

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/luqenov/DiscordPhoenixManager/internal/config"
	"github.com/luqenov/DiscordPhoenixManager/internal/console"
	"github.com/luqenov/DiscordPhoenixManager/internal/installed"
	"github.com/luqenov/DiscordPhoenixManager/internal/installer"
)

var hostBinaryCandidates = []string{
	"files/bin/DiscordDevelopment",
	"files/bin/DiscordCanary",
	"files/bin/DiscordPTB",
	"files/bin/Discord",
	"files/bin/discord-phoenix",
	"files/DiscordDevelopment",
	"files/DiscordCanary",
	"files/DiscordPTB",
	"files/Discord",
	"files/DiscordDevelopment.exe",
	"files/DiscordCanary.exe",
	"files/DiscordPTB.exe",
	"files/Discord.exe",
	"files/Discord Development.app/Contents/MacOS/Discord Development",
	"files/Discord Canary.app/Contents/MacOS/Discord Canary",
	"files/Discord PTB.app/Contents/MacOS/Discord PTB",
	"files/Discord.app/Contents/MacOS/Discord",
	"files/Discord Phoenix.app/Contents/MacOS/Discord",
}

type PatchResult struct {
	Executable          string
	HostPatched         bool
	ExperimentsEnabled  bool
	ExperimentsWarning  string
	AlreadyPatched      bool
}

func HostBinary(root string) string {
	for _, rel := range hostBinaryCandidates {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func atomicWriteBinary(target string, data []byte, mode os.FileMode) error {
	if err := config.WriteFileAtomic(target, data, mode); err != nil {
		if config.IsWindows && errors.Is(err, os.ErrPermission) {
			return errors.New("Could not replace the executable. Close Discord Phoenix before patching.")
		}
		return err
	}
	return nil
}

func PatchInstallation(root string, experiments bool) (PatchResult, error) {
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return PatchResult{}, errors.New("Discord Phoenix is not installed in this directory")
	}

	unlock, err := installer.InstallationLock(root)
	if err != nil {
		return PatchResult{}, err
	}
	defer unlock()

	app := HostBinary(root)
	if app == "" {
		return PatchResult{}, errors.New("No Phoenix binary was found in this directory")
	}

	statePath := filepath.Join(root, installed.StateFile)
	state, err := config.ReadJSON(statePath)
	if err != nil {
		state = map[string]any{}
	}

	appInfo, err := os.Stat(app)
	if err != nil {
		return PatchResult{}, err
	}
	mode := appInfo.Mode().Perm()
	appName := filepath.Base(app)

	var data []byte
	if err := console.Activity("Reading "+appName, func() error {
		var readErr error
		data, readErr = os.ReadFile(app)
		return readErr
	}); err != nil {
		return PatchResult{}, err
	}

	currentSHA := sha256Hex(data)
	statePatched, _ := state["patched"].(bool)
	stateSHA, _ := state["patched_sha256"].(string)
	stateExperiments, _ := state["experiments"].(bool)

	alreadyHostPatched := statePatched && stateSHA == currentSHA
	alreadyExperiments := alreadyHostPatched && stateExperiments

	if alreadyHostPatched && (!experiments || alreadyExperiments) {
		fmt.Println(console.Paint(fmt.Sprintf("%s is already patched.", appName), "92"))
		return PatchResult{
			Executable:         app,
			HostPatched:        false,
			ExperimentsEnabled: stateExperiments,
			AlreadyPatched:     true,
		}, nil
	}

	hostPatched := false
	if !alreadyHostPatched {
		if err := console.Activity("Patching "+appName, func() error {
			_, _, patchErr := PatchPhoenixHost(data)
			return patchErr
		}); err != nil {
			return PatchResult{}, err
		}
		hostPatched = true
	}

	experimentsEnabled := false
	if alreadyHostPatched {
		experimentsEnabled = stateExperiments
	}
	var experimentsWarning string
	if experiments && !alreadyExperiments {
		_ = console.Activity("Patching Experiments settings", func() error {
			if _, expErr := PatchExperimentSettings(data); expErr != nil {
				experimentsWarning = fmt.Sprintf("Could not enable Experiments in %s. %s", appName, expErr)
				fmt.Println(console.Paint("Warning: "+experimentsWarning, "93"))
			} else {
				experimentsEnabled = true
			}
			return nil
		})
	}

	if err := console.Activity("Saving patched "+appName, func() error {
		return atomicWriteBinary(app, data, mode)
	}); err != nil {
		return PatchResult{}, err
	}

	newState := make(map[string]any, len(state)+3)
	for k, v := range state {
		newState[k] = v
	}
	newState["patched"] = true
	newState["experiments"] = experimentsEnabled
	newState["patched_sha256"] = sha256Hex(data)

	stateBytes, err := json.Marshal(newState)
	if err != nil {
		return PatchResult{}, err
	}
	stateBytes = append(stateBytes, '\n')
	if err := config.WriteFileAtomic(statePath, stateBytes, 0o644); err != nil {
		return PatchResult{}, err
	}

	if hostPatched && experimentsEnabled {
		fmt.Println(console.Paint(fmt.Sprintf("Patched %s (access gate removed, Experiments enabled).", appName), "92"))
	} else if hostPatched {
		fmt.Println(console.Paint(fmt.Sprintf("Patched %s (access gate removed).", appName), "92"))
	} else if experimentsEnabled {
		fmt.Println(console.Paint(fmt.Sprintf("Enabled Experiments in %s.", appName), "92"))
	}

	return PatchResult{
		Executable:         app,
		HostPatched:        hostPatched,
		ExperimentsEnabled: experimentsEnabled,
		ExperimentsWarning: experimentsWarning,
	}, nil
}
