package center

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// maxJSONErrTolerated 棘轮上限：只许降不许升。
const maxJSONErrTolerated = 93

// jsonCodecErrorDropAllowlist 已清零：所有被扫描包不允许存在未处理或仅打日志放行的 encoding/json 错误。
var jsonCodecErrorDropAllowlist = map[string]int{}

// TestNoSwallowedJSONCodecErrors 扫描 internal/center/*.go、internal/subout/*.go、
// internal/kernelconf/*.go、internal/kernelconf/model/*.go、internal/store/*.go（不含 ent/）、
// internal/gate/*.go、internal/protection/*.go、internal/accountsecurity/*.go、
// internal/taskqueue/*.go、packages/contracts/*.go 与 packages/dsh/*.go
// （不含 _test.go 与生成文件），防止新增以下忽略 encoding/json 错误的写法（含别名导入）：
//  1. 赋值语句把 json.Marshal / json.MarshalIndent / json.Unmarshal / NewEncoder.Encode / NewDecoder.Decode 的错误赋给 _；
//  2. 作为表达式语句直接调用上述方法；
//  3. json.Unmarshal(...) / NewEncoder.Encode(...) / NewDecoder.Decode(...)（含变量绑定）!= nil 出现在 || / && 里当成布尔条件吞掉（或直接丢弃 err）；
//  4. 上述方法 == nil 当成布尔条件吞掉（唯一例外是整条 return 直接返回该比较结果）；
//  5. if err := json.X(...); err != nil {} 或两句式 err = json.X(...); if err != nil {} 分支体为空，或仅有 return/continue 且未用到 err。
func TestNoSwallowedJSONCodecErrors(t *testing.T) {
	dirs := []struct {
		keyPrefix string
		glob      string
	}{
		{keyPrefix: "internal/center/", glob: "*.go"},
		{keyPrefix: "internal/subout/", glob: filepath.Join("..", "subout", "*.go")},
		{keyPrefix: "internal/kernelconf/", glob: filepath.Join("..", "kernelconf", "*.go")},
		{keyPrefix: "internal/kernelconf/model/", glob: filepath.Join("..", "kernelconf", "model", "*.go")},
		{keyPrefix: "internal/store/", glob: filepath.Join("..", "store", "*.go")},
		{keyPrefix: "internal/gate/", glob: filepath.Join("..", "gate", "*.go")},
		{keyPrefix: "internal/protection/", glob: filepath.Join("..", "protection", "*.go")},
		{keyPrefix: "internal/accountsecurity/", glob: filepath.Join("..", "accountsecurity", "*.go")},
		{keyPrefix: "internal/taskqueue/", glob: filepath.Join("..", "taskqueue", "*.go")},
		{keyPrefix: "packages/contracts/", glob: filepath.Join("..", "..", "packages", "contracts", "*.go")},
		{keyPrefix: "packages/dsh/", glob: filepath.Join("..", "..", "packages", "dsh", "*.go")},
	}

	fset := token.NewFileSet()
	seen := map[string]int{}
	byFile := map[string][]string{}
	checked := 0

	for _, dir := range dirs {
		files, err := filepath.Glob(dir.glob)
		if err != nil {
			t.Fatal(err)
		}
		if len(files) == 0 {
			t.Fatalf("no go files found for %s", dir.glob)
		}
		sort.Strings(files)
		for _, path := range files {
			base := filepath.Base(path)
			if strings.HasSuffix(base, "_test.go") {
				continue
			}
			file, parseErr := parser.ParseFile(fset, path, nil, parser.ParseComments|parser.SkipObjectResolution)
			if parseErr != nil {
				t.Fatalf("parse %s: %v", path, parseErr)
			}
			if ast.IsGenerated(file) {
				continue
			}
			checked++
			key := dir.keyPrefix + base
			hits := findSwallowedJSONCodecErrors(fset, file)
			if len(hits) > 0 {
				seen[key] = len(hits)
				byFile[key] = hits
			}
		}
	}

	if checked == 0 {
		t.Fatal("no production files scanned")
	}

	var keys []string
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		got := seen[key]
		allowed, ok := jsonCodecErrorDropAllowlist[key]
		if !ok || got > allowed {
			t.Errorf("%s: found %d swallowed json codec errors (allowlist=%d):", key, got, allowed)
			for _, pos := range byFile[key] {
				t.Errorf("  %s", pos)
			}
		}
	}

	var allowKeys []string
	for k := range jsonCodecErrorDropAllowlist {
		allowKeys = append(allowKeys, k)
	}
	sort.Strings(allowKeys)
	for _, key := range allowKeys {
		allowed := jsonCodecErrorDropAllowlist[key]
		got := seen[key]
		if got < allowed {
			t.Errorf("jsonCodecErrorDropAllowlist[%q] allows %d occurrences, but found only %d; 请把表里的数改小", key, allowed, got)
		}
	}
}

func TestJSONErrToleratedRatchet(t *testing.T) {
	const marker = "json-err-tolerated:"
	repoRoot := filepath.Join("..", "..")
	roots := []string{"internal", "packages", "apps"}
	fset := token.NewFileSet()
	total := 0
	var emptyReasons []string

	for _, root := range roots {
		absRoot := filepath.Join(repoRoot, root)
		err := filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				name := d.Name()
				if name == "ent" || name == "node_modules" || name == "static" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
				return nil
			}
			file, parseErr := parser.ParseFile(fset, path, nil, parser.ParseComments|parser.SkipObjectResolution)
			if parseErr != nil {
				return parseErr
			}
			if ast.IsGenerated(file) {
				return nil
			}
			for _, cg := range file.Comments {
				for _, c := range cg.List {
					text := c.Text
					if strings.HasPrefix(text, "//") {
						text = strings.TrimPrefix(text, "//")
					} else if strings.HasPrefix(text, "/*") {
						text = strings.TrimSuffix(strings.TrimPrefix(text, "/*"), "*/")
					}
					idx := strings.Index(text, marker)
					if idx < 0 {
						continue
					}
					total++
					reason := strings.TrimSpace(text[idx+len(marker):])
					if reason == "" {
						emptyReasons = append(emptyReasons, fset.Position(c.Pos()).String())
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", root, err)
		}
	}

	for _, pos := range emptyReasons {
		t.Errorf("%s: json-err-tolerated: 理由不能为空", pos)
	}
	if total > maxJSONErrTolerated {
		t.Errorf("json-err-tolerated: 总数 %d 超过上限 %d；先尝试返回错误/未知", total, maxJSONErrTolerated)
	}
	if total < maxJSONErrTolerated {
		t.Errorf("json-err-tolerated: 总数 %d 低于上限 %d；请同步下调 maxJSONErrTolerated 棘轮上限", total, maxJSONErrTolerated)
	}
}
