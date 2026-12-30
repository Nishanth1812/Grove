package main

import (
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/testutil"
)

func TestErrorsSayWhatToRunNext(t *testing.T) {
	t.Parallel()
	outside := testutil.New(t)
	empty := initEnv(t)
	full := initEnv(t)
	setCommitIdentity(full, "1700000000 +0530")
	full.WriteFile("f", []byte("x\n"))
	full.MustRunGrove("add", "f")
	full.MustRunGrove("commit", "-m", "one")
	// A commit with no parent shares no history with the branch.
	alone := output(full, "commit-tree", output(full, "write-tree"), "-m", "alone")

	for _, c := range []struct {
		env  *testutil.Env
		args []string
		want string
	}{
		{outside, []string{"status"}, "grove init"},
		{outside, []string{"log"}, "grove init"},
		{empty, []string{"log"}, "grove commit -m <message>"},
		{empty, []string{"branch", "b"}, "grove commit -m <message>"},
		{empty, []string{"merge", "main"}, "grove commit -m <message>"},
		{full, []string{"checkout", "nothing"}, "grove branch"},
		{full, []string{"merge", "nothing"}, "grove branch"},
		{full, []string{"branch", "main"}, "grove checkout"},
		{full, []string{"add", "nothing"}, "grove status"},
		{full, []string{"rm", "--cached", "nothing"}, "grove ls-files --stage"},
		{full, []string{"merge", "--abort"}, "grove status"},
		{full, []string{"merge", alone}, "grove checkout"},
		{full, []string{"merge", "--preview", alone}, "grove checkout"},
	} {
		res := c.env.RunGrove(c.args...)
		if res.ExitCode == 0 || !strings.Contains(res.Stderr, c.want) {
			t.Errorf("grove %q: exit=%d stderr=%q, want %q in it", c.args, res.ExitCode, res.Stderr, c.want)
		}
	}
	// An error with nothing to add stays one line.
	if res := full.RunGrove("commit", "-m", ""); strings.Count(res.Stderr, "\n") != 1 {
		t.Errorf("stderr = %q", res.Stderr)
	}
}
