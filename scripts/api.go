// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

//go:build ignore

// This program writes api.txt, the list of every public name of the package with its type:
//
//	go run scripts/api.go
//
// Run it after a change of a public name and commit the file with the change.
package main

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func main() {
	log.SetFlags(0)
	files := token.NewFileSet()
	names, err := filepath.Glob("*.go")
	if err != nil {
		log.Fatal(err)
	}
	var parsed []*ast.File
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(files, name, nil, 0)
		if err != nil {
			log.Fatal(err)
		}
		parsed = append(parsed, file)
	}
	if len(parsed) == 0 {
		log.Fatal("no Go files here; run it in the root of the repository")
	}
	config := types.Config{Importer: importer.ForCompiler(files, "source", nil)}
	pkg, err := config.Check("github.com/beepyio/beepy-go", files, parsed, nil)
	if err != nil {
		log.Fatal(err)
	}
	lines := linesOf(pkg)
	slices.Sort(lines)
	if err := os.WriteFile("api.txt", []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		log.Fatal(err)
	}
}

func linesOf(pkg *types.Package) []string {
	text := func(t types.Type) string { return types.TypeString(t, types.RelativeTo(pkg)) }
	var lines []string
	add := func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	for _, name := range pkg.Scope().Names() {
		object := pkg.Scope().Lookup(name)
		if !object.Exported() {
			continue
		}
		switch object := object.(type) {
		case *types.Const:
			add("const %s %s = %s", name, text(object.Type()), object.Val().ExactString())
		case *types.Var:
			add("var %s %s", name, text(object.Type()))
		case *types.Func:
			add("func %s%s", name, strings.TrimPrefix(text(object.Type()), "func"))
		case *types.TypeName:
			if object.IsAlias() {
				add("type %s = %s", name, text(types.Unalias(object.Type())))
				continue
			}
			named := object.Type().(*types.Named)
			fields, isStruct := named.Underlying().(*types.Struct)
			if !isStruct {
				add("type %s %s", text(named), text(named.Underlying()))
			} else {
				add("type %s struct", text(named))
				for i := range fields.NumFields() {
					if field := fields.Field(i); field.Exported() {
						add("type %s struct, %s %s", text(named), field.Name(), text(field.Type()))
					}
				}
			}
			for method := range named.Methods() {
				if method.Exported() {
					signature := method.Signature()
					add("method (%s) %s%s", text(signature.Recv().Type()), method.Name(), strings.TrimPrefix(text(signature), "func"))
				}
			}
		}
	}
	return lines
}
