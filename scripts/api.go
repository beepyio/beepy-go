// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

//go:build ignore

// This program writes api.txt, the list of every public name with its type: first those of the package beepy, then those
// of beepytest, each with "beepytest: " in front.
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
	const module = "github.com/beepyio/beepy-go"
	files := token.NewFileSet()
	sources := importer.ForCompiler(files, "source", nil)
	lines := linesOf(check(files, sources, module, "."))
	for _, line := range linesOf(check(files, sources, module+"/beepytest", "beepytest")) {
		lines = append(lines, "beepytest: "+line)
	}
	if err := os.WriteFile("api.txt", []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		log.Fatal(err)
	}
}

// check reads the package in a folder.
func check(files *token.FileSet, sources types.Importer, path, folder string) *types.Package {
	names, err := filepath.Glob(filepath.Join(folder, "*.go"))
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
		log.Fatalf("no Go files in %s; run it in the root of the repository", folder)
	}
	config := types.Config{Importer: sources}
	pkg, err := config.Check(path, files, parsed, nil)
	if err != nil {
		log.Fatal(err)
	}
	return pkg
}

// linesOf returns the public names of a package, sorted.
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
			if name == "Version" { // its value changes with every release
				add("const %s %s", name, text(object.Type()))
				continue
			}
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
	slices.Sort(lines)
	return lines
}
