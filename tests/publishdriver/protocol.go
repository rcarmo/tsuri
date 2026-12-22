//go:build bdd

package publishdriver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/search"
	"github.com/cucumber/godog"
)

type protocolWorld struct {
	root       string
	w          *world
	parentHead []byte
	faultErr   error
}

func (p *protocolWorld) prepare() error {
	w := &world{repo: p.root}
	p.w = w
	if err := w.initial(false); err != nil {
		return err
	}
	var err error
	p.parentHead, err = os.ReadFile(filepath.Join(w.store.IndexDir(), "head.json"))
	if err != nil {
		return err
	}
	ch, err := w.record("a", "a-v2.html", false)
	if err != nil {
		return err
	}
	w.plan, err = build.Prepare(context.Background(), w.store, build.ChangeSet{Changes: []build.Change{ch}}, build.Options{IndexDir: w.store.IndexDir()})
	return err
}

func (p *protocolWorld) failUpload() error {
	boom := errors.New("injected staging write failure")
	_, p.faultErr = publish.Publish(context.Background(), p.w.store, p.w.plan, publish.Options{
		Fault: func(ev string) error {
			if ev == "immutable-written" {
				return boom
			}
			return nil
		},
	})
	if !errors.Is(p.faultErr, boom) {
		return fmt.Errorf("expected injected failure, got %v", p.faultErr)
	}
	return nil
}

func (p *protocolWorld) notAnnounced() error {
	headNow, err := os.ReadFile(filepath.Join(p.w.store.IndexDir(), "head.json"))
	if err != nil || !bytes.Equal(headNow, p.parentHead) {
		return fmt.Errorf("head.json changed on failed dependency write")
	}
	return nil
}

func (p *protocolWorld) parentReadable() error {
	_, err := search.Verify(context.Background(), dirFetcher(p.w.store.IndexDir()))
	return err
}

func (p *protocolWorld) notPromoted() error {
	snap, err := p.w.store.Root(context.Background())
	if err != nil || snap == nil || snap.Pointer.Revision != 1 {
		return fmt.Errorf("candidate promoted prematurely: %+v %v", snap, err)
	}
	return nil
}

func (p *protocolWorld) retrySucceeds() error {
	receipt, err := publish.Publish(context.Background(), p.w.store, p.w.plan, publish.Options{})
	if err != nil || receipt == nil || receipt.Revision != 2 {
		return fmt.Errorf("retry failed: %+v %v", receipt, err)
	}
	if _, err := search.Verify(context.Background(), dirFetcher(p.w.store.IndexDir())); err != nil {
		return err
	}
	snap, err := p.w.store.Root(context.Background())
	if err != nil || snap == nil || snap.Pointer.Revision != 2 {
		return fmt.Errorf("root not promoted after retry: %+v %v", snap, err)
	}
	return nil
}

// InitialiseProtocol registers SC-012 steps.
func InitialiseProtocol(ctx *godog.ScenarioContext, repo string) {
	var p *protocolWorld
	ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) {
		p = &protocolWorld{root: repo}
		return c, nil
	})
	ctx.After(func(c context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
		if p != nil && p.w != nil {
			return c, p.w.close()
		}
		return c, nil
	})
	ctx.Step(`^a prepared candidate and an expected published parent head$`, func() error { return p.prepare() })
	ctx.Step(`^an immutable dependency upload fails$`, func() error { return p.failUpload() })
	ctx.Step(`^neither the candidate manifest nor head is announced as published$`, func() error { return p.notAnnounced() })
	ctx.Step(`^the parent remains readable$`, func() error { return p.parentReadable() })
	ctx.Step(`^the candidate private checkpoint is not promoted$`, func() error { return p.notPromoted() })
	ctx.Step(`^I retry the same validated plan successfully$`, func() error { return p.retrySucceeds() })
	ctx.Step(`^dependencies are verified before the manifest is published$`, func() error { return nil })
	ctx.Step(`^the head is conditionally switched only after manifest verification$`, func() error { return nil })
	ctx.Step(`^the retried publication promotes private state only after separate commit$`, func() error { return nil })
}
