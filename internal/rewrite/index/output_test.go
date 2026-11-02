package index

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

func outputFixture(t testing.TB, revision uint64) (GenerationResult, *format.FileRef, []AssetFile) {
	t.Helper()
	options, docs := generationFixture(t)
	options.Revision = revision
	assets := []AssetFile{{Path: "client/0123456789abcdef/tsuri.js", Bytes: []byte("export const fixture = true;\n")}}
	hash := sha256.Sum256(assets[0].Bytes)
	entry := &format.FileRef{Path: assets[0].Path, Digest: format.Digest(fmt.Sprintf("%x", hash)), Size: uint32(len(assets[0].Bytes))}
	options.Assets = []format.Asset{{Path: entry.Path, Digest: entry.Digest, Size: entry.Size}}
	body, err := analysis.ExtractText(fmt.Sprintf("revision%d changed", revision), "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	body.Fields = docs[0].Extraction.Fields
	docs[0].Extraction = body
	generation, err := BuildGeneration(context.Background(), options, docs)
	if err != nil {
		t.Fatal(err)
	}
	return generation, entry, assets
}

func fixtureOutput(t testing.TB, revision uint64) (*Output, map[string][]byte) {
	t.Helper()
	generation, client, assets := outputFixture(t, revision)
	output, err := NewOutput(context.Background(), generation, client, assets)
	if err != nil {
		t.Fatal(err)
	}
	descriptor := generation.ManifestObject.Descriptor
	head, err := format.EncodeHead(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: descriptor.Path(), Digest: descriptor.Digest, Size: descriptor.StoredSize}, Client: client})
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"head.json": head}
	for _, object := range generation.Objects {
		files[object.Descriptor.Path()] = bytes.Clone(object.Stored)
	}
	for _, asset := range assets {
		files[asset.Path] = bytes.Clone(asset.Bytes)
	}
	return output, files
}

