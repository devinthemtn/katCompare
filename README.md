# katCompare

**Compare files, directories, and git refs — then merge just the changes you want. Also I wrote it to be easier for red/green colour blind people to use because I'm tired of all diff tools using at least by default red/green.**

katCompare is a fast, color-coded diff and merge tool written in Go that is clean looking and simple to use. It ships two ways from one engine: a **native desktop app** (Wails) and a **keyboard-driven terminal UI** (Bubble Tea).

![katCompare desktop GUI comparing a config file between HEAD and origin/main in unified view](assets/snip-gui-file-cmp.png)

<sub>The desktop GUI in Git mode, diffing `HEAD` against `origin/main` — changed files on the left, a color-coded unified diff on the right, with Side-by-side and Merge views one click away.</sub>

## Why katCompare?

- 🎨 **Diffs you can read at a glance** — blue for additions, red for deletions, with old/new line numbers and live `equal / +added / -deleted` counts
- 🌱 **Git-aware** — diff any ref against another ref, or against your working tree, without leaving the app
- 🕘 **File history** — step through every commit that changed a file, across renames, or compare any old version with your working copy
- 📁 **Whole-directory comparison** — recursively finds every text file on both sides and flags identical (✓), different (✗), and one-side-only files
- 🔀 **Cherry-pick merging** — choose individual lines or whole blocks of changes to apply and save them over the target file (the previous version is kept as `<file>.orig`)
- ⚔️ **Built-in git conflict resolver** — step through each `<<<<<<<` conflict with the changed words highlighted, take ours, theirs or both, or write the result yourself, then mark the file resolved (`git add`) and go straight to the next. Also works as `git mergetool`
- 📋 **Directory sync** — copy files that exist on only one side into the other, in either direction
- 👥 **Unified or side-by-side** views, switchable instantly
- ✏️ **Hand off to your own tools** — open a file in your editor at the line you're looking at, send the pair to your external diff tool (meld, kdiff3, VS Code, nvimdiff…), or resolve git merge conflicts with `git mergetool`
- 🔎 **Filter and autocomplete** — narrow the file list by name, and get live path suggestions as you type
- 🖱️⌨️ **Your choice of interface** — point-and-click desktop app or vim-style (`j`/`k`) terminal UI, same results either way
- 🔍 **60+ text file types** recognized by name, plus any other file that looks like text (no binary content)

## Quick Start

### Download

