package merge_test

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/merge"
)

func TestJSON(t *testing.T) {
	const base = "{\n  \"a\": 1,\n  \"b\": 2,\n  \"c\": 3\n}\n"
	for name, c := range map[string]struct{ base, ours, theirs, want string }{
		"different keys added at the same spot": {
			"{\n  \"a\": 1\n}\n",
			"{\n  \"a\": 1,\n  \"x\": 2\n}\n",
			"{\n  \"a\": 1,\n  \"y\": 3\n}\n",
			"{\n  \"a\": 1,\n  \"x\": 2,\n  \"y\": 3\n}\n"},
		"different keys changed": {base,
			"{\n  \"a\": 10,\n  \"b\": 2,\n  \"c\": 3\n}\n",
			"{\n  \"a\": 1,\n  \"b\": 20,\n  \"c\": 3\n}\n",
			"{\n  \"a\": 10,\n  \"b\": 20,\n  \"c\": 3\n}\n"},
		"first key removed": {base,
			"{\n  \"a\": 1,\n  \"b\": 2,\n  \"c\": 30\n}\n",
			"{\n  \"b\": 2,\n  \"c\": 3\n}\n",
			"{\n  \"b\": 2,\n  \"c\": 30\n}\n"},
		"last key removed": {base,
			"{\n  \"a\": 10,\n  \"b\": 2,\n  \"c\": 3\n}\n",
			"{\n  \"a\": 1,\n  \"b\": 2\n}\n",
			"{\n  \"a\": 10,\n  \"b\": 2\n}\n"},
		"every key removed": {`{"a":1,"b":2}`, `{"a":1}`, `{"b":2}`, `{}`},
		"added first and in the middle": {base,
			"{\n  \"a\": 1,\n  \"b\": 20,\n  \"c\": 3\n}\n",
			"{\n  \"z\": 0,\n  \"a\": 1,\n  \"m\": 5,\n  \"b\": 2,\n  \"c\": 3\n}\n",
			"{\n  \"z\": 0,\n  \"a\": 1,\n  \"m\": 5,\n  \"b\": 20,\n  \"c\": 3\n}\n"},
		"added into an empty object": {
			"{\n  \"d\": {},\n  \"v\": 1\n}\n",
			"{\n  \"d\": {},\n  \"v\": 2\n}\n",
			"{\n  \"d\": {\"x\": 1},\n  \"v\": 1\n}\n",
			"{\n  \"d\": {\n    \"x\": 1\n  },\n  \"v\": 2\n}\n"},
		"one line": {`{"a": 1}`, `{"a": 1, "b": 2}`, `{"a": 1, "c": 3}`, `{"a": 1, "b": 2, "c": 3}`},
		"minified, with a new line at the end": {
			"{\"a\":1}\n", "{\"a\":2}\n", "{\n \"a\": 1,\n \"b\": {\n  \"c\": [1, 2]\n }\n}\n", "{\"a\":2,\"b\":{\"c\":[1,2]}}\n"},
		"their object takes our indentation and line endings": {
			"{\r\n\t\"a\": 1\r\n}\r\n",
			"{\r\n\t\"a\": 2\r\n}\r\n",
			"{\n    \"a\": 1,\n    \"s\": {\n        \"t\": true\n    }\n}\n",
			"{\r\n\t\"a\": 2,\r\n\t\"s\": {\r\n\t    \"t\": true\r\n\t}\r\n}\r\n"},
		"our order and spacing stay": {
			`{"b":2,"a":1}`, `{ "a" : 1 , "b" : 2 }`, `{"b":2,"a":9}`, `{ "a" : 9 , "b" : 2 }`},
		"deeper": {
			`{"s":{"a":1,"b":1}}`, `{"s":{"a":2,"b":1}}`, `{"s":{"a":1,"b":2}}`, `{"s":{"a":2,"b":2}}`},
		"the same new object on both": {`{}`, `{"s":{"a":1}}`, `{"s":{"a":1},"t":2}`, `{"s":{"a":1},"t":2}`},
		"changed the same way":        {`{"a":1,"b":1}`, `{"a":2,"b":1}`, `{"a":2,"b":3}`, `{"a":2,"b":3}`},
		"an array on one side":        {`{"a":[1],"b":1}`, `{"a":[1],"b":2}`, `{"a":[1,2],"b":1}`, `{"a":[1,2],"b":2}`},
		"large numbers": {
			`{"n":123456789012345678901234567890,"f":1.00,"v":1}`,
			`{"n":123456789012345678901234567890,"f":1.00,"v":2}`,
			`{"n":123456789012345678901234567891,"f":1.00,"v":1}`,
			`{"n":123456789012345678901234567891,"f":1.00,"v":2}`},
		"a whole array changed on one side": {`[1]`, `[ 1 ]`, `[2]`, `[2]`},
	} {
		got, clash, ok := merge.JSON([]byte(c.base), []byte(c.ours), []byte(c.theirs))
		if !ok || clash != "" || string(got) != c.want {
			t.Errorf("%s: ok=%v clash=%q\n got %q\nwant %q", name, ok, clash, got, c.want)
		}
	}
}

