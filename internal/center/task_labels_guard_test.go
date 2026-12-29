package center

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestTaskLabelsCoverAllNotes 递归保证 internal/center 及其子包（跳过 ent 等生成目录）中
// 所有对 (*taskLog).note 的调用（含变量别名、字段链、方法值、方法表达式以及 forwarding 封装
// maintenanceSteps.note / dshLogger.note / 局部闭包）都使用常量或字符串字面量键，且进入
// Server.tasks 的键已在 taskLabels 中登记非空中文标签。
func TestTaskLabelsCoverAllNotes(t *testing.T) {
	missing, nonLiteral, err := scanTaskLabelsInDir(".", taskLabels, periodicAlertLabels)
	if err != nil {
		t.Fatal(err)
	}
	if len(nonLiteral) > 0 {
		sort.Strings(nonLiteral)
		t.Fatalf("(*taskLog).note calls with non-literal/non-const key:\n%s", strings.Join(nonLiteral, "\n"))
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		t.Fatalf("(*taskLog).note keys missing from taskLabels:\n%s", strings.Join(missing, "\n"))
	}
}

func scanTaskLabelsInDir(root string, labels, periodicLabels map[string]string) (missing, nonLiteral []string, err error) {
	dirSet := map[string]bool{}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			switch d.Name() {
			case "ent", "node_modules", "static":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		dirSet[filepath.Dir(path)] = true
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if len(dirSet) == 0 {
		return nil, nil, fmt.Errorf("no production go files found under %s", root)
	}

	var dirs []string
	for dir := range dirSet {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)

	for _, dir := range dirs {
		fset := token.NewFileSet()
		pkgPath, goFiles, imp, goListErr := loadGoListPackage(fset, dir)
		if goListErr != nil {
			// Fallback only when scanning a standalone synthetic directory without go.mod (e.g. unit self-tests).
			if _, statErr := os.Stat(filepath.Join(dir, "go.mod")); statErr == nil {
				return nil, nil, goListErr
			}
			if _, modErr := findParentGoMod(dir); modErr == nil {
				return nil, nil, goListErr
			}
			matches, globErr := filepath.Glob(filepath.Join(dir, "*.go"))
			if globErr != nil {
				return nil, nil, globErr
			}
			sort.Strings(matches)
			for _, m := range matches {
				if !strings.HasSuffix(m, "_test.go") {
					goFiles = append(goFiles, filepath.Base(m))
				}
			}
			pkgPath = filepath.Base(dir)
			imp = importer.Default()
		}
		if len(goFiles) == 0 {
			continue
		}
		var parsed []*ast.File
		var names []string
		for _, base := range goFiles {
			if strings.HasSuffix(base, "_test.go") {
				continue
			}
			full := filepath.Join(dir, base)
			file, parseErr := parser.ParseFile(fset, full, nil, 0)
			if parseErr != nil {
				return nil, nil, fmt.Errorf("parse %s: %w", full, parseErr)
			}
			parsed = append(parsed, file)
			names = append(names, full)
		}
		if len(parsed) == 0 {
			continue
		}
		m, nl, checkErr := inspectTaskLogNoteCallsWithImporter(fset, pkgPath, parsed, names, labels, periodicLabels, imp)
		if checkErr != nil {
			return nil, nil, fmt.Errorf("type-check %s: %w", dir, checkErr)
		}
		missing = append(missing, m...)
		nonLiteral = append(nonLiteral, nl...)
	}
	return missing, nonLiteral, nil
}
