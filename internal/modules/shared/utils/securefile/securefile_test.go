package securefile

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestCreateTemp(t *testing.T) {
	file, err := CreateTemp(CreateTempArgs{Dir: t.TempDir(), Pattern: "securefile-*"})
	if err != nil {
		t.Fatalf("CreateTemp() error = %v", err)
	}
	defer func() {
		_ = os.Remove(file.Name())
		_ = file.Close()
	}()

	info, err := file.Stat()
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("permissions = %04o, want 0600", info.Mode().Perm())
	}
}

func TestWriteAtomic(t *testing.T) {
	t.Run("publishes a private file", func(t *testing.T) {
		directory := t.TempDir()
		destination := filepath.Join(directory, "dump.sql")

		err := WriteAtomic(WriteAtomicArgs{
			Destination: destination,
			Write: func(writer io.Writer) error {
				_, err := io.WriteString(writer, "plaintext")
				return err
			},
		})
		if err != nil {
			t.Fatalf("WriteAtomic() error = %v", err)
		}

		content, err := os.ReadFile(destination)
		if err != nil {
			t.Fatalf("ReadFile() error = %v", err)
		}
		if string(content) != "plaintext" {
			t.Fatalf("content = %q, want plaintext", content)
		}
		info, err := os.Stat(destination)
		if err != nil {
			t.Fatalf("Stat() error = %v", err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("permissions = %04o, want 0600", info.Mode().Perm())
		}
		assertNoTemporaryFiles(t, directory)
	})

	t.Run("fails when the destination exists", func(t *testing.T) {
		directory := t.TempDir()
		destination := filepath.Join(directory, "dump.sql")
		if err := os.WriteFile(destination, []byte("original"), 0o600); err != nil {
			t.Fatalf("writing destination: %v", err)
		}

		err := WriteAtomic(WriteAtomicArgs{
			Destination: destination,
			Write: func(writer io.Writer) error {
				_, err := io.WriteString(writer, "replacement")
				return err
			},
		})
		if err == nil {
			t.Fatal("WriteAtomic() error = nil, want an error")
		}

		content, readErr := os.ReadFile(destination)
		if readErr != nil {
			t.Fatalf("ReadFile() error = %v", readErr)
		}
		if string(content) != "original" {
			t.Fatalf("content = %q, want original", content)
		}
		assertNoTemporaryFiles(t, directory)
	})

	t.Run("force replaces the destination", func(t *testing.T) {
		directory := t.TempDir()
		destination := filepath.Join(directory, "dump.sql")
		if err := os.WriteFile(destination, []byte("original"), 0o644); err != nil {
			t.Fatalf("writing destination: %v", err)
		}

		err := WriteAtomic(WriteAtomicArgs{
			Destination: destination,
			Force:       true,
			Write: func(writer io.Writer) error {
				_, err := io.WriteString(writer, "replacement")
				return err
			},
		})
		if err != nil {
			t.Fatalf("WriteAtomic() error = %v", err)
		}

		content, err := os.ReadFile(destination)
		if err != nil {
			t.Fatalf("ReadFile() error = %v", err)
		}
		if string(content) != "replacement" {
			t.Fatalf("content = %q, want replacement", content)
		}
		info, err := os.Stat(destination)
		if err != nil {
			t.Fatalf("Stat() error = %v", err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("permissions = %04o, want 0600", info.Mode().Perm())
		}
		assertNoTemporaryFiles(t, directory)
	})

	t.Run("failed write publishes nothing", func(t *testing.T) {
		directory := t.TempDir()
		destination := filepath.Join(directory, "dump.sql")
		writeErr := errors.New("disk full")

		err := WriteAtomic(WriteAtomicArgs{
			Destination: destination,
			Write: func(writer io.Writer) error {
				if _, err := io.WriteString(writer, "partial"); err != nil {
					return err
				}
				return writeErr
			},
		})
		if !errors.Is(err, writeErr) {
			t.Fatalf("WriteAtomic() error = %v, want %v", err, writeErr)
		}
		if _, statErr := os.Stat(destination); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("Stat() error = %v, want not exist", statErr)
		}
		assertNoTemporaryFiles(t, directory)
	})

	t.Run("failed write preserves an existing destination", func(t *testing.T) {
		directory := t.TempDir()
		destination := filepath.Join(directory, "dump.sql")
		if err := os.WriteFile(destination, []byte("original"), 0o600); err != nil {
			t.Fatalf("writing destination: %v", err)
		}
		writeErr := errors.New("disk full")

		err := WriteAtomic(WriteAtomicArgs{
			Destination: destination,
			Force:       true,
			Write: func(writer io.Writer) error {
				if _, err := io.WriteString(writer, "partial"); err != nil {
					return err
				}
				return writeErr
			},
		})
		if !errors.Is(err, writeErr) {
			t.Fatalf("WriteAtomic() error = %v, want %v", err, writeErr)
		}

		content, readErr := os.ReadFile(destination)
		if readErr != nil {
			t.Fatalf("ReadFile() error = %v", readErr)
		}
		if string(content) != "original" {
			t.Fatalf("content = %q, want original", content)
		}
		assertNoTemporaryFiles(t, directory)
	})

	t.Run("requires a destination and writer", func(t *testing.T) {
		if err := WriteAtomic(WriteAtomicArgs{Write: func(io.Writer) error { return nil }}); err == nil {
			t.Fatal("WriteAtomic() error = nil, want an error")
		}
		if err := WriteAtomic(WriteAtomicArgs{Destination: filepath.Join(t.TempDir(), "dump.sql")}); err == nil {
			t.Fatal("WriteAtomic() error = nil, want an error")
		}
	})

	t.Run("concurrent publications never replace the winner", func(t *testing.T) {
		directory := t.TempDir()
		destination := filepath.Join(directory, "dump.sql")
		start := make(chan struct{})
		results := make(chan error, 8)

		var wait sync.WaitGroup
		for index := 0; index < 8; index++ {
			wait.Add(1)
			go func(value int) {
				defer wait.Done()
				<-start
				results <- WriteAtomic(WriteAtomicArgs{
					Destination: destination,
					Write: func(writer io.Writer) error {
						_, err := io.WriteString(writer, string(rune('a'+value)))
						return err
					},
				})
			}(index)
		}
		close(start)
		wait.Wait()
		close(results)

		successes := 0
		for err := range results {
			if err == nil {
				successes++
			}
		}
		if successes != 1 {
			t.Fatalf("successful publications = %d, want exactly 1", successes)
		}

		content, err := os.ReadFile(destination)
		if err != nil {
			t.Fatalf("ReadFile() error = %v", err)
		}
		if len(content) != 1 || content[0] < 'a' || content[0] > 'h' {
			t.Fatalf("destination content = %q, want one writer's value", content)
		}
		assertNoTemporaryFiles(t, directory)
	})
}

// assertNoTemporaryFiles checks that WriteAtomic removed its staging files.
func assertNoTemporaryFiles(t *testing.T, directory string) {
	t.Helper()

	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatalf("ReadDir() error = %v", err)
	}
	for _, entry := range entries {
		if entry.Name() != "dump.sql" {
			t.Fatalf("unexpected leftover file %q", entry.Name())
		}
	}
}
