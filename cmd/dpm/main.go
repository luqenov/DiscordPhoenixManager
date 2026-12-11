package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/luqenov/DiscordPhoenixManager/internal/config"
	"github.com/luqenov/DiscordPhoenixManager/internal/console"
	"github.com/luqenov/DiscordPhoenixManager/internal/installed"
	"github.com/luqenov/DiscordPhoenixManager/internal/installer"
	"github.com/luqenov/DiscordPhoenixManager/internal/launchers"
	"github.com/luqenov/DiscordPhoenixManager/internal/patcher"
	"github.com/luqenov/DiscordPhoenixManager/internal/releases"
)

var version = "3.0.0"

func check(root string, targets []releases.Target, nativeTarget, nativeArch string) int {
	if len(targets) == 1 {
		installed.PrintStatus(root)
	}

	type fetchResult struct {
		rel releases.Release
		err error
	}
	results := make([]fetchResult, len(targets))

	_ = console.Activity("Checking Discord manifests", func() error {
		var wg sync.WaitGroup
		for i, target := range targets {
			wg.Add(1)
			go func(idx int, t releases.Target) {
				defer wg.Done()
				rel, err := releases.FetchRelease(t.Channel, t.Platform, t.Arch)
				results[idx] = fetchResult{rel: rel, err: err}
			}(i, target)
		}
		wg.Wait()
		return nil
	})

	channelsSeen := map[string]struct{}{}
	for _, t := range targets {
		channelsSeen[t.Channel] = struct{}{}
	}
	multiChannel := len(channelsSeen) > 1
	installedChannel := installed.InstalledChannel(root)
	hasInstalled := installed.Executable(root) != ""

	failed := 0
	lastChannel := ""
	for i, target := range targets {
		if multiChannel && target.Channel != lastChannel {
			if lastChannel != "" {
				fmt.Println()
			}
			fmt.Println(console.Paint(releases.ChannelLabel(target.Channel), "1;95"))
			lastChannel = target.Channel
		}
		label := fmt.Sprintf("%s %s", releases.Platforms[target.Platform], target.Arch)
		if !multiChannel {
			label = fmt.Sprintf("%s · %s", releases.ChannelLabel(target.Channel), label)
		}
		res := results[i]
		if res.err != nil {
			fmt.Fprintln(os.Stderr, console.Paint(fmt.Sprintf("%s  %s", label, res.err), "91"))
			failed = 1
			continue
		}
		fmt.Printf("%s  %s\n", label, console.Paint(res.rel.Version, "96"))
		if target.Platform == nativeTarget && target.Arch == nativeArch && hasInstalled {
			if installedChannel == "" || installedChannel == target.Channel {
				fmt.Printf("  %s\n", installed.Compare(installed.InstalledVersion(root), res.rel.Version))
			} else if len(targets) == 1 {
				fmt.Printf("  installed channel is %s (%s)\n", releases.ChannelLabel(installedChannel), installed.InstalledVersion(root))
			}
		}
		fmt.Printf("  %s\n", res.rel.URL)
	}
	return failed
}

func readLine(reader *bufio.Reader, prompt string) (string, error) {
	fmt.Print(prompt)
	line, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if errors.Is(err, io.EOF) && line == "" {
		return "", io.EOF
	}
	return strings.TrimSpace(line), nil
}

func selectChannelPrompt(reader *bufio.Reader, current string) (string, error) {
	fmt.Println("Available channels:")
	for i, ch := range releases.ChannelOrder {
		marker := ""
		if ch == current {
			marker = " (current)"
		}
		fmt.Printf("  %d  %s (%s)%s\n", i+1, releases.ChannelLabel(ch), ch, marker)
	}
	val, err := readLine(reader, fmt.Sprintf("Channel [Enter to keep %s] › ", current))
	if err != nil {
		return "", err
	}
	if val == "" {
		return current, nil
	}
	if idx, err := strconv.Atoi(val); err == nil && idx >= 1 && idx <= len(releases.ChannelOrder) {
		return releases.ChannelOrder[idx-1], nil
	}
	return releases.NormalizeChannel(val)
}

