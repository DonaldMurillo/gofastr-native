package desktop

import (
	"fmt"
	"os"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
)

func TestMain(m *testing.M) {
	// RunGame must run on the main thread and needs an X server (Xvfb
	// will do), so the graphics check is opt-in.
	if os.Getenv("GOFASTR_DESKTOP_GPU_TEST") == "1" {
		if err := testGPUWorkspace(ebiten.GraphicsLibraryOpenGL); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("OpenGL workspace rendered and preserved the paused viewport during replay")
	}
	os.Exit(m.Run())
}
