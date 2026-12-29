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

## Commands

`grove help` lists them, and `grove help <command>` shows how one is used.

| Everyday | |
|---|---|
| `grove init [<directory>]` | start a repository |
| `grove status [--short]` | what is staged, changed and untracked; `--short` matches `git status --porcelain` |
| `grove add <path>...` | stage files or folders; adding a deleted path unstages it |
| `grove rm --cached <path>...` | unstage files, leaving them on disk |
| `grove commit -m <message>` | commit what is staged |
| `grove log [<rev>]` | history, newest first |
| `grove diff [--staged \| <commit> <commit>]` | changed lines: not yet staged, staged, or between two commits |
| `grove branch [<name>]` | list branches, or create one |
| `grove checkout (<branch> \| <commit> \| -b <new-branch>)` | switch |
| `grove merge <branch>` / `grove merge --abort` | bring another branch into this one |
| `grove version` | which version this is |

| Looking inside | |
|---|---|
| `grove rev-parse <rev>` | turn `HEAD`, a branch or a short ID into a full ID |
| `grove merge-base <commit> <commit>` | the newest commit two histories share |
| `grove cat-file (-p \| -t \| -s) <object-id>` | an object's content, type or size |
| `grove ls-tree [-r] <tree-id>` | the entries of a tree |
| `grove ls-files --stage` | the staging list, laid out as Git's |
| `grove hash-object [-w] <file>` | a file's blob ID, optionally storing it |
| `grove write-tree` | turn the staging list into tree objects |
| `grove commit-tree <tree-id> [-p <parent-id>]... -m <message>` | create a commit object |

40 hex digits always mean that object, even if a branch has the same name.

## What Grove does not do yet

- **No remotes:** no clone, push, pull or fetch. Everything is local.
- **No undo:** there is no `reset`, `revert` or `restore`, so Grove cannot discard a change or take back a commit.
- **No branch deletion or renaming, and no tags or stash.**
- **It does not open Git repositories.** It reads and writes `.grove/`, not `.git/`.
- **No renames:** a moved file shows as deleted and new, in `status`, `diff` and `merge`.
- **No packing:** every version of a file is stored whole (compressed), so large histories take space.
- **Links are skipped.** A listed file that has since become a link keeps the version already staged.

## How it behaves

`.git` and `.grove` folders are never added. Grove does not expand wildcards itself, so `*.go` works only where your shell expands it. With `add` and `rm`, a path that begins with a dash goes after `--`, as in `grove add -- -notes`. `status` shows paths from the top of the project.

Writes are atomic and locked. Commands that change files, branches or the staging list take `.grove/lock`; if a command was killed and left it behind, delete the file. Grove does not follow links inside `.grove`: a repository that holds one where a file or folder should be is refused.

The staging list is `.grove/grove-index`. A repository made by an earlier version has none, so Grove starts it from the current commit.

### Configuration

`.grove/config` uses Git's config format. Set your name and email there:

```
[user]
	name = Your Name
	email = you@example.com
```

`GROVE_AUTHOR_NAME`, `GROVE_AUTHOR_EMAIL`, `GROVE_AUTHOR_DATE` and the matching `GROVE_COMMITTER_*` variables override it for one command. Dates are written `<unix-seconds> <+HHMM>`, for example `1700000000 +0530`.

### Comparing versions

`grove diff` shows what changed in the folder since it was staged, `grove diff --staged` what the next commit would change, and `grove diff <commit> <commit>` what changed between two commits, each given as an ID, a branch or `HEAD`. The output is laid out as Git's, and `git apply` accepts it for text files.

Unlike Git, it names no function after the `@@` signs, does not detect renames, has no colour and cannot be limited to some paths. A file that has become a link is only warned about. Where two versions of a large file differ a great deal, such as after sorting it, the search for the smallest change stops early and may show more lines than needed.

### Merging

`grove merge <branch>` moves your branch forward when it has nothing of its own, and otherwise combines the two sides from their common ancestor and commits the result with both as parents. A commit ID works in place of a branch name. It refuses to start while anything is uncommitted, and refuses, changing nothing, where one side has a file and the other a folder of the same name, or the two share no history.

Where both sides changed the same lines, the file holds all three versions between markers, as in Git's `diff3` style, and `grove status` lists it. Fix it, `grove add` it (or `grove rm --cached` it), then `grove commit`. A binary file is not marked: yours stays in the folder.

`grove merge --abort` puts the files and staging list back as your commit has them. A file you had changed while resolving is stored first, and its ID is printed so that `grove cat-file -p <id>` brings it back. A merge cut short while writing files is finished by running it again, or undone the same way.

Where there are several equally good common ancestors, as after two branches have merged into each other, they are first merged with each other, as Git does.

Unlike Git, renames are not detected: a file renamed on one side and edited on the other is a conflict, and the edit stays under the old name.

### Switching branches

`grove checkout` changes the files and the staging list to those of another commit. A branch name switches to that branch; a commit ID leaves `HEAD` detached on that commit. `-b` creates a branch at the current commit and switches to it without touching any file. Untracked files stay where they are.

Before changing anything it checks that nothing would be lost, and refuses if:

- anything is uncommitted, staged or not. Git carries some such changes across; Grove does not. When both commits hold the same files, nothing is written and your changes stay.
- an untracked file is where a committed one belongs, even an ignored one, which Git would overwrite.
- a link is on the way to a file it would change.
- the other commit holds a name this system cannot write (over 255 characters, or one Windows or macOS would change), or two names that differ only in letter case (on a disk that ignores case).
- a short name on the way opens a file or folder spelled otherwise (on Windows), which could be `.grove`.

If a switch is cut short (a crash, a full disk, a file held open on Windows), `status` says so and the commands that change the repository wait. Run `grove checkout` with the same target to finish it, or with the branch you were on to undo it. A file you have edited in the meantime is never overwritten.

### Ignoring files

A `.groveignore` file in the project's top folder lists what Grove should not track, so that `grove add .` leaves it out:

```
# secrets and build output
.env
*.log
build/
```

Each line matches a file or folder name anywhere in the project; a trailing slash means folders only. `*`, `?` and sets like `[a-z]` work. Unlike Git, a line with a slash elsewhere (`/dist`, `docs/*.md`) or starting with `!` is not supported, and Grove warns that it ignores nothing. Ignoring only hides untracked files: a file that is already staged stays tracked. Save the file as UTF-8. Without one, `grove add .` stages everything, including `.env` files and secrets.

## Roadmap

Done: repositories, objects, trees, commits and history, branches, the staging area, status, switching, diff and merge.

Planned:

- **Packing** (`gc`, optional).
- **Universal undo:** `grove undo` and `grove redo` for every command that changes something, including `merge --abort`.
- **Friendlier daily work:** `merge --preview`, warnings for likely secrets and very large files, and `--json` output.
- **JSON-aware merge:** merging `.json` files key by key while keeping their formatting. This will differ from Git on purpose.
- **Prebuilt programs** for Windows, Linux and macOS.

## Development

```bash
go build ./cmd/grove
go test ./...
```

The tests need `git` installed, because they compare Grove's results with Git's. They use temporary folders and their own Git configuration. Work happens on `dev`; `main` takes pull requests.

## License

[MIT](LICENSE)
