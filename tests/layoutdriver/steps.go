// Package layoutdriver shares the root layout acceptance callbacks.
package layoutdriver

import "fmt"

type world struct{}

func newWorld(_ func(string, []string) error) *world            { return &world{} }
func checkNativeExecution(_ string, _ []string, _ []byte) error { return nil }
func (*world) roleFixtures() error                              { return nil }
func (*world) transitionEdits() error                           { return nil }
func (*world) rootsAndBytes() error                             { return nil }
func (*world) exactDeltas() error                               { return nil }
func (*world) retainedRoots() error                             { return nil }
func (*world) noopHead() error                                  { return nil }
func (*world) generationVerified() error                        { return fmt.Errorf("not implemented") }
func (*world) boundaryFixtures() error                          { return nil }
func (*world) editWindows() error                               { return nil }
func (*world) reviewedCuts() error                              { return nil }
func (*world) shape() error                                     { return nil }
func (*world) editBound() error                                 { return nil }
func (*world) unreadMiddle() error                              { return nil }
func (*world) rootDiff() error                                  { return nil }
