package merge_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Nishanth1812/grove/internal/merge"
	"github.com/Nishanth1812/grove/internal/object"
)

func makeJSONKeys(n int, extraKey string, extraVal int) []byte {
	var b bytes.Buffer
	b.WriteString("{\n")
	for i := range n {
		fmt.Fprintf(&b, "  \"k%05d\": %d", i, i)
		if i < n-1 || extraKey != "" {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	if extraKey != "" {
		fmt.Fprintf(&b, "  %q: %d\n", extraKey, extraVal)
	}
	b.WriteString("}\n")
	return b.Bytes()
}

func BenchmarkJSONMerge(b *testing.B) {
	for _, n := range []int{100, 1000, 5000} {
		b.Run(fmt.Sprintf("keys=%d", n), func(b *testing.B) {
			base := makeJSONKeys(n, "", 0)
			ours := makeJSONKeys(n, "ours_added", 1)
			theirs := makeJSONKeys(n, "theirs_added", 2)
			b.ResetTimer()
			for b.Loop() {
				got, clash, ok := merge.JSON(base, ours, theirs)
				if !ok || clash != "" || len(got) == 0 {
					b.Fatalf("merge failed: ok=%v clash=%q", ok, clash)
				}
			}
		})
	}
}

func BenchmarkBases500(b *testing.B) {
	commits := make(map[string]object.Commit, 502)
	prev := ""
	for i := range 500 {
		id := fmt.Sprintf("c%04d", i)
		var parents []string
		if prev != "" {
			parents = []string{prev}
		}
		commits[id] = object.Commit{
			Parents:   parents,
			Committer: object.Signature{When: time.Unix(int64(1700000000+i), 0)},
		}
		prev = id
	}
	commits["sideA"] = object.Commit{Parents: []string{"c0499"}, Committer: object.Signature{When: time.Unix(1700001000, 0)}}
	commits["sideB"] = object.Commit{Parents: []string{"c0499"}, Committer: object.Signature{When: time.Unix(1700001001, 0)}}
	read := func(id string) (object.Commit, error) { return commits[id], nil }
	b.ResetTimer()
	for b.Loop() {
		got, err := merge.Bases(read, "sideA", "sideB")
		if err != nil || len(got) != 1 {
			b.Fatalf("Bases: got=%v err=%v", got, err)
		}
	}
}

func FuzzJSONMerge(f *testing.F) {
	f.Add(`{"a":1}`, `{"a":1,"b":2}`, `{"a":1,"c":3}`)
	f.Add(`{"a":[1,2]}`, `{"a":[0,2]}`, `{"a":[1,3]}`)
	f.Add(`{"s":"\ufffd"}`, `{"s":"\ufffd","x":1}`, `{"s":"\ufffd","y":2}`)
	f.Fuzz(func(t *testing.T, base, ours, theirs string) {
		got, clash, ok := merge.JSON([]byte(base), []byte(ours), []byte(theirs))
		if ok && clash == "" {
			if !json.Valid(got) {
				t.Fatalf("clean JSON merge produced invalid JSON: %q", got)
			}
		}
		_ = strings.Contains(clash, "")
	})
}
