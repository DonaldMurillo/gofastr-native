package desktop

import (
	"fmt"
	"os"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
)

func TestMain(m *testing.M) {
	// RunGame must run on the main thread and opens a visible window, so
	// the graphics check is opt-in.
	if os.Getenv("GOFASTR_DESKTOP_GPU_TEST") == "1" {
		if err := testGPUWorkspace(ebiten.GraphicsLibraryMetal); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("Metal workspace rendered and preserved the paused viewport during replay")
	}
	os.Exit(m.Run())
}
