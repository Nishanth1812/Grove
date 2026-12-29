<p align="center">
  <img src="assets/brand/banner.png" width="100%" alt="Grove: a version control system in Go, built on Git's object format.">
</p>

# Grove

A version control system in Go, built on Git's object format. &middot; [Brand guide](assets/brand/README.md)

**Status:** Active development &mdash; Phases 0&ndash;10 complete (repository init, blobs, trees, commits, branches, the staging area, status, switching branches, diff, and merge).

---

## Why Grove

Grove is a local version control system (`grove`, stored in `.grove/`) written from scratch using only the Go standard library.

It stores blobs, trees, commits, and refs in Git's exact on-disk format so real Git can inspect and verify Grove's repositories at every stage. Once the core works, Grove adds everyday safety and ergonomics that Git does not include out of the box—starting with universal command undo and JSON-aware merges.

## Design goals

- **Git-compatible storage:** Objects use Git's exact header, zlib compression, and SHA-1 hashing, checked against real `git` in automated tests.
- **Zero dependencies:** Written in Go using only the standard library, compiling to a single binary.
- **Safe by default:** Atomic, locked writes so interrupted operations leave the repository readable and recoverable; strict path validation against untrusted repository trees.
- **Cross-platform:** Targets Windows, Linux, and macOS without silently altering file contents or line endings.

## Planned features beyond Git's core

- **Universal undo (`grove undo` / `grove redo`):** Records before/after repository and working-tree state for every mutating command, allowing recovery even from operations like `merge --abort`.
- **JSON-aware merge:** Performs a key-level three-way merge on `.json` files while preserving formatting and key order, resolving non-overlapping key additions without false conflicts. *(This intentionally differs from Git's line-based merge.)*
- **Friendlier daily workflow:** Non-destructive `merge --preview`, warnings when staging likely secrets or oversized files, actionable error messages, and `--json` output for `status` and `log`.

## Usage

Build and run tests with Go (standard library only):

```bash
go build ./cmd/grove
go test ./...
```

Implemented commands so far:

- `grove init [<directory>]` — initialize a new `.grove/` repository
- `grove hash-object [-w] <file>` — compute a blob SHA-1 ID and optionally store it
- `grove cat-file (-p | -t | -s) <object-id>` — inspect a stored object's content, type, or size
- `grove add <path>...` — stage files or folders for the next commit; `add` on a deleted path unstages it
- `grove rm --cached <path>...` — unstage files without touching them on disk
- `grove ls-files --stage` — list what is staged, in the same layout as Git
- `grove status [--short]` — show what is staged, changed and untracked; `--short` matches `git status --porcelain`
- `grove diff [--staged | <commit> <commit>]` — show changed lines: not yet staged, staged, or between two commits
- `grove merge <branch>` / `grove merge --abort` — bring another branch into this one
- `grove merge-base <commit> <commit>` — show the newest commit two histories share
- `grove write-tree` — turn the staging list into tree objects
- `grove ls-tree [-r] <tree-id>` — list entries in a tree object (recursively with `-r`)
- `grove commit-tree <tree-id> [-p <parent-id>]... -m <message>` — create a commit object pointing to a tree
- `grove log [<rev>]` — walk commit history newest-first through every parent, from `HEAD` by default
- `grove commit -m <message>` — commit what is staged and move the current branch to the new commit
- `grove branch [<name>]` — list branches, or create one at the current commit
- `grove checkout (<branch> | <commit> | -b <new-branch>)` — switch to a branch or commit, or to a new branch
- `grove rev-parse <rev>` — turn `HEAD`, a branch name or a short ID into a full ID (40 hex digits always mean that object, even if a branch has the same name)
- `grove help [<command>]` — list commands or show usage for a command

Only added files are committed. `.git` and `.grove` folders are never added, and links are skipped; a listed file that has since become a link keeps the version already staged. Grove does not expand wildcards itself, so `*.go` works only where your shell expands it.

With `add` and `rm`, a path that begins with a dash goes after `--`, as in `grove add -- -notes`.

Grove does not follow links inside `.grove`: a repository that holds one where a file or folder should be is refused.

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

`status` does not detect renames (a moved file shows as deleted and new), and shows paths from the top of the project.

The staging list is `.grove/grove-index`. A repository made by an earlier version has none, so Grove starts it from the current commit.

Commands that change files, branches or the staging list take `.grove/lock`. If a command was killed and left it behind, delete the file.

## Roadmap

### Core VCS

- [x] **Phase 0:** CLI entry point, command dispatch, and shared Git-comparison test harness
- [x] **Phase 1:** Repository initialization (`grove init`) and discovery
- [x] **Phase 2:** Content-addressed blobs (`hash-object`, `cat-file`)
- [x] **Phase 3:** Directory snapshots and trees (`write-tree`, `ls-tree`)
- [x] **Phase 4:** Commits and history (`commit-tree`, `log`)
- [x] **Phase 5:** Branches, `HEAD`, `rev-parse`, and repository locking
- [x] **Phase 6:** Staging area (`add`, `rm --cached`, `ls-files --stage`)
- [x] **Phase 7:** Working tree status (`status`, `status --short`) and `.groveignore`
- [x] **Phase 8:** Crash-safe branch switching (`checkout`, `checkout -b`)
- [x] **Phase 9:** Unified diff (`diff`, `diff --staged`, commit-to-commit)
- [x] **Phase 10:** Three-way merge, `merge-base`, `diff3` conflict markers, and `merge --abort`

### Storage & beyond Git

- [ ] **Phase 11 (Optional):** Packfiles and `packed-refs` (`gc`)
- [ ] **Phase 12:** Operation log with `undo` and `redo`
- [ ] **Phase 13:** Everyday improvements (`merge --preview`, secret/size warnings, `--json`, benchmarked parallel hashing)
- [ ] **Phase 14:** Formatting-preserving JSON-aware merge

## License

[MIT](LICENSE)
