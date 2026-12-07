package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestActiveAtToken(t *testing.T) {
	tests := []struct {
		in        string
		wantOK    bool
		wantStart int
		wantQuery string
	}{
		{"@", true, 0, ""},
		{"@main", true, 0, "main"},
		{"cek @internal/tui", true, 4, "internal/tui"},
		{"lihat (@go.mod", true, 7, "go.mod"},
		{"user@example.com", false, 0, ""},
		{"@go.mod sudah selesai", false, 0, ""},
	}
	for _, tc := range tests {
		s, q, ok := ActiveAtToken(tc.in)
		if ok != tc.wantOK || (ok && (s != tc.wantStart || q != tc.wantQuery)) {
			t.Fatalf("ActiveAtToken(%q) = (%d, %q, %v), want (%d, %q, %v)",
				tc.in, s, q, ok, tc.wantStart, tc.wantQuery, tc.wantOK)
		}
	}
}

func TestFileIndexAndExtractPromptBlocks(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "hello.go"), []byte("package src\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Minimal valid PNG bytes
	if err := os.WriteFile(filepath.Join(dir, "shot.png"), []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, 0o644); err != nil {
		t.Fatal(err)
	}

	idx := NewFileIndex(dir)
	for _, e := range idx.Entries {
		if strings.Contains(e.RelPath, ".git") {
			t.Fatalf(".git should be skipped, got %q", e.RelPath)
		}
	}
	matches := idx.Suggest("hello", 5)
	if len(matches) == 0 || matches[0].RelPath != "src/hello.go" {
		t.Fatalf("Suggest('hello') = %+v", matches)
	}

	attached := []AttachedImage{{
		Label:      "clipboard.png",
		MimeType:   "image/png",
		Base64Data: "AQID",
		SizeBytes:  3,
	}}
	input, labels, err := ExtractPromptInput(dir, "jelaskan @src/hello.go dan @shot.png serta @src/ dan email@test.com", attached)
	if err != nil {
		t.Fatalf("ExtractPromptInput: %v", err)
	}
	if input.Text == "" {
		t.Fatalf("expected non-empty input.Text")
	}
	// Expected attachments: 2 files (hello.go, src/) + 2 images (shot.png, clipboard.png)
	if len(input.Files) != 2 || len(input.Images) != 2 {
		t.Fatalf("expected 2 files and 2 images, got %d files %d images: %+v", len(input.Files), len(input.Images), input)
	}
	if !strings.Contains(input.Files[0].Text, "package src") {
		t.Fatalf("unexpected embedded file block: %+v", input.Files[0])
	}
	if input.Images[0].MimeType != "image/png" {
		t.Fatalf("unexpected image file block: %+v", input.Images[0])
	}
	if !strings.Contains(input.Files[1].Text, "hello.go") {
		t.Fatalf("unexpected dir listing block: %+v", input.Files[1])
	}
	if input.Images[1].Base64Data != "AQID" {
		t.Fatalf("unexpected clipboard image block: %+v", input.Images[1])
	}
	if len(labels) != 4 {
		t.Fatalf("expected 4 labels, got %+v", labels)
	}
}
