<p align="center">
  <img src="assets/brand/banner.png" width="100%" alt="Grove: a version control system in Go, built on Git's object format.">
</p>

# Grove

Grove is a small version control system written in Go. It keeps the history of a folder on your own computer, much as Git does, and stores it in Git's object format.

> **This is an early release.** The core works and is tested on Windows, Linux and macOS, but there is no undo yet. Don't let Grove hold the only copy of work you can't afford to lose.

Your history lives in a `.grove/` folder. Blobs, trees, commits and refs are laid out exactly as Git lays them out, and the tests check that against real Git. I'm building Grove to learn: first Git's core, then safer everyday behaviour on top of it.

[How to use it](USAGE.md) &middot; [Using it from scripts and agents](USAGE.md#scripts-and-agents) &middot; [Brand guide](assets/brand/README.md)

## Install

You need [Go](https://go.dev/dl/) 1.25.5 or newer.

```bash
go install github.com/Nishanth1812/grove/cmd/grove@latest
grove version
```

This puts `grove` in `$(go env GOPATH)/bin`, so make sure that folder is on your `PATH`. There are no prebuilt downloads yet.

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
grove merge idea                # bring the idea back
grove log
```

## What Grove can't do yet

- **Work with other computers.** There is no clone, push, pull or fetch.
- **Undo.** There is no `reset`, `revert` or `restore`, so you can't discard a change or take back a commit.
- **Delete or rename a branch.** There are no tags or stash either.
- **Open a Git repository.** Grove reads and writes `.grove/`, never `.git/`.
- **Follow renames.** A moved file shows up as one deleted file and one new file, in `status`, `diff` and `merge`.
- **Pack old history.** Every version of a file is stored whole (compressed), so large histories take up space.
- **Track links.** Grove skips them. If a tracked file turns into a link, the version you staged earlier is kept.

## License

[MIT](LICENSE)
