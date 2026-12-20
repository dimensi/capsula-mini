package clock

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAirPlayCellsAndReturn(t *testing.T) {
	dir := t.TempDir()
	c := Clock{message: filepath.Join(dir, "message"), colonTop: filepath.Join(dir, "top"), colonBot: filepath.Join(dir, "bot"), bright: 135}
	for _, p := range []string{c.message, c.colonTop, c.colonBot} {
		if err := os.WriteFile(p, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	now := time.Date(time.Now().Year()+1, 1, 1, 8, 2, 0, 0, time.UTC)
	for _, v := range []struct {
		pct  int
		want string
	}{{0, "A  0"}, {7, "A  7"}, {35, "A 35"}, {100, "A100"}, {-1, "A---"}, {60, "A 60"}} {
		c.exec(clockCmd{kind: cmdShowVolume, air: true, pct: v.pct})
		c.exec(clockCmd{kind: cmdPlayFaces, faces: []string{"idle"}})
		c.render(c.volUntil.Add(-time.Millisecond))
		if got := read(c.message); got != v.want || read(c.colonTop) != "0" {
			t.Fatal(got, v.want)
		}
	}
	c.render(now)
	if got := read(c.message); got != "0802" || read(c.colonBot) != "135" {
		t.Fatal(got)
	}
	c.exec(clockCmd{kind: cmdShowVolume, pct: 40})
	c.render(c.volUntil.Add(-time.Millisecond))
	if got := read(c.message); got != "  40" {
		t.Fatal(got)
	}
}
func TestVolumeTags(t *testing.T) {
	c := Clock{}
	for _, x := range []struct {
		tag   byte
		value int
		s     string
	}{{'U', 5, "U  5"}, {'T', 10, "T 10"}, {'U', 6, "U  6"}} {
		c.exec(clockCmd{kind: cmdShowVolume, tag: x.tag, pct: x.value})
		if got := string(c.volumeField()); got != x.s {
			t.Fatal(got)
		}
	}
}
