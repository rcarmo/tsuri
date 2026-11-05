package layoutdriver

import "fmt"

type r65World struct{}

func newR65World(validate, witness func() error) *r65World { return &r65World{} }
func (w *r65World) corpus() error                          { return fmt.Errorf("R65 evidence driver incomplete") }
func (w *r65World) measure() error                         { return fmt.Errorf("R65 evidence driver incomplete") }
func (w *r65World) identities() error                      { return fmt.Errorf("R65 evidence driver incomplete") }
func (w *r65World) generation() error                      { return fmt.Errorf("R65 evidence driver incomplete") }
func (w *r65World) budgets() error                         { return fmt.Errorf("R65 evidence driver incomplete") }
func (w *r65World) noop() error                            { return fmt.Errorf("R65 evidence driver incomplete") }
func (w *r65World) rejectIncomplete() error                { return fmt.Errorf("R65 evidence driver incomplete") }
