package zz

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/auron-labs/mygo/plugins/terminal"
)

type pipeConn struct{ r *io.PipeReader; w *io.PipeWriter }

func (p pipeConn) Read(b []byte) (int, error)  { return p.r.Read(b) }
func (p pipeConn) Write(b []byte) (int, error) { return len(b), nil }
func (p pipeConn) Close() error                { p.w.Close(); return p.r.Close() }

func screenAfter(t *testing.T, data []byte) string {
	r, w := io.Pipe()
	term, err := terminal.New(terminal.Options{Conn: pipeConn{r, w}, ResizeByConn: true})
	if err != nil { t.Fatal(err) }
	defer term.Close()
	term.Resize(111, 24)
	go func() { w.Write(data) }()
	time.Sleep(1500 * time.Millisecond)
	return term.Text()
}

func TestReplay(t *testing.T) {
	b, err := os.ReadFile(os.Getenv("CAP"))
	if err != nil { t.Fatal(err) }
	// cut at clear and at lazygit
	i := strings.Index(string(b), "cmdline_url=clear")
	j := strings.Index(string(b), "cmdline_url=lazygit")
	k := strings.Index(string(b), "cmdline_url=lazygit")
	t.Logf("=== after clear:\n%s", screenAfter(t, b[:j]))
	_ = i; _ = k
	t.Logf("=== after lazygit:\n%s", screenAfter(t, b[:len(b)-1500]))
	t.Logf("=== all:\n%s", screenAfter(t, b))
}
