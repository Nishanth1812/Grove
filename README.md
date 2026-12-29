<p align="center">
  <img src="assets/brand/banner.png" width="100%" alt="Grove: a version control system in Go, built on Git's object format.">
</p>

# Grove

A local version control system written in Go, using only the standard library, that stores its history in Git's object format. &middot; [Brand guide](assets/brand/README.md)

> **Early release.** The core works and is tested on Windows, Linux and macOS, but Grove is young and has no undo yet. Do not make it the only copy of work you cannot afford to lose.

Grove keeps its history in a `.grove/` folder. Its blobs, trees, commits and refs are laid out exactly as Git's are, and the tests compare them with real Git. It is a learning-driven project: the aim is Git's core, then safer everyday behaviour on top.

## Install

You need [Go](https://go.dev/dl/) 1.25.5 or newer.

```bash
go install github.com/Nishanth1812/grove/cmd/grove@latest
grove version
```

The program is put in `$(go env GOPATH)/bin`, which must be on your `PATH`. There are no prebuilt downloads yet.

To build from a clone instead:

```bash
git clone https://github.com/Nishanth1812/Grove.git
cd Grove
go build ./cmd/grove
```

## Quick start

```bash
mkdir demo
cd demo
grove init
```

Before your first commit, add your name and email to `.grove/config`. Without them, commits are recorded as `Grove User`.

```
[user]
	name = Your Name
	email = you@example.com
```

Then work as you would with Git:

```bash
echo "hello" > notes.txt
grove add notes.txt
grove commit -m "First commit"

grove checkout -b idea          # a new branch
echo "an idea" >> notes.txt
grove diff                      # what changed
grove add .
grove commit -m "Try an idea"

grove checkout main
grove merge idea
grove log
```

## What Grove does not do yet

- **No remotes:** no clone, push, pull or fetch. Everything is local.
- **No undo:** there is no `reset`, `revert` or `restore`, so Grove cannot discard a change or take back a commit.
- **No branch deletion or renaming, and no tags or stash.**
- **It does not open Git repositories.** It reads and writes `.grove/`, not `.git/`.
- **No renames:** a moved file shows as deleted and new, in `status`, `diff` and `merge`.
- **No packing:** every version of a file is stored whole (compressed), so large histories take space.
- **Links are skipped.** A listed file that has since become a link keeps the version already staged.

## More

[USAGE.md](USAGE.md) has every command, how merging, switching and ignoring behave, configuration, the roadmap and how to work on Grove.

## License

[MIT](LICENSE)
