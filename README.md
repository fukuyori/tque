# tque

[English](README.md) | [日本語](README.ja.md)

tque is a terminal task manager with a CLI and an interactive TUI in one executable. Organize tasks into a hierarchy, track dependencies, set start and due dates, and manage manual or automatic progress. Tasks are kept by the Windows server `tque-server`, and the CLI and TUI on each PC connect to it (see [Server](#server)).

For everyday use, see the [User Manual](docs/user-manual.md). A [Japanese manual](docs/user-manual.ja.md) is also available.

See the [implementation and verification record (Japanese)](docs/implementation-status.md) for tested platforms and outstanding distribution work. A successful cross-build does not establish that the binary works on its target platform.

Windows targets Windows 11; the installer requires build 22000 or later and does not install on Windows 10.

## Screenshots

Interactive task tree with progress, due dates, and dependency indicators (Japanese UI).

![tque TUI showing hierarchical tasks and progress](images/screenshot1.png)

Adding tasks and listing the task tree from the CLI.

![tque CLI showing task creation and tree output](images/screenshot2.png)

## Build and run

```powershell
# Windows / PowerShell
go test ./...
go vet ./...
./scripts/build-release.ps1
./.work/build/tque.exe
```

```sh
# macOS / Linux, with Go installed
go test ./...
go vet ./...
bash scripts/build-release.sh "$(go env GOOS)" "$(go env GOARCH)"
./.work/build/tque-$(go env GOOS)-$(go env GOARCH)
```

The toolchain specified in `go.mod` is Go 1.27.3. Building may download that toolchain and dependencies. Running the application does not require Go, PowerShell, or an external database. Each build also produces the server, `tque-server`, with the version from `VERSION` embedded.

The examples below assume the executable is named `tque` and is on PATH. Otherwise, replace `tque` with its path, such as `.\tque.exe` in PowerShell.

## CLI

For command details and option tables, see [Commands](docs/user-manual.md#commands), [Add and edit options](docs/user-manual.md#add-and-edit-options), and [Listing, searching, and sorting](docs/user-manual.md#listing-searching-and-sorting) in the user manual.

Use `newproject` to create a top-level task. Use `add --parent ID` to create a child; the parent is required. `newproject` accepts the same creation attribute options except `--parent`. Replace previous parentless calls to `tque add "Title"` with `tque newproject "Title"`. Omitting `--parent ID` from `add` is a usage error (exit code 2).

```text
tque newproject "Prepare release" --due +7d
tque add "Storage work" --parent 1
tque add "Implement storage" --parent 2 -p 50
tque add "Integration tests" --parent 2 --dep 3
tque ls --all --tree
tque ls --search storage --sort due
tque ls --due-today
tque ls --ready --json
tque edit 2 -p auto
tque edit 2 --due none
tque edit 2 --note "A one-line note"
tque edit 2 --note-file memo.txt
tque show 2
tque done 3
tque undone 3
# Destructive: deletes task 1 and all descendants without a prompt
tque rm 1 --cascade
```

Replace example IDs with the IDs returned when you create tasks.

Use `tque renumber 8 6` (or `i` in the TUI) to change display numbers. Deleted numbers are never reused. Data from 0.9 and earlier is imported with `tque import FOLDER` (see the manual).

- `ls` shows incomplete tasks by default; `--all` includes completed tasks. `--due-today` includes overdue tasks.
- `--dep 2,3 --dep 4` accepts multiple dependencies. Editing replaces the entire dependency list.
- Use `none` with `edit --dep`, `--start`, `--due`, or `--note` to clear an attribute.
- A note is multi-line text of up to 10,000 code points. `--note-file` reads a UTF-8 file, or standard input when given `-`. Tasks with a note are marked `[note]`; `show ID` prints the whole note.
- `--tree --json` and `--ready --blocked` are invalid combinations.
- Progress of 100% does not automatically complete a task. Completing a parent does not complete its children; a parent can be completed only when all of its descendants are completed.
- Automatic progress averages the displayed progress of immediate children. `[manual]` indicates a fixed manual value.
- Incomplete dependencies produce a warning; they do not prevent editing or completion. Tasks referenced by dependencies outside the deletion set cannot be deleted.
- `rm ID` deletes without a confirmation prompt. `rm ID --cascade` also deletes all descendants. There is no undo.
- Exit codes: 0 success, 1 task/configuration/server error, 2 usage error, 3 result unknown, 4 cannot connect (nothing sent; safe to retry). For code 3, do not repeat the change; check the displayed request ID with `tque request REQUEST-ID`.
- `tque export [FILE]` writes every task in the `ls --json` format. The connection token is shown and renewed on the server PC: from the tray menu on Windows, with `tque-server --show-connection` and `--renew-token` on macOS and Linux.

## TUI

Run `tque` without arguments, or use `tque --tui`, in an interactive terminal.

| Key | Action |
| --- | --- |
| Up/Down or k/j | Move selection |
| PageUp / PageDown | Move by a page |
| g | Enter a task ID and press Enter to jump; expands ancestors within the current filters and root |
| J / K | Scroll down / up while keeping the selected screen line fixed |
| Left/Right | Collapse, expand, or navigate between parent and child |
| Enter / Esc | Open full details / return |
| a / A | Add a child of the selected task / a task on the same level |
| e | Open the edit screen for the title, dates, progress, dependencies, registrant, and assignee; Enter saves them together |
| E | Edit the note in an external editor; save and close the editor to apply |
| i | Renumber the selected task |
| Space | Toggle completed/incomplete |
| + / - | Change progress by 10 and switch to manual mode |
| x / Delete | Confirm deletion: y deletes; n, Esc, or Enter cancels |
| / | Search titles; Left/Right move the text cursor while typing |
| f | Cycle all → incomplete → due through today → overdue → ready |
| c | Toggle completed tasks (all ↔ incomplete; other filters switch to all) |
| o | Cycle ID/due-date/name sort |
| r | Reload tasks from the server |
| ? | Show help, including the full server address and latest notification |
| q / Ctrl+C | Quit; q is ordinary text in an input field |

In the edit screen, Up/Down select a field, Enter saves all changes, and Esc cancels. Empty date or dependency input clears it. The note editor is taken from the `EDITOR` environment variable; without it, `notepad` is used on Windows and `vi` elsewhere. Full details show the whole note. In search input, Enter keeps the query and Esc restores the previous query. Esc in the task list clears only the search, keeping the filter.

To manage several projects, put each project's tasks under a top-level task and start with `tque --root NAME_OR_ID` to show only that task and its descendants. Any task can be the root. If several titles match, the TUI asks which one to open. `tque ls --root NAME_OR_ID` limits a listing the same way. In the TUI, the root and its descendants start expanded; add `--collapse-done` to keep completed tasks collapsed.

Use `-r` for `--root` and `-c` for `--collapse-done`, for example `tque -r Blog -c` or `tque ls -r Blog`.

The TUI starts with every parent collapsed, showing only top-level tasks. Expanding a parent shows its immediate children; deeper parents stay collapsed. Reloading with `r` keeps your expanded/collapsed state.

Filtered trees retain ancestors as `[context]`; they are excluded from the match count. `!dep` means an incomplete dependency; `!` after a due date marks an overdue incomplete task.

Each change is saved individually. Update keys pressed during a save are ignored. During a save, only Ctrl+C requests exit after success; q is ignored. If the edited task was changed elsewhere, the TUI reloads the latest data and retains the draft for explicit reconfirmation. Changes from other PCs appear within about two seconds. When the server is unreachable the header shows “接続断” (disconnected) and editing is disabled until it reconnects.

## Server

tque 1.2.0 keeps tasks in an SQLite database managed by `tque-server` on one PC running Windows, macOS, or Linux. The CLI and TUI on Windows, macOS, and Linux connect to it, so several PCs share the same tasks. A single PC also runs the server locally.

- The Windows installer is for the server only. Use it on the server PC to install `tque-server.exe`. The server starts at logon (an installer option, checked by default) and lives in the notification area (start, stop, restart, back up now, show connection details, renew token, quit).
- **On Linux the server does not start until you log in, by default.** To run it from boot without a login, run `loginctl enable-linger` once as the account that runs the server.
- On macOS and Linux, `tque-server` is in the ZIP, in the deb package for Debian and Ubuntu, and in the macOS server installer. It runs without a tray icon, started by systemd or launchd with the files in `service/`, and is controlled with `--status`, `--restart`, `--backup`, `--show-connection`, `--renew-token`, and `--quit`.
- On a PC where 0.9 or earlier was installed with the Windows installer, uninstall the old tque from Windows Settings → Apps → Installed apps before using 1.0.0 or later. The old uninstaller removes the old `tque.exe` and the PATH entry it added. It does not delete the data folder of 0.9 and earlier, so you can still run `tque import` afterwards.
- The client `tque` is the executable from the ZIP on every PC, including the server PC, and has the same features everywhere. Clients on the server PC need no configuration.
- To accept other PCs, set `listen_tls` (default port 8766) on the server PC, show the connection details (接続情報を表示 in the tray, or `tque-server --show-connection`), and copy the token and certificate fingerprint into each client's `~/.tque/config.json` under `servers`. Clients verify the pinned fingerprint and never send the token over plain HTTP to another PC.
- `allow` and `deny` limit which PCs may connect to `listen_tls` (`deny` wins). On Windows, the firewall must allow inbound connections to `tque-server.exe`; if Cancel was chosen at the Windows Security prompt shown when the server first listens, see the manual for the fix.
- On a configuration error the Windows server shows the reason in a message box and stays in the tray, stopped; on macOS and Linux a start reports the reason and exits. The log (`server.log`) keeps 90 days.
- The server backs up the database at start, daily, and on demand, keeping 20 generations. Restoring is a manual file replacement while the server is stopped.
- Every PC must run the same tque version.
- Data from 0.9 and earlier is not migrated automatically; import it once with `tque import FOLDER`.

See the [manual](docs/user-manual.md#server-and-connection-setup) for configuration, import, backup, and recovery.

## GitHub Actions ZIP builds

The `test-and-package` workflow runs on branch pushes, `v*` tag pushes, pull requests, and manual dispatch. It validates `VERSION`, tests on Windows, macOS, and Linux, then builds ZIPs for five OS/architecture combinations on Ubuntu.

ZIP names use the version in `VERSION`:

```text
tque-1.2.0-windows-amd64.zip
tque-1.2.0-windows-arm64.zip
tque-1.2.0-darwin-arm64.zip
tque-1.2.0-linux-amd64.zip
tque-1.2.0-linux-arm64.zip
```

`darwin` means macOS, which is supported on Apple silicon (arm64) only. Each ZIP contains a directory with the same base name, containing the client `tque` and the server `tque-server` (`.exe` on Windows), the `service/` registration files on macOS/Linux, both README languages, CHANGELOG, docs (the English and Japanese user manuals and their images), the application license, and dependency licenses. Unix executables are archived with execute permissions.

In GitHub, open **Actions → test-and-package → a successful run → Artifacts**, then download the desired target. Each artifact includes the ZIP and its `.zip.sha256` checksum. The artifact download is a wrapper archive containing the named ZIP; extract that ZIP as well. Builds use the runner's temporary directory rather than placing bare executables in the repository's `dist` directory. A version-tag push also publishes a GitHub Release as described below. The workflow does not create tags or signed installers.

### Publish a version-tag release

Push a tag named exactly as the contents of `VERSION`, such as `1.2.0`. Commit and push the intended source and workflow changes before tagging that commit. A mismatched tag is rejected before testing or packaging. The format is `MAJOR.MINOR.PATCH` without a `v` prefix; prerelease suffixes are not accepted.

After all three OS test jobs and all five packaging jobs succeed, the release job downloads the artifacts from that same run, checks each ZIP and SHA256, and publishes a release titled `tque 1.2.0` with automatically generated notes. The assets are five ZIP files, two deb packages (Linux amd64 and arm64), and a `.sha256` file for each; download them directly from the repository's Releases page. These are application binaries, not signed installers.

Only a **tag push** publishes a release. Branch pushes, pull requests, and manual workflow dispatch only build artifacts. The release job alone receives `contents: write` through the built-in `GITHUB_TOKEN`; no personal access token is needed. An existing release is not overwritten on reruns. If uploading fails, inspect the existing release/draft and assets before retrying. Tag creation and pushing remain explicit maintainer actions. See [GitHub CLI release creation](https://cli.github.com/manual/gh_release_create).

The project's [MIT license](LICENSE) identifies the copyright holder as `fukuyori`. The license prerequisite for ZIP creation is satisfied.

Workflow reference: [setup-go version-file support](https://github.com/actions/setup-go/blob/main/docs/advanced-usage.md) and [upload-artifact documentation](https://github.com/actions/upload-artifact).

The packaging script can also be tested in a Unix environment with Go and `zip` installed:

```sh
bash scripts/build-release.sh linux amd64
bash scripts/package-zip.sh linux amd64
```

On Windows, `scripts/package-zip.ps1` makes the same ZIP in PowerShell: `dist/tque-<version>-windows-<arch>.zip` and its `.zip.sha256` (change the folder with `-OutputDirectory`; an existing ZIP and `.zip.sha256` of the same name are replaced once the new ones are complete). With `-Sign`, the `tque.exe` and `tque-server.exe` in the ZIP are signed (`CODESIGN_CERT`). The working folder is removed at the end.

```powershell
./scripts/build-release.ps1 -Arch amd64
./scripts/package-zip.ps1 -Arch amd64 -Sign
```

Explicit relative output paths in the build and collection scripts are resolved against the caller's working directory. Verify a downloaded ZIP with `sha256sum -c NAME.zip.sha256` on Linux or `shasum -a 256 -c NAME.zip.sha256` on macOS.

## Shell completion

Generate completion for `powershell`, `bash`, `zsh`, or `fish`. Profiles are not modified automatically.

```powershell
tque completion powershell | Out-String | Invoke-Expression
```

```sh
# Bash
source <(tque completion bash)
# Zsh
autoload -Uz compinit; compinit
source <(tque completion zsh)
# Fish
tque completion fish | source
```

## Other distribution scripts

`scripts/build-release.ps1` accepts `-OS windows|darwin|linux`, `-Arch amd64|arm64`, and `-OutputDirectory`. It builds `tque` and `tque-server` (`tque.exe` and `tque-server.exe` on Windows) into `.work/build` by default, replacing earlier ones, and does not sign them. Run it before `build-installer.ps1` and `package-zip.ps1`: they package the executables in `.work/build` without building again, and with `-Sign` they sign the copies they package. They stop if the executable is missing, is for another CPU, or is older than `VERSION`. Run it again after changing or pulling the source. The Bash equivalent, `build-release.sh`, accepts OS, architecture, and output directory as positional arguments and names the files `tque-OS-ARCH` and `tque-server-OS-ARCH`; run it in the same way before `package-zip.sh`, `package-deb.sh`, and `package-pkg.sh`. Executables go to `.work/build` by default and packages to `dist`; CI specifies a temporary output directory explicitly.

Distribution includes the project's [LICENSE](LICENSE), with `Copyright (c) 2026 fukuyori`. Packaging scripts reject missing or unresolved licensing information.

The [third-party module list](third-party-licenses/MODULES.txt) identifies the collected dependency versions. Original copyright notices and license texts are retained in the corresponding subdirectories. Package scripts collect these files again from the full module graph, including test/tool dependencies and licenses in subdirectories; this is broader than the modules linked into a particular executable.

On Windows, `scripts/build-installer.ps1` uses Inno Setup. The installer is for the server PC and contains only `tque-server.exe` (`dist/tque-server-<version>-windows-<arch>-setup.exe`). With `-Sign`, it signs `tque-server.exe`, the installer, and the uninstaller. The client is in the ZIP made by `package-zip.ps1`. The server icon (Tq) is generated by `go run ./scripts/icon`; the committed `cmd/tque-server/tque.ico` is used by the tray and the installer, and `rsrc_windows_*.syso` links it into `tque-server.exe`, which Installed apps shows. Set `CODESIGN_CERT` to the subject name of a certificate in your certificate store; it is passed to `signtool /n`. SignTool is discovered in the Windows SDK (native architecture first, then x64) or on PATH. The default RFC3161 timestamp URL is `http://timestamp.sectigo.com`.

```powershell
./scripts/build-release.ps1
./scripts/build-installer.ps1 -Sign
```

To select by a 40-digit SHA1 thumbprint instead, set `CODESIGN_CERT` to that thumbprint and add `-CertificateSelector Thumbprint`. The default selector is `SubjectName`; certificate files/PFX are not supported. Override SDK discovery or the timestamp service with `-SignToolPath` / `-TimestampUrl`. The default certificate store is CurrentUser; use `-MachineCertificateStore` for LocalMachine. Configuration, the server folder, and the database are retained on uninstall. See [Microsoft's SignTool options](https://learn.microsoft.com/en-us/windows/win32/seccrypto/signtool) for `/n` and `/sha1` selection.

The executables in the macOS and Linux ZIPs are not signed with Developer ID or notarized.

On Debian or Ubuntu, `bash scripts/package-deb.sh [amd64|arm64] [OUTPUT-DIR]` (after `bash scripts/build-release.sh linux amd64|arm64`) makes `tque-server_<version>_<arch>.deb` with the server and its systemd user unit, without the client. CI tests installing and removing it, and releases include it.

On macOS, `scripts/package-pkg.sh` builds the server installer `dist/tque-server-<version>-macos.pkg` for Apple silicon, signs it with Developer ID, submits it to Apple for notarization, and staples the ticket. It contains only `tque-server` and installs for the current user. Store the notarization credentials in the keychain once:

```sh
xcrun notarytool store-credentials notarytool --apple-id APPLE-ID --team-id TEAM-ID
bash scripts/build-release.sh
bash scripts/package-pkg.sh
```

It needs a "Developer ID Application" and a "Developer ID Installer" certificate. If the keychain holds several, choose with `TQUE_APP_SIGN_IDENTITY` and `TQUE_INSTALLER_SIGN_IDENTITY`. `TQUE_NOTARY_PROFILE` names another notarytool profile. `--skip-notarize` only signs, and `--unsigned` builds a package for testing. CI builds the unsigned package and tests installing, updating, and removing it; releases do not include the package.

The macOS and Linux packages hold the license files of the client in `third-party-licenses/` and those of the server in `third-party-licenses-server/`.

To install the extracted Unix executables into a user-owned directory:

```sh
mkdir -p "$HOME/.local/bin"
install -m 755 tque tque-server "$HOME/.local/bin/"
```

Add `~/.local/bin` to PATH in your shell configuration if needed. tque does not change shell configuration.