func menu(root, channel, nativeTarget, nativeArch string, redraw bool) int {
	launcherLabel := "a .desktop launcher"
	if config.IsWindows {
		launcherLabel = "a Start menu shortcut"
	}

	reader := bufio.NewReader(os.Stdin)
	for {
		if redraw {
			fmt.Print("\033[H\033[2J")
		}
		title := fmt.Sprintf("◆  Discord Phoenix  ·  %s", channel)
		if config.IsWindows {
			title = fmt.Sprintf("Discord Phoenix - %s", channel)
		}
		fmt.Printf("\n%s\n", console.Paint(title, "1;95"))
		installed.PrintStatus(root)
		fmt.Printf(
			"\n  1  Check for updates on this system\n"+
				"  2  List releases for all channels and platforms\n"+
				"  3  Download and install or update (Linux / Windows)\n"+
				"  4  Patch installed Discord Phoenix\n"+
				"  5  Create %s\n"+
				"  6  Change the default channel\n"+
				"  7  Change the default directory\n"+
				"  8  Remove previous installations\n"+
				"  9  Uninstall dpm\n"+
				"  0  Exit\n\n",
			launcherLabel,
		)

		var choice string
		for {
			line, err := readLine(reader, "Select › ")
			if errors.Is(err, io.EOF) {
				fmt.Println()
				return 130
			}
			if err != nil {
				fmt.Fprintln(os.Stderr, console.Paint("Error: "+err.Error(), "91"))
				return 1
			}
			if line == "" || strings.ContainsRune(line, '\x1b') || strings.ContainsRune(line, '\u009b') {
				continue
			}
			if len(line) == 1 && line[0] >= '0' && line[0] <= '9' {
				choice = line
				break
			}
			fmt.Println(console.Paint("Invalid option.", "93"))
		}

		if choice == "0" {
			return 0
		}
		if redraw {
			fmt.Print("\033[H\033[2J")
		}

		var actionErr error
		switch choice {
		case "1":
			t, a, err := releases.SelectedTarget(nativeTarget, nativeArch, "", "")
			if err != nil {
				actionErr = err
			} else {
				check(root, []releases.Target{{Channel: channel, Platform: t, Arch: a}}, nativeTarget, nativeArch)
			}
		case "2":
			check(root, releases.AllChannelTargets(), nativeTarget, nativeArch)
		case "3":
			actionErr = installer.Install(root, channel, nativeTarget, nativeArch, reader)
		case "4":
			ans, err := readLine(reader, "Enable Experiments in Settings as well? [Y/n] ")
			if err != nil {
				actionErr = err
			} else {
				lower := strings.ToLower(ans)
				enableExperiments := lower != "n" && lower != "no"
				_, actionErr = patcher.PatchInstallation(root, enableExperiments)
			}
		case "5":
			actionErr = launchers.CreateLauncher(root)
		case "6":
			newChannel, err := selectChannelPrompt(reader, channel)
			if err != nil {
				actionErr = err
			} else if newChannel != channel {
				if err := config.UpdateJSON(config.ConfigFile(), map[string]any{"channel": newChannel}, 0o600); err != nil {
					actionErr = err
				} else {
					channel = newChannel
					fmt.Printf("Default channel saved (%s) to %s\n", releases.ChannelLabel(channel), config.ConfigFile())
				}
			}
		case "7":
			defDir := config.DefaultDirectory()
			val, err := readLine(reader, fmt.Sprintf("New path [Enter for %s] › ", defDir))
			if err != nil {
				actionErr = err
			} else {
				targetDir := defDir
				if val != "" {
					targetDir, err = config.LocalPath(val)
				}
				if err != nil {
					actionErr = err
				} else {
					if err := config.UpdateJSON(config.ConfigFile(), map[string]any{"directory": targetDir}, 0o600); err != nil {
						actionErr = err
					} else {
						root = targetDir
						fmt.Printf("Default directory saved to %s\n", config.ConfigFile())
					}
				}
			}
		case "8":
			actionErr = installer.Cleanup(root, reader)
		case "9":
			uninstalled, err := installer.Uninstall(root, installer.UninstallOptions{}, reader)
			if err != nil {
				actionErr = err
			} else if uninstalled {
				return 0
			}
		}

		if errors.Is(actionErr, io.EOF) {
			fmt.Println()
			return 130
		}
		if actionErr != nil {
			fmt.Fprintln(os.Stderr, console.Paint("Error: "+actionErr.Error(), "91"))
		}
		if redraw {
			if _, err := readLine(reader, "\nPress Enter to return to the menu › "); errors.Is(err, io.EOF) {
				fmt.Println()
				return 130
			}
		}
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: dpm [-h] [--dir PATH] [--channel CHANNEL] [--version] {status,check,install,patch,desktop,cleanup,uninstall} ...")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Discord Phoenix Manager")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "commands:")
	fmt.Fprintln(w, "  status     show the installation status")
	fmt.Fprintln(w, "  check      check the official manifest")
	fmt.Fprintln(w, "  install    download and set up Phoenix on Linux or Windows")
	fmt.Fprintln(w, "  patch      patch the installed Phoenix executable")
	fmt.Fprintln(w, "  desktop    create a desktop launcher or Windows Start menu shortcut")
	fmt.Fprintln(w, "  cleanup    list and remove previous installations")
	fmt.Fprintln(w, "  uninstall  uninstall dpm (and optionally Discord Phoenix)")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "options:")
	fmt.Fprintln(w, "  --dir PATH           installation directory for this run")
	fmt.Fprintln(w, "  --channel CHANNEL    Phoenix channel (stable, ptb, canary, development)")
	fmt.Fprintln(w, "  --version            show version and exit")
	fmt.Fprintln(w, "  -h, --help           show this help message and exit")
}

