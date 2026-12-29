package center

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTaskLabelsGuardSelfTest(t *testing.T) {
	stub := `package center
type taskLog struct{}
func (t *taskLog) note(task string, err error) {}
type maintenanceSteps struct{ report *taskLog }
func (s *maintenanceSteps) note(name string, err error) { s.report.note(name, err) }
type dshHost struct{ log taskLog }
type otherHost struct{ log taskLog }
type Server struct{ tasks taskLog; dsh dshHost }
type dshLogger struct{ s *Server }
func (l dshLogger) note(task string, err error) { l.s.dsh.log.note(task, err) }
func (s *Server) dshLogNote() dshLogger { return dshLogger{s} }
`
	labels := map[string]string{"known-task": "已知任务"}
	cases := []struct {
		name        string
		src         string
		wantMissing int
		wantNonLit  int
	}{
		{
			name: "valid_literal_and_const",
			src: `package center
const knownConst = "known-task"
func ok(s *Server, err error) {
	s.tasks.note("known-task", err)
	s.tasks.note(knownConst, err)
	r := &s.tasks
	r.note("known-task", err)
	fn := s.tasks.note
	fn(knownConst, err)
	(*taskLog).note(&s.tasks, "known-task", err)
	steps := maintenanceSteps{report: &s.tasks}
	steps.note("known-task", err)
	s.dshLogNote().note("dsh-literal", err)
	note := func(name string, err error) { s.tasks.note(name, err) }
	note("known-task", err)
}`,
			wantMissing: 0,
			wantNonLit:  0,
		},
		{
			name: "missing_label_via_alias_and_const",
			src: `package center
const missingConst = "unregistered"
func bad(s *Server, err error) {
	tl := &s.tasks
	tl.note(missingConst, err)
	(*taskLog).note(&s.tasks, "unregistered-2", err)
	fn := s.tasks.note
	fn("unregistered-3", err)
}`,
			wantMissing: 3,
			wantNonLit:  0,
		},
		{
			name: "non_literal_direct_and_wrappers",
			src: `package center
func bad(s *Server, k string, err error) {
	s.tasks.note("prefix-"+k, err)
	tl := &s.tasks
	tl.note(k, err)
	fn := s.tasks.note
	fn(k, err)
	(*taskLog).note(&s.tasks, k, err)
	steps := maintenanceSteps{report: &s.tasks}
	steps.note(k, err)
	s.dshLogNote().note(k, err)
	note := func(name string, err error) { s.tasks.note(name, err) }
	note(k, err)
}`,
			wantMissing: 0,
			wantNonLit:  7,
		},
		{
			name: "other_struct_log_field_not_exempted",
			src: `package center
func bad(o *otherHost, err error) {
	o.log.note("unregistered-other-log", err)
}`,
			wantMissing: 1,
			wantNonLit:  0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fset := token.NewFileSet()
			fStub, err := parser.ParseFile(fset, "stub.go", stub, 0)
			if err != nil {
				t.Fatal(err)
			}
			fSrc, err := parser.ParseFile(fset, "sample.go", tc.src, 0)
			if err != nil {
				t.Fatal(err)
			}
			missing, nonLit, err := inspectTaskLogNoteCallsWithImporter(fset, "center", []*ast.File{fStub, fSrc}, []string{"stub.go", "sample.go"}, labels, nil, importer.Default())
			if err != nil {
				t.Fatalf("unexpected type-check error: %v", err)
			}
			if len(missing) != tc.wantMissing || len(nonLit) != tc.wantNonLit {
				t.Fatalf("missing=%v (want %d), nonLit=%v (want %d)", missing, tc.wantMissing, nonLit, tc.wantNonLit)
			}
		})
	}

	t.Run("subpackage_walk_detects_missing_label", func(t *testing.T) {
		dir := t.TempDir()
		files := map[string]string{
			"sub/stub.go": `package sub
type taskLog struct{}
func (t *taskLog) note(task string, err error) {}
type Server struct{ tasks taskLog }
`,
			"sub/bad.go": `package sub
func bad(s *Server, err error) { s.tasks.note("sub-missing", err) }
`,
			"ent/ignored.go": `package ent
type taskLog struct{}
func (t *taskLog) note(task string, err error) {}
func ignored(tl *taskLog, err error) { tl.note("ent-ignored", err) }
`,
		}
		for rel, body := range files {
			full := filepath.Join(dir, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
		missing, nonLit, err := scanTaskLabelsInDir(dir, labels, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(nonLit) != 0 || len(missing) != 1 || !strings.Contains(missing[0], "sub-missing") {
			t.Fatalf("subpackage scan got missing=%v nonLit=%v, want [sub-missing]", missing, nonLit)
		}
	})
}
