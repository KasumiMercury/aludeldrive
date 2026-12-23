package names_test

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/KasumiMercury/aludeldrive/server/internal/names"
	"github.com/KasumiMercury/aludeldrive/server/internal/store"
)

const (
	allow  = store.WindowsNamesAllow
	rename = store.WindowsNamesRename
)

func takenBy(existing ...string) func(string) (bool, error) {
	keys := make(map[string]bool, len(existing))
	for _, name := range existing {
		keys[names.Key(name)] = true
	}

	return func(key string) (bool, error) { return keys[key], nil }
}

func TestResolve(t *testing.T) {
	repeat := strings.Repeat

	tests := []struct {
		label    string
		input    string
		mode     store.WindowsNames
		existing []string
		want     string
		wantErr  error
	}{
		{"empty", "", rename, nil, "", names.ErrInvalid},
		{"dot", ".", rename, nil, "", names.ErrInvalid},
		{"dot dot", "..", rename, nil, "", names.ErrInvalid},
		{"dot in allow", ".", allow, nil, "", names.ErrInvalid},
		{"slash", "a/b", rename, nil, "", names.ErrInvalid},
		{"NUL byte", "a\x00b", rename, nil, "", names.ErrInvalid},
		{"invalid UTF-8", "a\xff", rename, nil, "", names.ErrInvalid},
		{"256 bytes", repeat("a", 256), allow, nil, "", names.ErrInvalid},
		{"256 bytes before trimming", repeat("a", 255) + ".", rename, nil, "", names.ErrInvalid},
		{"86 Japanese characters", repeat("あ", 86), allow, nil, "", names.ErrInvalid},
		{"255 bytes", repeat("a", 255), allow, nil, repeat("a", 255), nil},
		{"85 Japanese characters", repeat("あ", 85), rename, nil, repeat("あ", 85), nil},

		{"allow keeps forbidden characters", "a:b\x01", allow, nil, "a:b\x01", nil},
		{"allow keeps trailing dot and space", "memo. ", allow, nil, "memo. ", nil},
		{"allow keeps reserved name", "CON", allow, nil, "CON", nil},
		{"allow keeps three dots", "...", allow, nil, "...", nil},

		{"each forbidden character", `a\:*?"<>|b`, rename, nil, "a________b", nil},
		{"control characters", "a\x01\x1fb", rename, nil, "a__b", nil},
		{"DEL is kept", "a\x7fb", rename, nil, "a\x7fb", nil},
		{"trailing dots and spaces", "memo. .", rename, nil, "memo", nil},
		{"leading space and dot are kept", " .memo", rename, nil, " .memo", nil},
		{"ideographic space is kept", "memo\u3000", rename, nil, "memo\u3000", nil},
		{"only dots", "...", rename, nil, "_", nil},
		{"only spaces", "  ", rename, nil, "_", nil},

		{"CON", "CON", rename, nil, "CON_", nil},
		{"PRN", "PRN", rename, nil, "PRN_", nil},
		{"AUX", "Aux", rename, nil, "Aux_", nil},
		{"nul", "nul", rename, nil, "nul_", nil},
		{"COM1", "COM1", rename, nil, "COM1_", nil},
		{"lpt9", "lpt9", rename, nil, "lpt9_", nil},
		{"COM superscript one", "COM¹", rename, nil, "COM¹_", nil},
		{"LPT superscript three", "LPT³", rename, nil, "LPT³_", nil},
		{"reserved after trimming", "CON.", rename, nil, "CON_", nil},
		{"COM0 is not reserved", "COM0", rename, nil, "COM0", nil},
		{"COM10 is not reserved", "COM10", rename, nil, "COM10", nil},
		{"reserved with extension", "CON.txt", rename, nil, "CON.txt", nil},

		{"allow collision", "a:b", allow, []string{"a:b"}, "", names.ErrTaken},
		{"unchanged name collision", "a.txt", rename, []string{"a.txt"}, "", names.ErrTaken},
		{"NFC against NFD", "\u304c", rename, []string{"\u304b\u3099"}, "", names.ErrTaken},
		{"NFD against NFC", "e\u0301", allow, []string{"\u00e9"}, "", names.ErrTaken},
		{"letter case", "README", allow, []string{"readme"}, "", names.ErrTaken},
		{"Cherokee letter case", "\u13a0\u13f0", allow, []string{"\uab70\u13f8"}, "", names.ErrTaken},
		{"full case folding", "STRASSE", allow, []string{"straße"}, "", names.ErrTaken},
		{"NFD is stored as sent", "\u304b\u3099", rename, nil, "\u304b\u3099", nil},

		{"second", "a:b.txt", rename, []string{"A_B.txt"}, "a_b (2).txt", nil},
		{"third", "a:b.txt", rename, []string{"a_b.txt", "a_b (2).txt"}, "a_b (3).txt", nil},
		{"gap is filled", "a:b.txt", rename, []string{"a_b.txt", "a_b (3).txt"}, "a_b (2).txt", nil},
		{"last extension only", "a:b.tar.gz", rename, []string{"a_b.tar.gz"}, "a_b.tar (2).gz", nil},
		{"no extension", "CON", rename, []string{"con_"}, "CON_ (2)", nil},
		{"leading dot only", ".a:b", rename, []string{".a_b"}, ".a_b (2)", nil},
		{"stem is truncated", ":" + repeat("a", 250) + ".txt", rename, []string{"_" + repeat("a", 250) + ".txt"}, "_" + repeat("a", 246) + " (2).txt", nil},
		{"stem is truncated between characters", ":" + repeat("あ", 83) + ".txt", rename, []string{"_" + repeat("あ", 83) + ".txt"}, "_" + repeat("あ", 82) + " (2).txt", nil},
		{"extension leaves no room for the stem", ":." + repeat("b", 253), rename, []string{"_." + repeat("b", 253)}, "_." + repeat("b", 249) + " (2)", nil},
		{"extension leaves no room for one character", "あ." + repeat("b", 247) + ":", rename, []string{"あ." + repeat("b", 247) + "_"}, "あ." + repeat("b", 247) + " (2)", nil},
	}

	for _, tt := range tests {
		t.Run(tt.label, func(t *testing.T) {
			got, err := names.Resolve(tt.input, tt.mode, takenBy(tt.existing...))
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}

			var want names.Resolved
			if tt.wantErr == nil {
				want = names.Resolved{Name: tt.want, Key: names.Key(tt.want), OriginalName: ""}
				if tt.want != tt.input {
					want.OriginalName = tt.input
				}
			}

			if got != want {
				t.Fatalf("got %+q, want %+q", got, want)
			}
		})
	}
}