func run() int {
	fs := flag.NewFlagSet("dpm", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var dirFlag string
	var channelFlag string
	var showVersion bool
	var showHelp bool
	fs.StringVar(&dirFlag, "dir", "", "installation directory for this run")
	fs.StringVar(&channelFlag, "channel", "", "Phoenix release channel (stable, ptb, canary, development)")
	fs.BoolVar(&showVersion, "version", false, "show version and exit")
	fs.BoolVar(&showHelp, "help", false, "show help")
	fs.BoolVar(&showHelp, "h", false, "show help")

	if err := fs.Parse(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, console.Paint("Error: "+err.Error(), "91"))
		printUsage(os.Stderr)
		return 2
	}
	if showHelp {
		printUsage(os.Stdout)
		return 0
	}
	if showVersion {
		fmt.Printf("dpm %s\n", version)
		return 0
	}

	cfg, cfgErr := config.ReadJSON(config.ConfigFile())
	if cfgErr != nil {
		fmt.Fprintln(os.Stderr, console.Paint("Error: "+cfgErr.Error(), "91"))
		return 1
	}

	var root string
	var err error
	if dirFlag != "" {
		root, err = config.LocalPath(dirFlag)
	} else {
		savedDir := config.DefaultDirectory()
		if v, ok := cfg["directory"].(string); ok && v != "" {
			savedDir = v
		}
		root, err = config.LocalPath(savedDir)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, console.Paint("Error: "+err.Error(), "91"))
		return 1
	}

	channel := releases.DefaultChannel
	if v, ok := cfg["channel"].(string); ok && releases.IsValidChannel(v) {
		channel, _ = releases.NormalizeChannel(v)
	}
	channelExplicit := false
	if channelFlag != "" {
		var chErr error
		channel, chErr = releases.NormalizeChannel(channelFlag)
		if chErr != nil {
			fmt.Fprintln(os.Stderr, console.Paint("Error: "+chErr.Error(), "91"))
			return 2
		}
		channelExplicit = true
	}

	nativeTarget, nativeArch := releases.NativeTarget()
	args := fs.Args()
	if len(args) == 0 {
		return console.MenuScreen(func(redraw bool) int {
			return menu(root, channel, nativeTarget, nativeArch, redraw)
		})
	}

	cmd := args[0]
	cmdArgs := args[1:]

	switch cmd {
	case "status":
		if len(cmdArgs) > 0 && (cmdArgs[0] == "-h" || cmdArgs[0] == "--help") {
			fmt.Println("usage: dpm status")
			return 0
		}
		installed.PrintStatus(root)
		return 0

	case "check":
		checkFS := flag.NewFlagSet("dpm check", flag.ContinueOnError)
		checkFS.SetOutput(os.Stderr)
		var allFlag bool
		var cmdChannelFlag string
		var platformFlag string
		var archFlag string
		checkFS.BoolVar(&allFlag, "all", false, "check all channels and targets (or all targets for --channel)")
		checkFS.StringVar(&cmdChannelFlag, "channel", "", "channel to check (stable, ptb, canary, development)")
		checkFS.StringVar(&platformFlag, "platform", "", "platform to check (linux, osx, win)")
		checkFS.StringVar(&archFlag, "arch", "", "architecture to check (x64, arm64)")
		if err := checkFS.Parse(cmdArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		activeChannel := channel
		explicitChannel := channelExplicit
		if cmdChannelFlag != "" {
			var chErr error
			activeChannel, chErr = releases.NormalizeChannel(cmdChannelFlag)
			if chErr != nil {
				fmt.Fprintln(os.Stderr, "error: "+chErr.Error())
				return 2
			}
			explicitChannel = true
		}
		if allFlag && (platformFlag != "" || archFlag != "") {
			fmt.Fprintln(os.Stderr, "error: --all cannot be combined with --platform or --arch")
			return 2
		}
		if platformFlag != "" {
			if _, ok := releases.Platforms[platformFlag]; !ok {
				fmt.Fprintf(os.Stderr, "error: invalid --platform %q (choose linux, osx, or win)\n", platformFlag)
				return 2
			}
		}
		if archFlag != "" && archFlag != "x64" && archFlag != "arm64" {
			fmt.Fprintf(os.Stderr, "error: invalid --arch %q (choose x64 or arm64)\n", archFlag)
			return 2
		}
		var targets []releases.Target
		if allFlag {
			if explicitChannel {
				targets = releases.ChannelTargets(activeChannel)
			} else {
				targets = releases.AllChannelTargets()
			}
		} else {
			t, a, err := releases.SelectedTarget(nativeTarget, nativeArch, platformFlag, archFlag)
			if err != nil {
				fmt.Fprintln(os.Stderr, console.Paint("Error: "+err.Error(), "91"))
				return 1
			}
			targets = []releases.Target{{Channel: activeChannel, Platform: t, Arch: a}}
		}
		return check(root, targets, nativeTarget, nativeArch)

	case "install":
		installFS := flag.NewFlagSet("dpm install", flag.ContinueOnError)
		installFS.SetOutput(os.Stderr)
		var cmdChannelFlag string
		installFS.StringVar(&cmdChannelFlag, "channel", "", "channel to install (stable, ptb, canary, development)")
		if err := installFS.Parse(cmdArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		activeChannel := channel
		if cmdChannelFlag != "" {
			var chErr error
			activeChannel, chErr = releases.NormalizeChannel(cmdChannelFlag)
			if chErr != nil {
				fmt.Fprintln(os.Stderr, "error: "+chErr.Error())
				return 2
			}
		}
		reader := bufio.NewReader(os.Stdin)
		if err := installer.Install(root, activeChannel, nativeTarget, nativeArch, reader); err != nil {
			if errors.Is(err, io.EOF) {
				fmt.Println()
				return 130
			}
			fmt.Fprintln(os.Stderr, console.Paint("Error: "+err.Error(), "91"))
			return 1
		}
		return 0

	case "patch":
		patchFS := flag.NewFlagSet("dpm patch", flag.ContinueOnError)
		patchFS.SetOutput(os.Stderr)
		var noExperiments bool
		patchFS.BoolVar(&noExperiments, "no-experiments", false, "skip enabling Experiments in Settings")
		if err := patchFS.Parse(cmdArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		if _, err := patcher.PatchInstallation(root, !noExperiments); err != nil {
			fmt.Fprintln(os.Stderr, console.Paint("Error: "+err.Error(), "91"))
			return 1
		}
		return 0

	case "desktop":
		if len(cmdArgs) > 0 && (cmdArgs[0] == "-h" || cmdArgs[0] == "--help") {
			fmt.Println("usage: dpm desktop")
			return 0
		}
		if err := launchers.CreateLauncher(root); err != nil {
			fmt.Fprintln(os.Stderr, console.Paint("Error: "+err.Error(), "91"))
			return 1
		}
		return 0

	case "cleanup":
		if len(cmdArgs) > 0 && (cmdArgs[0] == "-h" || cmdArgs[0] == "--help") {
			fmt.Println("usage: dpm cleanup")
			return 0
		}
		reader := bufio.NewReader(os.Stdin)
		if err := installer.Cleanup(root, reader); err != nil {
			if errors.Is(err, io.EOF) {
				fmt.Println()
				return 130
			}
			fmt.Fprintln(os.Stderr, console.Paint("Error: "+err.Error(), "91"))
			return 1
		}
		return 0

	case "uninstall":
		uninstallFS := flag.NewFlagSet("dpm uninstall", flag.ContinueOnError)
		uninstallFS.SetOutput(os.Stderr)
		var removePhoenix bool
		var assumeYes bool
		uninstallFS.BoolVar(&removePhoenix, "remove-phoenix", false, "also remove Discord Phoenix installation and launcher")
		uninstallFS.BoolVar(&assumeYes, "yes", false, "skip confirmation prompts")
		uninstallFS.BoolVar(&assumeYes, "y", false, "skip confirmation prompts")
		if err := uninstallFS.Parse(cmdArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		reader := bufio.NewReader(os.Stdin)
		opts := installer.UninstallOptions{
			RemovePhoenix: removePhoenix,
			Yes:           assumeYes,
		}
		if _, err := installer.Uninstall(root, opts, reader); err != nil {
			if errors.Is(err, io.EOF) {
				fmt.Println()
				return 130
			}
			fmt.Fprintln(os.Stderr, console.Paint("Error: "+err.Error(), "91"))
			return 1
		}
		return 0

	default:
		fmt.Fprintf(os.Stderr, "error: unknown command %q\n", cmd)
		printUsage(os.Stderr)
		return 2
	}
}

func main() {
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		fmt.Println()
		os.Exit(130)
	}()
	os.Exit(run())
}
