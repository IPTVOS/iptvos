package ffx

import (
	"context"
	"os"
)

// InputFD is the path under which a run started with WithInput reads its
// input: the file the agent opened, given to the program as descriptor 3,
// so the run never resolves the source's own path (#128).
const InputFD = "/proc/self/fd/3"

type inputKey struct{}

// WithInput gives every run started with the returned context the file f
// as descriptor 3 (read it as InputFD).
func WithInput(ctx context.Context, f *os.File) context.Context {
	return context.WithValue(ctx, inputKey{}, f)
}

// InputFile is the file runs started with ctx get as descriptor 3 (nil
// without WithInput): for fakes of the import's media in tests, which read
// it in their own process.
func InputFile(ctx context.Context) *os.File { return inputOf(ctx) }

func inputOf(ctx context.Context) *os.File {
	f, _ := ctx.Value(inputKey{}).(*os.File)
	return f
}
