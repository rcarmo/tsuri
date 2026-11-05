package querydriver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/state"
)

func TestFieldTitlePostingAssembly(t *testing.T) {
	if err := fieldTitlePostingAssembly(); err != nil {
		t.Fatal(err)
	}
}
func fieldTitlePostingAssembly() error {
	ctx := context.Background()
	world := &fieldCheckpointWorld{}
	s, err := world.store()
	if err != nil {
		return err
	}
	defer os.RemoveAll(world.tmp)
	a, err := fieldUpdateDocument("a", "en", "heron marsh", "old title")
	if err != nil {
		return err
	}
	a.Extraction.Fields = &analysis.Fields{Meta: map[string]string{"description": "heron metadata"}}
	b, err := fieldUpdateDocument("b", "en", "heron marsh", "stable title")
	if err != nil {
		return err
	}
	b.Extraction.Fields = &analysis.Fields{Meta: map[string]string{"description": "heron metadata"}}
	docs := []build.Document{a, b}
	changes := build.ChangeSet{}
	for i := range docs {
		changes.Changes = append(changes.Changes, build.Change{Upsert: &docs[i]})
	}
	config := build.Options{Lineage: "field-retain", Config: state.Config{Metadata: []string{"description"}}}
	parent, err := build.Prepare(ctx, s, changes, config)
	if err != nil {
		return err
	}
	if err = fieldCheckpointPublish(s, parent); err != nil {
		return err
	}
	beforeRoot, err := s.Root(ctx)
	if err != nil {
		return err
	}
	beforeBytes, err := json.Marshal(beforeRoot)
	if err != nil {
		return err
	}
	beforeHost, err := filterFiles(s.OutputDir())
	if err != nil {
		return err
	}
	input := build.ChangeSet{Changes: []build.Change{{Upsert: &a}}}
	a.Title = "new title"
	beforeInput, _ := json.Marshal(input)
	calls := map[string]int{}
	observed := index.ObservePostings(ctx, func(profile, field string, id uint32) { calls[fmt.Sprintf("%s/%s/%d", profile, field, id)]++ })
	next, err := build.Prepare(observed, s, input, config)
	if err != nil {
		return err
	}
	if calls["en/title/0"] == 0 || len(calls) != 1 {
		return fmt.Errorf("A-SC029-057 actual assembler calls%v;want changed title only", calls)
	}
	afterInput, _ := json.Marshal(input)
	afterRoot, err := s.Root(ctx)
	if err != nil {
		return err
	}
	afterBytes, _ := json.Marshal(afterRoot)
	afterHost, err := filterFiles(s.OutputDir())
	if err != nil {
		return err
	}
	if !bytes.Equal(beforeInput, afterInput) || !bytes.Equal(beforeBytes, afterBytes) || !reflect.DeepEqual(beforeHost, afterHost) {
		return fmt.Errorf("A-SC029-057 caller/parent/host changed")
	}
	p0, p1 := parent.Manifest.Profiles[0], next.Manifest.Profiles[0]
	objects := append(slices.Clone(parent.Public), next.Public...)
	for _, i := range []int{0, 2} {
		before, err := fieldTerms(p0, parent.Public, p0.Fields[i].Name)
		if err != nil {
			return err
		}
		after, err := fieldTerms(p1, objects, p1.Fields[i].Name)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(before, after) {
			return fmt.Errorf("A-SC029-057 unchanged field %d terms changed", i)
		}
	}
	full, err := index.BuildGeneration(ctx, index.GenerationOptions{Lineage: next.Manifest.Lineage, Revision: next.Manifest.Revision, Metadata: config.Config.Metadata}, []index.Document{{ID: 0, URL: a.URL, Title: a.Title, Extraction: a.Extraction}, {ID: 1, URL: b.URL, Title: b.Title, Extraction: b.Extraction}})
	if err != nil {
		return err
	}
	if !bytes.Equal(next.ManifestObject.Stored, full.ManifestObject.Stored) {
		return fmt.Errorf("A-SC029-057 full manifest differs")
	}
	overlay, err := fieldReuseObjects(parent.Public)
	if err != nil {
		return err
	}
	wantObjects, err := fieldReuseObjects(full.Objects)
	if err != nil {
		return err
	}
	wantAdded, wantRemoved := map[format.Digest]bool{}, map[format.Digest]bool{}
	for digest := range wantObjects {
		if _, ok := overlay[digest]; !ok {
			wantAdded[digest] = true
		}
	}
	for digest := range overlay {
		if _, ok := wantObjects[digest]; !ok {
			wantRemoved[digest] = true
		}
	}
	for _, d := range next.Released {
		if d.Kind < 64 {
			if !wantRemoved[d.Digest] || overlay[d.Digest].Descriptor != d {
				return fmt.Errorf("A-SC029-057 unexpected public release")
			}
			delete(wantRemoved, d.Digest)
			delete(overlay, d.Digest)
		}
	}
	for _, o := range next.Public {
		if !wantAdded[o.Descriptor.Digest] {
			return fmt.Errorf("A-SC029-057 unexpected installed public object")
		}
		delete(wantAdded, o.Descriptor.Digest)
		overlay[o.Descriptor.Digest] = o
	}
	if len(wantAdded) != 0 || len(wantRemoved) != 0 {
		return fmt.Errorf("A-SC029-057 incomplete exact public delta")
	}
	if !reflect.DeepEqual(overlay, wantObjects) {
		return fmt.Errorf("A-SC029-057 full closure bytes differ")
	}
	for _, o := range parent.Public {
		got, e := s.Fetch(ctx, o.Descriptor)
		if e != nil || !bytes.Equal(got, o.Stored) {
			return fmt.Errorf("A-SC029-057 original stored bytes changed: %v", e)
		}
	}
	return publish.CheckPlan(ctx, s, next)
}