- **Windows:** [**Download the installer**](https://github.com/devinthemtn/katCompare/releases/latest/download/katcmp-gui-windows-amd64-installer.exe) and double-click it. It installs katCompare for your user only, so you don't need admin rights, and adds Start menu and desktop shortcuts. The installer is unsigned, so Windows SmartScreen will ask you to click *More info → Run anyway*.
- **Other platforms:** the Linux GUI, the portable Windows GUI, and the terminal UI for Linux, macOS and Windows are on the [Releases page](https://github.com/devinthemtn/katCompare/releases/latest).

### Build and install both in one step

From the repository root (needs [go-task](https://taskfile.dev) — `go install github.com/go-task/task/v3/cmd/task@latest` — plus the GUI prerequisites below):

```bash
task install                          # builds TUI + GUI, installs to $(go env GOPATH)/bin
task install BINDIR=~/.local/bin      # or pick another directory on your PATH
```

This installs `katcmp` (TUI) and `katcmp-gui` (GUI). `katCmp` works too (likewise `katCmp-gui`, and `katCmp-win` under WSL). Use `task install-tui` / `task install-gui` for just one, and `task uninstall` to remove them.

> **Upgrading from File Compare?** The project was renamed to katCompare, and the commands changed from `filecmp` / `filecmp-gui` / `filecmp-win` to `katcmp` / `katcmp-gui` / `katcmp-win`. `task install` removes the old commands, launcher entry and Windows folder (`task uninstall-legacy` does just that). `FILECMP_EDITOR` still works, but `KATCMP_EDITOR` is the new name. If you used the old Windows installer, uninstall "File Compare" from Windows Settings → Apps.

**Under WSL**, `task install` also cross-compiles the Windows builds, installs `katcmp.exe` and `katcmp-gui.exe` to `%LOCALAPPDATA%\Programs\katCompare`, and adds a `katcmp-win` wrapper to `BINDIR`:

```bash
katcmp-win ./a ./b          # Windows GUI in a native window
katcmp-win --wait ./a ./b   # Windows GUI; returns when its window closes
katcmp-win --tui ./a ./b    # Windows TUI in this terminal
```

The wrapper converts path arguments to Windows paths. The plain GUI form returns immediately, so use `--wait` when another program runs `katcmp-win` as its diff tool (`git difftool`, katbackup's `diff_tool`): those delete their temporary files as soon as the command returns, before the GUI can read them (see [Using katCompare as a diff tool](#using-katcompare-as-a-diff-tool-wsl)). `katcmp-win --help` lists the options. Use `task install WSL=` to skip the Windows builds, or `WIN_INSTALL_DIR=/mnt/c/...` to install them somewhere else. `task build-windows` / `task build-gui-windows` just build them (output goes to `build/`).

### Desktop GUI

Requires Go 1.26+, Node.js, [go-task](https://taskfile.dev) and the [Wails v3 CLI](https://v3.wails.io):

```bash
go install github.com/wailsapp/wails/v3/cmd/wails3@latest
task build-gui         # Linux: needs GTK/WebKit -dev packages (see below)
./katcmp-gui/bin/katcmp-gui
./katcmp-gui/bin/katcmp-gui old.yaml new.yaml   # pre-fill both paths and compare right away
./katcmp-gui/bin/katcmp-gui --git               # HEAD vs the working tree, with any conflicts
./katcmp-gui/bin/katcmp-gui --history main.go   # every change to one file
```

Pick the **Files / Directories** tab to compare two paths (type them, use the native file/folder picker, or pass them on the command line), or the **Git** tab to compare refs — leave the right ref blank to compare against the working tree.

### Terminal UI

```bash
go build -o katcmp
./katcmp                         # interactive path entry
./katcmp old.yaml new.yaml       # two files
./katcmp ./project-v1 ./project-v2   # two directories
./katcmp --git HEAD~1            # a git ref vs the working tree
```

---

## Desktop GUI (Wails)

The desktop app lives in [`katcmp-gui/`](katcmp-gui/). It imports the same diff/merge/file/git/external packages from the repository's `internal/` directory as the TUI, behind a mouse-driven interface built with [Wails](https://wails.io) — a Go backend with a vanilla HTML/CSS/JS frontend, no framework. Both share a single Go module; the TUI binary never imports Wails, so it doesn't pull in any GUI dependencies.

### GUI Features

- Compare two files or two directories (recursive, text-file-aware); the file list shows common files and files unique to either side, with identical/different indicators
- **Git mode**: diff a ref against another ref, or a ref against the working tree
- **History** (`H`): the commits that changed the selected file. See [File history](#file-history)
- **Unified** and **side-by-side** diff views, color-coded like the TUI (blue = added, red = deleted)
- **Merge view**: tick which insertions/deletions to apply (per line, or ▾ for a whole block), then save over the target file; the old version is kept as `<file>.orig`. A side that is a git revision can't be a target
- **Conflicts view**: opens automatically for a conflicted file in git mode. Each conflict is a card showing Ours and Theirs; pick **Ours / Theirs / Both**, or **Edit…** to write the result, then **Save & mark resolved** (`git add`). The next conflicted file opens by itself, and after the last one the git command that finishes the merge is shown. For a file that one side deleted, or a binary file, choose a side for the whole file. Choices are kept while you look at other files. Keys: `]`/`[` move, `o`/`t`/`b`/`B` choose, `c` edit, `v` common ancestors, `u` undo
- **Copy**: copy files that exist on only one side into the other directory, in either direction
- Path autocomplete and native file/folder picker dialogs
- File-list filtering
- **More room for the diff**: collapse the file list (`◂` or `l`) and the paths bar (`▴` or `P`) separately, or press **Focus** (`f`) to hide both and shrink the file header and merge toolbar to one row each, with the less common buttons, Edit paths and Help under **More ▾**. While the list is hidden, `‹ ›` or `n`/`p` change files. The choice is remembered between runs. To collapse the paths bar automatically after you run Compare, set `auto_collapse_paths` in the [config file](#config-file)
- **External tools**: **Open left/right** (or **Open working copy** in git mode) opens the file in your editor; click any line number to open it at that line. **External diff** opens the pair in your diff tool, **Folders in diff tool** opens two compared directories, and **Merge tool** runs `git mergetool` on conflicted files (marked ⚠). Shortcuts: `e` = open, `d` = external diff. See [Editor & external diff tools](#editor--external-diff-tools)

### Building the GUI

Prerequisites: Go 1.26+, Node.js (for the Vite-built frontend), [go-task](https://taskfile.dev), and the Wails v3 CLI:

```bash
go install github.com/go-task/task/v3/cmd/task@latest
go install github.com/wailsapp/wails/v3/cmd/wails3@latest
```

**Linux only:** Wails also needs GTK/WebKit *development* headers to compile against (having the runtime libraries installed isn't enough — `pkg-config` needs the `-dev` packages, or the Go build fails with a cgo/`pkg-config` error). On Debian/Ubuntu:

```bash
sudo apt install libgtk-3-dev libwebkit2gtk-4.1-dev
```

Run `wails3 doctor` to check what's missing on your system.

Then, from the repo root:

```bash
task dev-gui     # live development with hot reload
task build-gui   # production binary in katcmp-gui/bin/
task install-gui # build and install to $(go env GOPATH)/bin (+ Linux launcher entry)
```

The GUI's own Wails v3 Taskfiles live in `katcmp-gui/` (`Taskfile.yml` and `build/*/Taskfile.yml`), so `wails3 build` / `wails3 dev` also work from inside that directory.

#### Linux: GTK version

Wails v3 defaults to GTK4 + WebKitGTK 6.0 on Linux. This project builds with the `gtk3` tag instead (set as the default `EXTRA_TAGS` in `katcmp-gui/build/linux/Taskfile.yml`), so it links against GTK3 + WebKitGTK 4.1 — the packages above, available on most current distros (e.g. Ubuntu 24.04). To build against GTK4 instead, install `libgtk-4-dev libwebkitgtk-6.0-dev` and remove that `gtk3` default.

Because of the tag, plain `go build ./...` / `go vet ./...` at the repo root fail on Linux in the `katcmp-gui` package; use `go build -tags gtk3 ./...` / `go test -tags gtk3 ./...` (the tasks, including `task test`, handle this for you).

#### Building for Windows

**On Windows**, with Go, go-task and the Wails v3 CLI installed, just run `task build-gui` (or `wails3 build` in `katcmp-gui/`) — no extra setup needed. It uses WebView2 (present by default on current Windows 10/11).

**Cross-compiling from Linux/WSL** needs no extra compiler, since the Windows build doesn't use cgo. From the repository root:

```bash
task build-gui-windows     # → build/katcmp-gui-windows-amd64.exe
task build-win-installer   # → build/katcmp-gui-windows-amd64-installer.exe (needs: sudo apt install nsis)
```

The installer installs katCompare for the current user into `%LOCALAPPDATA%\Programs\katCompare`, with no admin prompt. It adds Start menu and desktop shortcuts and an uninstall entry in *Apps & features*. It's unsigned, so Windows SmartScreen asks users to click *More info → Run anyway*. Its product name and version come from the `info` section of `katcmp-gui/build/config.yml`. Bump `version` there when you release, then run `task update-gui-assets` to regenerate the derived files (`build/windows/info.json`, the NSIS defines, macOS `Info.plist`). That regeneration overwrites `build/windows/nsis/project.nsi`, so re-add the `MUI_FINISHPAGE_RUN` line (the "Run katCompare" checkbox) afterwards. The installer also installs WebView2 if it's missing.

#### Building for macOS

Wails does not support cross-compiling to macOS from Linux or Windows (it needs Apple's Cocoa/WebKit frameworks and `clang` with the macOS SDK). Build directly on a Mac with `task build-gui`.

### GUI project structure

```
katcmp-gui/
├── app.go               # Wails service: LoadComparison, LoadGitComparison,
│                        # GetDiff, SaveMerge, CopyFiles, SuggestPaths, dialogs
├── main.go              # application.New(...) entrypoint
│                        # (logic packages are imported from the root internal/)
├── Taskfile.yml         # Wails v3 build tasks (called by the root Taskfile)
├── build/               # config.yml (product info), icons, per-platform Taskfiles,
│                        # NSIS installer, Linux .desktop template
└── frontend/
    ├── index.html
    ├── bindings/        # generated by wails3 (gitignored)
    └── src/
        ├── main.js      # view state machine, rendering, all UI logic
        └── style.css
```

### GUI notes

- Copy mode is unavailable when comparing git refs, since the compared "roots" are synthetic (commit contents / working tree), not real directories to copy into.

---

## Terminal UI

The TUI is a full-screen, keyboard-driven interface built with [Bubble Tea](https://github.com/charmbracelet/bubbletea) and [Lip Gloss](https://github.com/charmbracelet/lipgloss). It adapts to terminal resizes and supports vim-style navigation.

### Installation

```bash
git clone <repository-url>
cd katCompare
go build -o katcmp     # or: task deps && task build
```

### Command Line Options

```bash
# Start with interactive file selection
./katcmp

# Compare two files directly
./katcmp file1.txt file2.txt

# Compare two directories (finds common files automatically)
./katcmp ./project-v1 ./project-v2

# Load left file, enter right path in TUI
./katcmp /path/to/file1.txt

# Compare HEAD against the working tree (must be run inside a git repo)
./katcmp --git

# Compare a ref against the working tree (includes staged changes)
./katcmp --git HEAD~1

# Compare two refs against each other
./katcmp --git HEAD~3 HEAD

# Look through every change to one file
./katcmp --history main.go

# Show comprehensive help
./katcmp --help
```

### Quick Start with Task

```bash
# Install dependencies and build
task deps && task build

# Quick test with sample files
task run-files

# Quick test with sample directories
task run-dirs
```

### Layout

The file list sits beside the diff, and the diff follows the selection, so you can move through a folder and read each change without switching screens. Each diff and merge opens on its first change. In a terminal narrower than 100 columns, one pane shows at a time with the same keys.

```
 katCompare  project-v1 ↔ project-v2                      5 files · 2 differ
╭─ Files 1/5 ──────────────╮╭─ long.txt · Unified · +1 -1 ─────────────────╮
│ ▶ ✗ long.txt             ││    19   line number 19                       │
│   ◄ onlyleft.txt    left ││▶   20 - line number 20                       │
│   ► onlyright.txt  right ││    20 + LINE NUMBER 20 changed               │
│   ✓ same.txt             ││    21   line number 21                       │
│   ◆ uni.txt         safe ││    22   line number 22                       │
╰──────────────────────────╯╰──────────────────────────────────────────────╯
 j/k move  Enter open diff  m merge  / filter  c copy  r reload  ? help
```

The bottom line shows the keys that work right now, and `?` lists them all.

### Interactive Controls

#### File List
- **↑/↓** or **j/k**: Move; the diff follows the selection
- **g/G**, **PgUp/PgDn**: Top/bottom, page up/down
- **Enter**, **Tab** or **Ctrl+D**: Focus the diff, on its first change
- **/**: Filter by name (Enter keeps the filter, Esc clears it)
- **m**: Merge the selected file
- **H**: Show the selected file's history
- **c**: Copy files that exist on only one side
- **r**: Reload from disk
- **x**: Swap left and right
- **F**: Open both folders in your external diff tool
- **o**: Change the paths
- **F2** or **Ctrl+G**: Compare git branches and commits
- **?**: Show help
- **q/Ctrl+C**: Quit

#### Diff (Unified & Side-by-Side)
- **↑/↓** or **j/k**: Move a line
- **g/G**, **PgUp/PgDn**: Top/bottom, page up/down
- **]** / **[**: Jump to the next / previous change
- **h/l** or **←/→**: Scroll sideways
- **s**: Switch between unified and side-by-side, staying on the same line
- **n** / **p**: Next / previous file
- **Tab** or **Esc**: Back to the file list
- **m**: Merge (only for files on both sides); on a git conflict it opens the conflict resolver
- **e** / **E**: Edit the right / left file at the cursor line
- **D**: Open the file pair in your external diff tool
- **R**: Resolve a git merge conflict with `git mergetool`
- **H**: Show this file's history
- **r**, **x**, **c**: Reload, swap, copy, as in the file list

#### Merge
The status line says what saving will do. A ticked change makes the target match the other side, so with target RIGHT a ticked insertion is removed from the right file.

- **↑/↓** or **j/k**: Move a line
- **]** / **[**: Jump to the next / previous change
- **h/l** or **←/→**: Scroll sideways
- **Space**: Tick the change on the current line
- **Enter**: Tick the whole block
- **t**: Switch the target (left/right file; a git revision can't be a target)
- **a** / **n**: Tick all / none
- **s**: Save over the target (the previous version is kept as `<file>.orig`). If the file changed on disk after it was loaded, the first **s** warns and a second one replaces those edits
- **r**: Reload from disk
- **Esc**: Back to the diff

#### Conflicts (`Enter` or `m` on a git conflict)
Conflicted files are listed first. Ours and theirs are labelled with what they are, since in a rebase ours is the branch you're rebasing onto and theirs is your own commit.

- **↑/↓**, **j/k** or **]**/**[**: Move between conflicts
- **n** / **p**: Next / previous conflicted file (choices are kept)
- **o** / **t**: Take ours / theirs. For a file that one side deleted, or a binary file, this chooses the whole file, or its deletion
- **e**: Write this conflict's result in your editor
- **v**: Show or hide the common ancestor
- **PgUp/PgDn**, **h/l**: Scroll the conflict
- **b** / **B**: Take both (ours first / theirs first)
- **u** / **U**: Undo this choice / every choice
- **O** / **T**: Take ours / theirs for every conflict
- **s**: Save the chosen resolutions (unresolved conflicts keep their markers; the version before your first save is kept as `<file>.orig`). If the file changed on disk, nothing is saved and it's reloaded, keeping the choices that still apply
- **A**: Save and mark resolved (`git add`), then go to the next conflicted file. After the last, the git command that finishes the merge or rebase is shown. katCompare never runs it. If lines that look like conflict markers remain, the first **A** warns and a second goes ahead
- **r**: Reload from disk
- **E**: Edit the file at the current conflict
- **R**: Resolve in your external merge tool instead
- **Esc**: Back to the diff

#### History (`H` on a file in a git repository)
See [File history](#file-history).

- **v**: Switch between what each version changed and how it differs from the working copy
- **n** / **p**: Next / previous version
- **/**: Filter by subject, author, date or hash
- **Esc**: From the list, back to the comparison you came from

#### Copy (Directories Only)
- **↑/↓** or **j/k**: Move through the files on only one side
- **Space/Enter**: Tick a file
- **t**: Switch the direction (it starts on one that has files to copy)
- **a** / **n**: Tick all / none
- **s**: Copy the ticked files
- **Esc**: Back to the file list

#### Open Screen
Shown when you start `katcmp` with no paths, or press **o**. Paths are suggested as you type, and you can paste them.

- **Tab** or **↑/↓**: Choose a suggestion (with one suggestion, Tab completes it). Tab moves to the next field when none are showing
- **Shift+Tab**: Previous field
- **Enter**: Accept a suggestion, then move on and compare
- **Esc**: Close the suggestions, then go back to the comparison
- **F2**, **Ctrl+G** or the **Git** button: Compare git branches and commits (Zellij, for one, keeps Ctrl+G for itself)
- **F1**: Help (`?` and `q` are ordinary characters in a path)
- **Ctrl+C**: Quit

## File history

Press `H` (GUI: **History**) on a file in a git repository, or start with `--history <file>`. The file list becomes the commits that changed that file, newest first and following renames, with any uncommitted changes on top. **M**, **A**, **D**, **R** and **C** mark versions that modified, added, deleted or renamed it, or copied it from another file.

Each version shows what it changed. `v` (GUI: **vs working copy**) compares it with the file as it is now instead. The diff views, filter and external diff tool work as usual, but nothing can be merged, copied or swapped. `Esc` goes back.

- When comparing two refs, the history is the right ref's, or the left's if the right never had the file.
- For two files or folders, it's the right file's history, or the left's if the right isn't in a repository.
- The latest 1,000 versions are listed.
- As in `git log --follow`, a change made only while resolving a merge isn't listed.
- Binary files have no history view.

## Config file

katCompare creates a settings file the first time the GUI or TUI runs. After that the file is yours: katCompare never changes or replaces it, and new settings use their default until you add them. Delete it to get a fresh copy the next time the app starts.

| OS | Location |
|----|----------|
| Linux | `~/.config/katcompare/config.toml` (or under `$XDG_CONFIG_HOME`) |
| macOS | `~/Library/Application Support/katcompare/config.toml` |
| Windows | `%AppData%\katcompare\config.toml` |

The GUI's and TUI's help screens show the exact path. Under WSL, the Windows and Linux builds each have their own file, since each uses its own OS's location. `katcmp-win` runs the Windows build, so it uses the one in `%AppData%`.

A copy made by an earlier version keeps working, and any setting it doesn't mention uses the default below. To get these comments too, delete it and restart.

```toml
[compare]
# Files and folders to skip when comparing folders.
# ignore = ["node_modules", "build", "dist", "*.log", "docs/generated/"]
ignore = []
show_hidden = false          # include dotfiles like .github (.git is always skipped)
hide_identical = false       # when comparing folders, list only the files that differ
ignore_line_endings = false  # treat CRLF and LF as the same
ignore_whitespace = "none"   # "none", "trailing" (at line ends) or "all" (anywhere)

[view]
default_view = "unified"       # the view to start in: "unified" or "sidebyside"
default_merge_target = "left"  # the side a merge saves to: "left" or "right"

[tools]
editor = ""  # ahead of $KATCMP_EDITOR, $VISUAL and $EDITOR; see below

[gui]
auto_collapse_paths = false  # collapse the paths bar after you run Compare
font_family = ""             # the interface's font; empty is the built-in one
font_size = 13               # the interface's size, from 8 to 32
diff_font_family = ""        # the diff text's font; empty is the built-in one
diff_font_size = 12.5        # the diff text's size, from 8 to 32
```

- **`ignore`** uses simple matching, not full `.gitignore` syntax. A name or wildcard matches at any depth, one containing `/` matches from the compared folder, and one ending in `/` matches only folders. Ignored folders aren't read at all, so listing `node_modules` also saves the time and memory of loading it. A path you name directly is always compared.
- **`ignore_line_endings` and `ignore_whitespace`** change what counts as a difference, and the file header says when either is on, because a file can show as the same while its bytes differ. Saving a merge keeps the target's own text on every line it doesn't change. With `ignore_line_endings` on, lines brought across take the target's most common line ending, so a merge can't leave a mixed file.
- **Fonts** are for the GUI, since a terminal chooses its own. In the GUI, `Ctrl+=` and `Ctrl+-` make all the text larger or smaller on the fly, staying within 8 to 32, and `Ctrl+0` goes back to the sizes in this file. That zoom is remembered between runs, and the file isn't changed. In the TUI, use your terminal's own zoom, which is `Ctrl+=` and `Ctrl+-` in Windows Terminal and many others: the layout adjusts to fit. `font_family` and `diff_font_family` take the name of a font you have installed, or a list to try in order, such as `"Cascadia Code, Consolas"`. A font that isn't installed falls back to the built-in one. A monospaced font keeps columns lined up in the diff. `font_size` scales the whole interface in proportion, buttons included
- **`editor`**: put double quotes around a path with spaces, and on Windows wrap the whole value in single quotes so backslashes work: `editor = '"C:\Program Files\Notepad++\notepad++.exe" -n'`. An editor that needs a terminal is skipped in the GUI, so the same setting can suit the TUI.

Edits apply on your next comparison, with no restart, except `default_view` and the TUI's `default_merge_target`, which are read when the app starts. If a setting is invalid or the file can't be read, the app uses all the defaults, says what's wrong, and leaves the file for you to fix.

Diff and merge tools aren't in this file. They come from git config, as described below.

## Editor & external diff tools

Both the GUI and the TUI can hand the current file off to other apps.

**Editor.** The first one found is used:
1. `$KATCMP_EDITOR`
2. `$VISUAL`
3. `$EDITOR`
4. the OS default app (`xdg-open` / `open` / `start`)

The `editor` setting in the [config file](#config-file) comes before all of these. The value can include arguments, for example `KATCMP_EDITOR="code --wait"`. The GUI has no terminal, so it skips terminal-only editors (`nvim`, `emacsclient -t`, `nano`, …) and moves on to the next choice. The TUI prefers terminal editors: if `$VISUAL` is a GUI editor (e.g. `emacsclient -c`) and `$EDITOR` runs in a terminal (e.g. `emacsclient -t`), the TUI uses `$EDITOR`. `$KATCMP_EDITOR` always wins. The TUI suspends itself while a terminal editor runs. Jumping to a line works for vi/vim/nvim, emacs/emacsclient, nano, micro, VS Code, Zed, Sublime and Helix.

**Diff and merge tools** come from your git config, so set them once:

```bash
git config --global diff.tool meld       # or kdiff3, vscode, nvimdiff, bc, ...
git config --global merge.tool meld
git config --global diff.guitool meld    # optional: GUI-only choice (e.g. diff.tool = nvimdiff for the TUI)
```

The **TUI prefers terminal tools** (vimdiff, nvimdiff, or a custom `difftool.<name>.cmd` that runs a terminal program such as `emacsclient -nw`). It checks `diff.tool`, then `diff.guitool`, then any installed nvim/vim. It only uses a GUI tool when it can't find a terminal one. The **GUI** checks `diff.guitool`, then `diff.tool`, and always skips terminal tools. Merge tools follow the same rules with `merge.tool` / `merge.guitool`.

- **Git mode** runs `git difftool <ref> [<ref>] -- <file>`.
- **Plain files and folders** don't need to be in a git repository. Files are passed to `git difftool --no-index`, which works anywhere. If git isn't installed or no tool is configured, the app launches the tool directly: a `difftool.<name>.cmd` you've defined, or the first of meld / kdiff3 / VS Code it finds (nvim/vim `-d` too, but only in the TUI). A file that exists on only one side is compared against an empty file.
- **Whole folders** open directly in tools that support directories (meld, kdiff3, Beyond Compare).
- **Merge conflicts**: in git mode (ref vs working tree), files with unresolved conflicts during a merge or rebase are marked ⚠. Resolve them in the built-in conflict view (GUI **Conflicts**, TUI `m`), or with **Merge tool** / `R`, which runs `git mergetool -- <file>` and then reloads the list.

### Using katCompare as git's merge tool

```bash
git config --global merge.tool katcmp
git config --global mergetool.katcmp.cmd 'katcmp --mergetool "$BASE" "$LOCAL" "$REMOTE" "$MERGED"'
git config --global mergetool.katcmp.trustExitCode true
```

Use `katcmp-gui` in place of `katcmp` for the GUI, or `katcmp-win --wait` for the Windows GUI from WSL. Then `git mergetool` opens each conflicted file in the resolver. **A** (GUI: **Save & finish**) saves it and exits with 0, and git stages it. Closing without that exits with 1, so git knows the file isn't resolved.

### Using katCompare as a diff tool (WSL)

To have another program open its comparisons in the Windows GUI, run `katcmp-win --wait`:

```bash
# git difftool
git config --global diff.tool katcmp
git config --global difftool.katcmp.cmd 'katcmp-win --wait "$LOCAL" "$REMOTE"'
```

```toml
# katbackup: ~/.config/katbackup/config.toml
diff_tool = 'katcmp-win --wait "$LOCAL" "$REMOTE"'
```

`--wait` keeps `katcmp-win` running until you close the window, and the calling program pauses until then. Without it, `katcmp-win` returns immediately and the calling program deletes its temporary files, so the GUI stays on "Nothing loaded yet" and the status bar reports that a path can't be found.

## Color Legend

### Diff Colors
- **Blue background**: Added lines (+)
- **Red background**: Deleted lines (-)
- **Gray text**: Unchanged lines
- **Blue or red text, no background**: Unticked changes (merge mode)

### File Status Indicators
- **✓ Green checkmark**: Identical files (same content in both directories)
- **✗ Red X**: Different files (content differs between directories)
- **◄ Blue arrow**: File exists only in LEFT directory **[LEFT ONLY]**
- **► Orange arrow**: File exists only in RIGHT directory **[RIGHT ONLY]**
- **⚠ Yellow warning**: File has unresolved git merge conflicts **[CONFLICT]**
- **◆ Green diamond**: File saved from the Merge or Conflicts view and passed its checks **[MERGED · SAFE]**
- **▲ Yellow triangle**: File saved, but a check failed; the banner above the diff says which **[MERGED · CHECK]**

### Merge Status

After each save from the Merge or Conflicts view, both the GUI and the TUI check that:

- the file on disk matches the merge result when read back
- the `.orig` backup matches the previous version
- no `<<<<<<<` or `>>>>>>>` lines remain

The status lasts until the app closes, and clears if the file changes.

"Safe" doesn't mean the two sides now match, so unchecked changes only appear as "N skipped". It also doesn't cover edits made outside the app before the save: those are replaced, with the version they were in kept as `.orig`. Only the latest version is kept, so a second save overwrites the backup, except in the Conflicts view, which keeps the version before your first save. A file that deliberately contains conflict markers reads as "check".

The Merge toolbar also shows whether the target file matches the view right now:

- **● Saved · matches disk**: nothing is checked, and the file hasn't changed since it was loaded
- **○ Unsaved · saving removes 20 lines from f.txt**: checked changes aren't in the file yet, and this says what saving would do. A checked change makes the target match the other side, so with Apply to right, a checked insertion is removed from the right file
- **▲ Changed on disk**: the file changed or disappeared after it was loaded. Use **Reload**, or **Overwrite anyway** to replace those edits (in the TUI, **r** reloads, and **s** warns before a second **s** replaces them)

This is checked when you change a pick or return to the window, so it won't update while the window stays focused and idle. The TUI also checks just before saving, and notices you returning to its window if your terminal reports focus.

## 📄 Supported File Types

Files with any of the 60+ extensions or names below are always treated as text. Any other file is still compared if its content looks like text — the same heuristic git uses: it's non-empty and has no NUL bytes in the first 8000 bytes. So `.lock`, `.tf`, `.vue`, extensionless scripts, etc. work fine, while images, archives, and compiled binaries are skipped.

### Programming Languages
`.go` `.js` `.ts` `.py` `.java` `.c` `.cpp` `.h` `.hpp` `.rs` `.swift` `.kt` `.cs` `.vb` `.fs` `.php` `.rb` `.scala` `.clj` `.hs` `.elm` `.pl` `.pm` `.r` `.R` `.m`

### Web & Data Files
`.html` `.htm` `.css` `.xml` `.json` `.yaml` `.yml` `.toml` `.csv`

### Documentation & Text
`.txt` `.md`

### Configuration & Scripts
`.sql` `.ini` `.cfg` `.conf` `.config` `.properties` `.env` `.sh` `.bash` `.zsh` `.fish` `.ps1` `.bat` `.cmd`

### Build & Project Files
`.dockerfile` `.makefile` `.cmake` `.ninja` `.gradle` `.pom` `.gitignore` `.gitattributes` `.editorconfig`

### Special Files (no extension, matched case-insensitively)
`README` `LICENSE` `CHANGELOG` `AUTHORS` `CONTRIBUTORS` `Makefile` `Dockerfile` `Gemfile` `Rakefile` `Procfile`

> Note: hidden files (names starting with `.`) are skipped during directory scans, so a bare `.gitignore` won't show up when comparing directories even though its extension is on the supported list.

## How It Works

1. **Load Paths**: Enter file or directory paths in the input fields (with live autocomplete), or use `--git` to diff against a git ref/working tree
2. **Analyze All Files**: For directories, the tool finds ALL text files from both locations
3. **Categorize Files**: Files are marked as common (both sides), left-only, or right-only
4. **Select File**: Move through the list with the arrow keys or j/k, optionally filtering it with `/`
5. **View Diff**: See the comparison with color-coded changes beside the list, updating as you move
6. **Navigate**: Move through all files (common and unique) seamlessly
7. **Merge Changes**: Press 'm' to enter merge mode (only for common files)
8. **Save Results**: Choose which changes to keep and save the merged file

## Examples

### Comparing Two Files
```bash
./katcmp config.old.yaml config.new.yaml
```

### Comparing Project Directories
```bash
./katcmp ./project-v1 ./project-v2
```
This will find all files from both directories and allow you to compare them, merge changes, and copy unique files.

### Interactive Mode
```bash
./katcmp
```
Then enter paths interactively using the TUI.

### Comparing Against Git
```bash
# HEAD vs working tree (includes staged and unstaged changes)
./katcmp --git

# A specific commit vs working tree
./katcmp --git HEAD~1

# Two commits/refs against each other
./katcmp --git main feature-branch
```

### Copy Unique Files Between Directories
```bash
# Compare directories, then press 'c' to enter copy mode
./katcmp old-project/ new-project/
# Select files to copy and press 's' to copy them
```

## 🏗️ Architecture

### Core Components
- **TUI Layer**: Built with [Bubble Tea](https://github.com/charmbracelet/bubbletea) for responsive terminal interface
- **Styling**: [Lip Gloss](https://github.com/charmbracelet/lipgloss) for beautiful colors and layouts
- **Diff Engine**: LCS-based line-level diff for accurate comparisons
- **File System**: Smart file detection and recursive directory traversal
- **Git Integration**: Shells out to `git` to diff refs/working tree for `--git` mode

### Project Structure
```
internal/
├── ui/         # TUI state and keys (model.go), rendering (views.go, layout.go, text.go)
├── differ/     # Diff computation engine
├── merge/      # Merge functionality and change selection
├── file/       # File operations and type detection
├── git/        # Git ref / working-tree comparison support (--git mode)
└── external/   # Launching editors and external diff/merge tools

katcmp-gui/    # Wails desktop GUI (same Go module, imports internal/) — see "Desktop GUI (Wails)" above
examples/       # Sample files for testing
```

## 🎛️ Advanced Usage

### Keyboard Shortcuts Summary
| Key | File List | Diff | Merge | Copy | Description |
|-----|-----------|------|-------|------|-------------|
| `↑/↓`, `j/k` | ✅ | ✅ | ✅ | ✅ | Move |
| `g/G`, `PgUp/PgDn` | ✅ | ✅ | ✅ | ❌ | Top/bottom, page up/down |
| `Tab` | ✅ | ✅ | ❌ | ❌ | Switch between the file list and the diff |
| `Enter` | ✅ | ❌ | ✅ | ✅ | Open the diff / Tick a block / Tick a file |
| `Ctrl+D` | ✅ | ❌ | ❌ | ❌ | Open the diff |
| `h/l` or `←/→` | ❌ | ✅ | ✅ | ❌ | Scroll sideways |
| `]/[` | ✅ | ✅ | ✅ | ❌ | Jump to next/previous change |
| `/` | ✅ | ✅ | ❌ | ❌ | Filter the file list |
| `s` | ✅ | ✅ | ✅ | ✅ | Switch view / Save / Copy |
| `n/p` | ✅ | ✅ | ❌ | ❌ | Next/previous file |
| `m` | ✅ | ✅ | ❌ | ❌ | Merge / resolve a conflict (`Enter` too, on a conflicted file) |
| `c` | ✅ | ✅ | ❌ | ❌ | Copy files on only one side |
| `r` | ✅ | ✅ | ✅ | ❌ | Reload from disk |
| `x` | ✅ | ✅ | ❌ | ❌ | Swap left and right |
| `F` | ✅ | ✅ | ❌ | ❌ | Open both folders in the diff tool |
| `o` | ✅ | ✅ | ❌ | ❌ | Change the paths |
| `F2`, `Ctrl+G` | ✅ | ✅ | ❌ | ❌ | Compare git refs |
| `e`/`E` | ✅ | ✅ | ❌ | ❌ | Edit right/left file in your editor |
| `D` | ✅ | ✅ | ❌ | ❌ | Open in external diff tool |
| `R` | ✅ | ✅ | ❌ | ❌ | Resolve git conflict with mergetool |
| `H` | ✅ | ✅ | ❌ | ❌ | Show the file's history (`v` there switches what versions are compared with) |
| `t` | ❌ | ❌ | ✅ | ✅ | Switch merge target / copy direction |
| `a/n` | ❌ | ❌ | ✅ | ✅ | Tick all / none |
| `Space` | ❌ | ❌ | ✅ | ✅ | Tick the current change/file |
| `Esc` | ❌ | ✅ | ✅ | ✅ | Back (in the file list: clear the filter) |
| `?` | ✅ | ✅ | ✅ | ✅ | Show help |
| `q`/`Ctrl+C` | ✅ | ✅ | ✅ | ✅ | Quit |

### Performance Tips
- A folder comparison reads only the start of each file, to tell text from binary, and keeps no file text in memory until you open a file. Files of different sizes are known to differ without being read. Files of the same size are compared once and not kept
- The diff (Myers' algorithm, as in git and GNU diff) uses memory proportional to file size. In testing, a 12,000-line file with scattered changes took about 4 ms and 7 MB, and a 200,000-line file about 80 ms and 125 MB. Very large files with little in common stop looking for the shortest possible diff, so the result is correct but may not be minimal
- In the GUI, every line of a large file is on the page, so opening a 50,000-line file takes a few seconds. Merge ticks stay quick. The TUI draws only what's on screen
- `ignore` in the [config file](#config-file) skips folders like `node_modules` entirely
- Git mode still loads each changed file's text, because it comes from `git show`
- A file you open shows its text as of that moment, which can be newer than the list if it changed after loading. Reload to refresh the list. While a file is open, an outside edit shows as **Changed on disk**

## License

MIT License - see [LICENSE](LICENSE) file for details.

## 🧪 Testing

Run the included test suite:
```bash
# Run Go unit tests
task test

# Try with examples
task demo
```

## 🚀 Building from Source

Build tasks use [go-task](https://taskfile.dev) (`go install github.com/go-task/task/v3/cmd/task@latest`); run `task --list` to see them all.

```bash
# Clone and build
git clone https://github.com/devinthemtn/katCompare.git
cd katCompare
task deps
task build

# Or build for multiple platforms
task build-all

# Install TUI + GUI to $(go env GOPATH)/bin (optional)
task install
```

## 🤝 Contributing

Contributions are welcome! Areas for improvement:
- Additional file type support
- Syntax highlighting within diffs
- Copy operation undo/rollback
- Export diff results
- Configuration file support
- Undo/redo for merge operations
- Directory structure visualization

Please feel free to submit issues, feature requests, or pull requests.

## 📋 Roadmap

- [x] Interactive merge mode with selective change application
- [x] Complete directory analysis (all files, not just common ones)
- [x] File source identification with clear indicators
- [x] Copy mode for easily copying unique files between directories
- [x] Side-by-side comparison view with unified/split toggle
- [x] File filtering by name
- [x] Path autocomplete
- [x] Integration with Git for ref/working-tree diffs
- [x] Built-in git merge conflict resolution
- [x] Works as git's merge tool
- [x] Native desktop GUI (Wails) — see [Desktop GUI (Wails)](#desktop-gui-wails)
- [ ] Syntax highlighting for code diffs
- [ ] Three-way merge support
- [ ] Export diffs to HTML/PDF
- [ ] Configuration file support
- [ ] Plugin system for custom file types
- [ ] Undo/redo functionality in merge mode
- [ ] Directory tree visualization
