package publishdriver

import (
	"errors"
	"fmt"
	"gitea.local/rcarmo/tsuri/internal/clientsrc"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestMain(m *testing.M) {
	if os.Getenv("TSURI_HARNESS") != "publish-bdd" {
		repo, e := filepath.Abs("../..")
		if e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
		exe, e := os.Executable()
		if e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
		cmd, e := clientsrc.HarnessCommand(repo, "publish-bdd", "tests")
		if e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
		cmd.Args = append(cmd.Args, exe)
		cmd.Args = append(cmd.Args, os.Args[1:]...)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		cmd.Env = os.Environ()
		e = cmd.Run()
		if e == nil {
			os.Exit(0)
		}
		var x *exec.ExitError
		if errors.As(e, &x) {
			os.Exit(x.ExitCode())
		}
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
	os.Exit(m.Run())
}
