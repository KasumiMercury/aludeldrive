package names

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"github.com/KasumiMercury/aludeldrive/server/internal/store"
)

const maxBytes = 255

var (
	ErrInvalid = errors.New("invalid name")
	ErrTaken   = errors.New("name already taken")
)

var (
	windowsForbidden = regexp.MustCompile(`[\\:*?"<>|\x01-\x1f]`)
	windowsReserved  = regexp.MustCompile(`(?i)^(?:CON|PRN|AUX|NUL|(?:COM|LPT)[1-9¹²³])$`)
)

type Resolved struct {
	Name         string
	Key          string
	OriginalName string
}

func Key(name string) string {
	return norm.NFC.String(cases.Fold().String(strings.Map(upperCherokee, norm.NFD.String(name))))
}

func upperCherokee(r rune) rune {
	if unicode.Is(unicode.Cherokee, r) {
		return unicode.ToUpper(r)
	}

	return r
}

func Resolve(name string, mode store.WindowsNames, taken func(key string) (bool, error)) (Resolved, error) {
	if !valid(name) {
		return Resolved{}, ErrInvalid
	}

	base := name
	if mode == store.WindowsNamesRename {
		base = windowsSafe(name)
	}

	resolved := Resolved{Name: base, Key: Key(base), OriginalName: ""}
	if base != name {
		resolved.OriginalName = name
	}

	for n := 2; ; n++ {
		used, err := taken(resolved.Key)
		if err != nil {
			return Resolved{}, err
		}

		if !used {
			return resolved, nil
		}

		if base == name {
			return Resolved{}, ErrTaken
		}

		resolved.Name = numbered(base, n)
		resolved.Key = Key(resolved.Name)
	}
}

func valid(name string) bool {
	return name != "" && name != "." && name != ".." &&
		len(name) <= maxBytes &&
		utf8.ValidString(name) &&
		!strings.ContainsAny(name, "/\x00")
}

func windowsSafe(name string) string {
	name = strings.TrimRight(windowsForbidden.ReplaceAllString(name, "_"), " .")
	if name == "" {
		return "_"
	}

	if windowsReserved.MatchString(name) {
		return name + "_"
	}

	return name
}

func numbered(name string, n int) string {
	suffix := fmt.Sprintf(" (%d)", n)

	if dot := strings.LastIndex(name, "."); dot > 0 {
		ext := name[dot:]
		if stem := truncate(name[:dot], maxBytes-len(suffix)-len(ext)); stem != "" {
			return stem + suffix + ext
		}
	}

	return truncate(name, maxBytes-len(suffix)) + suffix
}

func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}

	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}

	return s[:max(limit, 0)]
}
