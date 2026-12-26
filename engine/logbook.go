package engine

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.zx2c4.com/wireguard/device"
)

// The logbook holds what the service did, in much more detail than the journal
// of the system. It is a file next to the settings, so that a fault can still be
// understood on the next day and after a crash. Its size is limited.
//
// Never write codes, PINs, private keys or the contents of traffic into it.
type logbook struct {
	mu   sync.Mutex
	ring []string // newest last
	path string
	file *os.File
	size int64
}

const (
	bookLines = 3000
	bookSize  = 4 << 20 // each of the files
	bookFiles = 3       // older ones, mesh.log.1 is the newest of them
)

var book logbook

const bookName = "mesh.log"

// openBook starts writing to a file. The normal messages go there too.
func openBook(dir string) error {
	book.mu.Lock()
	err := book.open(filepath.Join(dir, bookName))
	book.mu.Unlock()
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	log.SetOutput(io.MultiWriter(&book, os.Stderr)) // in this order, a Windows service has no stderr
	if f, e := os.OpenFile(filepath.Join(dir, "crash.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); e == nil {
		if i, e := f.Stat(); e == nil && i.Size() > 1<<20 {
			_ = f.Truncate(0)
		}
		_ = debug.SetCrashOutput(f, debug.CrashOptions{})
		f.Close()
	}
	detail("start", "version %s, %s %s, %s, process %d", Version, runtime.GOOS, runtime.GOARCH, runtime.Version(), os.Getpid())
	return err
}

func (b *logbook) open(path string) error {
	if b.file != nil {
		b.file.Close()
		b.file = nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	b.path, b.file, b.size = path, f, 0
	if i, err := f.Stat(); err == nil {
		b.size = i.Size()
	}
	return nil
}

// Write takes whole lines from the log package.
func (b *logbook) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ring = append(b.ring, strings.TrimRight(string(p), "\n"))
	if len(b.ring) > bookLines+bookLines/4 {
		b.ring = slices.Clone(b.ring[len(b.ring)-bookLines:])
	}
	if b.file == nil {
		return len(p), nil
	}
	if b.size > bookSize {
		b.file.Close()
		b.file = nil
		for i := bookFiles; i > 1; i-- {
			_ = os.Rename(fmt.Sprintf("%s.%d", b.path, i-1), fmt.Sprintf("%s.%d", b.path, i))
		}
		_ = os.Rename(b.path, b.path+".1")
		if b.open(b.path) != nil {
			return len(p), nil
		}
	}
	n, _ := b.file.Write(p)
	b.size += int64(n)
	return len(p), nil // a full disk must not stop the mesh
}

// tail returns the newest lines.
func (b *logbook) tail(n int) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Join(b.ring[max(0, len(b.ring)-n):], "\n")
}

// detail writes to the logbook only. area says which part of the program speaks.
func detail(area, format string, a ...any) {
	fmt.Fprintf(&book, "%s [%s] %s\n", time.Now().Format("2006/01/02 15:04:05.000000"), area, strings.ReplaceAll(fmt.Sprintf(format, a...), "\n", " | "))
}

// Note lets an app write into the same logbook.
func Note(area, text string) { detail(area, "%s", text) }

// OpenBook is for apps, which have no service.
func OpenBook(dir string) error { return openBook(dir) }

// Book returns the newest lines of the logbook.
func Book(lines int) string { return book.tail(lines) }

// took logs how long a step lasted: defer took("tun", "creating it")().
func took(area, what string) func() {
	start := time.Now()
	detail(area, "%s ...", what)
	return func() { detail(area, "%s took %s", what, time.Since(start).Round(time.Millisecond)) }
}

// fewLines lets only some lines through in a while. Anybody can send packets that
// WireGuard complains about, and they must not push everything else out.
type fewLines struct {
	mu    sync.Mutex
	since time.Time
	n     int
}

func (l *fewLines) ok() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if time.Since(l.since) > 10*time.Second {
		l.since, l.n = time.Now(), 0
	}
	l.n++
	return l.n <= 200
}

// wgLogger passes on what WireGuard says, without the two lines it writes for
// every quiet moment of every device.
func wgLogger(id byte, onInvalidResponse func()) *device.Logger {
	area := fmt.Sprintf("wg%d", id)
	few := &fewLines{}
	return &device.Logger{
		Verbosef: func(f string, a ...any) {
			if strings.Contains(f, "keepalive packet") || strings.Contains(f, "Routine:") {
				return
			}
			if few.ok() {
				detail(area, f, a...)
			}
			if onInvalidResponse != nil && strings.HasPrefix(f, invalidResponse) {
				onInvalidResponse()
			}
		},
		Errorf: func(f string, a ...any) {
			if strings.HasSuffix(fmt.Sprintf(f, a...), "no known endpoint for peer") { // a device that is off
				detail(area, f, a...)
				return
			}
			log.Printf(area+": "+f, a...)
		},
	}
}

const invalidResponse = "Received invalid response message"

var (
	addr4 = regexp.MustCompile(`\b\d{1,3}(\.\d{1,3}){3}\b`)
	addr6 = regexp.MustCompile(`(?i)\b[0-9a-f]{1,4}(:[0-9a-f]{0,4}){3,7}(%[\w.]+)?`)
)

// maskAll hides public addresses in a text. Private ones stay, because a fault
// is hard to find without them.
func maskAll(s string) string {
	hide := func(m string) string {
		a, err := netip.ParseAddr(m)
		if err != nil || a.IsPrivate() || a.IsLoopback() || a.IsUnspecified() || a.IsLinkLocalUnicast() {
			return m
		}
		if a.Is4() {
			b := a.As4()
			return fmt.Sprintf("%d.%d.x.x", b[0], b[1])
		}
		b := a.As16()
		return fmt.Sprintf("%x:%x:x", uint16(b[0])<<8|uint16(b[1]), uint16(b[2])<<8|uint16(b[3]))
	}
	return addr6.ReplaceAllStringFunc(addr4.ReplaceAllStringFunc(s, hide), hide)
}

// bookFrom reads the newest part of the files, which reach back further than the
// memory does.
func bookFrom(dir string, limit int64) []byte {
	var out []byte
	for i := bookFiles; i >= 0; i-- {
		p := filepath.Join(dir, bookName)
		if i > 0 {
			p = fmt.Sprintf("%s.%d", p, i)
		}
		b, _ := os.ReadFile(p)
		out = append(out, b...)
	}
	if int64(len(out)) > limit {
		out = out[int64(len(out))-limit:]
		if i := bytes.IndexByte(out, '\n'); i >= 0 {
			out = out[i+1:]
		}
	}
	return out
}
