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

// Each Go block of the README but the import stands in one of the examples, word for word and comments included, so the examples
// prove the README. Only white space may differ, because gofmt owns it here.
func TestTheExamplesAreTheREADME(t *testing.T) {
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile("example_test.go")
	if err != nil {
		t.Fatal(err)
	}
	head, _, _ := strings.Cut(string(source), "\n)\n")
	imports := wordsOf(t, head)
	var examples [][]string
	for _, function := range strings.Split(string(source), "\nfunc Example")[1:] {
		examples = append(examples, wordsOf(t, function))
	}
	blocks := regexp.MustCompile("(?ms)^```go\n(.*?)^```$").FindAllStringSubmatch(string(readme), -1)
	if len(blocks) != len(examples)+1 {
		t.Errorf("the README has %d Go blocks, and there are %d examples and the import", len(blocks), len(examples))
	}
	for _, block := range blocks {
		words := wordsOf(t, block[1])
		if words[0] == "import" {
			if !holds(imports, words[1:]) {
				t.Errorf("the examples do not import the package as the README does:\n%s", block[1])
			}
			continue
		}
		if !slices.ContainsFunc(examples, func(example []string) bool { return holds(example, words) }) {
			t.Errorf("no example holds this block of the README:\n%s", block[1])
		}
	}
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
