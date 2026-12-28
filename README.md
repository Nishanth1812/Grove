<p align="center">
  <img src="assets/logo.svg" alt="Grove logo" width="96" height="96">
</p>

<h1 align="center">Grove</h1>

<p align="center">
  A version control system in Go, built on Git's object format.
</p>

<p align="center">
  <strong>Status:</strong> Active development &mdash; Phases 0&ndash;5 complete (repository init, blobs, trees, commits, and branches).
</p>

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
- `grove write-tree` — snapshot the working directory into blobs and trees
- `grove ls-tree [-r] <tree-id>` — list entries in a tree object (recursively with `-r`)
- `grove commit-tree <tree-id> [-p <parent-id>]... -m <message>` — create a commit object pointing to a tree
- `grove log [<rev>]` — walk commit history newest-first, from `HEAD` by default
- `grove commit -m <message>` — snapshot the project and move the current branch to the new commit
- `grove branch [<name>]` — list branches, or create one at the current commit
- `grove rev-parse <rev>` — turn `HEAD`, a branch name or a short ID into a full ID
- `grove help [<command>]` — list commands or show usage for a command

`.git` and `.grove` folders are never included in a snapshot. Until `.groveignore` arrives (Phase 7), `commit` includes every other file in the project.

Commands that change branches take `.grove/lock`. If a command crashed and left it behind, delete the file.

## Roadmap

### Core VCS

- [x] **Phase 0:** CLI entry point, command dispatch, and shared Git-comparison test harness
- [x] **Phase 1:** Repository initialization (`grove init`) and discovery
- [x] **Phase 2:** Content-addressed blobs (`hash-object`, `cat-file`)
- [x] **Phase 3:** Directory snapshots and trees (`write-tree`, `ls-tree`)
- [x] **Phase 4:** Commits and history (`commit-tree`, `log`)
- [x] **Phase 5:** Branches, `HEAD`, `rev-parse`, and repository locking
- [ ] **Phase 6:** Staging area (`add`, `rm --cached`, `ls-files --stage`)
- [ ] **Phase 7:** Working tree status (`status`, `status --short`) and `.groveignore`
- [ ] **Phase 8:** Crash-safe branch switching (`checkout`, `checkout -b`)
- [ ] **Phase 9:** Unified diff (`diff`, `diff --staged`, commit-to-commit)
- [ ] **Phase 10:** Three-way merge, `merge-base`, `diff3` conflict markers, and `merge --abort`

### Storage & beyond Git

- [ ] **Phase 11 (Optional):** Packfiles and `packed-refs` (`gc`)
- [ ] **Phase 12:** Operation log with `undo` and `redo`
- [ ] **Phase 13:** Everyday improvements (`merge --preview`, secret/size warnings, `--json`, benchmarked parallel hashing)
- [ ] **Phase 14:** Formatting-preserving JSON-aware merge

## License

[MIT](LICENSE)
