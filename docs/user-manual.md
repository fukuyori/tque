# tque User Manual

[English](user-manual.md) | [日本語](user-manual.ja.md)

Applies to tque 1.2.0.

tque is a terminal task manager. Use commands through its CLI or operate a task list with the keyboard through its TUI. Both connect to a server (`tque-server`) running on one PC (Windows, macOS, or Linux) and use the data it manages, so several PCs can share the same tasks. A single PC also runs the server locally. This manual is in English; it does not change the language of messages displayed by the application.

Version 1.0.0 changed how data is stored. Data from 0.9 and earlier is not carried over automatically; follow [Importing data from earlier versions](#importing-data-from-earlier-versions).

## Contents

- [Starting tque](#starting-tque)
- [Your first tasks](#your-first-tasks)
- [Worked example: preparing a document](#worked-example-preparing-a-document)
- [Using the TUI](#using-the-tui)
- [Using the CLI](#using-the-cli)
- [Hierarchy, dependencies, and progress](#hierarchy-dependencies-and-progress)
- [Server and connection setup](#server-and-connection-setup)
- [Backup and recovery](#backup-and-recovery)
- [Troubleshooting](#troubleshooting)
- [Shell completion](#shell-completion)

## Starting tque

Use an executable built for your operating system and CPU. `amd64` means x64; `arm64` means ARM64. macOS builds use the OS name `darwin` and run on Apple silicon (`arm64`) only, not on Intel Macs. Windows targets Windows 11; the installer requires build 22000 or later and does not install on Windows 10. Running tque does not require Go or an external database. The server `tque-server` also runs on all three. The ZIP for every OS contains both `tque` and `tque-server`. The installers are for the server PC and do not contain `tque`; on the server PC too, use `tque` from the ZIP. On Windows, install the server with the installer: `tque-server.exe` from the ZIP can be run directly, but does not start at sign-in. See the [README](../README.md) for builds and ZIP artifacts, and the [verification record (Japanese)](https://github.com/fukuyori/tque/blob/HEAD/docs/implementation-status.md) for platform coverage.

After extracting a ZIP, open a terminal in the directory containing the executable.

```powershell
# Windows / PowerShell
.\tque.exe
```

```sh
# macOS / Linux
./tque
```

If a Unix extraction tool did not preserve execute permission, set it with `chmod +x ./tque` before running. The ZIPs are unsigned.

The examples in this manual assume the executable is named `tque` and available on PATH. Otherwise, replace the first `tque` with its actual path, such as `.\tque.exe` in PowerShell or `./tque` on Unix.

```text
tque
tque --tui
tque --help
tque --version
tque newproject --help
tque add --help
```

The CLI and TUI connect to the server each time they start. If the server is not running, tque reports “cannot connect to the tque server” and exits with code 4. On a PC where the server has never run, there is no token yet, so tque reports “no token configured” (`ConfigError`, exit code 1). See [Server and connection setup](#server-and-connection-setup).

No arguments, or `--tui`, opens the TUI. An interactive terminal is required. Do not combine `--tui` with a subcommand such as `ls`.

## Your first tasks

### In the TUI

1. Start `tque`.
2. Press `A` (Shift+A), type `Prepare a document`, and press Enter.
3. Select the new task, press `e` to open the edit screen, move to 期日 (due date) with Down, enter `+7d`, and press Enter to save.
4. Press `a`, type `Plan the outline`, and press Enter to create a child task.
5. Select the child and press Space to complete it.
6. Press Enter to open full details, Esc to return, and `q` to quit.

Each confirmed change is saved immediately. There is no separate save-on-exit action. Text being edited is not saved until you confirm it with Enter.

### In the CLI

This example starts with an empty server. With existing data, use the actual IDs returned by creation.

```text
tque newproject "Prepare a document" --due +7d
tque add "Writing work" --parent 1
tque add "Plan the outline" --parent 2
tque add "Write the text" --parent 2 --dep 3
tque ls --all --tree
```

Task 1 is in the common file. Tasks 2, 3, and 4 share the branch file rooted at task 2. Dependencies must stay within a file.

## Worked example: preparing a document

Continue with the four tasks above. Task 4 is blocked while task 3 is incomplete.

```text
tque edit 3 --progress 50
tque done 3
tque ls --ready
tque done 4
tque done 2
tque done 1
tque ls --all --tree
```

With child progress at 50% and 0%, task 2 has automatic progress of 25%. Complete children before parents. Completing all children does not automatically complete a parent.

In the TUI, expand parents with the right arrow and open details with Enter. To remove the example, inspect the IDs and use `tque rm 1 --cascade`; it deletes the task and all descendants without confirmation.

## Using the TUI

In the task list, uppercase `J` / `K` scroll down / up while keeping the selected screen line fixed. The task arriving on that line becomes selected. Blank separators are skipped; scrolling stops at the viewport boundaries. In input fields, these keys enter text.

### Reading the screen

Top-level titles and branch guides are white. Child levels cycle through cyan, teal, blue, and purple by depth. All titles use normal font weight, including parents. Completed task rows use light gray and `[x]` to indicate completion. For incomplete tasks, overdue dates are red and today's dates are yellow; the dependency marker `!dep` is also yellow. Selection uses reverse video instead of these colors, and completed rows do not use warning colors. The exact colors depend on your terminal palette. Set `NO_COLOR` to a nonempty value to disable colors and reverse video.

The TUI and CLI `tque ls --tree` use `├─`, `└─`, and `│` to mark child tasks. One blank line separates a visible group of children from the next top-level task. Consecutive top-level tasks have no blank line between them. In the TUI, separators cannot be selected, and collapsing a parent's children also removes the separator after that group.

The initial view is a tree of all tasks. The header shows the server and search/filter information. The list occupies the center; selected-task information, the latest notification, and key hints appear below it. Press `?` to read the full server address and notification if they do not fit.

| Marker | Meaning |
| --- | --- |
| `>` at the start of a row | Selected task |
| `[ ]` / `[x]` | Incomplete / completed |
| `v` / `>` on a parent | Expanded / collapsed |
| `[manual]` | Progress is set manually |
| `[note]` | The task has a note |
| `[context]` | Ancestor included to show the location of a matching child |
| `!dep` | At least one dependency is incomplete |
| `!` after a due date | Incomplete and overdue |
| Bar made of `#` and `.`, or a percentage | Effective displayed progress |

The layout is designed around 80 columns by 24 rows. Narrower or shorter terminals omit the progress bar, due date, or lower detail area as needed. Use Enter for full details. Below 40 columns by 10 rows, normal operations are disabled: enlarge the terminal or quit with `q` / Ctrl+C.

### Keys in the task list

| Key | Action |
| --- | --- |
| Up / Down, k / j | Select previous / next task |
| PageUp / PageDown | Move by a page |
| Left | Collapse an expanded parent; otherwise move to its parent |
| Right | Expand a collapsed parent; otherwise move to a displayed child |
| Enter | Open full details of the selected task |
| a | Add a child of the selected task |
| A | Add a task on the same level as the selected task; with a top-level task selected, or with no tasks, it has no parent |
| e | Open the edit screen: title, start date, start time, due date, progress, dependencies, registrant, and assignee |
| E | Edit the note in an external editor |
| i | Renumber the selected task |
| Space | Toggle completed/incomplete |
| + / - | Adjust progress by 10 and switch to manual mode |
| x / Delete | Open deletion confirmation |
| / | Start a title search |
| f | Cycle all → incomplete → due through today → overdue → ready → all |
| c | Toggle completed tasks (all ↔ incomplete; other filters switch to all) |
| o | Cycle ID → due date → name → ID |
| Esc | Clear search; keep the filter selected with f |
| r | Reload saved task data |
| ? | Open help |
| q / Ctrl+C | Quit |

Use CLI `edit --parent` to change a parent; descendants move with the task. On a completed task, `+` and `-` do not change progress; reopen it with Space first.

### Editing, details, and deletion

In the edit screen (`e`), select a field with Up/Down (or Tab/Shift+Tab) and type. Enter saves all changed fields in one operation. Esc discards all of them.

- Changed fields are marked with `*`. For the selected field, the line below shows the input format and the previous value.
- If any value is invalid, nothing is saved. The screen moves to that field and shows the reason.
- An empty start date, start time, due date, dependency list, registrant, or assignee clears that attribute. Separate dependency IDs with commas, for example `2,3`.
- Progress is 0–100 or `auto` and cannot be empty; enter `auto` to restore automatic calculation.
- If the same task was changed elsewhere while you were editing, nothing is saved, and the fields you did not change show the latest values. Your changes are kept: check them and press Enter again.

When adding or renumbering a task, Enter saves and Esc cancels.

Left/Right move the text cursor. Home/End or Ctrl+A/Ctrl+E move to the beginning/end. Backspace/Delete remove text. Characters such as `q`, `j`, `k`, and `?` are ordinary input while editing. Ctrl+C quits without saving unconfirmed input.

Press `E` (Shift+E) in the list to edit the note; it is not part of the edit screen. tque writes the current note to a temporary file and opens it in an external editor. Edit the text, save it, and close the editor; the note is saved when the editor exits. Saving an empty file removes the note. Closing the editor without a change saves nothing. The TUI accepts no input while the editor is open.

- The editor is taken from the `EDITOR` environment variable. Without it, `notepad` is used on Windows and `vi` elsewhere. Arguments are allowed, for example `code --wait`.
- Use an editor that does not exit until you finish editing. An editor that returns immediately leaves the note unchanged, because tque reads the file before you edit it.
- Save the temporary file as UTF-8.
- If another process changed the data, or the text is not acceptable as a note, nothing is saved; the edited text stays in the temporary file and the notification shows its path. Press `?` to read the full notification.

Full details are read-only and include the whole note. Scroll with Up/Down, j/k, or PageUp/PageDown; Esc returns to the list. Pressing `q` in details quits the application. Close help with `?` or Esc.

Deletion confirmation shows the selected task ID and total number of tasks to remove, including hidden descendants; it does not list every descendant. Inspect the expanded tree before deleting. Press `y` to delete or `n`, `q`, Esc, or Enter to cancel. **There is no undo.** Deletion is refused if a task outside the deletion set depends on one of the tasks being removed.

### Search and filters

Press `/` and type to search titles immediately using a case-insensitive substring match. Enter keeps the query and returns to list navigation; Esc while editing restores the query that was active before editing. Regular expressions and fuzzy matching are not supported.

Search and the `f` filter are combined with AND. Ancestors of matching tasks remain visible as `[context]` but do not count as matches. While searching or filtering, matching paths are expanded and Left/Right navigate between parents and children. Clearing the conditions restores the previous collapsed state.

At startup, every task with children is collapsed and only top-level tasks are shown. Expanding a parent shows its immediate children; deeper parents remain collapsed. This happens only at startup: reloading with `r` keeps your current expanded/collapsed state, and a task that gains children after startup is shown expanded.

“Due through today” includes incomplete tasks due today or earlier. “Overdue” includes incomplete tasks due before today. “Ready” means incomplete, with no incomplete dependencies, and with a start date that is absent or no later than today.

### Showing one project (`--root`)

Use `-r` for `--root` and `-c` for `--collapse-done`, for example `tque -r Blog -c` or `tque ls -r Blog`.

To manage several projects, create one top-level task per project and add the project's tasks beneath it. Start the TUI with `--root` to show only one task and its descendants:

```text
tque --root Blog
tque --root 12
```

- The value is a task ID or a title. Titles must match exactly, ignoring case and surrounding spaces; partial matches are not used. A numeric value matches both the task with that ID and tasks with that title. Completed tasks can be chosen.
- Any task can be the root, not only a top-level one. The root appears at the top of the list at depth 0, followed by its descendants; ancestors above it are not shown. The header shows the path from the top-level task to the root and its ID.
- The root and all of its descendants start expanded. You can still collapse and expand them with Left and Right.
- With `--collapse-done`, every completed task (including the root) starts with its children collapsed, for example `tque --root Blog --collapse-done`. If the root is completed, only the root is shown. This applies only at startup. `--collapse-done` requires `--root`.
- If several tasks match, a selection screen lists each candidate with its ID, status, path, and progress. Enter opens the selected task, Esc opens the whole tree, and `q` quits. If nothing matches, the TUI does not start.
- `a` adds a child of the selected task; to add directly below the root, select the root and press `a`. `A` adds on the level of the selected task, except when the root itself is selected: it then shows a warning and adds nothing. Left on the root collapses it but does not move above it. The root follows renumbering. If the root is deleted, the TUI returns to the whole tree and says so.
- Search, filters, and sorting apply within the root. The root cannot be changed inside the TUI; restart with another value.

### Concurrent use

Changes made through the CLI or another TUI, including on other PCs, appear automatically. The TUI asks the server for changes every two seconds. In the task list it applies changes at once and shows “外部の変更を反映しました” (external changes applied). While you are typing, confirming a deletion, or viewing details or help, it shows a notice and applies the changes when you return to the list. Changes are not applied automatically while saving or after an uncertain save result. Press `r` to reload immediately; `r` reloads tasks, not configuration.

During a save, Ctrl+C requests exit after success; other keys, including `q`, are ignored. On failure, the application stays open and displays a notification.

If the task you are editing changed, the TUI reloads current data and preserves the draft for reconfirmation. A conflict occurs only when the edited task was changed or deleted after it was shown; changes to other tasks do not conflict. A cascade delete also checks that the whole set to be deleted is unchanged. Review the latest values before pressing Enter again, or cancel with Esc. If the edited task no longer exists, editing stops and the draft is retained in the notification.

When the server cannot be reached, the header shows “接続断” (disconnected) and editing and saving are refused; searching and moving still work. The TUI keeps polling, shows “再接続しました” (reconnected) when the connection returns, and displays the latest data.

## Using the CLI

### Commands

| Command | Purpose |
| --- | --- |
| tque newproject "Title" | Create a top-level task |
| tque add "Title" --parent ID | Create a child of the specified task |
| tque edit ID attribute-options | Change specified attributes |
| tque done ID | Complete a task |
| tque undone ID | Reopen a task |
| tque rm ID | Delete a task |
| tque rm ID --cascade | Delete the task and all descendants |
| tque ls | List incomplete tasks |
| tque show ID | Show one task's attributes and note |
| tque request REQUEST-ID | Check a request whose result was unknown |
| tque export [FILE] | Write all tasks in the `ls --json` format |
| tque import FOLDER | Import data from 0.9 and earlier into an empty server |

CLI deletion has no interactive confirmation. Check `ls --all --tree` before deleting. A task with children requires `--cascade`. Dependencies from outside the deletion set prevent deletion even with `--cascade`.

### Task IDs

A new task gets the number after the highest number ever used. Deleted numbers are not reused, even when the highest-numbered task is deleted.

Screen IDs, CLI arguments, and `ls --json` use display IDs. Stored tasks also have fixed internal IDs, used for parent and dependency references. There is no user command requiring internal IDs.

Example: after deleting 3 from 1, 2, 3, the next new task gets 4.

### Renumbering tasks

Run `tque renumber 8 6` to move display ID 8 to 6. If 6 is occupied, the former 6 and 7 become 7 and 8. Moving 6 to 8 shifts the former 7 and 8 to 6 and 7. If the destination is unused, only the selected task changes. Using the same ID is a no-op; zero, negative, and out-of-range numbers are rejected.

In the TUI, select a task and press `i`, enter the new number, then press `Enter` to save or `Esc` to cancel. Selection follows the same task, and the notification lists the changes. Name and due-date sorting remain active.

Renumbering includes completed, filtered-out, and collapsed tasks. Moving a parent's number does not move its descendants as a block. Parent and dependency relationships continue to refer to the same tasks. If another operation changes numbers while you are editing, the TUI reports a conflict and cancels the edit. Check the current numbers before retrying. Subsequent CLI commands also interpret numbers as current display IDs.

Other people working on other PCs are not told that numbers changed. Tell them if needed, and ask them to check the current list. `ls --json` and `export` list display IDs; use the server backups to preserve data.


### Add and edit options

Use `newproject` to create a top-level task. Use `add --parent ID` to create a child; the parent is required. `newproject` accepts the same creation attribute options except `--parent`. Replace previous parentless calls to `tque add "Title"` with `tque newproject "Title"`. Omitting `--parent ID` from `add` is a usage error (exit code 2).

| Option | Value |
| --- | --- |
| -t, --title | Title; edit only |
| -s, --start | Start date |
| -d, --due | Due date |
| -p, --progress | 0–100 or auto |
| --parent | Parent task ID; required for `add`, unavailable for `newproject` |
| --dep | Dependency IDs; comma-separated and repeatable |
| -n, --note | Note |
| --note-file | UTF-8 file to read the note from; `-` reads standard input |

```text
tque newproject "Check behavior" --start today --due +3d -p 20
tque edit 3 --title "Write the first draft" --start today --due +5d
tque edit 3 --dep 2,4 --dep 5
tque edit 3 --dep none --start none --due none
```

Omitted attributes remain unchanged during `edit`. Editing dependencies replaces the entire list rather than appending to it. The dependency example sets IDs 2, 4, and 5; they must exist.

Use `none` to clear dependencies, start date, due date, or note with `edit` only. When creating a task with `newproject` or `add`, omit unwanted optional attributes; `add` always requires `--parent`. If one attribute in a multi-attribute edit is invalid, none of the changes are saved.

Titles must contain 1–200 Unicode code points after trimming surrounding whitespace. Control characters, including tabs and newlines, are rejected. Quote titles that contain spaces.

### Notes

Each task can hold a note of multi-line text.

```text
tque newproject "Research" --note "A one-line note"
tque edit 3 --note-file memo.txt
Get-Content memo.txt -Raw | tque edit 3 --note-file -
tque show 3
tque edit 3 --note none
```

- `--note` stores its argument as given. Use `--note-file` for long or multi-line text. The two options cannot be combined.
- The file given to `--note-file` must be UTF-8. `-` reads standard input. When piping non-ASCII text in PowerShell, the encoding follows `$OutputEncoding`.
- A note holds up to 10,000 Unicode code points. Line feeds and tabs are allowed; other control characters are rejected.
- On save, line endings become LF, and a leading byte order mark and trailing whitespace and line breaks are removed. Leading spaces on a line and blank lines inside the text are kept.
- `edit --note none` removes the note, as does an empty file or an empty string. To store a note consisting only of the word `none`, use `--note-file`.
- Tasks with a note are marked `[note]` in `ls` and in the TUI list.

`tque show ID` prints the same line as `ls`, then the start date, due date, parent, dependencies, creation and completion times, and the whole note. With `--json`, the output has the same form as one element of `ls --json`.

### Dates

| Format | Example | Meaning |
| --- | --- | --- |
| YYYY-MM-DD | 2026-11-01 | An explicit date |
| today | today | The local date of the operation |
| +Nd | +7d | N days after the local date of the operation |

N must be between 0 and 36500. Dates do not include a time. If both dates exist, start must be on or before due. Change both in the same `edit` if necessary to keep the pair valid.

### Listing, searching, and sorting

| Option | Effect |
| --- | --- |
| --all | Include completed tasks |
| --hide-done | Exclude completed tasks explicitly (the default); overrides --all |
| --tree | Display the hierarchy |
| --search "text" | Match a substring in titles |
| --blocked | Tasks with incomplete dependencies |
| --due-today | Incomplete tasks due today or earlier |
| --overdue | Incomplete tasks due before today |
| --ready | Incomplete tasks ready to start |
| --sort name | Title in Unicode code-point order; ID breaks ties. No phonetic sorting of Japanese names |
| --sort id | ID order; default |
| --sort due | Due-date order; undated last, ID breaks ties |
| --json | Output a JSON array |
| -r, --root VALUE | Only that task and its descendants. VALUE is an ID or exact title; if several tasks match, the command fails and lists them with their IDs |

In every sort order, a task appears below the tasks it depends on. `--sort` decides the order of tasks that have no dependency between them. The TUI list follows the same rule.

- `--tree` and the TUI reorder only tasks with the same parent, including top-level tasks. A task that depends on a sibling, or on a descendant of that sibling, appears below that sibling's branch.
- A dependency held by a descendant does not move its parent. A dependency between children of different parents causes no reordering.
- Sibling branches that depend on each other appear in `--sort` order.
- A list without `--tree` has no hierarchy, so every dependency affects the order.

```text
tque ls --all --tree
tque ls --all --tree --root Blog
tque ls --search "document" --sort due
tque ls --due-today
tque ls --ready --json
tque ls --all --blocked
```

Conditions combine with AND. `--due-today`, `--overdue`, and `--ready` still select only incomplete tasks when combined with `--all`. A tree includes ancestors of matching children, so a completed parent can appear without `--all`. Tree sorting applies within sibling groups.

Do not combine `--tree` with `--json`, or `--ready` with `--blocked`. JSON is a flat array containing task attributes plus `effective_progress`, `blocked`, and `blocked_by` (IDs of incomplete dependencies). A task with a note also has `note`. `ls --json` includes only incomplete tasks by default. Use `tque export` to write every task. Its output cannot be read back; use the server backups to preserve data.

### Results and exit codes

`newproject` prints `Created new project #number` and `add` prints `Created task #number`; the number is the newly assigned ID. `Unchanged task` means there was no change. An empty text list displays `対象なし` (no matches); JSON returns `[]`. Errors go to standard error.

| Exit code | Meaning |
| --- | --- |
| 0 | Success |
| 1 | Task, configuration, server refusal, or other error |
| 2 | Invalid command arguments or options |
| 3 | Result unknown: the server may or may not have applied it. Do not retry; check the displayed request ID with `tque request` |
| 4 | Cannot connect to the server. Nothing was sent, so it is safe to run the command again |

Immediately after a command, inspect `$LASTEXITCODE` in PowerShell, `$?` in Bash/Zsh, or `$status` in Fish.

With exit code 3 the error shows a request ID. Check it with `tque request REQUEST-ID`:

| State | Meaning |
| --- | --- |
| 処理中 (pending) | The server is working on it; check again shortly |
| 成功 (succeeded) | Applied; do not run it again |
| 失敗確定 (failed) | Not applied (no change); read the reported error |
| 取消済み (cancelled) | It never reached the server, and that request ID will never run now; it is safe to repeat the operation |
| 確認不能 (unverifiable) | The server database was restored from a backup since then; check the list |
| 期限切れ (expired) | The result of a request older than seven days was deleted; check the list |

Do not automatically repeat `newproject` or `add` on every nonzero exit; that can create duplicates.

## Hierarchy, dependencies, and progress

A parent/child relationship describes the breakdown of work. A dependency identifies another task to finish first. Making a task a child does not automatically make it depend on the parent.

`--dep 2` means “this task depends on task 2.” An incomplete dependency makes the task blocked. This is a warning; editing and completion are still allowed. Even a completed task may display a dependency warning. Self-references and cycles within either relationship graph are rejected.

There are two progress modes:

- **Automatic (auto):** the default. Setting `auto` discards manual progress and resets the stored value to 0%. An incomplete parent displays the average of its immediate children's effective progress, rounded down. Without children it displays 0%. Completed tasks retain 100% for both stored and displayed progress.
- **Manual (manual):** setting a number switches to this mode. The value does not follow children. Use `edit ID -p auto`, or set progress to `auto` in the TUI edit screen (`e`), to return to automatic mode.

For example, children at 20% and 80% give an automatic parent 50%. In deeper hierarchies, each parent averages its immediate children, not all leaf tasks together.

**100% progress and completion are separate.** Parents can have manual progress of 0% or 100%; the chosen value stays in effect until explicitly switching to `auto` or completing the task. Completing a task sets its progress to 100% and its progress mode to `auto`. `-p 100` does not complete a task. `done` or Space can complete a parent only when all its descendants have completed status. An incomplete child at 100% still blocks completion. Children are not completed in bulk, and parents do not complete automatically.

The CLI rejects a numeric progress below 100 for a completed task. Use `undone ID` first, then `edit ID -p NUMBER`.

Reopening a completed task with `undone` or Space in the TUI resets its stored progress to 0% without changing its progress mode. A task without children displays 0%; an automatic parent recalculates from its children. Reopening only the parent does not change its children's progress. Running `undone` on an already incomplete task leaves its progress unchanged.

## Server and connection setup

### Layout

```text
Client PC (Windows / macOS / Linux) ── TLS ──┐
Client PC ──────────────────────────── TLS ──┤
Server PC (Windows / macOS / Linux)          ├─ tque-server ── SQLite (db_dir)
  tque (CLI/TUI) ── 127.0.0.1 ───────────────┘
```

- There is one fixed server. `tque-server` on the server PC performs all reads and writes.
- Data is stored in an SQLite database on the server PC's local disk, never in a synchronized folder such as Dropbox.
- The server runs for one OS account, not for the whole PC, and uses the database, configuration, and token of that account. Run it under one account on one PC, and connect to it from other PCs and other accounts. Servers under two accounts of the same PC hold separate tasks, and their default ports collide, so one of them needs another `listen`.
- Other PCs cannot connect while nobody is signed in on the server PC (for example right after a restart) or after signing out. On Linux, lingering removes this limit (see below).
- Use the same tque version on every PC. The server refuses requests from a different version (`VersionMismatch`).

### Preparing the server PC (Windows)

1. Run the Windows installer. With “Start the tque server at logon” checked, `tque-server` is registered to start at logon. With “Start the tque server now” checked on the finish page, it starts after installation. Both are checked by default; an update keeps the previous logon choice. The installer does not contain `tque.exe` and does not change PATH.
2. To use tasks on the server PC as well, place `tque.exe` from the ZIP anywhere you like.
3. A tque icon appears in the notification area. Right-click it to open the menu.

| Menu item | Action |
| --- | --- |
| tque server <version> | The version of the server. Also shown when you point at the icon |
| 状態 (status) | Shows the state (開始中 starting, 稼働中 running, 停止中 stopping, 停止済み stopped, 失敗 failed) and listening addresses |
| 開始 (start) | Opens the database and starts listening |
| 停止 (stop) | Stops accepting requests, waits for work in progress, then closes the database. The icon stays |
| 再起動 (restart) | Available while running. Stops, rereads the configuration file, and starts again. If stopping fails, the server is not started |
| 今すぐバックアップ (back up now) | Creates a backup |
| 接続情報を表示 (show connection details) | Shows the token and fingerprint |
| トークンを再発行 (renew token) | Renews the token after confirmation |
| 終了 (quit) | Stops the server and removes the icon |

`tque-server.exe --version` shows the version of the file in a message box, without starting or stopping a server. The tray shows the version of the running server.

Stopping waits up to 30 seconds. If work is still running, the state becomes 失敗 with “DBは開いたまま。置き換え不可” (database still open; do not replace it). It changes to 停止済み by itself when the work finishes.

### Preparing the server PC (macOS / Linux)

On macOS and Linux the server has no tray icon. It runs in the background and is controlled with the options of `tque-server`.

#### Debian and Ubuntu: the deb package

```sh
sudo apt install ./tque-server_<version>_amd64.deb
systemctl --user enable --now tque-server
loginctl enable-linger
```

**Without the third command the server does not start until that account logs in, and stops when it logs out.** With it, the server starts when the PC starts, without a login, and keeps running after logout. Always run it on a server that other PCs use. `loginctl show-user "$USER" -p Linger` prints `Linger=yes` when it is on; `loginctl disable-linger` turns it off.

Use the `arm64` file on ARM64. The package installs only the server, `tque-server`, in `/usr/bin`; take the client, `tque`, from the ZIP. It does not start the server; run the second and third commands once, without `sudo`, as the account that will run the server.

- To update, install the new package the same way, then run `systemctl --user daemon-reload` and `systemctl --user restart tque-server`. Until then the old server keeps running and refuses the new client (`VersionMismatch`).
- To remove it, run `systemctl --user disable --now tque-server`, then `sudo apt remove tque-server`. The database and configuration are kept.
- If you installed from the ZIP before, first stop that server with `systemctl --user disable --now tque-server`, and delete `~/.config/systemd/user/tque-server.service` and `~/.local/bin/tque-server`. They would be used instead of the package.

Run the commands shown later without the `~/.local/bin/` path.

#### macOS: the installer

Open `tque-server-<version>-macos.pkg` (Apple silicon, macOS 13 or later) and follow the steps. It installs for the current user only and needs no administrator rights. The server starts at once and at every login, and is restarted after a failure.

- The server is installed in `~/.local/lib/tque-server`, with a link at `~/.local/bin/tque-server`. PATH is not changed.
- The installer does not contain the client `tque`. Use the one from the ZIP of the same version.
- To update, open the new installer. It stops the server, replaces it, and starts it again. If the server does not stop, the installation is cancelled.
- To remove the server, run `~/.local/lib/tque-server/uninstall.sh`. The database and configuration are kept.

Check the server with `~/.local/bin/tque-server --status`. If it did not start, the reason is in `server.log` (see [Local connection and folders](#local-connection-and-folders)).

#### From the ZIP

1. Extract the ZIP and, in the extracted folder, install both executables into `~/.local/bin`.

   ```sh
   mkdir -p ~/.local/bin
   install -m 755 tque tque-server ~/.local/bin/
   ```

2. Register the server to start automatically.

   Linux (systemd):

   ```sh
   mkdir -p ~/.config/systemd/user
   cp service/tque-server.service ~/.config/systemd/user/
   systemctl --user daemon-reload
   systemctl --user enable --now tque-server
   ```

   **As it is, the server does not start until you log in, and stops when you log out.** To start it when the PC starts, without a login, and keep it running after logout, run `loginctl enable-linger` once. Always do so on a server that other PCs use.

   macOS (launchd). The server runs while you are logged in:

   ```sh
   mkdir -p ~/Library/LaunchAgents
   cp service/io.github.fukuyori.tque-server.plist ~/Library/LaunchAgents/
   launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/io.github.fukuyori.tque-server.plist
   ```

3. Check it with `~/.local/bin/tque-server --status`.

Without registration, running `tque-server` with no options starts the server in the foreground; Ctrl+C stops it. Only one server runs per user.

| Command | Action |
| --- | --- |
| `tque-server --status` | Shows the state and listening addresses. Exit code 0 only while running |
| `tque-server --restart` | Stops, rereads the configuration file, and starts again. With an invalid configuration file it reports the error and does not stop |
| `tque-server --backup` | Creates a backup |
| `tque-server --show-connection` | Shows the token and fingerprint |
| `tque-server --renew-token` | Renews the token after confirmation |
| `tque-server --quit` | Closes the database, ends the server, and waits for it to exit (up to 35 seconds) |

After `--quit`, start the server again with `systemctl --user restart tque-server` on Linux, or `launchctl kickstart gui/$(id -u)/io.github.fukuyori.tque-server` on macOS. Otherwise it starts at the next sign-in.

To update a server installed from the ZIP, install the new executables as in step 1, then restart the process with `systemctl --user restart tque-server` or `launchctl kickstart -k gui/$(id -u)/io.github.fukuyori.tque-server`. `--restart` keeps the old executable running.

To remove a server installed from the ZIP, run `systemctl --user disable --now tque-server` or `launchctl bootout gui/$(id -u)/io.github.fukuyori.tque-server`, then delete the registered file and the executables. The database is not deleted.

### Local connection and folders

On the server PC, tque connects to the local server (`http://127.0.0.1:8765`) and reads the token automatically. No configuration is needed.

The server uses these folders. The server folder, a `db_dir` created by the server, and `backup\` are restricted to the user running the server. If `db_dir` names an existing folder, its access rights are not changed; set them yourself if needed.

| OS | Server folder | Default `db_dir` |
| --- | --- | --- |
| Windows | `%LOCALAPPDATA%\tque\server\` | `%LOCALAPPDATA%\tque\db\` |
| macOS | `~/Library/Application Support/tque/server/` | `~/Library/Application Support/tque/db/` |
| Linux | `~/.local/share/tque/server/` | `~/.local/share/tque/db/` |

| Location | Contents |
| --- | --- |
| Server folder | `token` (shared token), `server.crt` and `server.key` (self-signed certificate and private key), `server-state.json` (database generation and highest used ID), `server.log` (log; lines older than 90 days are removed at startup and when a line is written 24 hours or more after the previous removal) |
| `db_dir` | `tque.db` (database), `backup\` (backups) |

On macOS and Linux the server folder also holds `server.lock` and `server.sock`, which the options above use. Do not delete them while the server is running. With systemd the log is also available from `journalctl --user -u tque-server`.

### Connecting from other PCs

The steps below name the tray menu items of Windows. On a macOS or Linux server PC, use the options instead: `--restart` for 再起動, `--show-connection` for 接続情報を表示, and `--renew-token` for トークンを再発行.

To accept connections from other PCs, enable the TLS listener on the server PC. Add `listen_tls` to the server PC's `~/.tque/config.json`, then choose 再起動 (restart) in the tray.

```json
{
  "listen_tls": "0.0.0.0:8766"
}
```

Port 8766 is used when the port is omitted. Allow inbound connections to this port in the firewall of the server PC.

When the server starts with `listen_tls`, Windows Security may ask whether to allow this app on public and private networks.

- Choose Allow to accept other PCs. If you choose Cancel, other PCs may not be able to connect.
- An unsigned `tque-server.exe` shows the publisher as unknown.
- To limit which PCs may connect, use `allow` and `deny` below.
- To allow it after choosing Cancel, or to change the decision later (administrator rights are required):
  1. Open Settings → Privacy & security → Windows Security → Firewall & network protection → Allow an app through firewall.
  2. Click Change settings.
  3. In the list of allowed apps and features, find `tque-server.exe`, check the box by its name and Private, then click OK. Leave Public unchecked unless other PCs connect over public networks.
  4. If it is not listed, click Allow another app → Browse, choose `%LOCALAPPDATA%\Programs\tque\tque-server.exe`, add it, and check the boxes as in step 3.

  ![Allow an app through firewall (Japanese Windows)](images/firewall-allow-app.ja.png)

If another PC reports `cannot connect to the tque server … i/o timeout`, check the server PC in this order:

1. The tray menu shows 稼働中 (running) with the `listen_tls` address (for example `[::]:8766`). If it shows 停止済み (stopped), choose 開始 (start).
2. In PowerShell run as administrator, list the rules for `tque-server.exe`:

   ```powershell
   $exe = "$env:LOCALAPPDATA\Programs\tque\tque-server.exe"
   Get-NetFirewallApplicationFilter -Program $exe | Get-NetFirewallRule | Select-Object DisplayName, Action, Profile, Enabled
   ```

   If `$env:LOCALAPPDATA` in the administrator PowerShell does not point to the folder of the user who runs the server, write `C:\Users\<user>\AppData\Local\Programs\tque\tque-server.exe` instead.
3. Delete any rule whose `Action` is `Block`. Choosing Cancel at the prompt creates such rules. Block rules take precedence over allow rules, so checking the boxes above is not enough while they exist.

   ```powershell
   Get-NetFirewallApplicationFilter -Program $exe | Get-NetFirewallRule | Where-Object Action -eq Block | Remove-NetFirewallRule
   ```

4. If no rule has `Action` `Allow`, create one. Match `-LocalPort` to the port of `listen_tls`. The example allows private networks only. Use `-Profile Private,Public` only if other PCs must connect over a network marked Public (then limit them with `allow`).

   ```powershell
   New-NetFirewallRule -DisplayName "tque server (TLS)" -Direction Inbound -Program $exe -Protocol TCP -LocalPort 8766 -Action Allow -Profile Private
   ```

5. Run `tque ls` on the other PC and confirm that it connects.

To limit which PCs may connect, add `allow` and `deny`:

```json
{
  "listen_tls": "0.0.0.0:8766",
  "allow": ["192.168.1.0/24"],
  "deny": ["192.168.1.50"]
}
```

- List address ranges (`192.168.1.0/24`) and single addresses (`192.168.1.50`), as many as needed. IPv6 is accepted.
- A PC matching `deny` is refused (`deny` wins). With `allow`, only PCs matching `allow` are accepted. With only `deny`, every other PC is accepted.
- A refused connection is closed before the TLS handshake, and its address is written to `server.log`. tque on a refused PC reports “cannot connect to the tque server” (exit code 4).
- Connections from the same PC (`listen`) are not limited. Without configuration, `tque` on the server PC connects to `listen` (`127.0.0.1:8765`), so `127.0.0.1` need not be in `allow`. `allow` and `deny` apply only to `listen_tls`: a connection from the server PC to `listen_tls` (such as `https://127.0.0.1:8766`) is checked too: when `allow` is set, it is refused unless `127.0.0.1` is in `allow` (without `allow`, it is accepted unless `deny` matches).
- An empty list (`[]`) or a malformed address stops the server from starting.

Next, choose 接続情報を表示 (show connection details) in the tray on the server PC. On Windows, press Ctrl+C in the displayed box to copy all of its text. The copied token stays on the clipboard. After pasting, copy other text to replace it. If clipboard history (Windows + V) is on, delete the entry from the history too. If the clipboard is synced between PCs, the token reaches them as well.

Copy the displayed `token` and `fingerprint` by hand into `~/.tque/config.json` on each client PC:

```json
{
  "server": "office",
  "servers": {
    "office": {
      "url": "https://desktop-pc:8766",
      "token": "value shown by 接続情報を表示",
      "fingerprint": "sha256:value shown by 接続情報を表示"
    }
  }
}
```

- `server` names the entry in `servers` used by default. Without it, tque connects to the server on the same PC.
- `url` uses the server PC's host name or IP address.
- The client connects only when the server certificate matches `fingerprint`. TLS without `fingerprint`, and `http://` to another PC, are refused so that the token is never sent in clear text.
- To use another server temporarily, pass `--server NAME` or set the `TQUE_SERVER` environment variable to a name in `servers` or a URL. For a URL, the token and fingerprint of the entry with the same `url` are used.

### Renewing the token

If the token leaks or a PC is lost, choose トークンを再発行 (renew token) in the tray on the server PC and confirm with Yes (macOS / Linux: `tque-server --renew-token`, then `y`).

The old token stops working immediately. Put the new token into the configuration of every remaining client. The token is shared by all PCs, so a single PC cannot be revoked on its own.

If you delete the certificate (`server.crt` and `server.key`), the server creates a new one at the next start. Update `fingerprint` on every client.

### Configuration file

On all operating systems the configuration path is `~/.tque/config.json`. `~` denotes the user's home directory, typically `C:\Users\username` on Windows. The application does not create the file; create the `.tque` directory and a UTF-8 `config.json`.

| Key | Used by | Meaning |
| --- | --- | --- |
| `server` | Client | Default server name. Without it, the server on the same PC |
| `servers` | Client | `url`, `token`, and `fingerprint` for each server |
| `db_dir` | Server | Database and backup folder. The default depends on the OS (see [Local connection and folders](#local-connection-and-folders)) |
| `listen` | Server | Local listener. Default `127.0.0.1:8765`. Loopback addresses only |
| `listen_tls` | Server | TLS listener for the LAN. Disabled by default |
| `allow` | Server | PCs that may connect to `listen_tls`. All when omitted |
| `deny` | Server | PCs refused by `listen_tls`. Wins over `allow` |
| `data_dir` | None | Data folder of 0.9 and earlier. Not used since 1.0.0; it may remain, but its value is still checked like other paths |

Comments, unknown or duplicate keys, `null`, and empty paths are rejected. Environment variables such as `%USERPROFILE%` and `$HOME` are not expanded. Paths starting with `~/` are relative to the home directory; other relative paths are relative to the configuration file. In JSON, write a backslash twice (`"D:\\tque-db"`) or use `/`. An invalid configuration stops with an error. On macOS and Linux, a server that is starting reports the reason and exits. On Windows, the server shows the reason in a message box and stays in the notification area as 停止済み（設定エラー） (stopped, configuration error), both at launch and on the tray's 開始 (start) or 再起動 (restart). Fix the file, then choose 開始. The reason is also written to `server.log`.

Do not set `db_dir` to a synchronized folder such as Dropbox.

After editing the configuration, restart tque on clients; on the server PC, choose 再起動 (restart) in the tray (stop and start works too), or run `tque-server --restart` on macOS / Linux. The server reads the configuration only when it starts. TUI `r` does not reload configuration.

### Importing data from earlier versions

Data from 0.9 and earlier (`tasks.json` and `tasks/`) is imported into an empty server with `tque import`. Any PC can run it.

1. Quit the old tque on every PC.
2. On each PC that ever changed the old data, start the old tque once and quit it, so it finishes any interrupted save recorded on that PC.
3. Confirm that synchronization (for example Dropbox) has finished on every PC.
4. Update every PC to 1.2.0 and prepare the server.
5. If the server is running and has ever been written to (for example during a test), choose 停止 (stop) in the tray, rename `tque.db` in `db_dir`, then choose 開始 (start). On macOS / Linux, use `tque-server --quit`, rename the file, and start the server again. A new empty database is created.
6. Make sure the server is running; the import needs it. If the tray does not show 稼働中 (running), choose 開始 (start); if the server was quit, launch `tque-server.exe`. On macOS / Linux, check with `tque-server --status`. Then run:

```text
tque import "D:/Dropbox/tque"
```

tque reports the number of tasks and the highest used ID. Internal IDs, display IDs, parents, dependencies, and every attribute are kept, and the server verifies the result. The old files are neither changed nor deleted.

- Only a server that has never been written to or imported into accepts an import (`AlreadyInitialized`). A server whose tasks were all deleted does not qualify.
- Import is refused when split files are missing (`IncompleteData`), display IDs are duplicated (`DuplicateIDs` for split data, `CorruptData` for single-file data), this PC has an unfinished save record (`RecoveryPending`), or the files changed while being read (`DataChanged`). Repair the data with the old tque, then retry.
- To import again, stop using every client, stop the server from the tray (macOS / Linux: `tque-server --quit`), rename `tque.db` in `db_dir`, start the server, and run `import` again.
- An old tque left on any PC can still change the old files, which then disagree with the server. Update every PC at the same time.

### Uninstalling the server

Uninstall tque from Settings → Apps → Installed apps. A running server is quit before uninstalling.

Uninstalling removes only the files installed in `%LOCALAPPDATA%\Programs\tque\` and the logon start entry (Run key). The following remain, so that a reinstall keeps your tasks, token, and certificate:

- `tque.db` and `backup\` in `db_dir` (default `%LOCALAPPDATA%\tque\db\`)
- `%LOCALAPPDATA%\tque\server\` (token, certificate and private key, log, and so on)
- The configuration file `~/.tque/config.json`
- Windows Firewall rules
- The client `tque.exe` you copied
- The data folder of 0.9 and earlier (import does not change it)

To remove everything, do the following in order. A deleted database and token cannot be recovered.

1. To keep your tasks, before uninstalling, write them out with `tque export tasks.json`, or stop the server and copy `tque.db`.
2. Uninstall tque.
3. Delete the server folder:

   ```powershell
   Remove-Item -Recurse -Force "$env:LOCALAPPDATA\tque"
   ```

   If `db_dir` named another folder, also delete `tque.db` and `backup\` there. If it was an existing folder of yours, delete only those two, not the folder.
4. If no client is used on this PC either, delete `~/.tque/config.json`. Clients share this file; to keep using a client, remove only the `listen_tls`, `allow`, `deny`, `db_dir`, and `listen` lines.
5. Delete the firewall rules (in PowerShell run as administrator):

   ```powershell
   $exe = "C:\Users\<user>\AppData\Local\Programs\tque\tque-server.exe"
   Get-NetFirewallApplicationFilter -Program $exe | Get-NetFirewallRule | Remove-NetFirewallRule
   ```

   This also removes a rule made with `New-NetFirewallRule` under “Connecting from other PCs”.
6. Delete the `tque.exe` you copied.

## Backup and recovery

### Backups

The server writes a backup to `db_dir\backup\` when it starts, once a day while running, and when you choose 今すぐバックアップ in the tray (macOS / Linux: `tque-server --backup`). Files are named `tque-<UTC time>.db`. Each backup is integrity-checked before it is kept, and 20 generations are kept. When a start-up or scheduled backup fails, it is logged and the tray status or `--status` shows “（バックアップ失敗）” (backup failed) until a later backup succeeds. Frequent stops and starts push out older generations, so how far back you can go is not guaranteed.

Before upgrading the database format, the server also saves the old database as `pre-migrate-v<version>-<time>.db`. This file does not count toward the 20 generations.

Backups are on the same disk as the database. To survive a disk failure, copy the `backup` folder to another disk regularly. The token, certificate, private key, and configuration are not backed up.

### Restoring a backup

1. Stop using every client.
2. Choose 停止 in the tray and wait for 停止済み. On macOS / Linux, run `tque-server --quit` and check that it succeeds.
3. Rename `tque.db` in `db_dir` (for example to `tque.db.old`) and keep it.
4. Copy the backup to `tque.db`.
5. Choose 開始 in the tray. On macOS / Linux, start the server again as described under [Preparing the server PC (macOS / Linux)](#preparing-the-server-pc-macos--linux).

- If `tque.db-journal` exists, do not replace the file yet. Start and stop the server once first.
- Changes after the backup are lost. The server detects the replaced database and the TUI reloads everything. Requests from before the replacement are reported as 確認不能 (unverifiable) by `tque request`.
- Deleted IDs are still not reused after a restore, because the highest used ID is also kept in `server-state.json`. If `server-state.json` is lost too (for example with the server PC), IDs may be reused.
- A backup from an older version is upgraded when the server starts. The server does not start with a database from a newer version.

## Troubleshooting

| Symptom or error | What to check |
| --- | --- |
| Command not found | Use the executable's path; for example .\tque.exe in PowerShell |
| TUI does not open | Use an interactive terminal. For pipes or redirection, use ls |
| A task is missing | CLI: ls --all. TUI: Esc to clear search and f to return to all. Check the server you are connected to |
| Parent progress does not change | Check manual mode and completion. Use -p auto to enable automatic calculation |
| ConfigError | Check the reported configuration path, JSON, keys, and paths |
| InvalidInput | Check title, dates, progress range, start/due order, and the note's length, control characters, and encoding |
| NotFound | Check IDs with ls --all |
| CycleDetected | Check hierarchy or dependencies for cycles |
| ReferencedTask | Inspect dependencies outside the deletion set; edit them appropriately before retrying |
| Conflict | The task edited in the TUI was changed or deleted. Review current data and reconfirm the retained draft |
| VersionMismatch | The server and client versions differ. Update every PC to the same version |
| Unauthorized | Check `token` for the server. After a token renewal, set the new value |
| AlreadyInitialized | `import` works only on an empty server. See how to import again |
| IncompleteData / DuplicateIDs / RecoveryPending / DataChanged | The data given to `import` has a problem. Repair it with the old tque, wait for synchronization, then retry |
| CorruptData | The data given to `import` is damaged. Check the old data |
| UnsupportedSchema | Check application/data compatibility; do not manually change the schema number |
| CommitUncertain / exit code 3 | The change may already be applied. Do not repeat it; check with `tque request REQUEST-ID` |
| Exit code 4 | Cannot connect. Check the server state in the server PC's tray (macOS / Linux: `tque-server --status`) and the client configuration |

When the result is unknown, TUI updates are disabled. Press `r`, then inspect the list or details. Reloading does not automatically resend a draft. In the CLI use `tque request` or `ls --all` to check the result; take particular care not to duplicate an addition.

## Shell completion

Generate and load completion into the current shell using the matching example below. Do not run examples for other shells.

```powershell
# PowerShell
tque completion powershell | Out-String | Invoke-Expression
```

```sh
# Bash
source <(tque completion bash)
```

```sh
# Zsh
autoload -Uz compinit
compinit
source <(tque completion zsh)
```

```fish
# Fish
tque completion fish | source
```

Dynamic task-ID completion is not supported. Profiles are not modified automatically. To enable completion permanently, load it through your shell's startup configuration.
