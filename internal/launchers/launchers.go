package launchers

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/luqenov/DiscordPhoenixManager/internal/config"
	"github.com/luqenov/DiscordPhoenixManager/internal/installed"
)

const (
	DesktopID = "com.discord.libdiscord"
	iconRel   = "files/share/icons/hicolor/512x512/apps/" + DesktopID + ".png"
)

func desktopString(value string) (string, error) {
	for _, r := range value {
		if r < 32 || r == 127 {
			return "", errors.New("The path contains characters unsupported by .desktop files")
		}
	}
	return strings.ReplaceAll(value, `\`, `\\`), nil
}

func escapeExecArg(value string) string {
	var b strings.Builder
	for _, r := range value {
		switch r {
		case '"', '`', '$', '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '%':
			b.WriteString("%%")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func DesktopEntry(root string) (string, error) {
	app := installed.Executable(root)
	if app == "" {
		return "", errors.New("No Phoenix executable was found in this directory")
	}
	command, err := desktopString(escapeExecArg(app))
	if err != nil {
		return "", err
	}
	iconValue := DesktopID
	iconPath := filepath.Join(root, filepath.FromSlash(iconRel))
	if info, err := os.Stat(iconPath); err == nil && info.Mode().IsRegular() {
		iconValue, err = desktopString(iconPath)
		if err != nil {
			return "", err
		}
	}
	return fmt.Sprintf(
		"[Desktop Entry]\n"+
			"Type=Application\n"+
			"Name=Discord Phoenix\n"+
			"Exec=\"%s\" %%u\n"+
			"Icon=%s\n"+
			"StartupWMClass=%s\n"+
			"Categories=Network;InstantMessaging;\n"+
			"StartupNotify=true\n"+
			"Terminal=false\n",
		command, iconValue, DesktopID,
	), nil
}

func CreateDesktop(root string) error {
	if runtime.GOOS != "linux" {
		return errors.New("The .desktop launcher requires Linux")
	}
	entry, err := DesktopEntry(root)
	if err != nil {
		return err
	}
	dest := filepath.Join(
		config.XDG("XDG_DATA_HOME", ".local/share"),
		"applications",
		DesktopID+".desktop",
	)
	if err := config.WriteFileAtomic(dest, []byte(entry), 0o644); err != nil {
		return err
	}
	fmt.Printf("Launcher    %s\n", dest)
	return nil
}

const windowsShortcutScript = `
$ErrorActionPreference = 'Stop'
$shell = New-Object -ComObject WScript.Shell
$programs = [Environment]::GetFolderPath('Programs')
if (!$programs) { throw 'The Start menu Programs folder is unavailable.' }
[void][IO.Directory]::CreateDirectory($programs)
$name = [Guid]::NewGuid().ToString() + '.lnk'
$temp = Join-Path $programs $name
$destination = Join-Path $programs 'Discord Phoenix.lnk'
try {
    $shortcut = $shell.CreateShortcut($temp)
    $shortcut.TargetPath = $env:DPM_SHORTCUT_TARGET
    $shortcut.WorkingDirectory = [IO.Path]::GetDirectoryName($shortcut.TargetPath)
    $shortcut.Save()
    if ([IO.File]::Exists($destination)) {
        [IO.File]::Replace($temp, $destination, [NullString]::Value)
    } else {
        [IO.File]::Move($temp, $destination)
    }
} finally {
    [IO.File]::Delete($temp)
}
`

func CreateWindowsShortcut(root string) error {
	app := installed.Executable(root)
	if app == "" {
		return errors.New("No Phoenix executable was found in this directory")
	}
	powershell, err := exec.LookPath("powershell.exe")
	if err != nil {
		return errors.New("Windows PowerShell is required to create the Start menu shortcut")
	}
	cmd := exec.Command(powershell, "-NoProfile", "-NonInteractive", "-Command", windowsShortcutScript)
	cmd.Env = append(os.Environ(), "DPM_SHORTCUT_TARGET="+app)
	out, err := cmd.CombinedOutput()
	if err != nil {
		detail := strings.TrimSpace(string(out))
		return fmt.Errorf("Could not create the Start menu shortcut: %s", detail)
	}
	fmt.Println("Launcher    Start menu > Discord Phoenix")
	return nil
}

func CreateLauncher(root string) error {
	if config.IsWindows {
		return CreateWindowsShortcut(root)
	}
	return CreateDesktop(root)
}
