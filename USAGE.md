# Using Grove

The [README](README.md) covers installing Grove and a first run. This page has the rest.

- [Commands](#commands)
- [Staging and ignoring](#staging-and-ignoring)
- [Comparing versions](#comparing-versions)
- [Switching branches](#switching-branches)
- [Merging](#merging)
- [Undo and redo](#undo-and-redo)
- [Configuration](#configuration)
- [Safety and recovery](#safety-and-recovery)
- [Scripts and agents](#scripts-and-agents)
- [Roadmap](#roadmap)
- [Working on Grove](#working-on-grove)

## Commands

Run Grove from anywhere inside your project. `grove help` lists the commands, and `grove help <command>` shows how to call one.

| Everyday | What it does |
|---|---|
| `grove init [<directory>]` | Start a repository. |
| `grove status [--short \| --json]` | Show what is staged, changed and untracked. |
| `grove add <path>...` | Stage files or folders. Adding a deleted path stages the deletion. |
| `grove rm --cached <path>...` | Stop tracking files. They stay on disk. |
| `grove commit -m <message>` | Commit what is staged, and print the new commit's ID. |
| `grove log [--json] [<rev>]` | Show history, newest first. |
| `grove diff [--staged \| <commit> <commit>]` | Show changed lines. |
| `grove branch [<name>]` | List branches, or create one. |
| `grove checkout (<branch> \| <commit> \| -b <new-branch>)` | Switch branches. |
| `grove merge ([--preview] (<branch> \| <commit>) \| --abort)` | Bring another branch into this one, see what that would do, or give up on a merge. |
| `grove undo [--list]` | Reverse the last change, or list what can be reversed. |
| `grove redo` | Reapply what you just undid. |
| `grove version` | Show which version you have. |

| Looking inside | What it does |
|---|---|
| `grove rev-parse <rev>` | Turn `HEAD`, a branch or a short ID into a full ID. |
| `grove merge-base <commit> <commit>` | Find the newest commit two histories share. |
| `grove cat-file (-p \| -t \| -s) <object-id>` | Show an object's content, type or size. |
| `grove ls-tree [-r] <tree-id>` | List the entries of a tree. |
| `grove ls-files --stage` | List what is staged, laid out as Git does. |
| `grove hash-object [-w] <file>` | Print a file's blob ID. `-w` also stores it. |
| `grove write-tree` | Turn the staging list into tree objects. |
| `grove commit-tree <tree-id> [-p <parent-id>]... -m <message>` | Create a commit object by hand. |

A full 40-digit ID always means that object, even if a branch has the same name.

## Staging and ignoring

Only files you have added are committed. Grove never adds `.git` or `.grove` folders. It doesn't expand wildcards itself, so `*.go` works only if your shell expands it. If a path starts with a dash, put `--` before it: `grove add -- -notes`.

To keep files out of `grove add .`, list them in a `.groveignore` file in the project's top folder:

```
# secrets and build output
.env
*.log
build/
```

**Without this file, `grove add .` stages everything, including `.env` files and other secrets.**

- Each line matches a file or folder name anywhere in the project. A trailing slash matches folders only.
- `*`, `?` and sets such as `[a-z]` work.
- Unlike Git, lines with a slash in any other place (`/dist`, `docs/*.md`) or starting with `!` aren't supported. Grove warns you that such a line ignores nothing.
- Ignoring only hides untracked files. A file you already staged stays tracked.
- Save the file as UTF-8.

`add` also warns, on stderr, about files that look as if they shouldn't be committed: ones named `.env` or `id_rsa` or ending in `.pem`, ones holding a private key, ones over 50 MB, and conflicted files that still contain conflict markers. It's a warning only, and the file is staged; `grove rm --cached <file>` takes a new file off again, and `grove undo` reverses staging a tracked file. Each is mentioned when it's new or has changed. The list is short on purpose and misses plenty, `.env.local` among them, so keep using `.groveignore`.

## Comparing versions

| Command | Shows |
|---|---|
| `grove diff` | Changes you haven't staged yet. |
| `grove diff --staged` | What the next commit would change. |
| `grove diff <commit> <commit>` | Changes between two commits, named by ID, branch or `HEAD`. |

The output looks like Git's, and `git apply` accepts it for text files. Unlike Git, it doesn't name the function after the `@@` signs, detect renames, use colour or limit itself to some paths. A file that has turned into a link only gets a warning. If two versions of a large file differ a lot (after sorting it, say), Grove stops searching for the smallest change early and may show more lines than it needs to.

## Switching branches

`grove checkout <branch>` changes your files and the staging list to match that branch. Give it a commit ID instead and `HEAD` is left detached on that commit. `grove checkout -b <name>` creates a branch where you are and switches to it without touching any file. Untracked files stay where they are.

Grove checks first that nothing would be lost. It refuses to switch if:

- You have uncommitted changes, staged or not. Git carries some of these across; Grove doesn't. (If both commits hold the same files, nothing needs writing, so your changes simply stay.)
- An untracked file is sitting where a committed file belongs, even an ignored one. Git would overwrite it.
- A link is in the way of a file it needs to change.
- The other commit holds a name this system can't write (longer than 255 characters, or one Windows or macOS would change), or two names that differ only in letter case on a disk that ignores case.
- On Windows, a short name on the way opens a file or folder spelled differently, which could be `.grove`.

A switch can be cut short by a crash, a full disk or, on Windows, a file another program has open. If that happens, `grove status` tells you, and other commands that change the repository wait. Run `grove checkout` with the same target to finish, or with the branch you were on to go back. A file you've edited in the meantime is never overwritten.

## Merging

`grove merge <branch>` brings that branch into yours. If your branch has no commits of its own, it just moves forward. Otherwise Grove combines both sides, starting from the commit they share, and records a merge commit. A commit ID works in place of a branch name.

It refuses to start, and changes nothing, if you have uncommitted changes, if one side has a file where the other has a folder of the same name, or if the two share no history. A merge that would commit by itself also needs a name and email to commit with.

### Looking before you merge

`grove merge --preview <branch>` says what that merge would do, and writes nothing:

```
Would merge idea into main
  modified:  app.go
  new:       util.go
  CONFLICT:  README.md (both modified)
```

It exits with `1` if the merge wouldn't go through cleanly, whether because of conflicts or because something of yours is in the way, such as an uncommitted change. The last line on stderr says which.

### When there are conflicts

If both sides changed the same lines, the file holds your version, the original and theirs between markers (Git calls this `diff3` style), and `grove status` lists it.

1. Edit the file until it says what you want.
2. Run `grove add <file>`, or `grove rm --cached <file>` to drop it.
3. Run `grove commit`. No message is needed.

A binary file gets no markers. Your version stays in the folder.

### JSON files

When both sides changed a `.json` file, Grove merges it key by key, not line by line. This is on purpose different from Git.

- Changes to different keys combine, even where Git would report a conflict, such as two keys added at the same spot. This works inside an object that was there before. If both sides added the same key with different contents, even two objects, it is a conflict.
- Your file's indentation, key order and line endings stay. Their changes are put into it, so a change of theirs that only reformats or reorders is left out.
- An array counts as one value. If both sides changed the same key, or the same array, in different ways, it is a conflict, even where Git would merge the lines.
- On a conflict the file gets the usual markers where the lines conflict. Where they don't, your file stays as it is and the message names the key.
- If any of the three versions isn't valid JSON, repeats a key, or starts with a byte order mark, the file is merged by lines as any other.

Measured on 5,289 cases of a JSON file changed by both sides, from the newest 1,500 merges of [webpack](https://github.com/webpack/webpack), [nest](https://github.com/nestjs/nest), [storybook](https://github.com/storybookjs/storybook) and [strapi](https://github.com/strapi/strapi), and all 485 of [express](https://github.com/expressjs/express):

| | Files |
| --- | --- |
| Git conflicts | 1,686 |
| Grove conflicts | 1,008 |
| Grove merges where Git conflicts | 688 |
| of those, with the same values as were committed | 562 |
| Grove conflicts where Git merges | 10 |

Where both merged cleanly, their values never differed. Most of the gain is in one project: 596 of the 688 are in strapi. The other 126 of the 688 were committed with different values. In the five that were checked, the person had edited by hand during the merge, for example to raise a version number, so read a merged `package.json` as you would any merge, and regenerate lock files.

To repeat it on a clone: `go run scripts/measure-json-merges.go <clone>`. Git's side is `git merge-file` on the three versions, with the ancestor that `git merge-base` names.

### Giving up on a merge

`grove merge --abort` puts your files and staging list back the way your last commit has them. If you had edited a file while resolving, Grove stores that copy first and prints its ID, and `grove cat-file -p <id>` shows it again.

If a merge is cut short while writing files, run it again to finish, or abort to undo it.

When two branches have merged into each other, there can be several equally good starting points. Grove merges those first, as Git does. Unlike Git, it doesn't detect renames: a file renamed on one side and edited on the other is a conflict, and the edit stays under the old name.

## Undo and redo

`grove undo` reverses the last command that changed something. Run it again to go back further, and use `grove redo` to come forward. It covers `add`, `rm --cached`, `commit`, `branch`, `checkout`, `merge` and `merge --abort`. That includes anything you had typed into a conflict before aborting the merge, unless the merge itself had been cut short: then `merge --abort` prints the ID of each file it replaces.

`grove undo --list` shows the commands, newest first:

```
2026-12-29 14:02:11  merge idea
2026-12-29 14:01:40  commit -m "Try an idea" (undone)
```

- **It changes only what that command changed.** Your other edits and your untracked files stay where they are.
- **It never overwrites later work.** If anything it would change has been changed since, it touches nothing and tells you what is in the way.
- **A new change ends redo.** Once you do something else, what you undid can't be redone.
- **An interrupted undo can be finished.** Run `grove undo` again. If you have edited one of its files meanwhile, it asks you to move that file aside first.
- **What you undo can be found again.** Undoing a commit or merge prints the commit the branch was at, and `grove checkout <commit ID>` goes back to it.
- `init`, `hash-object -w`, `write-tree` and `commit-tree` aren't recorded, and neither is anything done before you upgraded to a version with undo.

Grove keeps what a command overwrote inside `.grove/`. Nothing removes old records yet, so the folder only grows.

## Configuration

`.grove/config` uses Git's config format. Put your name and email there:

```
[user]
	name = Your Name
	email = you@example.com
```

These environment variables override it:

| Variable | Sets |
|---|---|
| `GROVE_AUTHOR_NAME`, `GROVE_AUTHOR_EMAIL`, `GROVE_AUTHOR_DATE` | Who wrote the change, and when. |
| `GROVE_COMMITTER_NAME`, `GROVE_COMMITTER_EMAIL`, `GROVE_COMMITTER_DATE` | Who committed it, and when. |

Write dates as `<unix-seconds> <+HHMM>`, for example `1700000000 +0530`.

## Safety and recovery

- Grove writes a file under a temporary name and then renames it into place, so a command that crashes doesn't leave a half-written file.
- Commands that change files, branches or the staging list first take `.grove/lock`. If a command was killed and left the lock behind, make sure no other Grove command is running, then delete it.
- Grove doesn't follow links inside `.grove`. It refuses a repository that has one where a file or folder should be.
- What `grove undo` works from is in `.grove/undo/`.
- The staging list is `.grove/grove-index`. New repositories write format version 2 with an entry count and SHA-1 integrity trailer; existing version 1 lists continue to be read and preserved without automatic upgrade, and repositories made before there was a staging list build it from the current commit.

## Scripts and agents

Grove is predictable to drive from a script or an AI agent:

- **It never waits for input.** No prompts, editor or pager, and no colour codes. Always pass `-m` to `commit`, except to finish a merge.
- **Exit codes:** `0` means success. `1` means the command failed or refused, and that includes a merge that stopped on conflicts.
- **Errors** go to stderr and start with `grove:`. Many are followed by a line saying what to run next. Warnings go to stderr too.
- **Read the state with `grove status --short`.** Its stdout matches `git status --porcelain` without rename detection. Notices about an unfinished merge or switch go to stderr. Paths are relative to the project's top folder, while paths you pass in are relative to the current folder.
- **IDs:** `grove commit` prints the new commit's ID, and `grove rev-parse HEAD` prints the current one.
- **Or read JSON.** `grove status --json` and `grove log --json` print one JSON value on stdout; see below.
- **Try a merge first** with `grove merge --preview <branch>`, which changes nothing.

`status --json` prints an object:

```json
{"branch":"main","head":"<commit ID>","merging":"","unfinished":"",
 "files":[{"path":"app.go","staged":"M","unstaged":""}],
 "untracked":[{"path":"notes.txt"}]}
```

- `branch` is `""` when `HEAD` is detached, and `head` is `""` before the first commit.
- `merging` names what is being merged. `unfinished` is `merge`, `abort`, `switch`, `undo` or `redo` when one was cut short.
- `staged` and `unstaged` hold the two letters of `--short`, with `""` for no change.

`log --json` prints a list, newest first, of `{"id", "parents", "author": {"name", "email", "date"}, "message"}`.

A file name that isn't valid UTF-8 also gets `pathBytes`, its exact bytes in base64, because `path` then shows replacement characters. Other text that isn't UTF-8 shows them too. Later versions may add fields, so ignore ones you don't know.

Set the identity through the environment, so nobody has to edit the config:

```bash
export GROVE_AUTHOR_NAME="Build Bot" GROVE_AUTHOR_EMAIL="bot@example.com"
export GROVE_COMMITTER_NAME="Build Bot" GROVE_COMMITTER_EMAIL="bot@example.com"
```

To handle a merge:

1. Run `grove merge <branch>`. On exit code `1`, run `grove status --short`.
2. Lines starting `UU` (both changed), `AA` (both added), `DU` (you deleted, they changed) or `UD` (you changed, they deleted) are conflicts. If there are none, read what the merge printed on stderr to see why it failed.
3. Resolve each file, `grove add` or `grove rm --cached` it, then `grove commit`. To back out, run `grove merge --abort`.

Before you act on someone's files:

- Run `grove status --short` first, and look at it before `grove add .`.
- `grove undo` takes back your own last change. Check `grove undo --list` first, so you don't undo someone else's.
- Don't edit anything inside `.grove/` other than `config`. Don't delete `.grove/lock` while another command may be running.

## Roadmap

Done: repositories, objects, trees, commits and history, branches, the staging area, status, switching, diff, merge, key-by-key merging of JSON files, undo, merge previews, warnings about likely secrets and very large files, and `--json` output.

Planned:

- **Packing** (`gc`, optional).

## Working on Grove

```bash
go build ./cmd/grove
go test ./...
```

The tests need `git` installed, because they compare Grove's results with Git's. They use temporary folders and their own Git configuration. Work happens on `dev`, and `main` takes pull requests.

### Releasing

A push to `dev` runs only the tests. After a merge into `main`, CI also builds the six downloads and tries each one on its own system (`scripts/package.sh` and `scripts/smoke.sh`). When that run has passed, push a `v*` tag: it builds them again and creates a draft release with the files. Read the draft, then publish it by hand.
