// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy_test

import (
	"go/scanner"
	"go/token"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Each Go block of the README stands in one of the examples, word for word and comments included, so the examples prove
// the README. An import at the start of a block stands among the imports of the examples. Only white space may differ,
// because gofmt owns it here.
func TestTheExamplesAreTheREADME(t *testing.T) {
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	imports, functions := examplesIn(t, "example_test.go", "\nfunc Example")
	testImports, tests := examplesIn(t, "beepytest/example_test.go", "\n\n// The example of the README")
	imports, examples := append(imports, testImports...), append(functions, tests...)
	blocks := regexp.MustCompile("(?ms)^```go\n(.*?)^```$").FindAllStringSubmatch(string(readme), -1)
	if len(blocks) != len(examples)+1 {
		t.Errorf("the README has %d Go blocks, and there are %d examples and the import", len(blocks), len(examples))
	}
	for _, block := range blocks {
		code := block[1]
		if first, rest, _ := strings.Cut(code, "\n"); strings.HasPrefix(first, "import ") {
			if !holds(imports, wordsOf(t, first)[1:]) {
				t.Errorf("the examples do not import the package as the README does:\n%s", first)
			}
			if code = strings.TrimSpace(rest); code == "" {
				continue
			}
		}
		words := wordsOf(t, code)
		if !slices.ContainsFunc(examples, func(example []string) bool { return holds(example, words) }) {
			t.Errorf("no example holds this block of the README:\n%s", block[1])
		}
	}
}

// examplesIn returns the imports of a file and its examples, which start with the given text.
func examplesIn(t *testing.T, name, start string) (imports []string, examples [][]string) {
	t.Helper()
	source, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	head, _, _ := strings.Cut(string(source), "\n)\n")
	for _, example := range strings.Split(string(source), start)[1:] {
		examples = append(examples, wordsOf(t, example))
	}
	return wordsOf(t, head), examples
}

// wordsOf splits Go source into its tokens and comments.
func wordsOf(t *testing.T, source string) []string {
	t.Helper()
	files := token.NewFileSet()
	var s scanner.Scanner
	s.Init(files.AddFile("", files.Base(), len(source)), []byte(source), func(at token.Position, message string) {
		t.Errorf("%v: %s", at, message)
	}, scanner.ScanComments)
	var words []string
	for {
		_, kind, text := s.Scan()
		if kind == token.EOF {
			return words
		}
		if kind == token.SEMICOLON || !kind.IsLiteral() && kind != token.COMMENT {
			text = kind.String() // the end of a line and a written semicolon are the same
		}
		words = append(words, text)
	}
}

func holds(all, part []string) bool {
	for i := 0; i+len(part) <= len(all); i++ {
		if slices.Equal(all[i:i+len(part)], part) {
			return true
		}
	}
	return false
}