func TestJSONClashes(t *testing.T) {
	for name, c := range map[string]struct{ base, ours, theirs, clash string }{
		"changed differently":            {`{"v":1}`, `{"v":2}`, `{"v":3}`, `"v"`},
		"deeper":                         {`{"s":{"v":1}}`, `{"s":{"v":2}}`, `{"s":{"v":3}}`, `"s.v"`},
		"added differently":              {`{}`, `{"v":2}`, `{"v":3}`, `"v"`},
		"new objects filled differently": {`{}`, `{"s":{"a":1}}`, `{"s":{"b":2}}`, `"s"`},
		"both became objects":            {`{"s":1}`, `{"s":{"a":1}}`, `{"s":{"b":2}}`, `"s"`},
		"deleted and edited":             {`{"v":1}`, `{}`, `{"v":3}`, `"v"`},
		"edited and deleted":             {`{"v":1}`, `{"v":2}`, `{}`, `"v"`},
		"an array on both":               {`{"a":[1,2]}`, `{"a":[0,1,2]}`, `{"a":[1,2,3]}`, `"a"`},
		"not an object":                  {`1`, `2`, `3`, "it"},
		"a number written two ways":      {`{"v":1}`, `{"v":1.0}`, `{"v":2}`, `"v"`},
		"a control character in a key":   {`{"\u001b":1}`, `{"\u001b":2}`, `{"\u001b":3}`, `"\x1b"`},
	} {
		got, clash, ok := merge.JSON([]byte(c.base), []byte(c.ours), []byte(c.theirs))
		if !ok || got != nil || !strings.Contains(clash, c.clash) {
			t.Errorf("%s: ok=%v clash=%q got %q", name, ok, clash, got)
		}
	}
}

func TestJSONLeaves(t *testing.T) {
	const good = `{"a":1}`
	for name, bad := range map[string]string{
		"not JSON":                `{"a":1,}`,
		"a comment":               "{} // no",
		"two values":              `{} {}`,
		"empty":                   "",
		"the same key twice":      `{"a":1,"a":2}`,
		"the same key deeper":     `[{"a":1,"\u0061":2}]`,
		"not UTF-8":               "{\"a\":\"\xff\"}",
		"half a surrogate pair":   `{"a":"\ud800"}`,
		"a key that is half one":  `{"\ud800":1}`,
		"a byte order mark first": "\ufeff{}",
	} {
		for i := range 3 {
			v := [3][]byte{[]byte(good), []byte(good), []byte(good)}
			v[i] = []byte(bad)
			if got, clash, ok := merge.JSON(v[0], v[1], v[2]); ok {
				t.Errorf("%s as version %d: got %q, clash %q", name, i, got, clash)
			}
		}
	}
}