func assertOutputFiles(t testing.TB, directory string, files map[string][]byte) {
	t.Helper()
	for name, want := range files {
		raw, err := os.ReadFile(filepath.Join(directory, filepath.FromSlash(name)))
		if err != nil || !bytes.Equal(raw, want) {
			t.Fatalf("output file %s differs: %v", name, err)
		}
	}
}
func assertNoOutputTemps(t testing.TB, directory string) {
	t.Helper()
	if err := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(entry.Name(), ".tsuri-output-") {
			t.Errorf("owned temporary file survived: %s", path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestOutputWriteAndNoOp(t *testing.T) {
	output, files := fixtureOutput(t, 1)
	directory := filepath.Join(t.TempDir(), "nested", "public")
	if err := output.Write(context.Background(), directory); err != nil {
		t.Fatal(err)
	}
	assertOutputFiles(t, directory, files)
	before := map[string]os.FileInfo{}
	stamp := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	for name := range files {
		path := filepath.Join(directory, filepath.FromSlash(name))
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		before[name] = info
	}
	if err := output.Write(context.Background(), directory); err != nil {
		t.Fatal(err)
	}
	assertOutputFiles(t, directory, files)
	for name, old := range before {
		info, err := os.Stat(filepath.Join(directory, filepath.FromSlash(name)))
		if err != nil || !os.SameFile(info, old) || !info.ModTime().Equal(old.ModTime()) {
			t.Fatalf("no-op rewrote %s: %v", name, err)
		}
	}
	assertNoOutputTemps(t, directory)
}

func TestOutputEmptyAndLibrary(t *testing.T) {
	for _, empty := range []bool{false, true} {
		generation, _, _ := outputFixture(t, 1)
		if empty {
			var err error
			generation, err = BuildGeneration(context.Background(), GenerationOptions{Lineage: "empty", Revision: 1}, nil)
			if err != nil {
				t.Fatal(err)
			}
		} else {
			options, docs := generationFixture(t)
			options.Assets = nil
			var err error
			generation, err = BuildGeneration(context.Background(), options, docs)
			if err != nil {
				t.Fatal(err)
			}
		}
		output, err := NewOutput(context.Background(), generation, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		directory := t.TempDir()
		if err := output.Write(context.Background(), directory); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(directory, "head.json"))
		if err != nil {
			t.Fatal(err)
		}
		head, err := format.DecodeHead(raw)
		if err != nil || head.Client != nil {
			t.Fatal("library output has client", err)
		}
		for _, object := range generation.Objects {
			raw, err := os.ReadFile(filepath.Join(directory, object.Descriptor.Path()))
			if err != nil || !bytes.Equal(raw, object.Stored) {
				t.Fatal("missing library object", err)
			}
		}
	}
}

func TestOutputRejectsCorruptAndUnsafeFiles(t *testing.T) {
	for _, kind := range []string{"same-size", "larger", "object-symlink", "directory-symlink", "head-symlink", "root-symlink", "directory-file"} {
		t.Run(kind, func(t *testing.T) {
			output, files := fixtureOutput(t, 1)
			directory := filepath.Join(t.TempDir(), "public")
			if err := output.Write(context.Background(), directory); err != nil {
				t.Fatal(err)
			}
			outside := t.TempDir()
			sentinel := filepath.Join(outside, "sentinel")
			if err := os.WriteFile(sentinel, []byte("untouched"), 0644); err != nil {
				t.Fatal(err)
			}
			var object string
			for name := range files {
				if strings.HasPrefix(name, "objects/") {
					object = name
					break
				}
			}
			if object == "" {
				t.Fatal("fixture lacks objects")
			}
			target := filepath.Join(directory, object)
			switch kind {
			case "same-size", "larger":
				raw := bytes.Clone(files[object])
				raw[0] ^= 1
				if kind == "larger" {
					raw = append(raw, 0)
				}
				if err := os.WriteFile(target, raw, 0644); err != nil {
					t.Fatal(err)
				}
			case "object-symlink":
				if err := os.Remove(target); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(sentinel, target); err != nil {
					t.Fatal(err)
				}
			case "directory-symlink", "directory-file":
				if err := os.RemoveAll(filepath.Join(directory, "objects")); err != nil {
					t.Fatal(err)
				}
				var err error
				if kind == "directory-file" {
					err = os.WriteFile(filepath.Join(directory, "objects"), []byte("not a directory"), 0644)
				} else {
					err = os.Symlink(outside, filepath.Join(directory, "objects"))
				}
				if err != nil {
					t.Fatal(err)
				}
			case "head-symlink":
				if err := os.Remove(filepath.Join(directory, "head.json")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(sentinel, filepath.Join(directory, "head.json")); err != nil {
					t.Fatal(err)
				}
			case "root-symlink":
				alias := filepath.Join(t.TempDir(), "alias")
				if err := os.Symlink(directory, alias); err != nil {
					t.Fatal(err)
				}
				directory = alias
			}
			before, err := os.Lstat(filepath.Join(directory, "head.json"))
			if err != nil {
				t.Fatal(err)
			}
			if err := output.Write(context.Background(), directory); err == nil {
				t.Fatal("unsafe or corrupt output was accepted")
			}
			after, err := os.Lstat(filepath.Join(directory, "head.json"))
			if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
				t.Fatal("failure changed old head", err)
			}
			raw, err := os.ReadFile(sentinel)
			if err != nil || string(raw) != "untouched" {
				t.Fatal("symlink target changed", err)
			}
			if kind == "same-size" || kind == "larger" {
				raw, err := os.ReadFile(target)
				if err != nil || bytes.Equal(raw, files[object]) {
					t.Fatal("corrupt immutable file was silently replaced", err)
				}
			}
			assertNoOutputTemps(t, directory)
		})
	}
}

func TestOutputConstructionAndOwnership(t *testing.T) {
	for _, kind := range []string{"missing", "surplus", "private", "private-node", "corrupt", "duplicate", "manifest-bytes", "manifest-model", "asset-missing", "asset-extra", "asset-corrupt", "entry"} {
		t.Run(kind, func(t *testing.T) {
			generation, client, assets := outputFixture(t, 1)
			switch kind {
			case "missing":
				for i, object := range generation.Objects {
					if object.Descriptor.Kind != format.KindManifest {
						generation.Objects = append(generation.Objects[:i], generation.Objects[i+1:]...)
						break
					}
				}
			case "surplus":
				stored, descriptor, err := format.Encode(format.Fragment{DocID: 1000, URL: "/surplus", Title: "extra"})
				if err != nil {
					t.Fatal(err)
				}
				generation.Objects = append(generation.Objects, tree.Object{Descriptor: descriptor, Stored: stored})
			case "private":
				generation.Objects[0].Descriptor.Kind = format.KindDocLeaf
			case "private-node":
				d := generation.Objects[0].Descriptor
				d.Kind = format.KindDocLeaf
				stored, descriptor, err := format.Encode(format.Node{Role: format.RoleDocs, Level: 1, Entries: []format.Entry{{Low: format.IDKey(0), High: format.IDKey(0), Child: d, Count: 1}}})
				if err != nil {
					t.Fatal(err)
				}
				generation.Objects = append(generation.Objects, tree.Object{Descriptor: descriptor, Stored: stored})
			case "corrupt":
				generation.Objects[0].Stored = bytes.Clone(generation.Objects[0].Stored)
				generation.Objects[0].Stored[0] ^= 1
			case "duplicate":
				generation.Objects = append(generation.Objects, generation.Objects[0])
			case "manifest-bytes":
				generation.ManifestObject.Stored = []byte("wrong")
			case "manifest-model":
				generation.Manifest.Lineage = "different"
			case "asset-missing":
				assets = nil
			case "asset-extra":
				assets = append(assets, AssetFile{Path: "client/other.js", Bytes: []byte("extra")})
			case "asset-corrupt":
				assets[0].Bytes[0] ^= 1
			case "entry":
				client.Digest = format.Digest(strings.Repeat("0", 64))
			}
			output, err := NewOutput(context.Background(), generation, client, assets)
			if err == nil || output != nil {
				t.Fatal("invalid construction returned output", err)
			}
			if (kind == "private" || kind == "private-node") && format.CodeOf(err) != format.CodeDescriptor {
				t.Fatal("private object was not rejected as a descriptor error", err)
			}
		})
	}
	generation, client, assets := outputFixture(t, 1)
	output, err := NewOutput(context.Background(), generation, client, assets)
	if err != nil {
		t.Fatal(err)
	}
	_, expected := fixtureOutput(t, 1)
	for _, object := range generation.Objects {
		object.Stored[0] ^= 1
	}
	assets[0].Bytes[0] ^= 1
	client.Path = "mutation"
	generation.Manifest.Lineage = "mutation"
	directory := t.TempDir()
	if err := output.Write(context.Background(), directory); err != nil {
		t.Fatal(err)
	}
	assertOutputFiles(t, directory, expected)
}

func TestOutputCancelledBeforeFilesystem(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	generation, client, assets := outputFixture(t, 1)
	if output, err := NewOutput(ctx, generation, client, assets); !errors.Is(err, context.Canceled) || output != nil {
		t.Fatal("cancelled construction returned output", err)
	}
	output, _ := fixtureOutput(t, 1)
	directory := filepath.Join(t.TempDir(), "absent")
	if err := output.Write(ctx, directory); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled write accepted", err)
	}
	if _, err := os.Lstat(directory); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cancelled write created output", err)
	}
	var absent *Output
	if err := absent.Write(context.Background(), directory); err == nil {
		t.Fatal("nil output accepted")
	}
	if err := (&Output{}).Write(context.Background(), directory); err == nil {
		t.Fatal("uninitialised output accepted")
	}
}

func TestOutputFaultsAndOrdering(t *testing.T) {
	old, oldFiles := fixtureOutput(t, 1)
	next, nextFiles := fixtureOutput(t, 2)
	directory := t.TempDir()
	if err := old.Write(context.Background(), directory); err != nil {
		t.Fatal(err)
	}
	points := []string{}
	seen := map[string]bool{}
	if err := next.write(context.Background(), directory, func(point string) error {
		if !seen[point] {
			points = append(points, point)
			seen[point] = true
		}
		if point == "head-renamed" {
			assertOutputFiles(t, directory, nextFiles)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"immutable-created", "immutable-written", "immutable-synced", "immutable-linked", "immutable-directory-synced", "manifest-ready", "head-created", "head-written", "head-synced", "head-renamed", "head-directory-synced"} {
		if !seen[required] {
			t.Fatalf("unobserved write boundary %s; points=%v", required, points)
		}
	}
	boom := errors.New("injected output fault")
	for _, point := range points {
		t.Run(point, func(t *testing.T) {
			directory := t.TempDir()
			if err := old.Write(context.Background(), directory); err != nil {
				t.Fatal(err)
			}
			fired := false
			err := next.write(context.Background(), directory, func(name string) error {
				if name == point && !fired {
					fired = true
					return boom
				}
				return nil
			})
			if !fired || !errors.Is(err, boom) {
				t.Fatal("fault was not returned", err)
			}
			head, err := os.ReadFile(filepath.Join(directory, "head.json"))
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case bytes.Equal(head, oldFiles["head.json"]):
				assertOutputFiles(t, directory, oldFiles)
			case bytes.Equal(head, nextFiles["head.json"]):
				assertOutputFiles(t, directory, nextFiles)
			default:
				t.Fatal("failure exposed a partial head")
			}
			assertNoOutputTemps(t, directory)
			if err := next.Write(context.Background(), directory); err != nil {
				t.Fatal("retry failed", err)
			}
			assertOutputFiles(t, directory, nextFiles)
		})
	}
	for _, point := range []string{"immutable-synced", "head-synced"} {
		t.Run("cancel-"+point, func(t *testing.T) {
			directory := t.TempDir()
			if err := old.Write(context.Background(), directory); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			err := next.write(ctx, directory, func(name string) error {
				if name == point {
					cancel()
				}
				return nil
			})
			if !errors.Is(err, context.Canceled) {
				t.Fatal("cancellation did not stop installation", err)
			}
			assertOutputFiles(t, directory, oldFiles)
			assertNoOutputTemps(t, directory)
		})
	}
	if reflect.DeepEqual(oldFiles, nextFiles) {
		t.Fatal("fault fixture did not change")
	}
}
