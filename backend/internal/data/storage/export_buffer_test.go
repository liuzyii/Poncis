package storage

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestExportBufferKeepsZIPBytesWithoutNamedScratchFiles(t *testing.T) {
	directory := t.TempDir()
	t.Setenv("TMPDIR", directory)
	buffer, err := NewExportBuffer()
	if err != nil {
		t.Fatal(err)
	}
	defer buffer.Close()
	assertEmpty := func() {
		t.Helper()
		entries, err := os.ReadDir(directory)
		if err != nil || len(entries) != 0 {
			t.Fatal("artifact scratch file remains visible", entries, err)
		}
	}
	assertEmpty()
	archive := zip.NewWriter(buffer)
	entry, err := archive.Create("images/原稿.png")
	if err != nil {
		t.Fatal(err)
	}
	content := bytes.Repeat([]byte{0, 1, 2, 3, 254, 255}, 4096)
	if _, err := entry.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	size, err := buffer.Seek(0, io.SeekEnd)
	if err != nil || size == 0 {
		t.Fatal(size, err)
	}
	if _, err := buffer.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(buffer)
	if err != nil || int64(len(raw)) != size {
		t.Fatal(len(raw), size, err)
	}
	parsed, err := zip.NewReader(bytes.NewReader(raw), size)
	if err != nil || len(parsed.File) != 1 || parsed.File[0].Name != "images/原稿.png" {
		t.Fatal(parsed, err)
	}
	body, err := parsed.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	actual, err := io.ReadAll(body)
	closeErr := body.Close()
	if err != nil || closeErr != nil || !bytes.Equal(actual, content) {
		t.Fatal("buffer changed ZIP entry bytes", err, closeErr)
	}
	assertEmpty()
	if err := buffer.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := buffer.Read(make([]byte, 1)); !errors.Is(err, os.ErrClosed) {
		t.Fatal("closed artifact still owns an open file", err)
	}
	assertEmpty()
}

func TestExportBufferSupportsLargeArtifactsWithoutAnInMemoryCopy(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	buffer, err := NewExportBuffer()
	if err != nil {
		t.Fatal(err)
	}
	defer buffer.Close()
	// A sparse file checks the large-artifact seek contract without allocating
	// hundreds of megabytes in the test runner or writing unrelated filler bytes.
	const offset int64 = 1024*1024*1024 + 31
	if position, err := buffer.Seek(offset, io.SeekStart); err != nil || position != offset {
		t.Fatal(position, err)
	}
	want := []byte("artifact-tail")
	if _, err := buffer.Write(want); err != nil {
		t.Fatal(err)
	}
	if size, err := buffer.Seek(0, io.SeekEnd); err != nil || size != offset+int64(len(want)) {
		t.Fatal(size, err)
	}
	if _, err := buffer.Seek(offset, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(want))
	if _, err := io.ReadFull(buffer, got); err != nil || !bytes.Equal(got, want) {
		t.Fatal(got, err)
	}
}

func TestExportBufferCreationFailureDoesNotReturnAResource(t *testing.T) {
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	buffer, err := NewExportBuffer()
	if err == nil || buffer != nil {
		t.Fatal("unavailable scratch space returned a buffer", buffer, err)
	}
}
