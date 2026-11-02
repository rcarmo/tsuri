package publish

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/build"
	"gitea.local/rcarmo/tsuri/internal/rewrite/index"
	"gitea.local/rcarmo/tsuri/internal/rewrite/state"
)

func TestPublicationCrashChild(t *testing.T) {
	private := os.Getenv("TSURI_PROTOCOL_CRASH_STORE")
	if private == "" {
		return
	}
	ctx := context.Background()
	armed := false
	eventIndex := 0
	target, err := strconv.Atoi(os.Getenv("TSURI_PROTOCOL_CRASH_EVENT"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := state.Open(private, os.Getenv("TSURI_PROTOCOL_CRASH_PUBLIC"), state.WithFaultHook(func(state.Event) error {
		if armed {
			eventIndex++
			if eventIndex == target {
				os.Exit(73)
			}
		}
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	extraction, err := analysis.ExtractText("alpha beta", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	doc := build.Document{SourceKey: "a", URL: "/a", Title: "Title", Extraction: extraction}
	options := build.Options{Lineage: "publish-envelope", Client: &build.ClientBundle{Entry: "client/0123456789abcdef/tsuri.js", Files: []index.AssetFile{{Path: "client/0123456789abcdef/tsuri.js", Bytes: []byte("export default 1;")}}}}
	p, err := build.Prepare(ctx, s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, options)
	if err != nil {
		t.Fatal(err)
	}
	hostEvent := os.Getenv("TSURI_PROTOCOL_CRASH_HOST")
	h, err := NewLocalHost(ctx, s.OutputDir(), LocalHostOptions{Fault: func(event string) error {
		if armed && hostEvent != "" && event == hostEvent {
			os.Exit(73)
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	armed = true
	verifyOptions := protocolOptions(t, p)
	verifyOptions.Verify = VerifyCandidate
	if _, err = Publish(ctx, s, h, p, verifyOptions); err != nil {
		t.Fatal(err)
	}
	t.Fatal("crash point was not reached")
}
func TestPublicationAbruptFailureMatrix(t *testing.T) {
	ctx := context.Background()
	var events []state.Event
	s, p, h, o := protocolFixture(t)
	tracked, err := state.Open(s.Dir(), s.OutputDir(), state.WithFaultHook(func(event state.Event) error { events = append(events, event); return nil }))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Publish(ctx, tracked, h, p, o); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cases := make([]struct {
		name  string
		event int
		host  string
	}, 0, len(events)+2)
	for i, event := range events {
		cases = append(cases, struct {
			name  string
			event int
			host  string
		}{event.Operation + "/" + event.Path + "/" + strconv.Itoa(i), i + 1, ""})
	}
	for _, name := range []string{"head-renamed", "head-directory-synced"} {
		cases = append(cases, struct {
			name  string
			event int
			host  string
		}{name, -1, name})
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			s, p, h, o := protocolFixture(t)
			childCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			child := exec.CommandContext(childCtx, executable, "-test.run=^TestPublicationCrashChild$", "-test.count=1")
			child.Env = append(os.Environ(), "TSURI_PROTOCOL_CRASH_STORE="+s.Dir(), "TSURI_PROTOCOL_CRASH_PUBLIC="+s.OutputDir(), "TSURI_PROTOCOL_CRASH_EVENT="+strconv.Itoa(test.event), "TSURI_PROTOCOL_CRASH_HOST="+test.host)
			output, err := child.CombinedOutput()
			exit, ok := err.(*exec.ExitError)
			if !ok || exit.ExitCode() != 73 {
				t.Fatalf("child did not crash at boundary: %v %s", err, output)
			}
			root, err := s.Root(ctx)
			if err != nil || root != nil {
				t.Fatal("crash changed private root", err)
			}
			head, err := h.Head(ctx)
			if err != nil {
				t.Fatal(err)
			}
			receipt, err := Recover(ctx, s, h, o)
			if head.Bytes == nil {
				if state.CodeOf(err) != "nothing_to_recover" {
					t.Fatal("parent recovery", err)
				}
				phase(t, s, "")
				return
			}
			if !bytes.Equal(head.Bytes, p.Head) || err != nil || receipt == nil {
				t.Fatal("candidate recovery", err)
			}
			if err = s.WithLock(ctx, func(tx *state.Locked) error { return tx.Commit(*receipt) }); err != nil {
				t.Fatal(err)
			}
			root, err = s.Root(ctx)
			if err != nil || root == nil || root.Pointer.Manifest != p.Pointer.Manifest {
				t.Fatal("mixed promotion", err)
			}
		})
	}
	t.Logf("checked %d abrupt publication boundaries", len(cases))
}
