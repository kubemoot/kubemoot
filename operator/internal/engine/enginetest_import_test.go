/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package engine_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const enginetestImport = "github.com/kubemoot/kubemoot/operator/internal/engine/enginetest"

// TestEnginetestIsNotImportedByProductionCode keeps the test support out of the
// operator binary: no Go file outside a _test.go file, and outside enginetest
// itself, may import it. The linter config does not enable depguard, so this
// test is the enforcement.
func TestEnginetestIsNotImportedByProductionCode(t *testing.T) {
	root := filepath.Join("..", "..") // the operator module
	checked := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !isProductionFile(path, d) {
			return err
		}
		checked++
		imports, perr := importsOf(path)
		if slices.Contains(imports, enginetestImport) {
			t.Errorf("%s imports enginetest; test support must not reach production code", path)
		}
		return perr
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 50 {
		t.Errorf("only %d production files were checked; the walk is not reaching the operator module", checked)
	}
}

// isProductionFile is a Go file that is neither a test nor part of enginetest.
func isProductionFile(path string, d fs.DirEntry) bool {
	if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
		return false
	}
	return filepath.Base(filepath.Dir(path)) != "enginetest"
}

// importsOf is the import paths of a Go file.
func importsOf(path string) ([]string, error) {
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(file.Imports))
	for _, imp := range file.Imports {
		paths = append(paths, strings.Trim(imp.Path.Value, `"`))
	}
	return paths, nil
}
