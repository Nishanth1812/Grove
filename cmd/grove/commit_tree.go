package main

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/repo"
)

func runCommitTree(c *cli, args []string) error {
	var (
		treeArg string
		parents []string
		message string
		hasMsg  bool
	)

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-p":
			if i+1 >= len(args) {
				return fmt.Errorf("missing value for -p")
			}
			i++
			parents = append(parents, args[i])
		case "-m":
			if i+1 >= len(args) {
				return fmt.Errorf("missing value for -m")
			}
			i++
			// As git commit-tree: a blank line between paragraphs, each ending
			// its own line, and nothing for an empty one at the start.
			if message != "" {
				message += "\n"
			}
			message += args[i]
			if message != "" && !strings.HasSuffix(message, "\n") {
				message += "\n"
			}
			hasMsg = true
		default:
			if strings.HasPrefix(args[i], "-") {
				return fmt.Errorf("unknown flag %q", args[i])
			}
			if treeArg != "" {
				return fmt.Errorf("usage: grove commit-tree <tree-id> [-p <parent-id>]... -m <message>")
			}
			treeArg = args[i]
		}
	}

	if treeArg == "" || !hasMsg || strings.TrimSpace(message) == "" {
		return fmt.Errorf("usage: grove commit-tree <tree-id> [-p <parent-id>]... -m <message>")
	}

	r, err := repo.Open(c.cwd)
	if err != nil {
		return err
	}
	objectsDir := r.Path("objects")

	treeObj, err := object.Read(objectsDir, treeArg)
	if err != nil {
		return err
	}
	if treeObj.Type != object.TypeTree {
		return fmt.Errorf("object %s is a %s, not a tree", treeObj.ID, treeObj.Type)
	}

	resolvedParents := make([]string, 0, len(parents))
	for _, p := range parents {
		pObj, err := object.Read(objectsDir, p)
		if err != nil {
			return fmt.Errorf("parent %s: %w", p, err)
		}
		if pObj.Type != object.TypeCommit {
			return fmt.Errorf("parent %s is a %s, not a commit", pObj.ID, pObj.Type)
		}
		// Git records a parent once.
		if !slices.Contains(resolvedParents, pObj.ID) {
			resolvedParents = append(resolvedParents, pObj.ID)
		}
	}

	if _, err := object.DecodeTree(treeObj.Data); err != nil {
		return fmt.Errorf("tree %s: %w", treeObj.ID, err)
	}

	id, err := storeCommit(r, treeObj.ID, resolvedParents, message)
	if err != nil {
		return err
	}

	fmt.Fprintln(c.stdout, id)
	return nil
}

// storeCommit saves a commit of tree, signed with the configured identity.
func storeCommit(r *repo.Repo, tree string, parents []string, message string) (string, error) {
	cfg, err := r.Config()
	if err != nil {
		return "", err
	}
	author, committer, err := buildSignatures(cfg)
	if err != nil {
		return "", err
	}

	raw, err := object.EncodeCommit(object.Commit{
		Tree:      tree,
		Parents:   parents,
		Author:    author,
		Committer: committer,
		Message:   message,
	})
	if err != nil {
		return "", err
	}
	return object.Write(r.Path("objects"), object.TypeCommit, raw)
}

func buildSignatures(cfg repo.Config) (object.Signature, object.Signature, error) {
	now := time.Now()

	authorTime := now
	if v := os.Getenv("GROVE_AUTHOR_DATE"); v != "" {
		t, err := object.ParseGitDate(v)
		if err != nil {
			return object.Signature{}, object.Signature{}, fmt.Errorf("GROVE_AUTHOR_DATE: %w", err)
		}
		authorTime = t
	}

	committerTime := authorTime
	if v := os.Getenv("GROVE_COMMITTER_DATE"); v != "" {
		t, err := object.ParseGitDate(v)
		if err != nil {
			return object.Signature{}, object.Signature{}, fmt.Errorf("GROVE_COMMITTER_DATE: %w", err)
		}
		committerTime = t
	}

	author := object.Signature{
		Name:  envOrDefault("GROVE_AUTHOR_NAME", cfg.UserName),
		Email: envOrDefault("GROVE_AUTHOR_EMAIL", cfg.UserEmail),
		When:  authorTime,
	}
	committer := object.Signature{
		Name:  envOrDefault("GROVE_COMMITTER_NAME", cfg.UserName),
		Email: envOrDefault("GROVE_COMMITTER_EMAIL", cfg.UserEmail),
		When:  committerTime,
	}
	return author, committer, nil
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