func TestResolveTakenError(t *testing.T) {
	var zero names.Resolved

	errLookup := errors.New("lookup failed")

	for failAt := 1; failAt <= 2; failAt++ {
		calls := 0

		got, err := names.Resolve("a:b", rename, func(string) (bool, error) {
			calls++
			if calls == failAt {
				return false, errLookup
			}

			return true, nil
		})
		if !errors.Is(err, errLookup) || got != zero {
			t.Fatalf("failure at call %d: got %+v, %v", failAt, got, err)
		}
	}
}

func TestKey(t *testing.T) {
	for _, tt := range []struct{ name, want string }{
		{"README.TXT", "readme.txt"},
		{"\u304b\u3099", "\u304c"},
		{"E\u0301", "\u00e9"},
		{"Straße", "strasse"},
	} {
		if got := names.Key(tt.name); got != tt.want {
			t.Errorf("Key(%+q) = %+q, want %+q", tt.name, got, tt.want)
		}
	}
}

func TestKeyIsIdempotent(t *testing.T) {
	for r := rune(1); r <= utf8.MaxRune; r++ {
		if !utf8.ValidRune(r) {
			continue
		}

		for _, name := range []string{string(r), "a" + string(r) + "\u0301", "α\u0345" + string(r)} {
			key := names.Key(name)
			if n := utf8.RuneCountInString(key); n > len(name) {
				t.Errorf("Key(%+q) has %d characters from %d bytes", name, n, len(name))
			}

			if again := names.Key(key); again != key {
				t.Errorf("Key(%+q) = %+q, then %+q", name, key, again)
			}
		}
	}
}

func FuzzRenameIsStable(f *testing.F) {
	for _, seed := range []string{
		"a:b.txt", "CON", "CON. ", "...", "COM¹", " .", ":.", ".:", "a. :",
		":" + strings.Repeat("あ", 83) + ".txt",
		":." + strings.Repeat("b", 253),
		strings.Repeat("a.", 126) + ":",
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, input string) {
		first, err := names.Resolve(input, rename, takenBy())
		if err != nil {
			t.Skip()
		}

		results := []names.Resolved{first}

		if first.OriginalName != "" {
			second, err := names.Resolve(input, rename, takenBy(first.Name))
			if err != nil {
				t.Fatal(err)
			}

			results = append(results, second)
		}

		for _, result := range results {
			if len(result.Name) > 255 || !utf8.ValidString(result.Name) {
				t.Fatalf("invalid result %+q", result.Name)
			}

			again, err := names.Resolve(result.Name, rename, takenBy())
			if err != nil || again.Name != result.Name || again.OriginalName != "" {
				t.Fatalf("Resolve(%+q) = %+q, %v", result.Name, again, err)
			}
		}
	})
}