// Each side adds, removes and changes its own keys, so nothing clashes and the
// splicing has to give exactly the two sets of changes.
func TestJSONRandom(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for round := range 2000 {
		base, ours, theirs := map[string]any{}, map[string]any{}, map[string]any{}
		want := map[string]any{}
		for i := range 8 {
			key := fmt.Sprint("k", i)
			var value any = float64(i)
			if i%3 == 0 {
				value = map[string]any{"in": []any{float64(i)}}
			}
			inBase := rng.IntN(2) == 0
			if inBase {
				base[key], ours[key], theirs[key], want[key] = value, value, value, value
			}
			side := []map[string]any{ours, theirs}[rng.IntN(2)]
			switch rng.IntN(3) {
			case 0: // add or change
				changed := map[string]any{"new": float64(round)}
				side[key], want[key] = changed, changed
			case 1:
				if inBase {
					delete(side, key)
					delete(want, key)
				}
			}
		}
		indent := []string{"", "  ", "\t"}[rng.IntN(3)]
		text := func(v any) []byte {
			data, err := json.MarshalIndent(v, "", indent)
			if indent == "" {
				data, err = json.Marshal(v)
			}
			if err != nil {
				t.Fatal(err)
			}
			return data
		}
		got, clash, ok := merge.JSON(text(base), text(ours), text(theirs))
		var back any
		if !ok || clash != "" || json.Unmarshal(got, &back) != nil || !reflect.DeepEqual(back, any(want)) {
			t.Fatalf("round %d: ok=%v clash=%q\nbase   %s\nours   %s\ntheirs %s\ngot    %s", round, ok, clash, text(base), text(ours), text(theirs), got)
		}
	}
}

func TestJSONAllowsValidReplacementCharacterAndSurrogatePairs(t *testing.T) {
	// Valid \ufffd escape must still use semantic JSON merge (arrays stay indivisible).
	base := []byte("{\n  \"note\": \"\\ufffd\",\n  \"arr\": [\n    1,\n    2,\n    3\n  ]\n}\n")
	ours := []byte("{\n  \"note\": \"\\ufffd\",\n  \"arr\": [\n    0,\n    2,\n    3\n  ]\n}\n")
	theirs := []byte("{\n  \"note\": \"\\ufffd\",\n  \"arr\": [\n    1,\n    2,\n    4\n  ]\n}\n")
	got, clash, ok := merge.JSON(base, ours, theirs)
	if !ok || got != nil || !strings.Contains(clash, `"arr"`) {
		t.Fatalf("expected JSON semantic clash on arr with valid \\ufffd: ok=%v clash=%q got=%q", ok, clash, got)
	}

	// Valid surrogate pair (emoji) and literal U+FFFD should merge cleanly.
	b2 := []byte(`{"e":"\ud83d\ude00","r":"` + "\ufffd" + `","a":1}`)
	o2 := []byte(`{"e":"\ud83d\ude00","r":"` + "\ufffd" + `","a":2}`)
	t2 := []byte(`{"e":"\ud83d\ude00","r":"` + "\ufffd" + `","a":1,"b":3}`)
	got, clash, ok = merge.JSON(b2, o2, t2)
	if !ok || clash != "" || !strings.Contains(string(got), `"b":3`) {
		t.Fatalf("valid surrogate pair + literal U+FFFD failed: ok=%v clash=%q got=%q", ok, clash, got)
	}

	// Lone low surrogate and two high surrogates must still be rejected.
	for _, bad := range []string{`{"a":"\udc00"}`, `{"a":"\ud800\ud800"}`, `{"a":"\ud800x"}`} {
		if _, _, ok := merge.JSON([]byte(bad), []byte(bad), []byte(bad)); ok {
			t.Errorf("accepted malformed surrogate %s", bad)
		}
	}
}
