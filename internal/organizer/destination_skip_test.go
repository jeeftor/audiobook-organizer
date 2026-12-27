package organizer

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func writeTestMetadataJSON(t *testing.T, path string) {
	t.Helper()
	content := `{"title": "Test Book", "authors": ["Test Author"]}`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("os.WriteFile() error = %v", err)
	}
}

func newSkipTestOrganizer(t *testing.T, baseDir, outputDir string, skipEnabled bool) *Organizer {
	t.Helper()
	org, err := NewOrganizer(&OrganizerConfig{
		BaseDir:                 baseDir,
		OutputDir:               outputDir,
		SkipDestinationHasFiles: skipEnabled,
		FieldMapping:            DefaultFieldMapping(),
	})
	if err != nil {
		t.Fatalf("NewOrganizer() error = %v", err)
	}
	return org
}

// TestDestinationContainsFiles verifies that only files (not subdirectories)
// make a destination folder ineligible, and that a missing folder is not
// considered occupied.
func TestDestinationContainsFiles(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "destination-contains-files")
	if err != nil {
		t.Fatalf("os.MkdirTemp() error = %v", err)
	}
	defer os.RemoveAll(tempDir)

	withFile := filepath.Join(tempDir, "with_file")
	if err := os.MkdirAll(withFile, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(withFile, "existing.m4b"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	onlySubdirs := filepath.Join(tempDir, "only_subdirs")
	if err := os.MkdirAll(filepath.Join(onlySubdirs, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}

	emptyDir := filepath.Join(tempDir, "empty")
	if err := os.MkdirAll(emptyDir, 0o755); err != nil {
		t.Fatal(err)
	}

	missingDir := filepath.Join(tempDir, "does_not_exist")

	tests := []struct {
		name    string
		path    string
		want    bool
		wantErr bool
	}{
		{"directory containing a file", withFile, true, false},
		{"directory containing only subdirectories", onlySubdirs, false, false},
		{"empty directory", emptyDir, false, false},
		{"missing directory", missingDir, false, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := destinationContainsFiles(tt.path)
			if (err != nil) != tt.wantErr {
				t.Errorf("destinationContainsFiles(%q) error = %v, wantErr %v", tt.path, err, tt.wantErr)
				return
			}
			if got != tt.want {
				t.Errorf("destinationContainsFiles(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

// TestOrganizeAudiobookSkipsOccupiedDestination verifies that organizing a
// book directory is skipped when the target folder already contains files,
// and proceeds when the target folder only contains subfolders.
func TestOrganizeAudiobookSkipsOccupiedDestination(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "organize-skip-directory")
	if err != nil {
		t.Fatalf("os.MkdirTemp() error = %v", err)
	}
	defer os.RemoveAll(tempDir)

	makeSource := func(t *testing.T, name, title string) string {
		t.Helper()
		sourceDir := filepath.Join(tempDir, name)
		if err := os.MkdirAll(sourceDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sourceDir, MetadataFileName), []byte(fmt.Sprintf(`{"title": %q, "authors": ["Test Author"]}`, title)), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sourceDir, "book.m4b"), []byte("fake audio"), 0o644); err != nil {
			t.Fatal(err)
		}
		return sourceDir
	}

	outputDir := filepath.Join(tempDir, "output")

	// Target directory already contains a file: the move must be skipped.
	occupiedTarget := filepath.Join(outputDir, "Test Author", "Test Book")
	if err := os.MkdirAll(occupiedTarget, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(occupiedTarget, "existing.m4b"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	sourceDir := makeSource(t, "source", "Test Book")
	org := newSkipTestOrganizer(t, tempDir, outputDir, true)
	if err := org.OrganizeAudiobook(sourceDir, NewJSONMetadataProvider(filepath.Join(sourceDir, MetadataFileName))); err != nil {
		t.Fatalf("OrganizeAudiobook() error = %v", err)
	}

	if _, err := os.Stat(filepath.Join(sourceDir, "book.m4b")); err != nil {
		t.Errorf("book.m4b was moved although the destination was occupied: %v", err)
	}
	entries, err := os.ReadDir(occupiedTarget)
	if err != nil || len(entries) != 1 || entries[0].Name() != "existing.m4b" {
		t.Errorf("occupied destination was modified, entries = %v", entries)
	}

	// Target directory containing only subdirectories is still eligible.
	freeTarget := filepath.Join(outputDir, "Test Author", "Other Book")
	if err := os.MkdirAll(filepath.Join(freeTarget, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}

	sourceDir2 := makeSource(t, "source2", "Other Book")
	org2 := newSkipTestOrganizer(t, tempDir, outputDir, true)
	if err := org2.OrganizeAudiobook(sourceDir2, NewJSONMetadataProvider(filepath.Join(sourceDir2, MetadataFileName))); err != nil {
		t.Fatalf("OrganizeAudiobook() error = %v", err)
	}

	if _, err := os.Stat(filepath.Join(freeTarget, "book.m4b")); err != nil {
		t.Errorf("book.m4b was not moved into the subdirectory-only destination: %v", err)
	}
	if _, err := os.Stat(filepath.Join(sourceDir2, "book.m4b")); err == nil {
		t.Error("book.m4b was not moved out of the source directory")
	}
}

// TestOrganizeProceedsIntoSubdirectoryOnlyDestination verifies the opposite
// of the skip rule: a destination containing only subfolders (no direct
// files) is still eligible, so the move proceeds into it instead of being skipped.
func TestOrganizeProceedsIntoSubdirectoryOnlyDestination(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "organize-proceed-subdirs")
	if err != nil {
		t.Fatalf("os.MkdirTemp() error = %v", err)
	}
	defer os.RemoveAll(tempDir)

	outputDir := filepath.Join(tempDir, "output")

	// Destination with only subdirectories (no direct files): eligible.
	freeTarget := filepath.Join(outputDir, "Test Author", "Subs Only")
	if err := os.MkdirAll(filepath.Join(freeTarget, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}

	sourceDir := filepath.Join(tempDir, "source")
	if err := os.MkdirAll(sourceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, MetadataFileName), []byte(`{"title": "Subs Only", "authors": ["Test Author"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, "book.m4b"), []byte("fake audio"), 0o644); err != nil {
		t.Fatal(err)
	}

	org := newSkipTestOrganizer(t, tempDir, outputDir, true)
	if err := org.OrganizeAudiobook(sourceDir, NewJSONMetadataProvider(filepath.Join(sourceDir, MetadataFileName))); err != nil {
		t.Fatalf("OrganizeAudiobook() error = %v", err)
	}

	// The book must have moved into the subdirectory-only destination.
	if _, err := os.Stat(filepath.Join(freeTarget, "book.m4b")); err != nil {
		t.Errorf("book.m4b was not moved into the subdirectory-only destination: %v", err)
	}
	if _, err := os.Stat(filepath.Join(sourceDir, "book.m4b")); err == nil {
		t.Error("book.m4b was not moved out of the source directory")
	}
}

// TestOrganizeSingleFileSkipsOccupiedDirectory verifies single-file moves are
// skipped into an occupied destination directory and proceed without the flag.
func TestOrganizeSingleFileSkipsOccupiedDirectory(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "organize-skip-file")
	if err != nil {
		t.Fatalf("os.MkdirTemp() error = %v", err)
	}
	defer os.RemoveAll(tempDir)

	outputDir := filepath.Join(tempDir, "output")

	occupiedDir := filepath.Join(outputDir, "Test Author", "Test Book")
	if err := os.MkdirAll(occupiedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(occupiedDir, "other.m4b"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	sourceFile := filepath.Join(tempDir, "book.m4b")
	if err := os.WriteFile(sourceFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	metadata := Metadata{Title: "Test Book", Authors: []string{"Test Author"}}
	org := newSkipTestOrganizer(t, tempDir, outputDir, true)
	if err := org.OrganizePathWithMetadata(sourceFile, metadata); err != nil {
		t.Fatalf("OrganizePathWithMetadata() error = %v", err)
	}

	if _, err := os.Stat(sourceFile); err != nil {
		t.Errorf("book.m4b was moved although the destination directory was occupied: %v", err)
	}

	// Without the flag, the same move proceeds into the occupied directory.
	sourceFile2 := filepath.Join(tempDir, "book2.m4b")
	if err := os.WriteFile(sourceFile2, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	org2 := newSkipTestOrganizer(t, tempDir, outputDir, false)
	if err := org2.OrganizePathWithMetadata(sourceFile2, metadata); err != nil {
		t.Fatalf("OrganizePathWithMetadata() error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(occupiedDir, "book2.m4b")); err != nil {
		t.Errorf("book2.m4b was not moved without --skip-if-destination-has-files: %v", err)
	}
	if _, err := os.Stat(sourceFile2); err == nil {
		t.Error("book2.m4b was not moved out of the source location")
	}
}
