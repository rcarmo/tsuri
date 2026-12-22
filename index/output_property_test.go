package index

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestOutputInitialFaults(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	output, files := fixtureOutput(t, 1)
	points := []string{}
	seen := map[string]bool{}
	if err := output.write(context.Background(), t.TempDir(), func(point string) error {
		if !seen[point] {
			points = append(points, point)
			seen[point] = true
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !seen["directory-created"] || !seen["directory-ready"] {
		t.Fatal("initial directory boundaries not observed")
	}
	boom := errors.New("initial output fault")
	for _, point := range points {
		t.Run(point, func(t *testing.T) {
			directory := filepath.Join(t.TempDir(), "new")
			fired := false
			err := output.write(context.Background(), directory, func(name string) error {
				if name == point && !fired {
					fired = true
					return boom
				}
				return nil
			})
			if !fired || !errors.Is(err, boom) {
				t.Fatal("initial fault was not returned", err)
			}
			head, err := os.ReadFile(filepath.Join(directory, "head.json"))
			if err == nil {
				if !bytes.Equal(head, files["head.json"]) {
					t.Fatal("partial initial head")
				}
				assertOutputFiles(t, directory, files)
			} else if !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			assertNoOutputTemps(t, directory)
			if err := output.Write(context.Background(), directory); err != nil {
				t.Fatal("initial retry failed", err)
			}
			assertOutputFiles(t, directory, files)
		})
	}
}

func TestOutputConcurrentDestinations(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	output, files := fixtureOutput(t, 1)
	directories := make([]string, 8)
	for i := range directories {
		directories[i] = t.TempDir()
	}
	var wg sync.WaitGroup
	for _, directory := range directories {
		wg.Go(func() {
			for range 2 {
				if err := output.Write(context.Background(), directory); err != nil {
					t.Error(err)
					return
				}
			}
			for name, expected := range files {
				raw, err := os.ReadFile(filepath.Join(directory, filepath.FromSlash(name)))
				if err != nil || !bytes.Equal(raw, expected) {
					t.Errorf("concurrent output %s differs: %v", name, err)
					return
				}
			}
		})
	}
	wg.Wait()
}

func TestOutputPreservesForeignFiles(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	output, files := fixtureOutput(t, 1)
	directory := t.TempDir()
	foreign := filepath.Join(directory, ".tsuri-output-foreign.tmp")
	if err := os.WriteFile(foreign, []byte("not owned by this call"), 0644); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("stop before head")
	if err := output.write(context.Background(), directory, func(name string) error {
		if name == "manifest-ready" {
			return boom
		}
		return nil
	}); !errors.Is(err, boom) {
		t.Fatal("fault not returned", err)
	}
	raw, err := os.ReadFile(foreign)
	if err != nil || string(raw) != "not owned by this call" {
		t.Fatal("foreign temporary file changed", err)
	}
	if err := output.Write(context.Background(), directory); err != nil {
		t.Fatal(err)
	}
	assertOutputFiles(t, directory, files)
	raw, err = os.ReadFile(foreign)
	if err != nil || string(raw) != "not owned by this call" {
		t.Fatal("foreign temporary file changed on retry", err)
	}
}
