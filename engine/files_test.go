package engine

import "testing"

func TestGoodFileName(t *testing.T) {
	for in, want := range map[string]string{
		"photo.jpg": "photo.jpg", "../../etc/passwd": "passwd", `C:\x\y.txt`: "y.txt", "": "file", "..": "file", ".bashrc": "bashrc",
		"a\nb\x00": "a_b_", "con.txt": "_con.txt", "COM1": "_COM1", "ü 1.pdf": "ü 1.pdf", "a:b?.txt": "a_b_.txt", "x/": "file", "bad\xff": "bad_",
	} {
		if got := goodFileName(in); got != want {
			t.Errorf("%q became %q", in, got)
		}
	}
}

func TestOwnTraffic(t *testing.T) {
	for _, c := range []struct {
		p    []byte
		want bool
	}{
		{packet(3, 2, 6, 40000, ownPort, 2), true},
		{packet(3, 2, 6, ownPort, ownPortTo, 18), true},
		{packet(3, 2, 6, 80, ownPort+5, 18), false}, // the answer to a connection of another program
		{packet(3, 2, 6, ownPort, 80, 2), false},
		{packet(3, 2, 17, 5, ownPort, 0), false},
	} {
		if ownTraffic(c.p) != c.want {
			t.Error(c.p[20:24], "should be", c.want)
		}
	}
}
