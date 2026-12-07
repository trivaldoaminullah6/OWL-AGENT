package backend_test

import (
	"strings"
	"testing"

	"owl-agent/internal/backend"
)

func TestFormatUnifiedDiffContextAndNewDelete(t *testing.T) {
	hunk := backend.FormatUnifiedDiff("a\nb\nc\nd\ne\nf\n", "a\nb\nX\nd\ne\nf\n")
	if !strings.Contains(hunk, "@@ edit @@") || !strings.Contains(hunk, "-c") || !strings.Contains(hunk, "+X") || !strings.Contains(hunk, " b") || !strings.Contains(hunk, " d") {
		t.Fatalf("unexpected edit hunk:\n%s", hunk)
	}
	if strings.Contains(hunk, " f") {
		t.Fatalf("expected lines beyond 2-line context to be omitted:\n%s", hunk)
	}

	newHunk := backend.FormatUnifiedDiff("", "line1\nline2\n")
	if !strings.Contains(newHunk, "@@ new file @@") || !strings.Contains(newHunk, "+line1") || !strings.Contains(newHunk, "+line2") {
		t.Fatalf("unexpected new file hunk:\n%s", newHunk)
	}

	delHunk := backend.FormatUnifiedDiff("gone1\ngone2", "")
	if !strings.Contains(delHunk, "@@ deleted @@") || !strings.Contains(delHunk, "-gone1") || !strings.Contains(delHunk, "-gone2") {
		t.Fatalf("unexpected deleted hunk:\n%s", delHunk)
	}
}

func TestExtractDiffsFromToolCallAgyAndClaude(t *testing.T) {
	cases := []struct {
		name     string
		tool     string
		args     string
		output   string
		wantPath string
		wantHas  []string
	}{
		{
			name:     "agy edit_file single",
			tool:     "edit_file",
			args:     `{"Path":"foo.go","Target":"old()","Replacement":"new()"}`,
			wantPath: "foo.go",
			wantHas:  []string{"-old()", "+new()"},
		},
		{
			name:     "agy edit_file Edits array",
			tool:     "edit_file",
			args:     `{"Path":"bar.go","Edits":[{"Target":"a := 1","Replacement":"a := 2"},{"Target":"b := 1","Replacement":"b := 3"}]}`,
			wantPath: "bar.go",
			wantHas:  []string{"-a := 1", "+a := 2", "-b := 1", "+b := 3"},
		},
		{
			name:     "agy replace_file_content",
			tool:     "replace_file_content",
			args:     `{"TargetFile":"baz.go","TargetContent":"x = 1","ReplacementContent":"x = 9"}`,
			wantPath: "baz.go",
			wantHas:  []string{"-x = 1", "+x = 9"},
		},
		{
			name:     "agy multi_replace_file_content",
			tool:     "multi_replace_file_content",
			args:     `{"TargetFile":"m.go","ReplacementChunks":[{"TargetContent":"p","ReplacementContent":"q"}]}`,
			wantPath: "m.go",
			wantHas:  []string{"-p", "+q"},
		},
		{
			name:     "agy write_file",
			tool:     "write_file",
			args:     `{"Path":"new.go","Content":"package main\nfunc main() {}"}`,
			wantPath: "new.go",
			wantHas:  []string{"@@ new file @@", "+package main"},
		},
		{
			name:     "claude Edit",
			tool:     "Edit",
			args:     `{"file_path":"app.go","old_string":"a()","new_string":"b()"}`,
			wantPath: "app.go",
			wantHas:  []string{"-a()", "+b()"},
		},
		{
			name:     "claude MultiEdit",
			tool:     "MultiEdit",
			args:     `{"file_path":"app.go","edits":[{"old_string":"one","new_string":"two"}]}`,
			wantPath: "app.go",
			wantHas:  []string{"-one", "+two"},
		},
		{
			name:     "claude Write",
			tool:     "Write",
			args:     `{"file_path":"hello.txt","content":"hello\nworld"}`,
			wantPath: "hello.txt",
			wantHas:  []string{"+hello", "+world"},
		},
		{
			name:     "fallback unified diff output",
			tool:     "apply_patch",
			args:     `{"path":"patch.go"}`,
			output:   "@@ -1,1 +1,1 @@\n-oldPatch\n+newPatch",
			wantPath: "patch.go",
			wantHas:  []string{"-oldPatch", "+newPatch"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			diffs := backend.ExtractDiffsFromToolCall(tc.tool, tc.args, tc.output)
			if len(diffs) == 0 {
				t.Fatalf("expected diffs, got none")
			}
			var joined strings.Builder
			for _, d := range diffs {
				if d.Path != tc.wantPath {
					t.Fatalf("Path = %q, want %q", d.Path, tc.wantPath)
				}
				joined.WriteString(d.Hunk + "\n")
			}
			all := joined.String()
			for _, sub := range tc.wantHas {
				if !strings.Contains(all, sub) {
					t.Fatalf("expected %q in hunks:\n%s", sub, all)
				}
			}
		})
	}
}
