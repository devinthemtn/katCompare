package main

import (
	"embed"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"katcompare/internal/config"
	"katcompare/internal/git"
	"katcompare/internal/gitload"

	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed all:frontend/dist
var assets embed.FS

// icon is the application/window icon on Linux (Windows uses the icon
// embedded from build/windows/icon.ico). It's build/appicon.png at 256px: GTK
// keeps it decoded while the app runs, which takes 4 MB at full size.
//
//go:embed windowicon.png
var icon []byte

// version is set at build time with -ldflags "-X main.version=v1.2.3".
var version = "dev"

func main() {
	version = resolveVersion()
	for _, arg := range os.Args[1:] {
		if arg == "-v" || arg == "--version" {
			fmt.Printf("katcmp-gui %s\n", version)
			return
		}
	}

	git.TrustWSLPaths()
	// Without the file the app runs on the defaults, so a failure here isn't fatal.
	config.Install() //nolint:errcheck

	service := NewApp(nil)
	if len(os.Args) > 1 && os.Args[1] == "--mergetool" {
		tool, err := gitload.NewMergetool(os.Args[2:])
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		service.mergetool = tool
	} else if len(os.Args) > 1 && os.Args[1] == "--git" {
		service.initialGit = initialGit(os.Args[2:])
	} else if len(os.Args) > 1 && os.Args[1] == "--history" {
		if len(os.Args) != 3 {
			fmt.Fprintln(os.Stderr, "Error: --history needs one file")
			os.Exit(1)
		}
		service.initialHistory = os.Args[2]
	} else {
		service.initialPaths = initialPaths(os.Args[1:])
	}

	app := application.New(application.Options{
		Name:        "katcmp-gui",
		Description: "Compare files and directories side by side",
		Icon:        icon,
		Services: []application.Service{
			application.NewService(service),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
		// Some platforms exit from inside Run.
		PostShutdown: func() {
			if code := service.exitCode(); code != 0 {
				os.Exit(code)
			}
		},
		Linux: application.LinuxOptions{
			ProgramName: "katcmp-gui",
		},
	})

	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "katCompare",
		Width:            1280,
		Height:           860,
		MinWidth:         900,
		MinHeight:        600,
		BackgroundColour: application.NewRGB(27, 38, 54),
		URL:              "/",
	})

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
	os.Exit(service.exitCode())
}

// resolveVersion prefers the ldflags-stamped version, falling back to the
// module version recorded by "go install module@version".
func resolveVersion() string {
	if version != "dev" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return version
}

// initialGit returns the left and right refs after --git. As in the TUI, they
// default to HEAD and the working tree ("").
func initialGit(args []string) []string {
	refs := []string{"HEAD", ""}
	copy(refs, args)
	return refs
}

// initialPaths turns up to two command-line arguments into absolute paths for
// the left/right inputs. Flag-like arguments (e.g. macOS -psn_*) are ignored.
func initialPaths(args []string) []string {
	var paths []string
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			continue
		}
		if abs, err := filepath.Abs(arg); err == nil {
			arg = abs
		}
		paths = append(paths, arg)
		if len(paths) == 2 {
			break
		}
	}
	return paths
}
