<p align="center">
  <img src="assets/brand/banner.png" width="100%" alt="Grove: a version control system in Go, built on Git's object format.">
</p>

# Grove

Grove is a small version control system written in Go. It keeps the history of a folder on your own computer, much as Git does, and stores it in Git's object format.

> **This is an early release.** The core works and is tested on Windows, Linux and macOS, but Grove is young. Don't let it hold the only copy of work you can't afford to lose.

Your history lives in a `.grove/` folder. Blobs, trees, commits and refs are laid out exactly as Git lays them out, and the tests check that against real Git. I'm building Grove to learn: first Git's core, then safer everyday behaviour on top of it.

[How to use it](USAGE.md) &middot; [Using it from scripts and agents](USAGE.md#scripts-and-agents) &middot; [Brand guide](assets/brand/README.md)

## Install

### Download a program

Get the file for your system from the [releases page](https://github.com/Nishanth1812/Grove/releases). `<version>` is the release, such as `v0.4.0`.

| System | File |
|---|---|
| Windows, Intel or AMD | `grove_<version>_windows_amd64.zip` |
| Windows, ARM | `grove_<version>_windows_arm64.zip` |
| macOS, Apple silicon | `grove_<version>_darwin_arm64.tar.gz` |
| macOS, Intel | `grove_<version>_darwin_amd64.tar.gz` |
| Linux, Intel or AMD | `grove_<version>_linux_amd64.tar.gz` |
| Linux, ARM | `grove_<version>_linux_arm64.tar.gz` |

To check that it arrived intact, download `SHA256SUMS` into the same folder and run:

- **Linux:** `sha256sum --ignore-missing -c SHA256SUMS`
- **macOS:** `shasum -a 256 --ignore-missing -c SHA256SUMS`
- **Windows (PowerShell):** `Get-FileHash <file>`, then compare the result with that file's line in `SHA256SUMS`.

Unpack it, move `grove` (`grove.exe` on Windows) to a folder on your `PATH`, and run `grove version`.

The programs aren't code-signed, so your system may warn you the first time. On macOS, run `xattr -d com.apple.quarantine grove` if it refuses to open the program. On Windows, if SmartScreen stops it, choose **More info**, then **Run anyway**.

### Or install with Go

You need [Go](https://go.dev/dl/) 1.25.5 or newer.

```bash
go install github.com/Nishanth1812/grove/cmd/grove@latest
grove version
```

This puts `grove` in `$(go env GOPATH)/bin`, so make sure that folder is on your `PATH`.

You can also build it from a clone:

```bash
git clone https://github.com/Nishanth1812/Grove.git
cd Grove
go build ./cmd/grove
```

## Quick start

Make a folder and turn it into a Grove repository:

```bash
mkdir demo
cd demo
grove init
```

Tell Grove who you are by adding this to `.grove/config`. If you skip it, your commits are signed `Grove User`.

```
[user]
	name = Your Name
	email = you@example.com
```

Then save some work, try an idea on a branch and merge it back:

```bash
echo "hello" > notes.txt
grove add notes.txt
grove commit -m "First commit"

grove checkout -b idea          # start a branch
echo "an idea" >> notes.txt
grove diff                      # see what changed
grove add .
grove commit -m "Try an idea"

grove checkout main
grove merge --preview idea      # see what merging would do
grove merge idea                # bring the idea back
grove log
grove undo                      # changed your mind? take the merge back
```

## Where Grove differs from Git

When both sides changed a `.json` file, `grove merge` combines it key by key, so two people adding different keys to the same object don't conflict. [Details](USAGE.md#json-files).

## What Grove can't do yet

- **Work with other computers.** There is no clone, push, pull or fetch.
- **Discard edits or old commits.** `grove undo` steps back through recent commands, but there is no `reset`, `revert` or `restore`.
- **Delete or rename a branch.** There are no tags or stash either.
- **Open a Git repository.** Grove reads and writes `.grove/`, never `.git/`.
- **Follow renames.** A moved file shows up as one deleted file and one new file, in `status`, `diff` and `merge`.
- **Pack old history.** Every version of a file is stored whole (compressed), so large histories take up space.
- **Track links.** Grove skips them. If a tracked file turns into a link, the version you staged earlier is kept.

## License

[MIT](LICENSE)
