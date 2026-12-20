package panel

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func item(code, v string) string {
	body := ""
	if v != "" {
		body = "\n<data encoding=\"base64\">\n" + base64.StdEncoding.EncodeToString([]byte(v)) + "</data>"
	}
	return fmt.Sprintf("<item><type>73736e63</type><code>%x</code><length>%d</length>%s</item>\n", code, len(v), body)
}
func TestMetadata(t *testing.T) {
	for raw, want := range map[string]int{"-144": -1, "-30": 0, "-19.50": 35, "-15": 50, "-0.01": 100, "0": 100} {
		e, ok := decodeItem([]byte(item("pvol", raw+",-35.26,-96.00,0.00")))
		if !ok || e.pct != want {
			t.Fatal(raw, e)
		}
	}
	for _, raw := range []string{"-31,0,0,0", "NaN,0,0,0", "+Inf,0,0,0", "1,2,3,4", "-3,0", "-1,0,0,NaN"} {
		if _, ok := decodeItem([]byte(item("pvol", raw))); ok {
			t.Fatal(raw)
		}
	}
	out := make(chan airEvent, 5)
	scanAir(context.Background(), strings.NewReader("<item>"+strings.Repeat("x", 4000)+"\n"+item("pbeg", "")+item("pvol", "-21.0,0,0,0")+item("pend", "")), out)
	if len(out) != 3 || (<-out).code != "pbeg" || (<-out).pct != 30 || (<-out).code != "pend" {
		t.Fatal("lost event")
	}
}
func TestRealFIFO(t *testing.T) {
	path := filepath.Join(t.TempDir(), "metadata")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := make(chan airEvent, 1)
	done := make(chan struct{})
	go func() { defer close(done); readAir(ctx, path, out) }()
	var f *os.File
	var err error
	for i := 0; i < 50; i++ {
		f, err = os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		if err == nil {
			break
		}
		time.Sleep(time.Millisecond * 10)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, s := range strings.SplitAfter(item("pvol", "-12.00,-20,-96,0"), "\n") {
		if _, err := f.WriteString(s); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case e := <-out:
		if e.pct != 60 {
			t.Fatal(e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no metadata")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("blocked reader")
	}
}
