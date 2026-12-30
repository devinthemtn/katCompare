# Changelog

All notable changes to katCompare (`katcmp`, `katcmp-gui`, `katcmp-win`).
Versions follow [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [2.3.0] - 2026-12-29

### Changed
- TUI: large diffs take less memory. Side-by-side rows are built only when that
  view is used, and the limit on recently viewed diffs counts all they hold.
- Git mode takes far less memory when many files changed. It no longer holds both
  sides of every one: files in the working tree are read when opened, and text
  from git is kept up to 16 MB and read again past that.
- GUI: large diffs put fewer nodes in the page, and the window icon takes less
  memory on Linux.
- The Linux amd64 TUI release is statically linked, so it no longer depends on
  the system's glibc version.

## [2.2.0] - 2026-12-26

### Added
- History of a single file: the commits that changed it, following renames, with
  each one's diff, or its differences from the working copy. Open it with `H`
  (GUI **History**) on a file in a git repository, or with `--history <file>`.

### Fixed
- GUI: a file that can't be read shows the reason, instead of leaving the
  previous file's diff on screen.

### Security
- Vite, which builds the GUI, is updated to 8.4.6 (GHSA-p4f5-76q4-ffq7). It
  affects only the development server, not released builds.

## [2.1.1] - 2026-12-13

### Security
- Built with Go 1.26.12, which fixes four vulnerabilities in the standard
  library's `net/http` (GO-2026-7037, GO-2026-7049, GO-2026-7051 and
  GO-2026-7052). They are reachable only through the GUI's local web view, so
  the risk was low, but every binary carried the vulnerable code.

## [2.1.0] - 2026-12-13

### Added
- Conflicts: write a result yourself (GUI **Edit…**, TUI `e`), see the common
  ancestor, and get the words that differ highlighted.
- Conflicts where one side deleted the file, or the file is binary, can be
  resolved by choosing a side.
- After a file is marked resolved, the next conflicted file opens. After the
  last, the git command that finishes the merge or rebase is shown.
- Ours and theirs say what they are, as they swap over in a rebase.
- GUI: `--git [left_ref] [right_ref]` opens on a git comparison, as in the TUI
  (and `katcmp-win --git`).
- `--mergetool` runs `katcmp` or `katcmp-gui` as git's merge tool.

### Changed
- Conflicted files are listed first. In the TUI, `Enter` opens the resolver,
  `e` edits one conflict and `E` the file, and long conflicts scroll.
- Conflict choices are kept when changing files, reloading or using an editor,
  and quitting the TUI with `q` warns about them.
- Git comparisons start git once instead of once for each file.

### Fixed
- Files with spaces or non-ASCII characters in their names were left out of git
  mode, and conflicted binary files were too.
- Saving conflicts could replace edits made outside the app, or put choices on
  the wrong conflicts.
- Files with mixed line endings or incomplete markers could be marked resolved
  with conflict markers still in them.
- The `.orig` backup of a conflicted file was replaced by a second save.
- A second merge save to the same file replaced its `.orig` backup, losing the
  original. A save also replaced any `.orig` file already there; it now uses
  the next free name (`file.1.orig`, ...) instead.
- Saves write a temporary file and rename it into place, so a crash or a full
  disk can't leave the file half-written.
- Copying files that exist on one side replaced a file that had appeared on
  the other side since the comparison was loaded, and dropped permissions such
  as the executable bit.
- GUI: overlapping requests from the page, such as a reload during a copy,
  could see half of an old comparison and half of a new one.

## [2.0.0] - 2026-11-21

### Added
- GUI: `q` and `Ctrl+Q` quit, and ask first when there are unsaved merge picks
  or conflict choices.
- GUI: `/` focuses the file filter (`Esc` clears it), `1`–`4` switch views and
  `r` reloads the comparison from disk.
- `katCmp` alias installed alongside `katcmp`, `katcmp-gui` and `katcmp-win`.
- `task release` and `task release-publish` for building and publishing
  releases, with safety checks: the build must match the tag on `HEAD`, the
  working tree must be clean and `main` must be checked out.
- `task test-race` runs the tests with the race detector.

### Changed
- Built with Go 1.26.11 (pinned with a `toolchain` line in `go.mod`), which
  picks up the standard library security fixes since 1.26.8.
- Published TUI binaries are stripped and built with `-trimpath`.
- `.orig` merge backups and old `filecmp` build leftovers are ignored by git.

### Removed
- Old demo and test shell scripts in the repo root, and the `demo*`,
  `test-responsive` and `test-width-fix` tasks that ran them.
- Unused `merge.SaveWithBackup` (replaced by `SaveVerified`).

## [1.4.0] - 2026-11-08

### Added
- GUI focus mode, and a config file with settings, including fonts.
- GUI font zoom keys.
- TUI two-pane layout, matching the GUI.
- TUI Git button and `F2` key to open the git picker.
- `--wait` for `katcmp-win`, for use as a git diff tool.
- GUI shows merged, safe and saved status, and the Merge toolbar says what
  saving will do.

### Changed
- Faster, lighter comparisons.
- Merge and Conflicts toolbars stay visible while scrolling.
- Unticked lines are easier to read in the GUI's Merge view.
- Binary files are left out of git mode, as in a folder comparison.

### Fixed
- CRLF line endings are kept when saving a merge.
- Merge and copy bugs.

## [1.3.0] - 2026-10-31

### Added
- Resolve git conflicts in the app and save merges over the target file.
- Next/previous change navigation in the GUI and TUI.
- Compare is highlighted when the inputs don't match what's displayed.
- Windows git can use repos inside WSL.

### Changed
- Renamed to katCompare (`katcmp`, `katcmp-gui`, `katcmp-win`), with a new
  KC app icon.
- GUI upgraded to Wails v3.
- Makefile replaced with a go-task Taskfile.
- GUI file dialogs open in the current directory.

### Fixed
- Child processes no longer open console windows in the Windows GUI.

## [1.2.0] - 2026-10-30

### Added
- Git dropdown picker.
- Per-user Windows installer (`task build-win-installer`).
- `task install` under WSL also installs the Windows builds.

### Changed
- Less duplicated code between the TUI and GUI.

## [1.1.0] - 2026-10-29

### Added
- `--version` flag, and the version shown in TUI and GUI help.

## [1.0.0] - 2026-10-29

First release: a TUI and a GUI for comparing files and folders, with external
editor and diff tool support. Unknown file types are treated as text when
they look like text.

[Unreleased]: https://github.com/devinthemtn/katCompare/compare/v2.3.0...HEAD
[2.3.0]: https://github.com/devinthemtn/katCompare/compare/v2.2.0...v2.3.0
[2.2.0]: https://github.com/devinthemtn/katCompare/compare/v2.1.1...v2.2.0
[2.1.1]: https://github.com/devinthemtn/katCompare/compare/v2.1.0...v2.1.1
[2.1.0]: https://github.com/devinthemtn/katCompare/compare/v2.0.0...v2.1.0
[2.0.0]: https://github.com/devinthemtn/katCompare/compare/v1.4.0...v2.0.0
[1.4.0]: https://github.com/devinthemtn/katCompare/compare/v1.3.0...v1.4.0
[1.3.0]: https://github.com/devinthemtn/katCompare/compare/v1.2.0...v1.3.0
[1.2.0]: https://github.com/devinthemtn/katCompare/compare/v1.1.0...v1.2.0
[1.1.0]: https://github.com/devinthemtn/katCompare/compare/v1.0.0...v1.1.0
[1.0.0]: https://github.com/devinthemtn/katCompare/releases/tag/v1.0.0
